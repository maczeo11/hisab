package evidence

// Bundle collects ids that prove an exception.
type Bundle struct {
	PaymentID     string   `json:"payment_id"`
	ExceptionID   string   `json:"exception_id"`
	EventIDs      []string `json:"event_ids"`
	SettlementIDs []string `json:"settlement_ids"`
	LedgerIDs     []string `json:"ledger_ids"`
}
