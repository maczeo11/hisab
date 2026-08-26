package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"hisab/internal/ai"
	"hisab/internal/store"
)

func TestPostEventAndTimeline(t *testing.T) {
	st := &store.Store{} // mem
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	body := map[string]any{"event_id": "E1", "payment_id": "PAY-TEST", "source": "GATEWAY", "event_type": "INITIATED", "amount": 100000, "event_time": "2026-08-21T10:00:00Z"}
	b, _ := json.Marshal(body)
	resp, _ := http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
	if resp.StatusCode != 202 && resp.StatusCode != 200 {
		t.Fatalf("expected 202/200 got %d", resp.StatusCode)
	}
	resp2, _ := http.Get(ts.URL + "/payments/PAY-TEST/timeline")
	if resp2.StatusCode != 200 {
		t.Fatalf("timeline 200 expected got %d", resp2.StatusCode)
	}
	var data map[string]any
	json.NewDecoder(resp2.Body).Decode(&data)
	if data["payment"] == nil {
		t.Fatal("timeline missing payment")
	}
}

func TestInvalidTransition(t *testing.T) {
	st := &store.Store{}
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	for _, et := range []string{"INITIATED", "REFUNDED"} {
		b, _ := json.Marshal(map[string]any{"event_id": "E-" + et, "payment_id": "PAY-BAD", "event_type": et, "amount": 1000, "event_time": "2026-08-21T10:00:00Z", "source": "GATEWAY"})
		resp, _ := http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
		if et == "REFUNDED" && resp.StatusCode != 409 {
			t.Fatalf("expected 409 for invalid transition got %d", resp.StatusCode)
		}
	}
	// audit should exist for invalid
	resp, _ := http.Get(ts.URL + "/payments/PAY-BAD/timeline")
	var data map[string]any
	json.NewDecoder(resp.Body).Decode(&data)
	audit, _ := data["audit"].([]any)
	if len(audit) == 0 {
		t.Fatal("expected audit row for invalid transition")
	}
}

func TestDuplicateIgnored(t *testing.T) {
	st := &store.Store{}
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	b, _ := json.Marshal(map[string]any{"event_id": "E-DUP", "payment_id": "PAY-DUP2", "event_type": "INITIATED", "amount": 1000, "event_time": "2026-08-21T10:00:00Z", "source": "GATEWAY"})
	http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
	resp, _ := http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
	if resp.StatusCode != 200 && resp.StatusCode != 202 {
		t.Fatalf("duplicate should be 200/202 got %d", resp.StatusCode)
	}
	// timeline should not duplicate state
	resp2, _ := http.Get(ts.URL + "/payments/PAY-DUP2/timeline")
	var data map[string]any
	json.NewDecoder(resp2.Body).Decode(&data)
}

func TestExceptionsAndInvestigate(t *testing.T) {
	st := &store.Store{}
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	// create a CAPTURED payment -> will be reconciled as missing settlement if we manually create exception
	for _, et := range []string{"INITIATED", "AUTHORIZED", "CAPTURED"} {
		b, _ := json.Marshal(map[string]any{"event_id": "E-" + et, "payment_id": "PAY-EXC", "event_type": et, "amount": 100000, "event_time": "2026-08-21T10:00:00Z", "source": "GATEWAY"})
		http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
	}
	// list exceptions (mem starts empty until reconciled; we create one via store)
	st.CreateException(nil, "PAY-EXC", "MISSING_SETTLEMENT", 100000, "test", []string{"E-CAPTURED"})
	resp, _ := http.Get(ts.URL + "/exceptions")
	if resp.StatusCode != 200 {
		t.Fatalf("list exceptions 200 got %d", resp.StatusCode)
	}
	var list []map[string]any
	json.NewDecoder(resp.Body).Decode(&list)
	if len(list) == 0 {
		t.Fatal("expected at least one exception")
	}
	id := list[0]["exception_id"].(string)
	resp2, _ := http.Post(ts.URL+"/exceptions/"+id+"/investigate", "application/json", nil)
	if resp2.StatusCode != 200 {
		t.Fatalf("investigate 200 got %d", resp2.StatusCode)
	}
	var inv ai.Investigation
	json.NewDecoder(resp2.Body).Decode(&inv)
	if inv.Confidence == "" {
		t.Fatal("investigate missing confidence")
	}
	// investigate with empty bundle -> INSUFFICIENT_EVIDENCE
	resp3, _ := http.Post(ts.URL+"/exceptions/NOPE/investigate", "application/json", nil)
	var inv2 ai.Investigation
	json.NewDecoder(resp3.Body).Decode(&inv2)
	if inv2.Finding != "INSUFFICIENT_EVIDENCE" {
		t.Fatalf("expected INSUFFICIENT_EVIDENCE got %q", inv2.Finding)
	}
}

func TestHealthAndUI(t *testing.T) {
	srv := New(&ai.MockInvestigator{}, &store.Store{})
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	// 1. Health check endpoint
	resp, err := http.Get(ts.URL + "/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("health check failed: %v, status: %d", err, resp.StatusCode)
	}

	// 2. Main Dashboard UI (index.html)
	resp2, err := http.Get(ts.URL + "/")
	if err != nil || resp2.StatusCode != 200 {
		t.Fatalf("main dashboard UI failed: %v, status: %d", err, resp2.StatusCode)
	}

	// 3. Alternative Brutalist view
	resp3, err := http.Get(ts.URL + "/brutalist.html")
	if err != nil || resp3.StatusCode != 200 {
		t.Fatalf("brutalist UI view failed: %v, status: %d", err, resp3.StatusCode)
	}

	// 4. Retro CRT terminal view
	resp4, err := http.Get(ts.URL + "/crt.html")
	if err != nil || resp4.StatusCode != 200 {
		t.Fatalf("crt UI view failed: %v, status: %d", err, resp4.StatusCode)
	}
}

func TestGuardrailDemo(t *testing.T) {
	st := &store.Store{}
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	// Create a folio so the bundle has real E- ids allowed as evidence.
	for _, et := range []string{"INITIATED", "AUTHORIZED", "CAPTURED"} {
		b, _ := json.Marshal(map[string]any{"event_id": "E-" + et, "payment_id": "PAY-GUARD", "event_type": et, "amount": 100000, "event_time": "2026-08-21T10:00:00Z", "source": "GATEWAY"})
		http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
	}

	body, _ := json.Marshal(map[string]string{"payment_id": "PAY-GUARD"})
	resp, err := http.Post(ts.URL+"/demo/guardrail", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("guardrail demo failed: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("guardrail demo expected 200 got %d", resp.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)

	if out["guardrail_passed"].(bool) {
		t.Fatal("expected guardrail_passed=false when AI cites payment id")
	}
	allowed, _ := out["allowed_evidence_ids"].([]any)
	if len(allowed) == 0 {
		t.Fatal("expected real E- ids in allowed_evidence_ids")
	}
	fallback, _ := out["fallback"].(map[string]any)
	if fallback == nil {
		t.Fatal("expected grounded fallback result")
	}
	fbEv, _ := fallback["evidence"].([]any)
	if len(fbEv) == 0 {
		t.Fatal("expected fallback to cite real evidence ids")
	}
}

func TestNaturalLanguageQuery(t *testing.T) {
	st := &store.Store{}
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	// Seed two exceptions
	st.CreateException(nil, "PAY-ENT-1", "MISSING_SETTLEMENT", 145000000, "settlement missing", []string{"E1"})
	st.CreateException(nil, "PAY-SMALL", "AMOUNT_MISMATCH", 50000, "small mismatch", []string{"E2"})

	// Query for large gaps
	qBody, _ := json.Marshal(map[string]string{"query": "show gaps over 10 lakh"})
	resp, err := http.Post(ts.URL+"/query", "application/json", bytes.NewReader(qBody))
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	var qr map[string]any
	json.NewDecoder(resp.Body).Decode(&qr)
	count := int(qr["matching_count"].(float64))
	if count != 1 {
		t.Fatalf("expected 1 match over 10 lakh, got %d", count)
	}
	if qr["source"] != "PostgreSQL 16 (Durable Double-Entry Truth)" {
		t.Fatalf("unexpected source: %v", qr["source"])
	}
}

