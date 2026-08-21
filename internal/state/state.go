package state

import "fmt"

type Status string

const (
	Initiated         Status = "INITIATED"
	Authorized        Status = "AUTHORIZED"
	Captured          Status = "CAPTURED"
	SettlementPending Status = "SETTLEMENT_PENDING"
	Settled           Status = "SETTLED"
	Refunded          Status = "REFUNDED"
	Failed            Status = "FAILED"
)

// allowed transitions from each status
var allowed = map[Status][]Status{
	Initiated:         {Authorized, Failed},
	Authorized:        {Captured, Failed},
	Captured:          {SettlementPending, Refunded},
	SettlementPending: {Settled, Failed},
	Settled:           {Refunded},
	Refunded:          {},
	Failed:            {},
}

func CanTransition(from, to Status) bool {
	for _, s := range allowed[from] {
		if s == to {
			return true
		}
	}
	return false
}

func ValidateTransition(from, to Status) error {
	if CanTransition(from, to) {
		return nil
	}
	return fmt.Errorf("invalid transition %s -> %s", from, to)
}

// Invariant: captured - refunded = net_settled + outstanding
func CheckInvariant(captured, refunded, netSettled, outstanding int64) error {
	if captured-refunded != netSettled+outstanding {
		return fmt.Errorf("invariant violated: captured(%d)-refunded(%d) != net_settled(%d)+outstanding(%d)", captured, refunded, netSettled, outstanding)
	}
	return nil
}
