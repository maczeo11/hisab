package api

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"hisab/internal/ai"
	"hisab/internal/reconcile"
	"hisab/internal/store"
)

type Server struct {
	Investigator ai.Investigator
	Store        *store.Store
	Reconciler   *reconcile.Worker
}

func New(inv ai.Investigator, st *store.Store) *Server {
	if st == nil {
		st = &store.Store{}
	}
	return &Server{Investigator: inv, Store: st}
}

func NewWithReconciler(inv ai.Investigator, st *store.Store, rec *reconcile.Worker) *Server {
	if st == nil {
		st = &store.Store{}
	}
	return &Server{Investigator: inv, Store: st, Reconciler: rec}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", s.handlePostEvent)
	mux.HandleFunc("GET /payments/{id}/timeline", s.handleTimeline)
	mux.HandleFunc("GET /exceptions", s.handleListExceptions)
	mux.HandleFunc("GET /exceptions/{id}", s.handleGetException)
	mux.HandleFunc("POST /exceptions/{id}/investigate", s.handleInvestigate)
	mux.HandleFunc("POST /reconcile/{id}", s.handleReconcile)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	// serve UI static files (handle both / and /web/ for tests)
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /index.html", s.handleIndex)
	mux.HandleFunc("GET /web/", func(w http.ResponseWriter, r *http.Request) {
		// try web dir relative to repo root or package dir
		for _, d := range []string{"web", "../../web"} {
			if _, err := http.Dir(".").Open(d + "/index.html"); err == nil {
				http.StripPrefix("/web/", http.FileServer(http.Dir(d))).ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	})
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	// try multiple locations (local, go test, docker)
	for _, p := range []string{"web/index.html", "../../web/index.html", "./web/index.html", "/web/index.html", "/app/web/index.html"} {
		if _, err := http.Dir("/").Open(p[1:]); err == nil { // absolute
			http.ServeFile(w, r, p)
			return
		}
		if _, err := http.Dir(".").Open(p); err == nil {
			http.ServeFile(w, r, p)
			return
		}
	}
	// fallback: inline minimal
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
	// trigger reconcile on settlement events (CAPTURED missing is handled by ticker/manual reconcile)
	if s.Reconciler != nil && (req.EventType == "SETTLEMENT_PENDING" || req.EventType == "SETTLED") {
		go s.Reconciler.Reconcile(r.Context(), req.PaymentID)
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

func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var bundle ai.EvidenceBundle
	if exc, err := s.Store.GetException(r.Context(), id); err == nil {
		bundle.PaymentID = exc.PaymentID
		bundle.Exception = exc.ExceptionID
		bundle.Events = exc.EvidenceIDs
		if data, err := s.Store.Timeline(r.Context(), exc.PaymentID); err == nil {
			if sess, ok := data["settlements"].([]map[string]any); ok {
				for _, ss := range sess {
					if sid, ok := ss["settlement_id"].(string); ok {
						bundle.Settlements = append(bundle.Settlements, sid)
					}
				}
			}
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
	}
	inv, _ := s.Investigator.Investigate(r.Context(), bundle)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(inv)
}
