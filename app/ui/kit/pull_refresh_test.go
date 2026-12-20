package kit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

func TestPullToRefreshDesktopMouseDrag(t *testing.T) {
	refreshing := myui.NewSignal(false)
	scroll := myui.NewScrollState()
	fired := 0

	tt := myui.NewTester(func() {
		sv := myui.ScrollView().TrackScroll(scroll).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			myui.Box().Style(s.Width(s.Fill), s.Height(800))
		})
		PullToRefresh(sv, scroll, refreshing, func() {
			fired++
		})
	}, 400, 400)
	defer tt.Close()
	tt.Frame()

	// Short mouse drag does not trigger refresh.
	tt.PressButton(myui.Point{X: 120, Y: 40}, 0, 1)
	tt.MoveTo(myui.Point{X: 120, Y: 70})
	tt.ReleaseButton(myui.Point{X: 120, Y: 70}, 0)
	if fired != 0 || refreshing.Peek() {
		t.Fatalf("short mouse drag fired=%d refreshing=%v", fired, refreshing.Peek())
	}

	// Long downward mouse drag from top triggers refresh.
	tt.PressButton(myui.Point{X: 120, Y: 40}, 0, 1)
	tt.MoveTo(myui.Point{X: 120, Y: 140})
	tt.ReleaseButton(myui.Point{X: 120, Y: 140}, 0)
	if fired != 1 || !refreshing.Peek() {
		t.Fatalf("long mouse drag fired=%d refreshing=%v, want 1/true", fired, refreshing.Peek())
	}

	// Dragging again while already refreshing does not double-trigger.
	tt.PressButton(myui.Point{X: 120, Y: 40}, 0, 1)
	tt.MoveTo(myui.Point{X: 120, Y: 140})
	tt.ReleaseButton(myui.Point{X: 120, Y: 140}, 0)
	if fired != 1 {
		t.Fatalf("drag while refreshing fired=%d, want 1", fired)
	}
}
