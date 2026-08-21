package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type LLMInvestigator struct {
	APIKey  string
	BaseURL string
	Model   string
	Client  *http.Client
}

type llmRequest struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Temperature float64 `json:"temperature"`
	ResponseFormat *struct {
		Type string `json:"type"`
	} `json:"response_format,omitempty"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type llmResponse struct {
	Choices []struct {
		Message message `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error,omitempty"`
}

var systemPrompt = `You are Hisab Bahi Khata investigator — old paper ledger forensics for Razorpay Track 04.
You receive ONLY an evidence bundle: payment (payment_id, amount, status), events (E ids with event_type/source/amount), settlements (B ids with expected/actual), ledger_entries (L ids with account/debit/credit), audit, exception.

Context: This is a real double-entry Bahi Khata. Ledger must balance: debit = credit. Settlement expected vs actual shows drift. Old paper pothi feel, but forensics is precise.

Rules:
- Every factual claim must cite an evidence id (E for events, B for settlements, L for ledger). No citation -> don't say it. Use B42, L55 style.
- Never invent amounts. Use amounts only from bundle. Financial impact = expected - actual in paise, cite B id.
- If settlement missing (CAPTURED but 0 B ids or B status PENDING with actual 0) -> finding MISSING_SETTLEMENT, impact = payment amount.
- If settlement mismatch (B expected != actual) -> finding AMOUNT_MISMATCH, impact = expected - actual.
- Include ledger view: mention L ids for DR Cash / CR Revenue entries.
- Output strictly JSON: {"finding":string,"financial_impact":int,"likely_cause":string,"evidence":string[],"recommended_action":string,"confidence":"HIGH"|"MEDIUM"|"LOW","can_auto_resolve":bool}
- If bundle has 0 events and 0 settlements and 0 ledger -> return {"finding":"INSUFFICIENT_EVIDENCE","financial_impact":0,"likely_cause":"insufficient evidence — bahi pothi has no panna","evidence":[],"recommended_action":"collect more evidence","confidence":"LOW","can_auto_resolve":false}
- You cannot modify state. Never suggest auto-refund without human. can_auto_resolve is true only if HIGH confidence and simple duplicate.
Return ONLY JSON, no markdown, no extra text.`

func NewLLMFromEnv() (*LLMInvestigator, bool) {
	provider := strings.ToLower(os.Getenv("LLM_PROVIDER"))
	if provider == "" || provider == "mock" {
		return nil, false
	}
	key := os.Getenv("LLM_API_KEY")
	if key == "" {
		// support generic OPENAI_API_KEY as fallback
		key = os.Getenv("OPENAI_API_KEY")
	}
	if key == "" {
		return nil, false
	}
	base := os.Getenv("LLM_BASE_URL")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		// cheap default, works with OpenAI
		model = "gpt-4o-mini"
	}
	return &LLMInvestigator{
		APIKey:  key,
		BaseURL: strings.TrimSuffix(base, "/"),
		Model:   model,
		Client:  &http.Client{Timeout: 30 * time.Second},
	}, true
}

func NewInvestigatorFromEnv() Investigator {
	if llm, ok := NewLLMFromEnv(); ok {
		return llm
	}
	return &MockInvestigator{}
}

func (l *LLMInvestigator) Investigate(ctx context.Context, b EvidenceBundle) (Investigation, error) {
	if len(b.Events) == 0 && len(b.Settlements) == 0 && len(b.LedgerIDs) == 0 {
		return Investigation{Finding: "INSUFFICIENT_EVIDENCE", Confidence: "LOW", CanAutoResolve: false}, nil
	}

	// Build user content as JSON bundle so LLM has structured evidence
	bundleJSON, _ := json.Marshal(b)
	userContent := fmt.Sprintf("Evidence bundle:\n%s\n\nInvestigate and return JSON only. Cite evidence ids. If weak, return INSUFFICIENT_EVIDENCE.", string(bundleJSON))

	reqBody := llmRequest{
		Model:       l.Model,
		Temperature: 0.2,
		Messages: []message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userContent},
		},
		ResponseFormat: &struct{ Type string `json:"type"`}{Type: "json_object"},
	}
	bodyBytes, _ := json.Marshal(reqBody)

	httpReq, err := http.NewRequestWithContext(ctx, "POST", l.BaseURL+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return fallback(b, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+l.APIKey)

	resp, err := l.Client.Do(httpReq)
	if err != nil {
		return fallback(b, err)
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		// try to parse error, fallback to mock
		return fallback(b, fmt.Errorf("llm %d: %s", resp.StatusCode, string(respBytes)))
	}

	var lr llmResponse
	if err := json.Unmarshal(respBytes, &lr); err != nil {
		return fallback(b, err)
	}
	if len(lr.Choices) == 0 {
		return fallback(b, fmt.Errorf("no choices"))
	}
	content := lr.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	// strip markdown code block if present
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var inv Investigation
	if err := json.Unmarshal([]byte(content), &inv); err != nil {
		return fallback(b, fmt.Errorf("parse investigation json: %w body=%s", err, content))
	}

	// Grounding checks
	if err := validateGrounding(b, inv); err != nil {
		// downgrade instead of fail
		return Investigation{
			Finding:          "INSUFFICIENT_EVIDENCE",
			FinancialImpact:  0,
			LikelyCause:      "grounding failed: " + err.Error(),
			Evidence:         []string{},
			RecommendedAction: "collect more evidence",
			Confidence:       "LOW",
			CanAutoResolve:   false,
		}, nil
	}

	return inv, nil
}

func validateGrounding(b EvidenceBundle, inv Investigation) error {
	if inv.Finding == "INSUFFICIENT_EVIDENCE" {
		return nil
	}
	// evidence ids must be subset of bundle
	allowed := map[string]bool{}
	for _, id := range b.Events {
		allowed[id] = true
	}
	for _, id := range b.Settlements {
		allowed[id] = true
	}
	for _, id := range b.LedgerIDs {
		allowed[id] = true
	}
	// exception id is also allowed
	if b.Exception != "" {
		allowed[b.Exception] = true
	}
	if len(inv.Evidence) == 0 {
		return fmt.Errorf("no evidence cited")
	}
	for _, eid := range inv.Evidence {
		if !allowed[eid] {
			return fmt.Errorf("evidence %s not in bundle", eid)
		}
	}
	return nil
}

func fallback(b EvidenceBundle, cause error) (Investigation, error) {
	// fallback to deterministic mock — never invent, never fail demo
	m := &MockInvestigator{}
	inv, _ := m.Investigate(context.Background(), b)
	// annotate likely cause with fallback reason if mock was generic
	if inv.Finding != "INSUFFICIENT_EVIDENCE" && cause != nil {
		inv.LikelyCause = inv.LikelyCause + " (llm fallback: " + cause.Error() + ")"
	}
	return inv, nil
}
