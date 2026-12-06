package api

import (
	"fmt"
	"net/http"

	"github.com/example/quill/internal/config"
)

// Server exposes the Quill HTTP management and relay API.
type Server struct {
	cfg config.Config
}

// NewServer creates a Server with the provided configuration.
func NewServer(cfg config.Config) *Server {
	return &Server{cfg: cfg}
}

// Routes registers all HTTP handlers for Quill.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("POST /v1/relays", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintln(w, `{"id":"rly_1"}`)
	})
	mux.HandleFunc("GET /v1/relays/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"id":%q}`+"\n", r.PathValue("id"))
	})
	mux.HandleFunc("DELETE /v1/relays/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/deliveries/{id}/replay", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprintf(w, `{"replayed":%q}`+"\n", r.PathValue("id"))
	})
	return mux
}
