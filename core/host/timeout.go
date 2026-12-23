package host

import (
	"context"
	"sync"
	"time"
)

// timeoutContext is a deadline whose remaining time can be paused while the
// user is being asked for something. Cancellation from the parent still works
// while it is paused.
type timeoutContext struct {
	parent context.Context
	done   chan struct{}

	mu        sync.Mutex
	err       error
	remaining time.Duration
	deadline  time.Time
	timer     *time.Timer
	waits     int // how many are waiting for the user
	gen       uint64
	stop      func() bool
}

type timeoutControllerKey struct{}

type timeoutController interface {
	pause()
	resume()
}

// WithTimeout is context.WithTimeout with a clock that BeginUserWait can stop.
func WithTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	t := &timeoutContext{
		parent:    parent,
		done:      make(chan struct{}),
		remaining: timeout,
	}
	t.mu.Lock()
	t.stop = context.AfterFunc(parent, func() {
		t.cancel(parent.Err())
	})
	if parent.Err() != nil {
		t.cancelLocked(parent.Err())
	} else if timeout <= 0 {
		t.cancelLocked(context.DeadlineExceeded)
	} else {
		t.armLocked()
	}
	t.mu.Unlock()
	return t, func() { t.cancel(context.Canceled) }
}

func (t *timeoutContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (t *timeoutContext) Done() <-chan struct{}       { return t.done }

func (t *timeoutContext) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

func (t *timeoutContext) Value(key any) any {
	if _, ok := key.(timeoutControllerKey); ok {
		return t
	}
	return t.parent.Value(key)
}

func (t *timeoutContext) cancel(err error) {
	t.mu.Lock()
	t.cancelLocked(err)
	t.mu.Unlock()
}

func (t *timeoutContext) cancelLocked(err error) {
	if t.err != nil {
		return
	}
	if err == nil {
		err = context.Canceled
	}
	t.err = err
	if t.timer != nil {
		t.timer.Stop()
	}
	if t.stop != nil {
		t.stop()
	}
	close(t.done)
}

func (t *timeoutContext) armLocked() {
	t.gen++
	gen := t.gen
	t.deadline = time.Now().Add(t.remaining)
	t.timer = time.AfterFunc(t.remaining, func() { t.expire(gen) })
}

func (t *timeoutContext) expire(gen uint64) {
	t.mu.Lock()
	if t.err == nil && t.waits == 0 && t.gen == gen {
		t.cancelLocked(context.DeadlineExceeded)
	}
	t.mu.Unlock()
}

func (t *timeoutContext) pause() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.waits++
	if t.err != nil || t.waits > 1 {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.gen++ // a timer callback already queued must not expire a paused clock
	if !t.deadline.IsZero() {
		t.remaining = time.Until(t.deadline)
	}
	t.deadline = time.Time{}
	if t.remaining <= 0 {
		t.cancelLocked(context.DeadlineExceeded)
	}
}

func (t *timeoutContext) resume() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.waits--
	if t.err != nil || t.waits > 0 {
		return
	}
	if t.remaining <= 0 {
		t.cancelLocked(context.DeadlineExceeded)
		return
	}
	t.armLocked()
}

// PauseTimeout pauses a timeout clock made by WithTimeout and returns a resume
// function to call when the wait ends (safe to call more than once). For other
// contexts resume is a no-op. Cancellation still works while paused.
func PauseTimeout(ctx context.Context) (resume func()) {
	if ctx == nil {
		return func() {}
	}
	c, ok := ctx.Value(timeoutControllerKey{}).(timeoutController)
	if !ok {
		return func() {}
	}
	c.pause()
	var once sync.Once
	return func() { once.Do(c.resume) }
}

// BeginUserWait pauses a timeout made by WithTimeout and gives the wait for the
// user its own limit. The returned end function must always be called.
func BeginUserWait(ctx context.Context, limit time.Duration) (context.Context, func()) {
	resume := func() {}
	if c, ok := ctx.Value(timeoutControllerKey{}).(timeoutController); ok {
		c.pause()
		resume = c.resume
	}
	wait, cancel := context.WithTimeout(ctx, limit)
	var once sync.Once
	return wait, func() {
		once.Do(func() {
			cancel()
			resume()
		})
	}
}
