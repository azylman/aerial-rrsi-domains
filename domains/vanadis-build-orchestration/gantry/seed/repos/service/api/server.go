package api

import "net/http"

type Server struct{}

func (s *Server) ServeRequest(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}
