package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// pickOpaqueWait is how often an opaquePick looks whether typing is over.
const pickOpaqueWait = 200 * time.Millisecond

// opaquePick is for the OnChange of a color picker of pick whose colors have no
// opacity: what it returns gives the color picked, and takes the opacity out of
// pick. While the user types it leaves pick alone until they leave the text box:
// a half-typed #1234 reads as a color with opacity, and setting pick would write
// another text over it.
func opaquePick(pick *myui.Signal[s.Color]) func() s.Color {
	c := myui.Current()
	opaque := func() s.Color {
		col := pick.Peek()
		return s.RGB(col.R, col.G, col.B)
	}
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var clean func()
	clean = func() {
		stop()
		switch {
		case pick.Peek().A == 255:
		case c.FocusTakesText():
			cancel = c.After(pickOpaqueWait, clean)
		default:
			pick.Set(opaque())
		}
	}
	myui.OnCleanup(func() {
		stop()
		if pick.Peek().A != 255 {
			pick.Set(opaque())
		}
	})
	return func() s.Color {
		clean()
		return opaque()
	}
}
