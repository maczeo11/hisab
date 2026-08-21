package reconcile

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"hisab/internal/store"
)

type Worker struct {
	Store    *store.Store
	Interval time.Duration
}

func New(s *store.Store) *Worker {
	return &Worker{Store: s, Interval: 10 * time.Second}
}

// Reconcile checks expected vs actual for a payment and creates exception if needed.
func (w *Worker) Reconcile(ctx context.Context, paymentID string) (bool, string) {
	if w.Store == nil {
		return true, ""
	}
	data, err := w.Store.Timeline(ctx, paymentID)
	if err != nil {
		return false, err.Error()
	}
	// determine status - only reconcile CAPTURED+ payments
	var status string
	if p, ok := data["payment"].(store.Payment); ok {
		status = p.Status
	} else if pm, ok := data["payment"].(map[string]any); ok {
		if s, ok := pm["status"].(string); ok {
			status = s
		}
	}
	if status == "INITIATED" || status == "AUTHORIZED" || status == "" {
		return true, ""
	}

	settlements, _ := data["settlements"].([]map[string]any)
	events, _ := data["events"].([]map[string]any)

	// missing settlement for CAPTURED+ payment
	if len(settlements) == 0 {
		var amount int64
		if p, ok := data["payment"].(store.Payment); ok {
			amount = p.Amount
		}
		ids := []string{}
		for _, ev := range events {
			if eid, ok := ev["event_id"].(string); ok {
				ids = append(ids, eid)
			}
		}
		// avoid duplicate exception
		if w.hasOpenException(ctx, paymentID, "MISSING_SETTLEMENT") {
			return false, "MISSING_SETTLEMENT"
		}
		_, err := w.Store.CreateException(ctx, paymentID, "MISSING_SETTLEMENT", amount, "settlement record missing", ids)
		if err != nil {
			log.Printf("reconcile create exception failed: %v", err)
		} else {
			log.Printf("reconcile: created MISSING_SETTLEMENT for %s impact %d", paymentID, amount)
		}
		return false, "MISSING_SETTLEMENT"
	}

	// check settled settlements for mismatch, pending alone is not an exception
	var settledFound bool
	var mismatchID string
	var mismatchImpact int64
	for _, s := range settlements {
		status, _ := s["status"].(string)
		if status != "SETTLED" {
			continue
		}
		settledFound = true
		var exp, act int64
		switch v := s["expected_amount"].(type) {
		case int:
			exp = int64(v)
		case int32:
			exp = int64(v)
		case int64:
			exp = v
		case float64:
			exp = int64(v)
		case json.Number:
			exp, _ = v.Int64()
		}
		switch v := s["actual_amount"].(type) {
		case int:
			act = int64(v)
		case int32:
			act = int64(v)
		case int64:
			act = v
		case float64:
			act = int64(v)
		case json.Number:
			act, _ = v.Int64()
		}
		if exp != act {
			if v, ok := s["settlement_id"].(string); ok {
				mismatchID = v
			}
			mismatchImpact = exp - act
			break
		}
		// settled and matched => reconciled
		return true, ""
	}
	if mismatchID != "" {
		if w.hasOpenException(ctx, paymentID, "AMOUNT_MISMATCH") {
			return false, "AMOUNT_MISMATCH"
		}
		_, err := w.Store.CreateException(ctx, paymentID, "AMOUNT_MISMATCH", mismatchImpact, "amount mismatch", []string{mismatchID})
		if err != nil {
			log.Printf("reconcile mismatch exception failed: %v", err)
		}
		return false, "AMOUNT_MISMATCH"
	}
	if settledFound {
		return true, ""
	}
	// no settled yet, only pending or none (already handled missing above) => not yet an exception
	return true, ""
}

func (w *Worker) hasOpenException(ctx context.Context, paymentID, typ string) bool {
	if w.Store.Pool != nil {
		var exists string
		err := w.Store.Pool.QueryRow(ctx, `SELECT exception_id FROM exceptions WHERE payment_id=$1 AND type=$2 AND status='OPEN' LIMIT 1`, paymentID, typ).Scan(&exists)
		return err == nil
	}
	list, err := w.Store.ListExceptions(ctx)
	if err != nil {
		return false
	}
	for _, e := range list {
		if e.PaymentID == paymentID && e.Type == typ && e.Status == "OPEN" {
			return true
		}
	}
	return false
}

func (w *Worker) Start(ctx context.Context) {
	if w.Interval <= 0 {
		w.Interval = 30 * time.Second
	}
	ticker := time.NewTicker(w.Interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.reconcileAll(ctx)
			}
		}
	}()
}

// reconcileAll scans all payments — for PG we query, for mem we scan map
func (w *Worker) reconcileAll(ctx context.Context) {
	if w.Store == nil {
		return
	}
	if w.Store.Pool != nil {
		rows, err := w.Store.Pool.Query(ctx, `SELECT payment_id FROM payments WHERE status IN ('CAPTURED','SETTLEMENT_PENDING','SETTLED','REFUNDED')`)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var pid string
			rows.Scan(&pid)
			w.Reconcile(ctx, pid)
		}
	} else {
		// mem: iterate via store's internal — we need a helper, for now List via timeline not available
		// this will be called on-demand via API instead
	}
}
