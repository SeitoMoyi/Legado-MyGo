package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// fingerDrag moves a finger already down from a to b in steps of a few DIPs,
// as a phone reports it.
func fingerDrag(tt *myui.Tester, a, b myui.Point, steps int) {
	for i := 1; i <= steps; i++ {
		f := float32(i) / float32(steps)
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(myui.Point{X: a.X + (b.X-a.X)*f, Y: a.Y + (b.Y-a.Y)*f})
	}
}

func TestFingerScrollsTheText(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	a, b := myui.Point{X: 200, Y: 600}, myui.Point{X: 206, Y: 300}
	tt.FingerDown(a)
	fingerDrag(tt, a, b, 20)
	if y := rs.scrollState.Y(); y < 200 {
		t.Fatalf("finger going up 300 scrolled to %v", y)
	}
	tt.FingerUp(b)
	tt.Advance(time.Second)
	settle(tt)
	if rs.showMenu.Peek() || rs.sel.active.Peek() {
		t.Fatal("a scroll opened the menu or selected text")
	}
	assertCleanTester(t, tt)
}

func TestFingerTapStillRunsTapArea(t *testing.T) {
	app, tt := openScrollReader(t)
	p := myui.Point{X: 206, Y: 410}
	tt.FingerDown(p)
	tt.Advance(60 * time.Millisecond)
	tt.FingerUp(p)
	settle(tt)
	if !app.reader.showMenu.Peek() {
		t.Fatal("a tap in the middle did not open the menu")
	}
}

func TestFingerLongPressDragSelectsWithoutScrolling(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	p, _ := charPoint(t, app, 1, 4, true)
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	word := rs.selectionText()
	if word == "" {
		t.Fatal("holding a finger selected nothing")
	}
	to := myui.Point{X: p.X + 60, Y: p.Y + 150}
	fingerDrag(tt, p, to, 15)
	long := rs.selectionText()
	if len([]rune(long)) < len([]rune(word))+20 {
		t.Fatalf("drag extended %q only to %q", word, long)
	}
	tt.FingerUp(to)
	settle(tt)
	if y := rs.scrollState.Y(); y != 0 {
		t.Fatalf("selecting scrolled the text to %v", y)
	}
	if rs.selectionText() != long || !tt.HasText("复制选中文字") || rs.sel.capture.Peek() {
		t.Fatalf("after the lift: %q menu=%v capture=%v", rs.selectionText(), tt.HasText("复制选中文字"), rs.sel.capture.Peek())
	}

	// The end handle drags down as well.
	_, end, ok := rs.selectionHandlePoints(app.prefs.Peek(), 820)
	if !ok {
		t.Fatal("no handles")
	}
	tt.FingerDown(end)
	tt.Advance(30 * time.Millisecond)
	to = myui.Point{X: end.X, Y: end.Y + 90}
	fingerDrag(tt, end, to, 12)
	tt.FingerUp(to)
	settle(tt)
	if len(rs.selectionText()) <= len(long) || rs.scrollState.Y() != 0 {
		t.Fatalf("handle drag: %q y=%v", rs.selectionText(), rs.scrollState.Y())
	}

	// With text selected, a finger elsewhere still scrolls.
	a, b := myui.Point{X: 200, Y: 700}, myui.Point{X: 200, Y: 500}
	tt.FingerDown(a)
	fingerDrag(tt, a, b, 12)
	tt.FingerUp(b)
	settle(tt)
	if rs.scrollState.Y() < 100 {
		t.Fatalf("text does not scroll while selected: %v", rs.scrollState.Y())
	}
	assertCleanTester(t, tt)
}

func TestFingerTakenAwayLeavesSelectionUsable(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	p, _ := charPoint(t, app, 1, 4, true)
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.FingerCancel()
	waitUntil(t, tt, time.Second, "drag layer gone", func() bool { return !rs.sel.capture.Peek() })
	settle(tt)
	if !tt.HasText("复制选中文字") {
		t.Fatal("no menu after the system took the finger")
	}
}

func TestLongPressWithMenuOpenOnlyClosesMenu(t *testing.T) {
	for name, open := range map[string]func(*testing.T) (*App, *myui.Tester){"paged": openDesktopReader, "scroll": openScrollReader} {
		t.Run(name, func(t *testing.T) {
			app, tt := open(t)
			rs := app.reader
			rs.showMenu.Set(true)
			settle(tt)
			longPressAt(tt, myui.Point{X: 206, Y: 410}, true)
			if rs.showMenu.Peek() || rs.sel.active.Peek() || rs.sel.dragging.Peek() {
				t.Fatalf("menu=%v selection=%v dragging=%v", rs.showMenu.Peek(), rs.sel.active.Peek(), rs.sel.dragging.Peek())
			}
			longPressAt(tt, myui.Point{X: 206, Y: 410}, true)
			if !rs.sel.active.Peek() || !tt.HasText("复制选中文字") {
				t.Fatal("the next long press did not select")
			}
		})
	}
}

func TestDialogStaysAboveKeyboard(t *testing.T) {
	app, tt := openScrollReader(t)
	p, _ := charPoint(t, app, 1, 4, true)
	longPressAt(tt, p, true)
	click(t, tt, "为选中文字添加书签")
	settle(tt)
	tt.SetInsets(30, 0, 330, 0)
	settle(tt)
	r, ok := tt.Find("保存")
	if !ok || r.Y+r.H > 820-330 {
		t.Fatalf("save button %+v %v lies under the keyboard", r, ok)
	}
}
