package dispatcher

import "example.com/keystone/scheduler"

type Dispatcher struct {
	Queue *scheduler.MemoryQueue
}

func (d *Dispatcher) DispatchNext() (scheduler.Job, bool) {
	return d.Queue.Dequeue()
}
