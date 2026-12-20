package auth

import (
	"sync"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
)

// Limiter is a fixed-window counter per key, kept in memory.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	clk    clock.Clock
	hits   map[string]*bucket
}

type bucket struct {
	start time.Time
	count int
}

func NewLimiter(max int, window time.Duration, clk clock.Clock) *Limiter {
	return &Limiter{max: max, window: window, clk: clk, hits: map[string]*bucket{}}
}

func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	for k, b := range l.hits {
		if now.Sub(b.start) >= l.window {
			delete(l.hits, k)
		}
	}
	b, ok := l.hits[key]
	if !ok {
		b = &bucket{start: now}
		l.hits[key] = b
	}
	if b.count >= l.max {
		return false
	}
	b.count++
	return true
}
