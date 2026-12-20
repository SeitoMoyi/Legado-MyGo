package kit

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

func TestBindPressDesktopMouseAndTouchLongPress(t *testing.T) {
	clicks, longs := 0, 0
	tt := myui.NewTester(func() {
		box := myui.Box().Label("条目").Style(s.Width(200), s.Height(60))
		BindPress(box, func() { clicks++ }, func() { longs++ })
	}, 300, 200)
	defer tt.Close()
	tt.Frame()

	r, ok := tt.Find("条目")
	if !ok {
		t.Fatal("target missing")
	}
	p := r.Center()

	// Short mouse click triggers onClick only.
	tt.PressButton(p, 0, 1)
	tt.Advance(100 * time.Millisecond)
	tt.ReleaseButton(p, 0)
	tt.Frame()
	if clicks != 1 || longs != 0 {
		t.Fatalf("short mouse click: clicks=%d longs=%d, want 1/0", clicks, longs)
	}

	// Mouse hold >= 450ms triggers onLongPress and suppresses trailing onClick.
	tt.PressButton(p, 0, 1)
	tt.Advance(500 * time.Millisecond)
	tt.ReleaseButton(p, 0)
	tt.Frame()
	if clicks != 1 || longs != 1 {
		t.Fatalf("mouse long press: clicks=%d longs=%d, want 1/1", clicks, longs)
	}

	// Mouse hold that moves beyond slop cancels long press.
	tt.PressButton(p, 0, 1)
	tt.MoveTo(myui.Point{X: p.X + 30, Y: p.Y})
	tt.Advance(500 * time.Millisecond)
	tt.ReleaseButton(myui.Point{X: p.X + 30, Y: p.Y}, 0)
	tt.Frame()
	if longs != 1 {
		t.Fatalf("dragged mouse hold should not trigger long press: longs=%d", longs)
	}

	// Touch hold triggers native OnLongPress.
	tt.FingerDown(p)
	tt.Advance(700 * time.Millisecond)
	tt.FingerUp(p)
	tt.Frame()
	if longs != 2 {
		t.Fatalf("touch long press: longs=%d, want 2", longs)
	}
}
