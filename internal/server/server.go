package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/adammck/docket/internal/index"
)

type Server struct {
	idx *index.Index
	mux *http.ServeMux
}

func New(idx *index.Index) *Server {
	s := &Server{idx: idx}
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("POST /tests", s.handleTests)
	s.mux.HandleFunc("POST /index", s.handleIndex)
	s.mux.HandleFunc("POST /gc", s.handleGC)
	s.mux.HandleFunc("GET /status", s.handleStatus)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

type testsRequest struct {
	Ref     string   `json:"ref"`
	BaseRef string   `json:"base_ref"`
	Markers []string `json:"markers"`
}

type testsResponse struct {
	Tests          []string `json:"tests"`
	RefIndexed     bool     `json:"ref_indexed"`
	BaseRefIndexed bool     `json:"base_ref_indexed"`
}

func (s *Server) handleTests(w http.ResponseWriter, r *http.Request) {
	var req testsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Ref == "" {
		http.Error(w, "ref is required", http.StatusBadRequest)
		return
	}

	refWasIndexed := s.idx.IsIndexed(req.Ref)
	baseWasIndexed := req.BaseRef == "" || s.idx.IsIndexed(req.BaseRef)

	tests, err := s.idx.QueryTests(r.Context(), req.Ref, req.BaseRef, req.Markers)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if tests == nil {
		tests = []string{}
	}

	writeJSON(w, http.StatusOK, testsResponse{
		Tests:          tests,
		RefIndexed:     refWasIndexed,
		BaseRefIndexed: baseWasIndexed,
	})
}

type indexRequest struct {
	Ref       string `json:"ref"`
	ForceFull bool   `json:"force_full"`
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	var req indexRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Ref == "" {
		http.Error(w, "ref is required", http.StatusBadRequest)
		return
	}

	// detach from request context — the goroutine outlives the HTTP response
	go func() {
		_ = s.idx.IndexCommit(context.Background(), req.Ref, req.ForceFull)
	}()

	w.WriteHeader(http.StatusAccepted)
}

type gcRequest struct {
	Ref string `json:"ref"`
}

func (s *Server) handleGC(w http.ResponseWriter, r *http.Request) {
	var req gcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Ref == "" {
		http.Error(w, "ref is required", http.StatusBadRequest)
		return
	}

	if err := s.idx.Compact(r.Context(), req.Ref); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

type statusResponse struct {
	RefCount int `json:"ref_count"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{
		RefCount: s.idx.RefCount(),
	})
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
