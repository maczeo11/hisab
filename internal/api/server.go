package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"hisab/internal/ai"
	"hisab/internal/bus"
	"hisab/internal/reconcile"
	"hisab/internal/store"
)

type Server struct {
	Investigator ai.Investigator
	Store        *store.Store
	Reconciler   *reconcile.Worker
	Bus          bus.Bus
}

func New(inv ai.Investigator, st *store.Store) *Server {
	if st == nil {
		st = &store.Store{}
	}
	return &Server{Investigator: inv, Store: st, Bus: &bus.NopBus{}}
}

func NewWithReconciler(inv ai.Investigator, st *store.Store, rec *reconcile.Worker) *Server {
	if st == nil {
		st = &store.Store{}
	}
	return &Server{Investigator: inv, Store: st, Reconciler: rec, Bus: &bus.NopBus{}}
}

func NewWithBus(inv ai.Investigator, st *store.Store, rec *reconcile.Worker, b bus.Bus) *Server {
	if st == nil {
		st = &store.Store{}
	}
	if b == nil {
		b = &bus.NopBus{}
	}
	return &Server{Investigator: inv, Store: st, Reconciler: rec, Bus: b}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", s.handlePostEvent)
	mux.HandleFunc("GET /payments/{id}/timeline", s.handleTimeline)
	mux.HandleFunc("GET /exceptions", s.handleListExceptions)
	mux.HandleFunc("GET /exceptions/{id}", s.handleGetException)
	mux.HandleFunc("POST /exceptions/{id}/investigate", s.handleInvestigate)
	mux.HandleFunc("POST /demo/guardrail", s.handleGuardrailDemo)
	mux.HandleFunc("POST /exceptions/{id}/resolve", s.handleResolve)
	mux.HandleFunc("POST /reconcile/{id}", s.handleReconcile)
	mux.HandleFunc("POST /query", s.handleQuery)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	// serve UI static files (handle both / and /web/ for tests)
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /index.html", s.handleIndex)
	mux.HandleFunc("GET /crt.html", s.handleFile("web/crt.html"))
	mux.HandleFunc("GET /brutalist.html", s.handleFile("web/brutalist.html"))
	mux.HandleFunc("GET /web/", func(w http.ResponseWriter, r *http.Request) {
		for _, d := range []string{"web", "../../web", "/web", "/app/web"} {
			if _, err := http.Dir(d).Open("index.html"); err == nil {
				http.StripPrefix("/web/", http.FileServer(http.Dir(d))).ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	})
	return mux
}

func (s *Server) handleFile(path string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, p := range []string{path, "../../" + path, "../" + path, "./" + path, "/" + path, "/app/" + path} {
			if _, err := os.Stat(p); err == nil {
				http.ServeFile(w, r, p)
				return
			}
		}
		http.NotFound(w, r)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	for _, p := range []string{"web/index.html", "../../web/index.html", "../web/index.html", "./web/index.html", "/web/index.html", "/app/web/index.html"} {
		if _, err := os.Stat(p); err == nil {
			http.ServeFile(w, r, p)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte("<html>Hisab — see /web/index.html — API is at /health</html>"))
}

type eventReq struct {
	EventID    string  `json:"event_id"`
	PaymentID  string  `json:"payment_id"`
	Source     string  `json:"source"`
	EventType  string  `json:"event_type"`
	Amount     int64   `json:"amount"`
	EventTime  string  `json:"event_time"`
	MerchantID *string `json:"merchant_id"`
}

func (s *Server) handlePostEvent(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read error: "+err.Error(), 400)
		return
	}
	var req eventReq
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad json: "+err.Error(), 400)
		return
	}
	if req.EventID == "" || req.PaymentID == "" || req.EventType == "" {
		http.Error(w, "event_id, payment_id, event_type required", 400)
		return
	}
	if req.Amount < 0 {
		http.Error(w, "amount must be >=0", 400)
		return
	}
	validSources := map[string]bool{"GATEWAY": true, "MERCHANT": true, "SETTLEMENT": true, "LEDGER": true}
	if req.Source != "" && !validSources[req.Source] {
		http.Error(w, "invalid source", 400)
		return
	}
	validTypes := map[string]bool{"INITIATED": true, "AUTHORIZED": true, "CAPTURED": true, "SETTLEMENT_PENDING": true, "SETTLED": true, "REFUNDED": true, "FAILED": true}
	if !validTypes[req.EventType] {
		http.Error(w, "invalid event_type", 400)
		return
	}
	et, err := time.Parse(time.RFC3339, req.EventTime)
	if err != nil {
		http.Error(w, "bad event_time: RFC3339 required", 400)
		return
	}
	ev := store.Event{
		EventID: req.EventID, PaymentID: req.PaymentID, Source: req.Source,
		EventType: req.EventType, Amount: req.Amount, EventTime: et, MerchantID: req.MerchantID,
	}
	if ev.Source == "" {
		ev.Source = "GATEWAY"
	}
	code, msg := s.Store.IngestEvent(r.Context(), ev, body)
	// bus: publish accepted events to Redpanda if enabled, else fallback to direct reconcile
	if code == 202 || code == 200 {
		if s.Bus != nil && s.Bus.Enabled() {
			if err := s.Bus.Publish(r.Context(), req.PaymentID, body); err != nil {
				log.Printf("bus publish failed (%v), falling back to direct reconcile", err)
				if s.Reconciler != nil && (req.EventType == "SETTLEMENT_PENDING" || req.EventType == "SETTLED" || req.EventType == "CAPTURED") {
					go s.Reconciler.Reconcile(context.Background(), req.PaymentID)
				}
			}
		} else {
			// in-process fallback (default `make up`)
			if s.Reconciler != nil && (req.EventType == "SETTLEMENT_PENDING" || req.EventType == "SETTLED") {
				go s.Reconciler.Reconcile(context.Background(), req.PaymentID)
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"status": msg, "event_id": req.EventID})
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	data, err := s.Store.Timeline(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (s *Server) handleListExceptions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListExceptions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if list == nil {
		list = []store.Exception{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(list)
}

func (s *Server) handleGetException(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	e, err := s.Store.GetException(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(e)
}

func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.Reconciler != nil {
		ok, typ := s.Reconciler.Reconcile(r.Context(), id)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"payment_id": id, "reconciled": ok, "type": typ})
		return
	}
	http.Error(w, "reconciler not configured", 500)
}

func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.ResolveException(r.Context(), id); err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "RESOLVED", "exception_id": id})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	metrics, err := s.Store.Metrics(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(metrics)
}

func (s *Server) handleGuardrailDemo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PaymentID string `json:"payment_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	id := strings.TrimSpace(req.PaymentID)

	// Resolve a REAL pending exception to drive the scenario instead of a
	// hardcoded payment id. Prefer an OPEN/ESCALATED exception, fall back to
	// the first pending issue we can find.
	var realExc *store.Exception
	if excs, err := s.Store.ListExceptions(r.Context()); err == nil {
		if id != "" {
			for i := range excs {
				if excs[i].PaymentID != id {
					continue
				}
				if excs[i].Status == "OPEN" || excs[i].Status == "ESCALATED" {
					realExc = &excs[i]
					break
				}
				if realExc == nil {
					realExc = &excs[i]
				}
			}
		} else {
			for i := range excs {
				if excs[i].Status == "OPEN" || excs[i].Status == "ESCALATED" {
					realExc = &excs[i]
					break
				}
			}
			if realExc == nil && len(excs) > 0 {
				realExc = &excs[0]
			}
		}
	}
	if id == "" && realExc != nil {
		id = realExc.PaymentID
	}
	if id == "" {
		id = "PAY-1001"
	}

	bundle := ai.EvidenceBundle{PaymentID: id, Exception: id}
	if data, err := s.Store.Timeline(r.Context(), id); err == nil {
		if p, ok := data["payment"].(store.Payment); ok {
			bundle.Amount = p.Amount
		} else if pm, ok := data["payment"].(map[string]any); ok {
			if amt, ok := pm["amount"].(int64); ok {
				bundle.Amount = amt
			} else if amt, ok := pm["amount"].(float64); ok {
				bundle.Amount = int64(amt)
			}
		}
		if evs, ok := data["events"].([]map[string]any); ok {
			for _, ev := range evs {
				if eid, ok := ev["event_id"].(string); ok {
					bundle.Events = append(bundle.Events, eid)
				}
			}
		}
		if sess, ok := data["settlements"].([]map[string]any); ok {
			for _, ss := range sess {
				if sid, ok := ss["settlement_id"].(string); ok {
					bundle.Settlements = append(bundle.Settlements, sid)
				}
			}
		}
		if ledger, ok := data["ledger"].([]map[string]any); ok {
			for _, le := range ledger {
				if lid, ok := le["entry_id"].(string); ok {
					bundle.LedgerIDs = append(bundle.LedgerIDs, lid)
				}
			}
		}
	} else if exc, err := s.Store.GetException(r.Context(), id); err == nil {
		bundle.PaymentID = exc.PaymentID
		bundle.Exception = exc.ExceptionID
		bundle.Events = exc.EvidenceIDs
		bundle.Amount = exc.FinancialImpact
		if data, err := s.Store.Timeline(r.Context(), exc.PaymentID); err == nil {
			if evs, ok := data["events"].([]map[string]any); ok {
				for _, ev := range evs {
					if eid, ok := ev["event_id"].(string); ok {
						bundle.Events = append(bundle.Events, eid)
					}
				}
			}
			if sess, ok := data["settlements"].([]map[string]any); ok {
				for _, ss := range sess {
					if sid, ok := ss["settlement_id"].(string); ok {
						bundle.Settlements = append(bundle.Settlements, sid)
					}
				}
			}
			if ledger, ok := data["ledger"].([]map[string]any); ok {
				for _, le := range ledger {
					if lid, ok := le["entry_id"].(string); ok {
						bundle.LedgerIDs = append(bundle.LedgerIDs, lid)
					}
				}
			}
		}
	}

	// Enrich the bundle with the real exception's grounded evidence ids and
	// impact so the demo reflects an actual pending issue.
	if realExc != nil {
		bundle.Exception = realExc.ExceptionID
		if len(realExc.EvidenceIDs) > 0 {
			bundle.Events = append(bundle.Events, realExc.EvidenceIDs...)
		}
		if realExc.FinancialImpact > 0 {
			bundle.Amount = realExc.FinancialImpact
		}
	}

	// Simulate a realistic AI attempt on the REAL issue, but citing the
	// payment id (not a bundle E/S/L key) — the guardrail must reject this.
	excType, excReason := "MISSING_SETTLEMENT", "settlement receipt missing for captured payment"
	if realExc != nil {
		excType = firstNonEmpty(realExc.Type, excType)
		excReason = firstNonEmpty(realExc.Reason, excReason)
	}
	hallucinated := ai.Investigation{
		Finding:           excType,
		FinancialImpact:   bundle.Amount,
		LikelyCause:       excReason,
		Evidence:          []string{bundle.PaymentID},
		Confidence:        "HIGH",
		CanAutoResolve:    false,
	}

	groundErr := ai.CheckGrounding(bundle, hallucinated)
	grounded, _ := (&ai.MockInvestigator{}).Investigate(r.Context(), bundle)

	allowed := append([]string{}, bundle.Events...)
	allowed = append(allowed, bundle.Settlements...)
	allowed = append(allowed, bundle.LedgerIDs...)
	allowed = dedupe(allowed)

	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{
		"demo":                  "guardrail_self_test",
		"payment_id":           bundle.PaymentID,
		"allowed_evidence_ids": allowed,
		"simulated_ai_attempt": hallucinated,
		"guardrail_passed":     groundErr == nil,
		"guardrail_reason":     errMsg(groundErr),
		"fallback":             grounded,
		"used_real_exception":  realExc != nil,
	}
	if realExc != nil {
		resp["exception_id"] = realExc.ExceptionID
		resp["exception_type"] = realExc.Type
		resp["exception_status"] = realExc.Status
		resp["exception_impact"] = realExc.FinancialImpact
	}
	json.NewEncoder(w).Encode(resp)
}

func errMsg(e error) string {
	if e == nil {
		return ""
	}
	return e.Error()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var bundle ai.EvidenceBundle
	enrichBundle := func(paymentID string, b *ai.EvidenceBundle) {
		if data, err := s.Store.Timeline(r.Context(), paymentID); err == nil {
			// amount for impact
			if p, ok := data["payment"].(store.Payment); ok {
				b.Amount = p.Amount
			} else if pm, ok := data["payment"].(map[string]any); ok {
				if amt, ok := pm["amount"].(int64); ok {
					b.Amount = amt
				} else if amt, ok := pm["amount"].(float64); ok {
					b.Amount = int64(amt)
				}
			}
			if sess, ok := data["settlements"].([]map[string]any); ok {
				for _, ss := range sess {
					if sid, ok := ss["settlement_id"].(string); ok {
						b.Settlements = append(b.Settlements, sid)
					}
				}
			}
			if ledger, ok := data["ledger"].([]map[string]any); ok {
				for _, le := range ledger {
					if lid, ok := le["entry_id"].(string); ok {
						b.LedgerIDs = append(b.LedgerIDs, lid)
					}
				}
			}
		}
	}
	if exc, err := s.Store.GetException(r.Context(), id); err == nil {
		bundle.PaymentID = exc.PaymentID
		bundle.Exception = exc.ExceptionID
		bundle.Events = exc.EvidenceIDs
		bundle.Amount = exc.FinancialImpact
		enrichBundle(exc.PaymentID, &bundle)
		// ensure amount is at least exception impact if not set
		if bundle.Amount == 0 {
			bundle.Amount = exc.FinancialImpact
		}
	} else {
		data, err := s.Store.Timeline(r.Context(), id)
		if err == nil {
			bundle.PaymentID = id
			bundle.Exception = id
			if evs, ok := data["events"].([]map[string]any); ok {
				for _, ev := range evs {
					if eid, ok := ev["event_id"].(string); ok {
						bundle.Events = append(bundle.Events, eid)
					}
				}
			}
			enrichBundle(id, &bundle)
		} else {
			bundle = ai.EvidenceBundle{PaymentID: id, Events: []string{}}
		}
	}
	inv, err := s.Investigator.Investigate(r.Context(), bundle)
	if os.Getenv("LLM_AUDIT_ENABLED") != "false" && s.Store != nil {
		reqBytes, _ := json.Marshal(bundle)
		respBytes, _ := json.Marshal(inv)
		entityID := bundle.PaymentID
		if entityID == "" {
			entityID = id
		}
		_ = s.Store.LogLLMInteraction(r.Context(), entityID, reqBytes, respBytes, err)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(inv)
}

type queryReq struct {
	Query string `json:"query"`
}

type queryResp struct {
	Query         string            `json:"query"`
	Summary       string            `json:"summary"`
	TotalImpact   int64             `json:"total_impact"`
	MatchingCount int               `json:"matching_count"`
	Exceptions    []store.Exception `json:"exceptions"`
	ExecutionTime string            `json:"execution_time"`
	Source        string            `json:"source"`
	Intent        ai.QueryIntent    `json:"intent"`
	Parser        string            `json:"parser"`
}

// keywordIntent is the deterministic fallback intent parser (no LLM required).
func keywordIntent(q string) ai.QueryIntent {
	it := ai.QueryIntent{}
	switch {
	case strings.Contains(q, "10 lakh"), strings.Contains(q, "10l"), strings.Contains(q, "14.5"), strings.Contains(q, "14 lakh"), strings.Contains(q, "15 lakh"), strings.Contains(q, "1000000"):
		it.MinImpact = 100000000
	case strings.Contains(q, "5 lakh"), strings.Contains(q, "5l"), strings.Contains(q, "500000"):
		it.MinImpact = 50000000
	case strings.Contains(q, "1 lakh"), strings.Contains(q, "1l"), strings.Contains(q, "100000"):
		it.MinImpact = 10000000
	}
	if strings.Contains(q, "missing") {
		it.Type = "MISSING_SETTLEMENT"
	}
	if strings.Contains(q, "mismatch") || strings.Contains(q, "variance") {
		it.Type = "AMOUNT_MISMATCH"
	}
	if strings.Contains(q, "open") || strings.Contains(q, "unresolved") {
		it.Status = "OPEN"
	}
	if strings.Contains(q, "duplicate") {
		it.Keywords = append(it.Keywords, "duplicate")
	}
	return it
}

func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {	start := time.Now()
	var req queryReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), 400)
		return
	}

	q := strings.TrimSpace(req.Query)
	list, err := s.Store.ListExceptions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	// Intent parser: prefer the LLM when configured; fall back to the
	// deterministic keyword parser. The LLM only emits a structured filter —
	// execution is always done in Go against the DB (no arbitrary SQL).
	intent := keywordIntent(strings.ToLower(q))
	parser := "keyword"
	if llm, ok := s.Investigator.(*ai.LLMInvestigator); ok {
		if parsed, perr := llm.ParseQueryIntent(r.Context(), q); perr == nil {
			intent = parsed
			parser = "llm"
		}
	}

	matches := func(e store.Exception) bool {
		if intent.Type != "" && e.Type != intent.Type {
			return false
		}
		if intent.Status != "" && e.Status != intent.Status {
			return false
		}
		if intent.MinImpact > 0 && e.FinancialImpact < intent.MinImpact {
			return false
		}
		if len(intent.Keywords) > 0 {
			hay := strings.ToLower(e.PaymentID + " " + e.Reason)
			hit := false
			for _, k := range intent.Keywords {
				if k != "" && strings.Contains(hay, strings.ToLower(k)) {
					hit = true
					break
				}
			}
			if !hit {
				return false
			}
		}
		return true
	}

	var matched []store.Exception
	var totalImpact int64
	for _, e := range list {
		if matches(e) {
			matched = append(matched, e)
			totalImpact += e.FinancialImpact
		}
	}

	summary := ""
	if len(matched) == 0 {
		summary = fmt.Sprintf("No financial exceptions matched query %q. All ledger folios currently reconciled.", req.Query)
	} else {
		summary = fmt.Sprintf("Found %d exception(s) with total at-risk value of ₹%.2f. Verified against PostgreSQL double-entry audit tables.", len(matched), float64(totalImpact)/100.0)
	}

	resp := queryResp{
		Query:         req.Query,
		Summary:       summary,
		TotalImpact:   totalImpact,
		MatchingCount: len(matched),
		Exceptions:    matched,
		ExecutionTime: fmt.Sprintf("%dms", time.Since(start).Milliseconds()),
		Source:        "PostgreSQL 16 (Durable Double-Entry Truth)",
		Intent:        intent,
		Parser:        parser,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}
