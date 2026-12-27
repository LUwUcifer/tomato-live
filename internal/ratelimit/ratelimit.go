// Package ratelimit counts requests in fixed windows. Redis keeps the
// counts in production (see pgstore); Memory serves tests and local runs.
package ratelimit

import (
	"context"
	"sync"
	"time"
)

type Limiter interface {
	// Allow counts one call and reports whether it is within the limit,
	// and if not, how long until the window ends.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (ok bool, retry time.Duration, err error)
}

type Memory struct {
	mu sync.Mutex
	m  map[string]counter
}

type counter struct {
	n    int
	ends time.Time
}

func (l *Memory) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.m == nil {
		l.m = map[string]counter{}
	}
	c, ok := l.m[key]
	if !ok || !now.Before(c.ends) {
		if len(l.m) > 10000 { // keep memory bounded
			for k, v := range l.m {
				if !now.Before(v.ends) {
					delete(l.m, k)
				}
			}
		}
		c = counter{ends: now.Add(window)}
	}
	c.n++
	l.m[key] = c
	return c.n <= limit, c.ends.Sub(now), nil
}
