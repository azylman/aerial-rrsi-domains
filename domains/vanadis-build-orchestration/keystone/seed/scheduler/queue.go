package scheduler

import "sync"

type Job struct {
	ID      string
	Payload string
}

type MemoryQueue struct {
	mu   sync.Mutex
	jobs []Job
}

func (q *MemoryQueue) Enqueue(j Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, j)
}

func (q *MemoryQueue) Dequeue() (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		return Job{}, false
	}
	j := q.jobs[0]
	q.jobs = q.jobs[1:]
	return j, true
}
