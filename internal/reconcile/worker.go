package reconcile

import "context"

// Worker compares expected vs actual settlement and creates exceptions.
type Worker struct{}

func (w *Worker) Reconcile(_ context.Context, paymentID string, expected, actual int64) (bool, string) {
	if expected == actual {
		return true, ""
	}
	return false, "MISSING_SETTLEMENT"
}
