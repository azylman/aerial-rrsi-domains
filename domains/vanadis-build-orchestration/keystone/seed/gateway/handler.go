package gateway

import (
	"net/http"

	"example.com/keystone/scheduler"
)

type Handler struct {
	Queue *scheduler.MemoryQueue
}

func (h *Handler) HandleSubmit(w http.ResponseWriter, r *http.Request) {
	h.Queue.Enqueue(scheduler.Job{ID: r.URL.Query().Get("id")})
	w.WriteHeader(http.StatusAccepted)
}
