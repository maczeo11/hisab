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
	"sync"
	"time"
)

type LLMInvestigator struct {
	APIKey  string
	BaseURL string
	Model   string
	Client  *http.Client
}

type llmRequest struct {
	Model       string    `json:"model"`
	Messages    []message `json:"messages"`
	Temperature float64   `json:"temperature"`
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

var (
	rateMu         sync.Mutex
	rateTokens     = 5.0
	rateMaxTokens  = 5.0
	rateRefillRate = 5.0 / 60.0 // 5 tokens per minute
	lastRefillTime = time.Now()
)

// rateLimit enforces an in-memory token bucket rate limit (default: 5 calls/min)
func rateLimit() error {
	rateMu.Lock()
	defer rateMu.Unlock()
	now := time.Now()
	elapsed := now.Sub(lastRefillTime).Seconds()
	rateTokens += elapsed * rateRefillRate
	if rateTokens > rateMaxTokens {
		rateTokens = rateMaxTokens
	}
	lastRefillTime = now
	if rateTokens < 1.0 {
		return fmt.Errorf("rate limit exceeded: max 5 requests per minute")
	}
	rateTokens -= 1.0
	return nil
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
	if provider == "mock" {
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

	// Auto-detect Groq keys starting with "gsk_" or DeepSeek
	if provider == "" {
		if strings.HasPrefix(key, "gsk_") {
			provider = "groq"
		} else if strings.Contains(os.Getenv("LLM_BASE_URL"), "deepseek") {
			provider = "deepseek"
		} else {
			provider = "openai"
		}
	}

	base := os.Getenv("LLM_BASE_URL")
	if base == "" {
		if provider == "groq" {
			base = "https://api.groq.com/openai/v1"
		} else if provider == "deepseek" {
			base = "https://api.deepseek.com"
		} else {
			base = "https://api.openai.com/v1"
		}
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		if provider == "groq" {
			model = "llama-3.3-70b-versatile"
		} else if provider == "deepseek" {
			model = "deepseek-chat"
		} else {
			model = "gpt-4o-mini"
		}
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

var (
	cacheMu      sync.RWMutex
	patternCache = make(map[string]Investigation)
)

func (l *LLMInvestigator) Investigate(ctx context.Context, b EvidenceBundle) (Investigation, error) {
	if len(b.Events) == 0 && len(b.Settlements) == 0 && len(b.LedgerIDs) == 0 {
		return Investigation{Finding: "INSUFFICIENT_EVIDENCE", Confidence: "LOW", CanAutoResolve: false}, nil
	}

	// 1. Smart Pattern Cache lookup ($0 cost, 1ms latency)
	sigKey := fmt.Sprintf("%s:%d:%d:%d", b.PaymentID, b.Amount, len(b.Events), len(b.Settlements))
	cacheMu.RLock()
	if cached, found := patternCache[sigKey]; found {
		cacheMu.RUnlock()
		cached.CacheHit = true
		cached.LatencyMs = 1
		cached.EstimatedCostUSD = 0.0
		return cached, nil
	}
	cacheMu.RUnlock()

	startTime := time.Now()

	// Guardrail: in-memory rate limiting
	if err := rateLimit(); err != nil {
		return fallback(b, err)
	}

	// Build user content as JSON bundle so LLM has structured evidence
	bundleJSON, _ := json.Marshal(b)
	allowed := append([]string{}, b.Events...)
	allowed = append(allowed, b.Settlements...)
	allowed = append(allowed, b.LedgerIDs...)
	if b.Exception != "" {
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
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var inv Investigation
	if err := json.Unmarshal([]byte(content), &inv); err != nil {
		return fallback(b, fmt.Errorf("parse investigation json: %w body=%s", err, content))
	}

	// Strict Guardrails & Grounding validation
	if err := validateInvestigationGuardrails(b, inv); err != nil {
		return fallbackWithReason(b, err, true, "guardrail/grounding validation failed: "+err.Error())
	}

	// Calculate tokens & production economics
	latency := time.Since(startTime).Milliseconds()
	tokens := (len(userContent) + len(content)) / 4
	if tokens < 100 {
		tokens = 350
	}
	costPerMillion := 0.14 // default for Groq/DeepSeek
	if strings.Contains(l.Model, "gpt") {
		costPerMillion = 2.50
	}
	cost := (float64(tokens) / 1000000.0) * costPerMillion

	inv.ModelUsed = l.Model
	inv.TokensUsed = tokens
	inv.EstimatedCostUSD = cost
	inv.LatencyMs = latency
	inv.CacheHit = false

	if inv.SimpleExplanation == "" {
		if inv.Finding == "MISSING_SETTLEMENT" {
			inv.SimpleExplanation = fmt.Sprintf("A customer paid ₹%.2f, but the bank settlement batch has not arrived. Action: Contact bank settlement clearing desk to re-batch.", float64(inv.FinancialImpact)/100.0)
		} else if inv.Finding == "AMOUNT_MISMATCH" {
			inv.SimpleExplanation = fmt.Sprintf("The gateway captured amount and bank settled amount have a ₹%.2f variance. Action: Re-batch or adjust fee deduction.", float64(inv.FinancialImpact)/100.0)
		} else {
			inv.SimpleExplanation = fmt.Sprintf("Discrepancy detected. Action: %s", inv.RecommendedAction)
		}
	}

	// Store in pattern cache for future sub-millisecond $0 lookups
	cacheMu.Lock()
	patternCache[sigKey] = inv
	cacheMu.Unlock()

	return inv, nil
}

func validateInvestigationGuardrails(b EvidenceBundle, inv Investigation) error {
	if inv.Finding == "INSUFFICIENT_EVIDENCE" {
		return nil
	}
	// 1. Grounding check: evidence IDs must be subset of allowed IDs
	if err := validateGrounding(b, inv); err != nil {
		return err
	}

	// 2. Confidence validation
	conf := strings.ToUpper(inv.Confidence)
	if conf != "HIGH" && conf != "MEDIUM" && conf != "LOW" {
		return fmt.Errorf("invalid confidence %q: must be HIGH, MEDIUM, or LOW", inv.Confidence)
	}

	// 3. Financial impact bounds
	if inv.FinancialImpact < 0 {
		return fmt.Errorf("negative financial impact %d", inv.FinancialImpact)
	}
	if b.Amount > 0 && inv.FinancialImpact > b.Amount*2 {
		return fmt.Errorf("financial impact %d exceeds payment amount bounds", inv.FinancialImpact)
	}

	// 4. Auto-resolve safety check
	if inv.CanAutoResolve {
		if conf != "HIGH" {
			return fmt.Errorf("can_auto_resolve requires HIGH confidence")
		}
		if inv.Finding != "MISSING_SETTLEMENT" && inv.Finding != "DUPLICATE_EVENT" {
			return fmt.Errorf("can_auto_resolve not allowed for finding %s", inv.Finding)
		}
	}

	return nil
}

func validateGrounding(b EvidenceBundle, inv Investigation) error {
	if inv.Finding == "INSUFFICIENT_EVIDENCE" {
		return nil
	}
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
	return fallbackWithReason(b, cause, false, "")
}

func fallbackWithReason(b EvidenceBundle, cause error, guardrail bool, reason string) (Investigation, error) {
	// fallback to deterministic mock — never invent, never leak internal error
	m := &MockInvestigator{}
	inv, _ := m.Investigate(context.Background(), b)
	inv.GuardrailTriggered = guardrail
	if reason != "" {
		inv.GuardrailReason = reason
	} else if cause != nil {
		inv.GuardrailReason = cause.Error()
	}
	return inv, nil
}

func CheckGrounding(b EvidenceBundle, inv Investigation) error {
	return validateInvestigationGuardrails(b, inv)
}

// QueryIntent is the structured filter the LLM (or keyword fallback) emits for a
// natural-language reconcile question. Execution always happens in Go against the
// DB — the model never writes or runs SQL.
type QueryIntent struct {
	Type        string   `json:"type"`         // MISSING_SETTLEMENT | AMOUNT_MISMATCH | ""
	Status      string   `json:"status"`       // OPEN | ESCALATED | RESOLVED | ""
	MinImpact   int64    `json:"min_impact"`   // paise; 0 = no threshold
	Keywords    []string `json:"keywords"`     // substring tokens for payment_id / reason
	SummaryHint string   `json:"summary_hint"` // optional free-text summary style
}

var querySystemPrompt = `You are the intent parser for a payment reconciliation ledger assistant.
You receive a user's natural-language question about financial exceptions (payment discrepancies).
Convert it into a STRICT JSON filter spec. You do NOT have database access and you MUST NOT write SQL.
Return ONLY JSON of shape:
{"type": string, "status": string, "min_impact": int, "keywords": string[], "summary_hint": string}
Rules:
- type: one of "MISSING_SETTLEMENT", "AMOUNT_MISMATCH", or "" for any.
- status: one of "OPEN", "ESCALATED", "RESOLVED", or "" for any.
- min_impact: minimum financial impact in paise (100 paise = 1 rupee). Interpret "10 lakh" => 100000000, "5 lakh" => 50000000, "1 lakh" => 10000000, "10 thousand" => 1000000. Use 0 if no threshold.
- keywords: lower-case tokens to substring-match against payment id or reason (e.g. ["duplicate"]). Empty array if none.
- summary_hint: a short phrase describing how to summarize the result, else "".
Examples:
"Show gaps over 10 lakh" => {"type":"","status":"","min_impact":100000000,"keywords":[],"summary_hint":"high value gaps"}
"Missing settlements" => {"type":"MISSING_SETTLEMENT","status":"","min_impact":0,"keywords":[],"summary_hint":""}
"Open unresolved mismatches" => {"type":"AMOUNT_MISMATCH","status":"OPEN","min_impact":0,"keywords":[],"summary_hint":""}
"Total at risk" => {"type":"","status":"","min_impact":0,"keywords":[],"summary_hint":"total"}
Return ONLY JSON, no markdown, no extra text.`

// ParseQueryIntent asks the LLM to turn a free-text question into a QueryIntent.
func (l *LLMInvestigator) ParseQueryIntent(ctx context.Context, query string) (QueryIntent, error) {
	if err := rateLimit(); err != nil {
		return QueryIntent{}, err
	}
	reqBody := llmRequest{
		Model:       l.Model,
		Temperature: 0.0,
		Messages: []message{
			{Role: "system", Content: querySystemPrompt},
			{Role: "user", Content: query},
		},
		ResponseFormat: &struct{ Type string `json:"type"` }{Type: "json_object"},
	}
	bodyBytes, _ := json.Marshal(reqBody)
	httpReq, err := http.NewRequestWithContext(ctx, "POST", l.BaseURL+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return QueryIntent{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+l.APIKey)
	if strings.Contains(l.BaseURL, "openrouter") {
		httpReq.Header.Set("HTTP-Referer", "https://github.com/maczeo11/hisab")
		httpReq.Header.Set("X-Title", "Hisab — Bound Ledger")
	}
	resp, err := l.Client.Do(httpReq)
	if err != nil {
		return QueryIntent{}, err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return QueryIntent{}, fmt.Errorf("llm %d: %s", resp.StatusCode, string(respBytes))
	}
	var lr llmResponse
	if err := json.Unmarshal(respBytes, &lr); err != nil {
		return QueryIntent{}, err
	}
	if len(lr.Choices) == 0 {
		return QueryIntent{}, fmt.Errorf("no choices")
	}
	content := strings.TrimSpace(lr.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)
	var intent QueryIntent
	if err := json.Unmarshal([]byte(content), &intent); err != nil {
		return QueryIntent{}, err
	}
	return intent, nil
}

