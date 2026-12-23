package ui

import (
	"math"
	"sync/atomic"

	myui "github.com/egoist/mygo/ui"
)

// pressOnField says that the last press was on a text box.
var pressOnField atomic.Bool

// textInput is myui.TextInput. Every text box is made here or by textArea, so
// that commitTextOnTap can tell a tap on a text box from one on a button.
func textInput(value *myui.Signal[string]) *myui.TextInputElement {
	t := myui.TextInput(value)
	t.ObserveInput(notePressOnField)
	return t
}

// textArea is myui.TextArea; see textInput.
func textArea(value *myui.Signal[string]) *myui.TextAreaElement {
	t := myui.TextArea(value)
	t.ObserveInput(notePressOnField)
	return t
}

func notePressOnField(ev myui.InputEvent) {
	if ev.Kind == myui.InputPointerDown {
		pressOnField.Store(true) // after commitTextOnTap, which is further out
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
