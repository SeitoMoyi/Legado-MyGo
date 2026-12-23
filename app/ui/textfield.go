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
// made here or by textArea, so that commitTextOnTap can tell a tap on a text box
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
		pressOnField.Store(true) // after commitTextOnTap, which is further out
	case ev.Kind == myui.InputKeyDown && ev.Key == myui.KeyEnter && phoneKeyboard && composing():
		// The keyboard's Search or Next key comes with the word still open, and
		// MyGo ignores Enter then. Leaving the text box commits the word, and
		// back in it, Enter does its work.
		c.Blur()
		el.Focus()
	}
}

// commitTextOnTap keeps the word being typed when a finger taps a button in el.
// A phone keyboard holds each word open until a space or a choice. MyGo
// v1.0.0-beta.15 runs the button's OnClick first and commits the word after, so
// Save would save the text without it. Taking the focus away as the finger
// lifts commits it before. An overlay needs its own call: el does not see its
// input.
func commitTextOnTap(c *myui.Context, el myui.Element) {
	var composing bool
	var downX, downY float32
	el.ObserveInput(func(ev myui.InputEvent) {
		switch ev.Kind {
		case myui.InputCompose:
			composing = ev.Text != ""
		case myui.InputText:
			composing = false
		case myui.InputPointerDown:
			downX, downY = ev.X, ev.Y
			pressOnField.Store(false)
		case myui.InputPointerUp:
			if !composing || ev.Canceled || ev.Pointer != myui.PointerTouch || pressOnField.Load() ||
				math.Hypot(float64(ev.X-downX), float64(ev.Y-downY)) > 10 {
				return
			}
			composing = false
			c.Blur()
		}
	})
}
