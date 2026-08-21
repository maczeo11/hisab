package reconcile

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"hisab/internal/store"
)

type Worker struct {
	Store *store.Store
}

// Reconcile checks expected vs actual for a payment and creates exception if needed.
func (w *Worker) Reconcile(ctx context.Context, paymentID string) (bool, string) {
	if w.Store == nil || w.Store.Pool == nil {
		return true, ""
	}
	data, err := w.Store.Timeline(ctx, paymentID)
	if err != nil {
		return false, err.Error()
	}
	settlements, _ := data["settlements"].([]map[string]any)
	if len(settlements) == 0 {
		// missing settlement for CAPTURED+ payment
		payment, _ := data["payment"].(store.Payment)
		evs, _ := data["events"].([]map[string]any)
		ids := []string{}
		for _, ev := range evs {
			ids = append(ids, ev["event_id"].(string))
		}
		evidence, _ := json.Marshal(ids)
		w.Store.Pool.Exec(ctx, `INSERT INTO exceptions(exception_id, payment_id, type, financial_impact, status, reason, evidence_ids) VALUES($1,$2,'MISSING_SETTLEMENT',$3,'OPEN','settlement missing',$4)`,
			uuid.NewString(), paymentID, payment.Amount, evidence)
		return false, "MISSING_SETTLEMENT"
	}
	for _, s := range settlements {
		exp := s["expected_amount"].(int64)
		act := s["actual_amount"].(int64)
		if exp != act {
			ids := []string{s["settlement_id"].(string)}
			evidence, _ := json.Marshal(ids)
			w.Store.Pool.Exec(ctx, `INSERT INTO exceptions(exception_id, payment_id, type, financial_impact, status, reason, evidence_ids) VALUES($1,$2,'AMOUNT_MISMATCH',$3,'OPEN','amount mismatch',$4)`,
				uuid.NewString(), paymentID, exp-act, evidence)
			return false, "AMOUNT_MISMATCH"
		}
	}
	return true, ""
}
