package ui

import (
	"math"
	"runtime"
	"sync/atomic"

	myui "github.com/egoist/mygo/ui"
)

// pressOnField says that the last press was on a text box.
var pressOnField atomic.Bool

// phoneKeyboard says that text comes from an on-screen keyboard.
var phoneKeyboard = runtime.GOOS == "android" || runtime.GOOS == "ios"

// textInput is myui.TextInput with help for phone keyboards. Every text box is
// made here or by textArea, so that leaveTextOnTap can tell a tap on a text box
// from one on a button.
func textInput(value *myui.Signal[string]) *myui.TextInputElement {
	t := myui.TextInput(value)
	c := myui.Current()
	t.ObserveInput(func(ev myui.InputEvent) { observeField(c, t.Element, t.Composing, ev) })
	return t
}

// textArea is myui.TextArea; see textInput.
func textArea(value *myui.Signal[string]) *myui.TextAreaElement {
	t := myui.TextArea(value)
	c := myui.Current()
	t.ObserveInput(func(ev myui.InputEvent) { observeField(c, t.Element, t.Composing, ev) })
	return t
}

func observeField(c *myui.Context, el myui.Element, composing func() bool, ev myui.InputEvent) {
	switch {
	case ev.Kind == myui.InputPointerDown:
		pressOnField.Store(true) // after leaveTextOnTap, which is further out
	case ev.Kind == myui.InputKeyDown && ev.Key == myui.KeyEnter && phoneKeyboard && composing():
		// The keyboard's Search or Next key comes with the word still open, and
		// MyGo ignores Enter then. Leaving the text box commits the word, and
		// back in it, Enter does its work.
		c.Blur()
		el.Focus()
	}
}

// hideKeyboard puts a phone's keyboard away from over what a dialog now shows.
func (a *App) hideKeyboard() {
	if c := a.context(); c != nil && phoneKeyboard {
		c.Blur()
	}
}

// leaveTextOnTap takes the focus away from a text box when a finger taps
// something else in el, which puts the keyboard away. Without it MyGo
// v1.0.0-beta.15 has two faults. A phone keyboard holds each word open until a
// space or a choice, and a button's OnClick runs before that word is committed,
// so Save would save the text without it. And the system's text menu opens over
// the text box. An overlay needs its own call: el does not see its input.
func leaveTextOnTap(c *myui.Context, el myui.Element) {
	var downX, downY float32
	el.ObserveInput(func(ev myui.InputEvent) {
		switch ev.Kind {
		case myui.InputPointerDown:
			downX, downY = ev.X, ev.Y
			pressOnField.Store(false)
		case myui.InputPointerUp:
			if ev.Canceled || ev.Pointer != myui.PointerTouch || pressOnField.Load() || !c.FocusTakesText() ||
				math.Hypot(float64(ev.X-downX), float64(ev.Y-downY)) > 10 {
				return
			}
			c.Blur()
		}
	})
}
