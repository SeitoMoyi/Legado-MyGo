package ui

import (
	"time"

	myui "github.com/egoist/mygo/ui"
)

const (
	// wheelPageStep is how far, in DIPs, precise scrolling goes before it
	// turns a page. A whole wheel notch is 50 DIPs on Linux.
	wheelPageStep = 48
	// wheelIdle separates scrolls on platforms that report no gesture phase.
	wheelIdle = 400 * time.Millisecond
)

// pageWheel turns scroll events into page turns: one page for each wheel
// event, one for each touchpad gesture, and none for its momentum.
type pageWheel struct {
	acc    float32
	turned bool
	last   time.Time
}

// step returns 1 for the next page, -1 for the previous one, or 0.
func (w *pageWheel) step(e myui.ScrollEvent, now time.Time) int {
	_, dy := e.Distance()
	if e.Momentum {
		return 0
	}
	switch e.Phase {
	case myui.ScrollBegan:
		*w = pageWheel{}
	case myui.ScrollEnded, myui.ScrollCanceled:
		*w = pageWheel{}
		return 0
	case myui.ScrollNoPhase:
		if !e.Precise { // a wheel's whole notches
			*w = pageWheel{}
			return sign(dy)
		}
		if now.Sub(w.last) > wheelIdle {
			*w = pageWheel{}
		}
		w.last = now
	}
	if w.turned {
		return 0
	}
	if w.acc*dy < 0 { // the direction changed
		w.acc = 0
	}
	w.acc += dy
	if w.acc < wheelPageStep && w.acc > -wheelPageStep {
		return 0
	}
	dir := sign(w.acc)
	w.acc = 0
	// Only a gesture that reports its end can hold further turns back.
	w.turned = e.Phase != myui.ScrollNoPhase
	return dir
}

func sign(v float32) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}
