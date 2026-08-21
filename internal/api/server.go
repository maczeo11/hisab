package api

import (
	"encoding/json"
	"net/http"

	"hisab/internal/ai"
)

type Server struct {
	Investigator ai.Investigator
}

func New(inv ai.Investigator) *Server {
	return &Server{Investigator: inv}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", s.handlePostEvent)
	mux.HandleFunc("GET /payments/{id}/timeline", s.handleTimeline)
	mux.HandleFunc("POST /exceptions/{id}/investigate", s.handleInvestigate)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})
	return mux
}

func (s *Server) handlePostEvent(w http.ResponseWriter, r *http.Request) {
	// TODO: validate + idempotency + state transition + publish
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]string{"status": "accepted"})
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	// TODO: return events + settlements + audit
	json.NewEncoder(w).Encode(map[string]string{"payment_id": r.PathValue("id")})
}

func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) {
	// TODO: fetch evidence bundle -> AI
	bundle := ai.EvidenceBundle{PaymentID: r.PathValue("id"), Events: []string{"E12"}}
	inv, _ := s.Investigator.Investigate(r.Context(), bundle)
	json.NewEncoder(w).Encode(inv)
}
