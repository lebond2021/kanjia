package auth

import (
	"sync"
	"time"
)

// Limiter is a per-key failure counter with a sliding window and a lockout.
// It is deliberately in-memory: a restart clears it, which is fine for a
// single-process appliance and keeps the DB out of the login hot path.
type Limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	lockFor time.Duration
	m       map[string]*attempts
	now     func() time.Time
}

type attempts struct {
	hits  []time.Time
	until time.Time
}

// NewLimiter locks a key for lockFor once it produced max failures within window.
func NewLimiter(max int, window, lockFor time.Duration) *Limiter {
	if max <= 0 {
		max = 5
	}
	return &Limiter{max: max, window: window, lockFor: lockFor, m: map[string]*attempts{}, now: time.Now}
}

// Allow reports whether key may try again, and how long it must wait otherwise.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	a := l.m[key]
	if a == nil {
		return true, 0
	}
	if now.Before(a.until) {
		return false, a.until.Sub(now)
	}
	// prune expired hits so an old burst does not linger
	cut := now.Add(-l.window)
	kept := a.hits[:0]
	for _, t := range a.hits {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	a.hits = kept
	if len(a.hits) == 0 && !now.Before(a.until) {
		delete(l.m, key)
	}
	return true, 0
}

// Fail records one failure for key and locks the key when the budget is spent.
func (l *Limiter) Fail(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	a := l.m[key]
	if a == nil {
		a = &attempts{}
		l.m[key] = a
	}
	a.hits = append(a.hits, now)
	if len(a.hits) >= l.max {
		a.until = now.Add(l.lockFor)
		a.hits = nil
	}
	if len(l.m) > 4096 {
		l.sweepLocked(now)
	}
}

// Reset clears the failure history for key (called after a successful login).
func (l *Limiter) Reset(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

func (l *Limiter) sweepLocked(now time.Time) {
	cut := now.Add(-l.window)
	for k, a := range l.m {
		if now.Before(a.until) {
			continue
		}
		if len(a.hits) == 0 {
			delete(l.m, k)
			continue
		}
		if a.hits[len(a.hits)-1].Before(cut) {
			delete(l.m, k)
		}
	}
}
