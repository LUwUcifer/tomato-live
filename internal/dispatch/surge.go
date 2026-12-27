package dispatch

import (
	"context"
	"log"
	"sync"
	"time"
)

// Surge makes rush-hour dispatch serve the oldest orders first. Triggers
// that arrive during a pass are folded into one more pass.
type Surge struct {
	mu             sync.Mutex
	running, again bool
}

func (q *Surge) oldestFirst(ctx context.Context, e Engine, now time.Time) error {
	q.mu.Lock()
	q.again = true
	if q.running {
		q.mu.Unlock()
		return nil
	}
	q.running = true
	q.mu.Unlock()

	e.Surge = nil // offer directly
	start := time.Now()
	var err error
	for {
		q.mu.Lock()
		if !q.again || err != nil {
			q.running = false
			q.mu.Unlock()
			return err
		}
		q.again = false
		q.mu.Unlock()

		at := now.Add(time.Since(start))
		waiting, werr := e.Store.Waiting(ctx, at)
		err = werr
		for _, o := range waiting {
			if derr := e.Dispatch(ctx, o.ID, at); derr != nil {
				log.Printf("dispatch: order %s: %v", o.ID, derr)
			}
		}
	}
}
