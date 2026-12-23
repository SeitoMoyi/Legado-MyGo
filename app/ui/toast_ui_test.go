package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// Messages of any length stay inside the window, with the same margin on both
// sides, and short ones stay small and in the middle.
func TestToastStaysInsideWindow(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "toast.db"), nil)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	settle(tt)
	const line = 38 // height of a toast of one line
	for _, tc := range []struct {
		name, msg string
		short     bool
	}{
		{"short", "已保存", true},
		{"title", "Removed from bookshelf: " + strings.Repeat("とても長い題名の物語", 6), false},
		{"address", "Get https://example.com/" + strings.Repeat("abcdefgh", 20) + ": EOF", false},
		{"huge", strings.Repeat("长消息", 1000), false},
	} {
		for _, win := range []struct{ w, left, right float32 }{
			{360, 0, 0}, {360, 0, 40}, {800, 48, 0}, {1200, 0, 0},
		} {
			tt.Resize(win.w, 800)
			tt.SetInsets(24, win.right, 24, win.left)
			app.context().CloseToast("")
			app.Toast(tc.msg, true)
			settle(tt)
			r, ok := tt.Find(toastText(tc.msg))
			if !ok {
				t.Fatalf("%s at %v: no toast", tc.name, win)
			}
			a, ok := tt.AccessNamed(toastText(tc.msg))
			if !ok || a.Role != myui.RoleStatus {
				t.Errorf("%s at %v: role %v, want a status", tc.name, win, a.Role)
			}
			left, right := r.X-win.left, win.w-win.right-r.X-r.W
			if d := left - right; d < -1 || d > 1 || left < 16 {
				t.Errorf("%s at %v: margins %v and %v", tc.name, win, left, right)
			}
			// 24 is the gesture bar here, 72 the room for the tab bar.
			if r.Y < 24 || r.Y+r.H > 800-24 || win.w < wideBreakpoint && r.Y+r.H > 800-24-72 {
				t.Errorf("%s at %v: %v is off the window or over the tabs", tc.name, win, r)
			}
			if tc.short && (r.W > 120 || r.H > line) {
				t.Errorf("%s at %v: not compact: %v", tc.name, win, r)
			}
			if !tc.short && r.H <= line {
				t.Errorf("%s at %v: did not wrap: %v", tc.name, win, r)
			}
		}
	}
	assertCleanTester(t, tt)
}

// The placing keeps MyGo's error look and action button, and does not cover
// what is beside a short message.
func TestToastLookActionAndHover(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "toast.db"), nil)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	settle(tt)
	undone := false
	msg := strings.Repeat("とても長い題名の物語", 6)
	app.context().AddToast(myui.Toast{Title: msg, Type: "error", Action: "Undo", OnAction: func() { undone = true }})
	settle(tt)
	r, _ := tt.Find(msg)
	b, ok := tt.Find("Undo")
	if !ok || b.X < r.X || b.X+b.W > r.X+r.W || r.X < 16 || r.X+r.W > 344 {
		t.Errorf("button %v, toast %v", b, r)
	}
	img, danger := tt.Image(), app.context().Theme().Danger
	scale := float32(img.Bounds().Dx()) / 360
	got := img.RGBAAt(int((r.X+6)*scale), int((r.Y+r.H/2)*scale))
	if got.R != danger.R || got.G != danger.G || got.B != danger.B {
		t.Errorf("error toast is %v, want %v", got, danger)
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !undone || tt.HasText(msg) {
		t.Errorf("action ran: %v, toast still shown: %v", undone, tt.HasText(msg))
	}

	// The toasts' time stops while the pointer is over their column, so that a
	// message going away shows that the column is no wider than the message.
	for _, side := range []float32{-1, 1} {
		app.Toast("已保存", true)
		settle(tt)
		r, ok := tt.Find("已保存")
		if !ok {
			t.Fatal("no short message")
		}
		mid := myui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.MoveTo(mid)
		tt.Advance(7 * time.Second)
		if !tt.HasText("已保存") {
			t.Error("the message went away under the pointer")
		}
		tt.MoveTo(myui.Point{X: mid.X + side*(r.W/2+20), Y: mid.Y})
		tt.Advance(7 * time.Second)
		if tt.HasText("已保存") {
			t.Errorf("the pointer beside the message %v still holds it", r)
		}
	}
	assertCleanTester(t, tt)
}
