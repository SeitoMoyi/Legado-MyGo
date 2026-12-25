package ui

import (
	"testing"

	myui "github.com/egoist/mygo/ui"
)

// A phone on its side keeps the text clear of the camera. The strip beside the
// text must turn pages all the same, and the zones must split the text evenly.
func TestTapsBesideTheCameraCutout(t *testing.T) {
	const w, h = 800, 360
	for _, side := range []struct {
		name        string
		left, right float32
	}{{"camera left", 50, 0}, {"camera right", 0, 50}, {"both", 50, 24}} {
		for _, scroll := range []bool{false, true} {
			name := side.name + " paged"
			if scroll {
				name = side.name + " scroll"
			}
			t.Run(name, func(t *testing.T) {
				app, tt := openDesktopReader(t)
				rs := app.reader
				tt.Resize(w, h)
				tt.SetInsets(0, side.right, 0, side.left)
				app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.ScrollMode = scroll
					p.ClickActions = [9]int{
						-1, -1, -1,
						clickActionPrevPage, clickActionMenu, clickActionNextPage,
						-1, -1, -1,
					}
					return p
				})
				settle(tt)
				place := func() float32 {
					if scroll {
						return rs.scrollState.Y()
					}
					return float32(rs.pageIdx.Peek())
				}
				tap := func(x float32) {
					tt.ClickAt(myui.Point{X: x, Y: h / 2})
					settle(tt)
				}
				third := (w - side.left - side.right) / 3
				// The very edge, inside the strip, and up to the middle zone.
				for _, x := range []float32{w - 2, w - side.right + 5, w - side.right - 5, side.left + 2*third + 4} {
					if x >= w {
						continue
					}
					was := place()
					tap(x)
					if place() <= was {
						t.Errorf("tap at %v did not go on: %v", x, place())
					}
				}
				tap(w - 2) // one more, so that every tap below can go back
				for _, x := range []float32{2, side.left - 5, side.left + 5, side.left + third - 4} {
					if x < 0 {
						continue
					}
					was := place()
					tap(x)
					if place() >= was {
						t.Errorf("tap at %v did not go back: %v", x, place())
					}
				}
				for _, x := range []float32{side.left + third + 4, side.left + 2*third - 4} {
					tap(x)
					if !rs.showMenu.Peek() {
						t.Errorf("tap at %v did not open the menu", x)
					}
					was := place()
					tap(2) // the strip closes the menu and does nothing else
					if rs.showMenu.Peek() || place() != was {
						t.Errorf("edge tap with the menu open: menu=%v moved=%v", rs.showMenu.Peek(), place() != was)
					}
				}

				// Bars reach the edges: a tap on them there does what a tap on
				// any free place of theirs does.
				tap(w / 2)
				settle(tt)
				free := func(x float32) bool {
					rs.showMenu.Set(true)
					settle(tt)
					bar, ok := tt.Find("阅读底部栏")
					if !ok {
						t.Fatal("no bottom bar")
					}
					tt.ClickAt(myui.Point{X: x, Y: bar.Y + bar.H - 3})
					settle(tt)
					return rs.showMenu.Peek()
				}
				if in, strip := free(side.left+5), free(2); in != strip {
					t.Errorf("menu open after a tap on the bar: inside %v, in the strip %v", in, strip)
				}
				rs.showMenu.Set(false)

				// The contents lie over the text, but not over the strips.
				rs.showTOC.Set(true)
				settle(tt)
				was := place()
				tap(2)
				tap(w - 2)
				if place() != was || rs.showMenu.Peek() {
					t.Errorf("tap beside the contents reached the text: %v to %v", was, place())
				}
				rs.showTOC.Set(false)
				settle(tt)

				rs.preview.Set(readerImagePreview{Open: true})
				settle(tt)
				was = place()
				tap(w - 2)
				tap(2)
				if place() != was || rs.showMenu.Peek() {
					t.Errorf("tap beside a picture reached the text: %v to %v", was, place())
				}
				rs.closePreview()
				settle(tt)
				assertCleanTester(t, tt)
			})
		}
	}
}

// Swiping may start in the strip too.
func TestSwipeFromBesideTheCameraCutout(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	tt.Resize(800, 360)
	tt.SetInsets(0, 50, 0, 0)
	settle(tt)
	was := rs.pageIdx.Peek()
	tt.FingerDown(myui.Point{X: 780, Y: 180})
	for x := float32(760); x >= 500; x -= 20 {
		tt.FingerMove(myui.Point{X: x, Y: 180})
	}
	tt.FingerUp(myui.Point{X: 500, Y: 180})
	settle(tt)
	if rs.pageIdx.Peek() <= was {
		t.Errorf("swipe from the strip: page %d, was %d", rs.pageIdx.Peek(), was)
	}
	assertCleanTester(t, tt)
}
