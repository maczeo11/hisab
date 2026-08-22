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

func TestNewInvestigatorFromEnv_GroqDetection(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "")
	t.Setenv("LLM_API_KEY", "gsk_test1234567890abcdef")
	t.Setenv("LLM_BASE_URL", "")
	t.Setenv("LLM_MODEL", "")

	llm, ok := NewLLMFromEnv()
	if !ok {
		t.Fatal("expected Groq LLM to be detected and initialized")
	}
	if llm.BaseURL != "https://api.groq.com/openai/v1" {
		t.Fatalf("expected Groq base URL, got %q", llm.BaseURL)
	}
	if llm.Model != "llama-3.3-70b-versatile" {
		t.Fatalf("expected Groq default model llama-3.3-70b-versatile, got %q", llm.Model)
	}
}

func TestNewInvestigatorFromEnv_DeepSeekDetection(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "deepseek")
	t.Setenv("LLM_API_KEY", "sk-deepseek-key-12345")
	t.Setenv("LLM_BASE_URL", "")
	t.Setenv("LLM_MODEL", "")

	llm, ok := NewLLMFromEnv()
	if !ok {
		t.Fatal("expected DeepSeek LLM to be detected and initialized")
	}
	if llm.BaseURL != "https://api.deepseek.com" {
		t.Fatalf("expected DeepSeek base URL, got %q", llm.BaseURL)
	}
	if llm.Model != "deepseek-chat" {
		t.Fatalf("expected DeepSeek default model deepseek-chat, got %q", llm.Model)
	}
}

func TestRateLimit(t *testing.T) {
	rateMu.Lock()
	rateTokens = 1.0
	rateMu.Unlock()

	if err := rateLimit(); err != nil {
		t.Fatalf("expected first token to succeed, got %v", err)
	}
	if err := rateLimit(); err == nil {
		t.Fatal("expected rate limit error on immediate second call when tokens empty")
	}

	// Reset tokens for other tests
	rateMu.Lock()
	rateTokens = 5.0
	rateMu.Unlock()
}

func TestValidateInvestigationGuardrails(t *testing.T) {
	bundle := EvidenceBundle{
		PaymentID:   "PAY-100",
		Amount:      100000,
		Events:      []string{"E1", "E2"},
		Settlements: []string{"S1"},
	}

	// Valid investigation
	valid := Investigation{
		Finding:         "MISSING_SETTLEMENT",
		FinancialImpact: 100000,
		Evidence:        []string{"E1"},
		Confidence:      "HIGH",
		CanAutoResolve:  true,
	}
	if err := validateInvestigationGuardrails(bundle, valid); err != nil {
		t.Fatalf("expected valid investigation to pass, got %v", err)
	}

	// Invalid confidence
	badConf := valid
	badConf.Confidence = "INVALID"
	if err := validateInvestigationGuardrails(bundle, badConf); err == nil {
		t.Fatal("expected error on invalid confidence")
	}

	// Negative financial impact
	badImpact := valid
	badImpact.FinancialImpact = -500
	if err := validateInvestigationGuardrails(bundle, badImpact); err == nil {
		t.Fatal("expected error on negative financial impact")
	}

	// Excessive financial impact beyond payment bounds
	hugeImpact := valid
	hugeImpact.FinancialImpact = 50000000
	if err := validateInvestigationGuardrails(bundle, hugeImpact); err == nil {
		t.Fatal("expected error on excessive financial impact")
	}

	// Unsafe auto-resolve with non-HIGH confidence
	unsafeAuto := valid
	unsafeAuto.Confidence = "MEDIUM"
	unsafeAuto.CanAutoResolve = true
	if err := validateInvestigationGuardrails(bundle, unsafeAuto); err == nil {
		t.Fatal("expected error on can_auto_resolve with MEDIUM confidence")
	}
}

func TestInvestigation_CostAndCache(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inv := Investigation{
			Finding:          "MISSING_SETTLEMENT",
			FinancialImpact:  100000,
			LikelyCause:      "settlement missing",
			Evidence:         []string{"E1"},
			Confidence:       "HIGH",
			CanAutoResolve:   false,
		}
		b, _ := json.Marshal(inv)
		resp := map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	t.Setenv("LLM_PROVIDER", "groq")
	t.Setenv("LLM_API_KEY", "gsk_test123")
	t.Setenv("LLM_BASE_URL", srv.URL)
	t.Setenv("LLM_MODEL", "llama-3.3-70b-versatile")

	llm, _ := NewLLMFromEnv()
	bundle := EvidenceBundle{PaymentID: "PAY-CACHE-1", Amount: 100000, Events: []string{"E1"}}

	// First call -> fresh LLM call
	inv1, err := llm.Investigate(context.Background(), bundle)
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	if inv1.CacheHit {
		t.Fatal("expected first call to not be a cache hit")
	}
	if inv1.TokensUsed <= 0 {
		t.Fatalf("expected tokens_used > 0, got %d", inv1.TokensUsed)
	}
	if inv1.SimpleExplanation == "" {
		t.Fatal("expected non-empty simple_explanation")
	}

	// Second call -> smart pattern cache hit ($0 cost, 1ms)
	inv2, err := llm.Investigate(context.Background(), bundle)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if !inv2.CacheHit {
		t.Fatal("expected second call to be a cache hit")
	}
	if inv2.EstimatedCostUSD != 0.0 {
		t.Fatalf("expected cache hit cost $0.00, got %f", inv2.EstimatedCostUSD)
	}
}


