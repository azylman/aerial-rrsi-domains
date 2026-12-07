package queue

import "sync"

// Queue is a concurrency-safe FIFO queue.
type Queue struct {
	mu    sync.Mutex
	items []string
}

// Push appends an item.
func (q *Queue) Push(v string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, v)
}

// Drain removes and returns all queued items.
func (q *Queue) Drain() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.items
	q.items = nil
	return out
}
