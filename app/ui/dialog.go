package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
)

// keyboardInset is the least bottom inset that is an on-screen keyboard
// rather than a navigation bar.
const keyboardInset = 120

// keyboardDialog is myui.Dialog whose panel moves up and shrinks to stay
// above a phone's on-screen keyboard, which otherwise covers its buttons.
func keyboardDialog(open *myui.Signal[bool], fn func(panel myui.Element)) {
	c := myui.Current()
	myui.Dialog(open, func(panel myui.Element) {
		panel.Style(s.Radius(kit.RadiusSheet))
		commitTextOnTap(c, panel)
		fn(panel)
		panel.Style(s.Dynamic(func() s.Attr {
			in := c.SafeArea().Get()
			if in.Bottom < keyboardInset {
				return s.Of()
			}
			room := c.Size().Get().Height - in.Top - in.Bottom - 16
			return s.Of(s.MarginBottom(in.Bottom), s.MarginTop(in.Top), s.MaxHeight(max(room, 160)))
		}))
	})
}
