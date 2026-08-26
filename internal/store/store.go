package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"hisab/internal/state"
)

type Store struct {
	Pool *pgxpool.Pool
	DSN  string
	mu   sync.RWMutex
	// mem fallback when PG not reachable (for tests without docker)
	mem        map[string]*Payment
	memEvents  map[string]map[string]Event // payment_id -> event_id -> Event
	memHashes  map[string]bool             // payload_hash -> seen
	memAudit   map[string][]map[string]any
	memSettle  map[string][]*Settlement // multiple per payment
	memLedger  map[string][]map[string]any
	memExcept  []Exception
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
		return &Store{DSN: dsn, mem: make(map[string]*Payment), memEvents: make(map[string]map[string]Event), memHashes: make(map[string]bool), memAudit: make(map[string][]map[string]any), memSettle: make(map[string][]*Settlement), memLedger: make(map[string][]map[string]any)}, nil
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return &Store{DSN: dsn, mem: make(map[string]*Payment), memEvents: make(map[string]map[string]Event), memHashes: make(map[string]bool), memAudit: make(map[string][]map[string]any), memSettle: make(map[string][]*Settlement), memLedger: make(map[string][]map[string]any)}, nil
	}
	return &Store{Pool: pool, DSN: dsn, mem: make(map[string]*Payment), memEvents: make(map[string]map[string]Event), memHashes: make(map[string]bool), memAudit: make(map[string][]map[string]any), memSettle: make(map[string][]*Settlement), memLedger: make(map[string][]map[string]any)}, nil
}

func PayloadHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// IngestEvent implements POST /events behavior. Returns (httpStatus, msg).
func (s *Store) IngestEvent(ctx context.Context, e Event, raw []byte) (int, string) {
	hash := PayloadHash(raw)
	e.PayloadHash = hash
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
		return 500, err.Error()
	}
	// also check payload_hash duplicate
	var hid string
	if err := tx.QueryRow(ctx, `SELECT event_id FROM payment_events WHERE payload_hash=$1`, hash).Scan(&hid); err == nil {
		return 200, "duplicate_ignored"
	} else if err != pgx.ErrNoRows {
		return 500, err.Error()
	}

	// load payment or create
	var currentStatus string
	var currentAmount int64
	err = tx.QueryRow(ctx, `SELECT status, amount FROM payments WHERE payment_id=$1`, e.PaymentID).Scan(&currentStatus, &currentAmount)
	if err == pgx.ErrNoRows {
		currentStatus = string(state.Initiated)
		_, err = tx.Exec(ctx, `INSERT INTO payments(payment_id, merchant_id, amount, currency, status) VALUES($1,$2,$3,'INR',$4)`,
			e.PaymentID, strOr(e.MerchantID, "M0"), e.Amount, currentStatus)
		if err != nil {
			return 500, err.Error()
		}
		currentAmount = e.Amount
	} else if err != nil {
		return 500, err.Error()
	}

	target := state.Status(e.EventType)
	if string(target) != currentStatus {
		if err := state.ValidateTransition(state.Status(currentStatus), target); err != nil {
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

	// update payment status and amount if changed
	if string(target) != currentStatus {
		before := currentStatus
		// keep amount as latest captured amount where relevant
		newAmount := currentAmount
		if e.EventType == "CAPTURED" || e.EventType == "AUTHORIZED" || e.EventType == "INITIATED" {
			newAmount = e.Amount
		}
		_, err = tx.Exec(ctx, `UPDATE payments SET status=$1, amount=$2, updated_at=now() WHERE payment_id=$3`, string(target), newAmount, e.PaymentID)
		if err != nil {
			return 500, err.Error()
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_log(entity_id, action, actor, before_state, after_state) VALUES($1,$2,$3,$4,$5)`,
			e.PaymentID, "state_transition", e.Source,
			jsonRaw(map[string]string{"status": before}),
			jsonRaw(map[string]string{"status": string(target)})); err != nil {
			tx.Rollback(ctx)
			return 500, fmt.Errorf("audit write failed: %w", err).Error()
		}

		// real double-entry ledger — only for financial state changes
		if target == state.Captured {
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(payment_id, account, debit, credit, amount, event_id) VALUES($1,'CASH',$2,0,$2,$3),($1,'REVENUE',0,$2,$2,$3)`, e.PaymentID, e.Amount, e.EventID); err != nil {
				tx.Rollback(ctx)
				return 500, fmt.Errorf("ledger write failed: %w", err).Error()
			}
		} else if target == state.Settled {
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(payment_id, account, debit, credit, amount, event_id) VALUES($1,'SETTLEMENT_RECEIVABLE',$2,0,$2,$3),($1,'CASH',0,$2,$2,$3)`, e.PaymentID, e.Amount, e.EventID); err != nil {
				tx.Rollback(ctx)
				return 500, fmt.Errorf("ledger write failed: %w", err).Error()
			}
		} else if target == state.Refunded {
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(payment_id, account, debit, credit, amount, event_id) VALUES($1,'REFUND_PAYABLE',$2,0,$2,$3),($1,'CASH',0,$2,$2,$3)`, e.PaymentID, e.Amount, e.EventID); err != nil {
				tx.Rollback(ctx)
				return 500, fmt.Errorf("ledger write failed: %w", err).Error()
			}
		}
		// enforce ledger invariant: sum(debit) == sum(credit) for this payment
		var sumDebit, sumCredit int64
		if err := tx.QueryRow(ctx, `SELECT coalesce(sum(debit),0), coalesce(sum(credit),0) FROM ledger_entries WHERE payment_id=$1`, e.PaymentID).Scan(&sumDebit, &sumCredit); err == nil {
			if sumDebit != sumCredit {
				tx.Rollback(ctx)
				return 500, fmt.Errorf("ledger invariant debit %d != credit %d", sumDebit, sumCredit).Error()
			}
		}
		// enforce payment invariant: captured - refunded = net_settled + outstanding.
		// outstanding is the residual not yet settled, so a captured-but-unsettled
		// payment (no settlement row yet) legally holds the full amount outstanding.
		var captured, refunded, netSettled int64
		_ = tx.QueryRow(ctx, `SELECT coalesce(sum(amount),0) FROM payment_events WHERE payment_id=$1 AND event_type='CAPTURED'`, e.PaymentID).Scan(&captured)
		_ = tx.QueryRow(ctx, `SELECT coalesce(sum(amount),0) FROM payment_events WHERE payment_id=$1 AND event_type='REFUNDED'`, e.PaymentID).Scan(&refunded)
		_ = tx.QueryRow(ctx, `SELECT coalesce(sum(actual_amount),0) FROM settlements WHERE payment_id=$1 AND status='SETTLED'`, e.PaymentID).Scan(&netSettled)
		outstanding := captured - refunded - netSettled
		if outstanding < 0 {
			outstanding = 0
		}
		if err := state.CheckInvariant(captured, refunded, netSettled, outstanding); err != nil {
			tx.Rollback(ctx)
			return 500, err.Error()
		}
	}

	// settlement rows are created only by settlement system — allow multiple per payment
	if e.EventType == "SETTLEMENT_PENDING" || e.EventType == "SETTLED" {
		actual := int64(0)
		status := "PENDING"
		if e.EventType == "SETTLED" {
			actual = e.Amount
			status = "SETTLED"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO settlements(settlement_id, payment_id, expected_amount, actual_amount, status) VALUES($1,$2,$3,$4,$5)`,
			"S"+uuid.NewString(), e.PaymentID, e.Amount, actual, status); err != nil {
			tx.Rollback(ctx)
			return 500, fmt.Errorf("settlement write failed: %w", err).Error()
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 500, err.Error()
	}
	return 202, "accepted"
}

func (s *Store) ingestMem(e Event, hash string) (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mem == nil {
		s.mem = make(map[string]*Payment)
	}
	if s.memEvents == nil {
		s.memEvents = make(map[string]map[string]Event)
	}
	if s.memHashes == nil {
		s.memHashes = make(map[string]bool)
	}
	if s.memAudit == nil {
		s.memAudit = make(map[string][]map[string]any)
	}
	if s.memSettle == nil {
		s.memSettle = make(map[string][]*Settlement)
	}
	if s.memLedger == nil {
		s.memLedger = make(map[string][]map[string]any)
	}
	// idempotency
	if m, ok := s.memEvents[e.PaymentID]; ok {
		if _, exists := m[e.EventID]; exists {
			return 200, "duplicate_ignored"
		}
	}
	if s.memHashes[hash] {
		return 200, "duplicate_ignored"
	}

	p, ok := s.mem[e.PaymentID]
	if !ok {
		p = &Payment{PaymentID: e.PaymentID, MerchantID: strOr(e.MerchantID, "M0"), Amount: e.Amount, Status: string(state.Initiated), CreatedAt: time.Now(), UpdatedAt: time.Now()}
		s.mem[e.PaymentID] = p
		s.memEvents[e.PaymentID] = make(map[string]Event)
	}
	target := state.Status(e.EventType)
	if p.Status != string(target) {
		if err := state.ValidateTransition(state.Status(p.Status), target); err != nil {
			s.memAudit[e.PaymentID] = append(s.memAudit[e.PaymentID], map[string]any{"action": "invalid_transition", "actor": e.Source, "before": p.Status, "after": string(target), "error": err.Error(), "timestamp": time.Now()})
			return 409, err.Error()
		}
		before := p.Status
		p.Status = string(target)
		if e.EventType == "CAPTURED" || e.EventType == "AUTHORIZED" || e.EventType == "INITIATED" {
			p.Amount = e.Amount
		}
		p.UpdatedAt = time.Now()
		s.memAudit[e.PaymentID] = append(s.memAudit[e.PaymentID], map[string]any{"action": "state_transition", "actor": e.Source, "before": before, "after": string(target), "timestamp": time.Now()})
		// ledger for mem
		if target == state.Captured {
			s.memLedger[e.PaymentID] = append(s.memLedger[e.PaymentID], map[string]any{"entry_id": uuid.NewString(), "account": "CASH", "debit": e.Amount, "credit": int64(0), "amount": e.Amount, "event_id": e.EventID})
			s.memLedger[e.PaymentID] = append(s.memLedger[e.PaymentID], map[string]any{"entry_id": uuid.NewString(), "account": "REVENUE", "debit": int64(0), "credit": e.Amount, "amount": e.Amount, "event_id": e.EventID})
		} else if target == state.Settled {
			s.memLedger[e.PaymentID] = append(s.memLedger[e.PaymentID], map[string]any{"entry_id": uuid.NewString(), "account": "SETTLEMENT_RECEIVABLE", "debit": e.Amount, "credit": int64(0), "amount": e.Amount, "event_id": e.EventID})
			s.memLedger[e.PaymentID] = append(s.memLedger[e.PaymentID], map[string]any{"entry_id": uuid.NewString(), "account": "CASH", "debit": int64(0), "credit": e.Amount, "amount": e.Amount, "event_id": e.EventID})
		} else if target == state.Refunded {
			s.memLedger[e.PaymentID] = append(s.memLedger[e.PaymentID], map[string]any{"entry_id": uuid.NewString(), "account": "REFUND_PAYABLE", "debit": e.Amount, "credit": int64(0), "amount": e.Amount, "event_id": e.EventID})
			s.memLedger[e.PaymentID] = append(s.memLedger[e.PaymentID], map[string]any{"entry_id": uuid.NewString(), "account": "CASH", "debit": int64(0), "credit": e.Amount, "amount": e.Amount, "event_id": e.EventID})
		}
	}
	// record idempotency
	if s.memEvents[e.PaymentID] == nil {
		s.memEvents[e.PaymentID] = make(map[string]Event)
	}
	s.memEvents[e.PaymentID][e.EventID] = e
	s.memHashes[hash] = true

	// settlement for mem — allow multiple per payment
	if e.EventType == "SETTLEMENT_PENDING" || e.EventType == "SETTLED" {
		actual := int64(0)
		status := "PENDING"
		if e.EventType == "SETTLED" {
			actual = e.Amount
			status = "SETTLED"
		}
		s.memSettle[e.PaymentID] = append(s.memSettle[e.PaymentID], &Settlement{SettlementID: "S" + uuid.NewString(), PaymentID: e.PaymentID, ExpectedAmount: e.Amount, ActualAmount: actual, Status: status})
	}
	return 202, "accepted"
}

func (s *Store) Timeline(ctx context.Context, paymentID string) (map[string]any, error) {
	if s.Pool == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		p, ok := s.mem[paymentID]
		if !ok {
			return nil, fmt.Errorf("not found")
		}
		events := []map[string]any{}
		if m, ok := s.memEvents[paymentID]; ok {
			for _, ev := range m {
				events = append(events, map[string]any{"event_id": ev.EventID, "source": ev.Source, "event_type": ev.EventType, "amount": ev.Amount, "event_time": ev.EventTime})
			}
		}
		settlements := []map[string]any{}
		if list, ok := s.memSettle[paymentID]; ok {
			for _, st := range list {
				settlements = append(settlements, map[string]any{"settlement_id": st.SettlementID, "expected_amount": st.ExpectedAmount, "actual_amount": st.ActualAmount, "status": st.Status})
			}
		}
		audit := s.memAudit[paymentID]
		if audit == nil {
			audit = []map[string]any{}
		}
		derived := []map[string]string{}
		for _, ev := range events {
			derived = append(derived, map[string]string{"entry": fmt.Sprintf("DR Cash %v / CR Revenue %v", ev["amount"], ev["amount"]), "source": ev["event_id"].(string)})
		}
		if len(derived) == 0 {
			derived = append(derived, map[string]string{"entry": fmt.Sprintf("DR Cash %d / CR Revenue %d", p.Amount, p.Amount), "source": p.Status})
		}
		ledgerMem := s.memLedger[paymentID]
		if ledgerMem == nil {
			ledgerMem = []map[string]any{}
		}
		return map[string]any{"payment": p, "events": events, "settlements": settlements, "audit": audit, "derived_ledger": derived, "ledger": ledgerMem}, nil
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
	// real ledger_entries (bahi khata double-entry) — if table exists
	ledger := []map[string]any{}
	if lrows, err := s.Pool.Query(ctx, `SELECT entry_id, account, debit, credit, amount, event_id FROM ledger_entries WHERE payment_id=$1 ORDER BY created_at`, paymentID); err == nil {
		defer lrows.Close()
		for lrows.Next() {
			var eid, acct string
			var debit, credit, amt int64
			var eventID *string
			lrows.Scan(&eid, &acct, &debit, &credit, &amt, &eventID)
			evID := ""
			if eventID != nil {
				evID = *eventID
			}
			ledger = append(ledger, map[string]any{"entry_id": eid, "account": acct, "debit": debit, "credit": credit, "amount": amt, "event_id": evID})
		}
	}
	return map[string]any{"payment": p, "events": events, "settlements": settlements, "audit": audit, "derived_ledger": derived, "ledger": ledger}, nil
}

func (s *Store) ListExceptions(ctx context.Context) ([]Exception, error) {
	if s.Pool == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		return append([]Exception(nil), s.memExcept...), nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT exception_id, payment_id, type, financial_impact, status, reason, evidence_ids, created_at FROM exceptions ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Exception
	for rows.Next() {
		var e Exception
		var evidence json.RawMessage
		rows.Scan(&e.ExceptionID, &e.PaymentID, &e.Type, &e.FinancialImpact, &e.Status, &e.Reason, &evidence, &e.CreatedAt)
		json.Unmarshal(evidence, &e.EvidenceIDs)
		out = append(out, e)
	}
	return out, nil
}

func (s *Store) GetException(ctx context.Context, id string) (*Exception, error) {
	if s.Pool == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		for _, e := range s.memExcept {
			if e.ExceptionID == id {
				ee := e
				return &ee, nil
			}
		}
		return nil, fmt.Errorf("not found")
	}
	var e Exception
	var evidence json.RawMessage
	err := s.Pool.QueryRow(ctx, `SELECT exception_id, payment_id, type, financial_impact, status, reason, evidence_ids, created_at FROM exceptions WHERE exception_id=$1`, id).Scan(&e.ExceptionID, &e.PaymentID, &e.Type, &e.FinancialImpact, &e.Status, &e.Reason, &evidence, &e.CreatedAt)
	if err != nil {
		return nil, err
	}
	json.Unmarshal(evidence, &e.EvidenceIDs)
	return &e, nil
}

func (s *Store) CreateException(ctx context.Context, paymentID, typ string, impact int64, reason string, evidence []string) (string, error) {
	id := uuid.NewString()
	evidenceJSON, _ := json.Marshal(evidence)
	if s.Pool == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.memExcept = append(s.memExcept, Exception{ExceptionID: id, PaymentID: paymentID, Type: typ, FinancialImpact: impact, Status: "OPEN", Reason: reason, EvidenceIDs: evidence, CreatedAt: time.Now()})
		return id, nil
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO exceptions(exception_id, payment_id, type, financial_impact, status, reason, evidence_ids) VALUES($1,$2,$3,$4,'OPEN',$5,$6)`, id, paymentID, typ, impact, reason, evidenceJSON)
	return id, err
}

func (s *Store) ResolveException(ctx context.Context, id string) error {
	if s.Pool == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, e := range s.memExcept {
			if e.ExceptionID == id {
				s.memExcept[i].Status = "RESOLVED"
				s.memExcept[i].CreatedAt = time.Now()
				// add audit
				s.memAudit[e.PaymentID] = append(s.memAudit[e.PaymentID], map[string]any{"action": "exception_resolved", "actor": "HUMAN", "before": "OPEN", "after": "RESOLVED", "timestamp": time.Now()})
				return nil
			}
		}
		return fmt.Errorf("not found")
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE exceptions SET status='RESOLVED', resolved_at=now() WHERE exception_id=$1 AND status='OPEN'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("not found or already resolved")
	}
	// audit
	var pid string
	s.Pool.QueryRow(ctx, `SELECT payment_id FROM exceptions WHERE exception_id=$1`, id).Scan(&pid)
	s.Pool.Exec(ctx, `INSERT INTO audit_log(entity_id, action, actor, before_state, after_state) VALUES($1,'exception_resolved','HUMAN',$2,$3)`, pid, jsonRaw(map[string]string{"status": "OPEN"}), jsonRaw(map[string]string{"status": "RESOLVED"}))
	return nil
}

func (s *Store) Metrics(ctx context.Context) (map[string]any, error) {
	if s.Pool == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		totalPayments := len(s.mem)
		totalExceptions := len(s.memExcept)
		open := 0
		var impact int64
		for _, e := range s.memExcept {
			if e.Status == "OPEN" {
				open++
			}
			impact += e.FinancialImpact
		}
		rate := 100.0
		if totalPayments > 0 {
			rate = float64(totalPayments-open) / float64(totalPayments) * 100
		}
		return map[string]any{"total_payments": totalPayments, "total_exceptions": totalExceptions, "open_exceptions": open, "total_impact": impact, "reconciliation_rate": fmt.Sprintf("%.1f", rate)}, nil
	}
	var totalPayments, totalExceptions, open int
	var impact int64
	s.Pool.QueryRow(ctx, `SELECT count(*) FROM payments`).Scan(&totalPayments)
	s.Pool.QueryRow(ctx, `SELECT count(*) FROM exceptions`).Scan(&totalExceptions)
	s.Pool.QueryRow(ctx, `SELECT count(*) FROM exceptions WHERE status='OPEN'`).Scan(&open)
	s.Pool.QueryRow(ctx, `SELECT coalesce(sum(financial_impact),0) FROM exceptions WHERE status='OPEN'`).Scan(&impact)
	rate := 100.0
	if totalPayments > 0 {
		rate = float64(totalPayments-open) / float64(totalPayments) * 100
	}
	return map[string]any{"total_payments": totalPayments, "total_exceptions": totalExceptions, "open_exceptions": open, "total_impact": impact, "reconciliation_rate": fmt.Sprintf("%.1f", rate)}, nil
}

func (s *Store) LogLLMInteraction(ctx context.Context, entityID string, requestJSON, responseJSON []byte, err error) error {
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	details := map[string]any{
		"request":   json.RawMessage(requestJSON),
		"response":  json.RawMessage(responseJSON),
		"error":     errMsg,
		"timestamp": time.Now().Format(time.RFC3339),
	}
	if s.Pool == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.memAudit == nil {
			s.memAudit = make(map[string][]map[string]any)
		}
		s.memAudit[entityID] = append(s.memAudit[entityID], map[string]any{
			"action":    "llm_investigation",
			"actor":     "AI_INVESTIGATOR",
			"details":   details,
			"timestamp": time.Now(),
		})
		return nil
	}
	_, dbErr := s.Pool.Exec(ctx, `INSERT INTO audit_log(entity_id, action, actor, before_state, after_state) VALUES($1, 'llm_investigation', 'AI_INVESTIGATOR', $2, $3)`,
		entityID, jsonRaw(map[string]string{"type": "prompt"}), jsonRaw(details))
	return dbErr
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

