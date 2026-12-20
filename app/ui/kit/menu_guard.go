package kit

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// menuGuard keeps a press that dismisses a popover menu from reaching the
// control under it. MyGo lets an outside press close such a menu and go on,
// while a modal layer would swallow it; a transparent child at the end of
// the root takes only the press that closed a menu.
type menuGuard struct {
	ctx     *myui.Context
	el      myui.Element
	tracked []*menuTrigger
	hold    bool
	cancel  func()
}

type menuTrigger struct {
	el      myui.Element
	guard   *menuGuard
	counted bool
}

var activeMenuGuard *menuGuard

func menuGuardFor(ctx *myui.Context) *menuGuard {
	if g := activeMenuGuard; g != nil && g.ctx == ctx {
		return g
	}
	g := &menuGuard{ctx: ctx}
	activeMenuGuard = g
	return g
}

func (g *menuGuard) mount() {
	if g.el.Valid() {
		return
	}
	// Mount the clickable guard only while a menu is open or dismissing so it
	// never adds a full-screen Cover over embedded native views (such as
	// Android WebView login pages).
	g.ctx.Root().Children(func() {
		g.el = myui.Box().Style(
			s.Position(s.Absolute),
			s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Width(s.Fill), s.Height(s.Fill),
			s.ZIndex(1000),
			s.Background(transparent),
		).AccessHidden(true).OnClick(func() {
			g.clearHold()
		}).Draw(func(*myui.Painter, myui.Rect) {
			g.hold = false
			if len(g.tracked) == 0 && g.el.Valid() && g.cancel == nil {
				g.cancel = g.ctx.After(0, func() {
					g.clearHold()
				})
			}
		}).HitTest(func(x, y float32, _ myui.Rect) bool {
			return g.blocks()
		})
	})
}

func (g *menuGuard) clearHold() {
	g.hold = false
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	if len(g.tracked) == 0 && g.el.Valid() {
		g.el.Remove()
	}
}

func (g *menuGuard) blocks() bool {
	return g.hold && g.el.Valid()
}

func (g *menuGuard) drop(tr *menuTrigger) {
	for i, t := range g.tracked {
		if t == tr {
			g.tracked = append(g.tracked[:i], g.tracked[i+1:]...)
			return
		}
	}
}

// watchMenuGuard follows a menu's open signal and keeps the guard active
// for the press that closes it.
func watchMenuGuard(ctx *myui.Context, open *myui.Signal[bool], tr *menuTrigger) {
	myui.Watch(func() bool { return open.Get() }, func(on, _ bool) {
		if on {
			g := menuGuardFor(ctx)
			if !tr.counted {
				tr.counted, tr.guard = true, g
				g.tracked = append(g.tracked, tr)
				if g.cancel != nil {
					g.cancel()
					g.cancel = nil
				}
				g.hold = false
				g.mount()
			}
			return
		}
		if tr.counted {
			tr.counted = false
			tr.guard.drop(tr)
			if len(tr.guard.tracked) == 0 {
				g := tr.guard
				g.hold = true
				if g.el.Valid() {
					g.el.Repaint()
				}
				if g.cancel == nil {
					g.cancel = g.ctx.After(0, func() {
						g.clearHold()
					})
				}
			}
		}
	})
	myui.OnCleanup(func() {
		if !tr.counted {
			return
		}
		tr.counted = false
		tr.guard.drop(tr)
		if len(tr.guard.tracked) == 0 && !tr.guard.hold && tr.guard.el.Valid() {
			tr.guard.el.Remove()
		}
	})
}
