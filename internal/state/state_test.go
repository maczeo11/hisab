package state

import "testing"

func TestCanTransition(t *testing.T) {
	if !CanTransition(Initiated, Authorized) {
		t.Fatal("expected INITIATED->AUTHORIZED allowed")
	}
	if CanTransition(Refunded, Captured) {
		t.Fatal("REFUNDED->CAPTURED should be rejected")
	}
	if CanTransition(Settled, Authorized) {
		t.Fatal("SETTLED->AUTHORIZED should be rejected")
	}
}

func TestInvariant(t *testing.T) {
	if err := CheckInvariant(100000, 20000, 50000, 30000); err != nil {
		t.Fatal(err)
	}
	if err := CheckInvariant(100000, 0, 0, 0); err == nil {
		t.Fatal("should have violated invariant")
	}
}
