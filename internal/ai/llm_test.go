package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewInvestigatorFromEnv_DefaultsToMock(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "mock")
	t.Setenv("LLM_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	inv := NewInvestigatorFromEnv()
	if _, ok := inv.(*MockInvestigator); !ok {
		t.Fatalf("expected mock without key, got %T", inv)
	}
}

func TestLLMInvestigator_GroundedAndFallback(t *testing.T) {
	// fake OpenAI server that returns valid JSON
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// echo valid investigation citing E1
		inv := Investigation{
			Finding: "Settlement discrepancy", FinancialImpact: 100000,
			LikelyCause: "settlement missing", Evidence: []string{"E1"},
			RecommendedAction: "check batch", Confidence: "HIGH", CanAutoResolve: false,
		}
		b, _ := json.Marshal(inv)
		resp := map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	t.Setenv("LLM_PROVIDER", "openai")
	t.Setenv("LLM_API_KEY", "test-key")
	t.Setenv("LLM_BASE_URL", srv.URL)
	t.Setenv("LLM_MODEL", "test-model")

	llm, ok := NewLLMFromEnv()
	if !ok {
		t.Fatal("expected llm enabled")
	}
	inv, err := llm.Investigate(context.Background(), EvidenceBundle{PaymentID: "PAY-1", Events: []string{"E1"}, Settlements: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Finding != "Settlement discrepancy" {
		t.Fatalf("got %q", inv.Finding)
	}
}

func TestLLMInvestigator_FallbackOnBadEvidence(t *testing.T) {
	// server returns evidence id not in bundle -> should fallback to mock (grounded) -> MISSING_SETTLEMENT
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inv := Investigation{Finding: "x", Evidence: []string{"E-BAD"}, Confidence: "HIGH"}
		b, _ := json.Marshal(inv)
		resp := map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}}}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	t.Setenv("LLM_PROVIDER", "openai")
	t.Setenv("LLM_API_KEY", "test-key")
	t.Setenv("LLM_BASE_URL", srv.URL)
	t.Setenv("LLM_MODEL", "m")

	llm, _ := NewLLMFromEnv()
	inv, _ := llm.Investigate(context.Background(), EvidenceBundle{Events: []string{"E1"}})
	// fallback to mock returns MISSING_SETTLEMENT (grounded on E1)
	if inv.Finding != "MISSING_SETTLEMENT" {
		t.Fatalf("expected MISSING_SETTLEMENT on bad grounding fallback, got %q evidence %v", inv.Finding, inv.Evidence)
	}
	if inv.Evidence[0] != "E1" {
		t.Fatalf("expected fallback evidence E1, got %v", inv.Evidence)
	}
}
