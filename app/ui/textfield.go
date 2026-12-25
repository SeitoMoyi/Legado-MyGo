package ui

import (
	"runtime"

	myui "github.com/egoist/mygo/ui"
)

// phoneKeyboard says that text comes from an on-screen keyboard.
var phoneKeyboard = runtime.GOOS == "android" || runtime.GOOS == "ios"

// textInput is myui.TextInput with help for phone keyboards. Every text box is
// made here or by textArea.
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
	if ev.Kind == myui.InputKeyDown && ev.Key == myui.KeyEnter && phoneKeyboard && composing() {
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
