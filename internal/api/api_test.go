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
}

func TestInvalidTransition(t *testing.T) {
	st := &store.Store{}
	srv := New(&ai.MockInvestigator{}, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	// create INITIATED then jump to REFUNDED (invalid)
	for _, et := range []string{"INITIATED", "REFUNDED"} {
		b, _ := json.Marshal(map[string]any{"event_id": "E-" + et, "payment_id": "PAY-BAD", "event_type": et, "amount": 1000, "event_time": "2026-08-21T10:00:00Z", "source": "GATEWAY"})
		resp, _ := http.Post(ts.URL+"/events", "application/json", bytes.NewReader(b))
		if et == "REFUNDED" && resp.StatusCode != 409 {
			t.Fatalf("expected 409 for invalid transition got %d", resp.StatusCode)
		}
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
}
