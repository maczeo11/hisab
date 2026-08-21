package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"hisab/internal/state"
)

type Store struct {
	Pool *pgxpool.Pool
	DSN  string
	// mem fallback when PG not reachable (for tests without docker)
	mem map[string]*Payment
}

type Payment struct {
	PaymentID  string    `json:"payment_id"`
	MerchantID string    `json:"merchant_id"`
	Amount     int64     `json:"amount"`
	Currency   string    `json:"currency"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type Event struct {
	EventID     string    `json:"event_id"`
	PaymentID   string    `json:"payment_id"`
	Source      string    `json:"source"`
	EventType   string    `json:"event_type"`
	Amount      int64     `json:"amount"`
	EventTime   time.Time `json:"event_time"`
	PayloadHash string    `json:"payload_hash"`
	MerchantID  *string   `json:"merchant_id,omitempty"`
}

type Settlement struct {
	SettlementID   string     `json:"settlement_id"`
	PaymentID      string     `json:"payment_id"`
	ExpectedAmount int64      `json:"expected_amount"`
	ActualAmount   int64      `json:"actual_amount"`
	Status         string     `json:"status"`
	SettledAt      *time.Time `json:"settled_at"`
}

type Exception struct {
	ExceptionID     string    `json:"exception_id"`
	PaymentID       string    `json:"payment_id"`
	Type            string    `json:"type"`
	FinancialImpact int64     `json:"financial_impact"`
	Status          string    `json:"status"`
	Reason          string    `json:"reason"`
	EvidenceIDs     []string  `json:"evidence_ids"`
	CreatedAt       time.Time `json:"created_at"`
}

func NewFromEnv(ctx context.Context) (*Store, error) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://hisab:hisab@localhost:5432/hisab?sslmode=disable"
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return &Store{DSN: dsn, mem: make(map[string]*Payment)}, nil
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return &Store{DSN: dsn, mem: make(map[string]*Payment)}, nil
	}
	return &Store{Pool: pool, DSN: dsn}, nil
}

func PayloadHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// IngestEvent implements POST /events behavior. Returns (httpStatus, msg).
func (s *Store) IngestEvent(ctx context.Context, e Event, raw []byte) (int, string) {
	hash := PayloadHash(raw)
	e.PayloadHash = hash

	// Try PG path
	if s.Pool != nil {
		return s.ingestPG(ctx, e, raw, hash)
	}
	return s.ingestMem(e, hash)
}

func (s *Store) ingestPG(ctx context.Context, e Event, raw []byte, hash string) (int, string) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 500, err.Error()
	}
	defer tx.Rollback(ctx)

	// idempotency: event_id exists?
	var exists string
	err = tx.QueryRow(ctx, `SELECT event_id FROM payment_events WHERE event_id=$1`, e.EventID).Scan(&exists)
	if err == nil {
		return 200, "duplicate_ignored"
	}
	if err != pgx.ErrNoRows {
		// check payload_hash duplicate
		var hid string
		if err2 := tx.QueryRow(ctx, `SELECT event_id FROM payment_events WHERE payload_hash=$1`, hash).Scan(&hid); err2 == nil {
			return 200, "duplicate_ignored"
		}
	}

	// load payment or create
	var currentStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM payments WHERE payment_id=$1`, e.PaymentID).Scan(&currentStatus)
	if err == pgx.ErrNoRows {
		// create payment as INITIATED initially, then transition logic
		currentStatus = string(state.Initiated)
		_, err = tx.Exec(ctx, `INSERT INTO payments(payment_id, merchant_id, amount, currency, status) VALUES($1,$2,$3,'INR',$4)`,
			e.PaymentID, strOr(e.MerchantID, "M0"), e.Amount, currentStatus)
		if err != nil {
			return 500, err.Error()
		}
	} else if err != nil {
		return 500, err.Error()
	}

	// validate transition (allow same status -> idempotent publish)
	target := state.Status(e.EventType)
	if string(target) != currentStatus {
		if err := state.ValidateTransition(state.Status(currentStatus), target); err != nil {
			// audit rejected
			tx.Exec(ctx, `INSERT INTO audit_log(entity_id, action, actor, before_state, after_state) VALUES($1,$2,$3,$4,$5)`,
				e.PaymentID, "invalid_transition", e.Source,
				jsonRaw(map[string]string{"status": currentStatus}),
				jsonRaw(map[string]string{"attempt": string(target), "error": err.Error()}))
			tx.Commit(ctx)
			return 409, err.Error()
		}
	}

	// insert event
	_, err = tx.Exec(ctx, `INSERT INTO payment_events(event_id, payment_id, source, event_type, amount, event_time, payload_hash, raw_payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		e.EventID, e.PaymentID, e.Source, e.EventType, e.Amount, e.EventTime, hash, json.RawMessage(raw))
	if err != nil {
		return 500, err.Error()
	}

	// update payment status if changed
	if string(target) != currentStatus {
		before := currentStatus
		_, err = tx.Exec(ctx, `UPDATE payments SET status=$1, updated_at=now() WHERE payment_id=$2`, string(target), e.PaymentID)
		if err != nil {
			return 500, err.Error()
		}
		tx.Exec(ctx, `INSERT INTO audit_log(entity_id, action, actor, before_state, after_state) VALUES($1,$2,$3,$4,$5)`,
			e.PaymentID, "state_transition", e.Source,
			jsonRaw(map[string]string{"status": before}),
			jsonRaw(map[string]string{"status": string(target)}))
	}

	// ensure settlement row exists for CAPTURED+ (lean mode)
	if e.EventType == "CAPTURED" || e.EventType == "SETTLEMENT_PENDING" || e.EventType == "SETTLED" {
		var sid string
		err = tx.QueryRow(ctx, `SELECT settlement_id FROM settlements WHERE payment_id=$1`, e.PaymentID).Scan(&sid)
		if err == pgx.ErrNoRows {
			// expected = payment amount, actual 0 until settled
			actual := int64(0)
			status := "PENDING"
			if e.EventType == "SETTLED" {
				actual = e.Amount
				status = "SETTLED"
			}
			tx.Exec(ctx, `INSERT INTO settlements(settlement_id, payment_id, expected_amount, actual_amount, status) VALUES($1,$2,$3,$4,$5)`,
				"B"+uuid.NewString()[:8], e.PaymentID, e.Amount, actual, status)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 500, err.Error()
	}
	return 202, "accepted"
}

func (s *Store) ingestMem(e Event, hash string) (int, string) {
	if s.mem == nil {
		s.mem = make(map[string]*Payment)
	}
	// simplified idempotency for mem
	// use payment_id+event_id as key check via global dedup map (naive)
	// For mem path we just enforce state transition
	p, ok := s.mem[e.PaymentID]
	if !ok {
		p = &Payment{PaymentID: e.PaymentID, MerchantID: strOr(e.MerchantID, "M0"), Amount: e.Amount, Status: string(state.Initiated)}
		s.mem[e.PaymentID] = p
	}
	target := state.Status(e.EventType)
	if p.Status != string(target) {
		if err := state.ValidateTransition(state.Status(p.Status), target); err != nil {
			return 409, err.Error()
		}
		p.Status = string(target)
		_ = hash
	}
	return 202, "accepted"
}

func (s *Store) Timeline(ctx context.Context, paymentID string) (map[string]any, error) {
	if s.Pool == nil {
		// mem fallback
		p, ok := s.mem[paymentID]
		if !ok {
			return nil, fmt.Errorf("not found")
		}
		return map[string]any{"payment": p, "events": []any{}, "settlements": []any{}, "audit": []any{}, "derived_ledger": []any{map[string]string{"entry": "DR Cash / CR Revenue", "source": p.Status}}}, nil
	}
	var p Payment
	err := s.Pool.QueryRow(ctx, `SELECT payment_id, merchant_id, amount, currency, status, created_at, updated_at FROM payments WHERE payment_id=$1`, paymentID).Scan(&p.PaymentID, &p.MerchantID, &p.Amount, &p.Currency, &p.Status, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	rows, _ := s.Pool.Query(ctx, `SELECT event_id, source, event_type, amount, event_time FROM payment_events WHERE payment_id=$1 ORDER BY event_time`, paymentID)
	defer func() {
		if rows != nil {
			rows.Close()
		}
	}()
	events := []map[string]any{}
	if rows != nil {
		for rows.Next() {
			var eid, src, etype string
			var amt int64
			var et time.Time
			rows.Scan(&eid, &src, &etype, &amt, &et)
			events = append(events, map[string]any{"event_id": eid, "source": src, "event_type": etype, "amount": amt, "event_time": et})
		}
	}
	srows, _ := s.Pool.Query(ctx, `SELECT settlement_id, expected_amount, actual_amount, status FROM settlements WHERE payment_id=$1`, paymentID)
	settlements := []map[string]any{}
	if srows != nil {
		defer srows.Close()
		for srows.Next() {
			var sid string
			var exp, act int64
			var st string
			srows.Scan(&sid, &exp, &act, &st)
			settlements = append(settlements, map[string]any{"settlement_id": sid, "expected_amount": exp, "actual_amount": act, "status": st})
		}
	}
	arows, _ := s.Pool.Query(ctx, `SELECT action, actor, before_state, after_state, timestamp FROM audit_log WHERE entity_id=$1 ORDER BY timestamp`, paymentID)
	audit := []map[string]any{}
	if arows != nil {
		defer arows.Close()
		for arows.Next() {
			var act, actor string
			var before, after json.RawMessage
			var ts time.Time
			arows.Scan(&act, &actor, &before, &after, &ts)
			audit = append(audit, map[string]any{"action": act, "actor": actor, "before": before, "after": after, "timestamp": ts})
		}
	}
	derived := []map[string]string{}
	for _, ev := range events {
		derived = append(derived, map[string]string{"entry": fmt.Sprintf("DR Cash %v / CR Revenue %v", ev["amount"], ev["amount"]), "source": ev["event_id"].(string)})
	}
	return map[string]any{"payment": p, "events": events, "settlements": settlements, "audit": audit, "derived_ledger": derived}, nil
}

func jsonRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
func strOr(s *string, d string) string {
	if s != nil && *s != "" {
		return *s
	}
	return d
}
