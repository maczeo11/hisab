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

var systemPrompt = `You are Reconcile Bound Ledger investigator — paper ledger forensics for Track 04.
You receive ONLY an evidence bundle: payment (payment_id, amount, status), events (E ids with event_type/source/amount), settlements (S ids with expected/actual), ledger_entries (L ids with account/debit/credit), audit, exception.

Context: Double-entry bound ledger. Ledger must balance: debit = credit. Settlement expected vs actual shows variance. Precise forensics.

CRITICAL EVIDENCE RULES — READ CAREFULLY:
- Allowed evidence ids are ONLY those listed in the bundle's "events" (E-...), "settlements" (S-... or B-...), "ledger_ids" (L-...). 
- NEVER cite payment_id (PAY-...) or exception_id as evidence — those are NOT evidence. Only E-*, S-*, B-*, L-* are valid.
- Every factual claim must cite at least one allowed evidence id. Use S42, L55 style.
- Example: if bundle has events ["E-M1","E-M2"] and settlements [] then valid evidence is ["E-M1"] or ["E-M1","E-M2"] — NOT ["PAY-MISS3"].

Rules:
- Never invent amounts. Use amounts only from bundle. Financial impact = expected - actual in paise, cite S id when possible.
- If settlement missing (CAPTURED but 0 S ids or S status PENDING with actual 0) -> finding MISSING_SETTLEMENT, impact = payment amount, evidence = E ids.
- If settlement mismatch (S expected != actual) -> finding AMOUNT_MISMATCH, impact = expected - actual, evidence = S ids.
- Include ledger view: mention L ids for DR Cash / CR Revenue entries when relevant.
- Output strictly JSON: {"finding":string,"financial_impact":int,"likely_cause":string,"evidence":string[],"recommended_action":string,"confidence":"HIGH"|"MEDIUM"|"LOW","can_auto_resolve":bool}
- If bundle has 0 events and 0 settlements and 0 ledger -> return {"finding":"INSUFFICIENT_EVIDENCE","financial_impact":0,"likely_cause":"insufficient evidence — ledger has no pages","evidence":[],"recommended_action":"collect more evidence","confidence":"LOW","can_auto_resolve":false}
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
	allowed := append([]string{}, b.Events...)
	allowed = append(allowed, b.Settlements...)
	allowed = append(allowed, b.LedgerIDs...)
	if b.Exception != "" {
		// exception id is allowed but NOT payment_id
		allowed = append(allowed, b.Exception)
	}
	allowedStr := strings.Join(allowed, ", ")
	if allowedStr == "" {
		allowedStr = "(none — return INSUFFICIENT_EVIDENCE)"
	}
	userContent := fmt.Sprintf("Evidence bundle:\n%s\n\nAllowed evidence ids (cite ONLY these): [%s]\nDO NOT cite payment_id %s as evidence.\nInvestigate and return JSON only. Cite evidence ids from allowed list. If weak, return INSUFFICIENT_EVIDENCE.", string(bundleJSON), allowedStr, b.PaymentID)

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
	// OpenRouter recommended headers (optional but improves rate-limit)
	if strings.Contains(l.BaseURL, "openrouter") {
		httpReq.Header.Set("HTTP-Referer", "https://github.com/maczeo11/hisab")
		httpReq.Header.Set("X-Title", "Hisab — Bound Ledger")
	}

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
		// fallback to mock on grounding fail — mock is deterministic and grounded
		return fallback(b, fmt.Errorf("grounding failed: %w", err))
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
