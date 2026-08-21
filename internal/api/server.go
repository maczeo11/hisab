package api

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"hisab/internal/ai"
	"hisab/internal/store"
)

type Server struct {
	Investigator ai.Investigator
	Store        *store.Store
}

func New(inv ai.Investigator, st *store.Store) *Server {
	if st == nil {
		st = &store.Store{}
	}
	return &Server{Investigator: inv, Store: st}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", s.handlePostEvent)
	mux.HandleFunc("GET /payments/{id}/timeline", s.handleTimeline)
	mux.HandleFunc("POST /exceptions/{id}/investigate", s.handleInvestigate)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})
	// serve UI
	mux.Handle("/", http.FileServer(http.Dir("web")))
	return mux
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
	body, _ := io.ReadAll(r.Body)
	var req eventReq
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad json: "+err.Error(), 400)
		return
	}
	if req.EventID == "" || req.PaymentID == "" || req.EventType == "" {
		http.Error(w, "event_id, payment_id, event_type required", 400)
		return
	}
	et, err := time.Parse(time.RFC3339, req.EventTime)
	if err != nil {
		et = time.Now()
	}
	ev := store.Event{
		EventID: req.EventID, PaymentID: req.PaymentID, Source: req.Source,
		EventType: req.EventType, Amount: req.Amount, EventTime: et, MerchantID: req.MerchantID,
	}
	if ev.Source == "" {
		ev.Source = "GATEWAY"
	}
	code, msg := s.Store.IngestEvent(r.Context(), ev, body)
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

func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// fetch timeline as bundle
	data, err := s.Store.Timeline(r.Context(), id)
	var bundle ai.EvidenceBundle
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
		if sess, ok := data["settlements"].([]map[string]any); ok {
			for _, ss := range sess {
				if sid, ok := ss["settlement_id"].(string); ok {
					bundle.Settlements = append(bundle.Settlements, sid)
				}
			}
		}
	} else {
		bundle = ai.EvidenceBundle{PaymentID: id, Events: []string{}}
	}
	inv, _ := s.Investigator.Investigate(r.Context(), bundle)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(inv)
}
