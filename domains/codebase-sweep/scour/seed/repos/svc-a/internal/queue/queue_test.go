package queue

import (
	"sync"
	"testing"
)

func TestQueueConcurrentDrain(t *testing.T) {
	var q Queue
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.Push("item")
			_ = q.Drain()
		}()
	}
	wg.Wait()
}

func TestQueueSequentialLiterals(t *testing.T) {
	t.Run("PushOne", func(t *testing.T) {
		var q Queue
		q.Push("a")
		if len(q.Drain()) != 1 {
			t.Fatal("expected 1")
		}
	})
	t.Run("PushTwo", func(t *testing.T) {
		var q Queue
		q.Push("a")
		q.Push("b")
		if len(q.Drain()) != 2 {
			t.Fatal("expected 2")
		}
	})
}
