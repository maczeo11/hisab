package ai

import "context"

// EvidenceBundle is what deterministic code gives to AI — never raw money state.
type EvidenceBundle struct {
	PaymentID   string   `json:"payment_id"`
	Amount      int64    `json:"amount"`
	Events      []string `json:"events"`      // event_ids
	Settlements []string `json:"settlements"` // settlement_ids
	LedgerIDs   []string `json:"ledger_ids"`
	Exception   string   `json:"exception"`
}

type Investigation struct {
	Finding          string   `json:"finding"`
	FinancialImpact  int64    `json:"financial_impact"`
	LikelyCause      string   `json:"likely_cause"`
	Evidence         []string `json:"evidence"`
	RecommendedAction string  `json:"recommended_action"`
	Confidence       string   `json:"confidence"`
	CanAutoResolve   bool     `json:"can_auto_resolve"`
}

type Investigator interface {
	Investigate(ctx context.Context, bundle EvidenceBundle) (Investigation, error)
}

// MockInvestigator passes tests without LLM keys. Bahi-aware: distinguishes missing vs mismatch.
type MockInvestigator struct{}

func (m *MockInvestigator) Investigate(_ context.Context, b EvidenceBundle) (Investigation, error) {
	if len(b.Events) == 0 && len(b.Settlements) == 0 && len(b.LedgerIDs) == 0 {
		return Investigation{
			Finding:    "INSUFFICIENT_EVIDENCE",
			Confidence: "LOW",
			CanAutoResolve: false,
		}, nil
	}
	impact := b.Amount
	if impact == 0 {
		impact = 100000
	}
	// missing settlement: no S ids but has E ids
	if len(b.Settlements) == 0 && len(b.Events) > 0 {
		evidence := b.Events
		if len(evidence) > 3 {
			evidence = evidence[:3]
		}
		return Investigation{
			Finding:          "MISSING_SETTLEMENT",
			FinancialImpact:  impact,
			LikelyCause:      "settlement receipt missing for captured payment — ledger variance, receipt S missing",
			Evidence:         evidence,
			RecommendedAction: "check settlement receipt S and ledger page L — reconcile or raise manual settlement",
			Confidence:       "HIGH",
			CanAutoResolve:   false,
		}, nil
	}
	// mismatch: has S id
	if len(b.Settlements) > 0 {
		return Investigation{
			Finding:          "AMOUNT_MISMATCH",
			FinancialImpact:  impact,
			LikelyCause:      "settlement amount variance — expected vs actual mismatch, ledger folio variance",
			Evidence:         b.Settlements,
			RecommendedAction: "verify settlement receipt and ledger entries L, correct actual_amount or re-batch",
			Confidence:       "HIGH",
			CanAutoResolve:   false,
		}, nil
	}
	return Investigation{
		Finding:          "Settlement discrepancy",
		FinancialImpact:  100000,
		LikelyCause:      "settlement record missing",
		Evidence:         b.Events,
		RecommendedAction: "investigate settlement batch",
		Confidence:       "HIGH",
		CanAutoResolve:   false,
	}, nil
}
