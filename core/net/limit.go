package net

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limiter spaces out the requests of each source by its concurrentRate:
// "1000" runs one at a time with a second between starts, "20/60000" allows 20
// a minute.
type Limiter struct {
	mu   sync.Mutex
	recs map[string]*record
	now  func() time.Time
}

type record struct {
	mu     sync.Mutex
	window bool
	start  time.Time
	count  int
}

func NewLimiter() *Limiter { return &Limiter{recs: map[string]*record{}, now: time.Now} }

// Acquire waits for a turn and returns the function that ends it.
func (l *Limiter) Acquire(ctx context.Context, key, rate string) (release func(), err error) {
	for {
		rec, wait := l.try(key, rate)
		if wait <= 0 {
			return func() { rec.end() }, nil
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func (r *record) end() {
	if r != nil && !r.window {
		r.mu.Lock()
		r.count--
		r.mu.Unlock()
	}
}

func (l *Limiter) try(key, rate string) (*record, time.Duration) {
	if rate == "" || rate == "0" {
		return nil, 0
	}
	slash := strings.IndexByte(rate, '/')
	window := slash > 0
	l.mu.Lock()
	rec := l.recs[key]
	if rec == nil || rec.window != window {
		rec = &record{window: window, start: l.now(), count: 1}
		l.recs[key] = rec
		l.mu.Unlock()
		return rec, 0
	}
	l.mu.Unlock()

	rec.mu.Lock()
	defer rec.mu.Unlock()
	ms, err := strconv.Atoi(rate[slash+1:])
	if err != nil { // no limit, as on Android
		if !rec.window {
			rec.count++ // keeps end() in balance
		}
		return rec, 0
	}
	length := time.Duration(ms) * time.Millisecond
	if !rec.window && rec.count > 0 {
		return nil, max(length, 0)
	}
	next := rec.start.Add(length)
	if !l.now().Before(next) {
		rec.start, rec.count = l.now(), 1
		return rec, 0
	}
	if !rec.window {
		return nil, max(next.Sub(l.now()), time.Millisecond)
	}
	n, err := strconv.Atoi(rate[:slash])
	if err != nil {
		return rec, 0
	}
	if rec.count > n {
		return nil, max(next.Sub(l.now()), time.Millisecond)
	}
	rec.count++
	return rec, 0
}
