package kit

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

func menuGuardTestView(adjacentClicks, chosen, bottomClicks *int) func() {
	return func() {
		myui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			myui.Row().Style(s.Padding(16), s.Gap(16), s.Align(s.Center)).Children(func() {
				IconMenuButton(MoreHorizontal(), "菜单", Ghost, func(m *myui.Menu) {
					m.Item("第一项").OnClick(func() { *chosen++ })
					m.Item("第二项")
				})
				Button("相邻按钮", Outline, MD, func() { *adjacentClicks++ })
			})
			Button("底部按钮", Outline, MD, func() { *bottomClicks++ }).Style(
				s.Position(s.Absolute), s.Left(16), s.Top(300),
			)
		})
	}
}

func TestMenuOutsideClickDoesNotActivateControlAndNextClickDoes(t *testing.T) {
	adjacentClicks, chosen, bottomClicks := 0, 0, 0
	tt := myui.NewTester(menuGuardTestView(&adjacentClicks, &chosen, &bottomClicks), 480, 400)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("第一项") {
		t.Fatalf("menu did not open: %q", tt.Texts())
	}
	adjacent, ok := tt.Find("相邻按钮")
	if !ok {
		t.Fatalf("adjacent button not found: %q", tt.Texts())
	}
	tt.ClickAt(adjacent.Center())
	if adjacentClicks != 0 {
		t.Fatalf("outside click activated the adjacent button %d time(s)", adjacentClicks)
	}
	if tt.HasText("第一项") {
		t.Fatalf("outside click did not close the menu: %q", tt.Texts())
	}
	if chosen != 0 {
		t.Fatalf("outside click activated a menu item %d time(s)", chosen)
	}

	tt.ClickAt(adjacent.Center())
	if adjacentClicks != 1 {
		t.Fatalf("second click on adjacent button fired %d time(s), want 1", adjacentClicks)
	}

	// A touch tap outside closes the menu without activating the control.
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("第一项") {
		t.Fatalf("menu did not reopen: %q", tt.Texts())
	}
	bottom, ok := tt.Find("底部按钮")
	if !ok {
		t.Fatalf("bottom button not found: %q", tt.Texts())
	}
	tt.FingerDown(bottom.Center())
	tt.FingerUp(bottom.Center())
	tt.Frame()
	if bottomClicks != 0 {
		t.Fatalf("outside tap activated the bottom button %d time(s)", bottomClicks)
	}
	if tt.HasText("第一项") {
		t.Fatalf("outside tap did not close the menu: %q", tt.Texts())
	}
	tt.ClickAt(bottom.Center())
	if bottomClicks != 1 {
		t.Fatalf("next click on bottom button fired %d time(s), want 1", bottomClicks)
	}

	// Tester.Click finds the control under the open menu, and the click
	// only closes the menu.
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("相邻按钮"); err != nil {
		t.Fatalf("outside click by label: %v (%q)", err, tt.Texts())
	}
	if adjacentClicks != 1 {
		t.Fatalf("outside Click activated adjacent button, clicks = %d", adjacentClicks)
	}
	if tt.HasText("第一项") {
		t.Fatalf("outside Click did not close the menu: %q", tt.Texts())
	}
	if err := tt.Click("相邻按钮"); err != nil {
		t.Fatal(err)
	}
	if adjacentClicks != 2 {
		t.Fatalf("Click after close fired adjacent button %d time(s), want 2", adjacentClicks)
	}

	// A held mouse press and release outside behaves the same.
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	tt.PressButton(bottom.Center(), 0, 1)
	tt.ReleaseButton(bottom.Center(), 0)
	if bottomClicks != 1 {
		t.Fatalf("held outside press activated bottom button, clicks = %d", bottomClicks)
	}
	if tt.HasText("第一项") {
		t.Fatalf("held outside press did not close the menu: %q", tt.Texts())
	}
	tt.ClickAt(bottom.Center())
	if bottomClicks != 2 {
		t.Fatalf("click after held press fired bottom button %d time(s), want 2", bottomClicks)
	}
}

func TestMenuInteractionsStillWork(t *testing.T) {
	adjacentClicks, chosen, bottomClicks := 0, 0, 0
	tt := myui.NewTester(menuGuardTestView(&adjacentClicks, &chosen, &bottomClicks), 480, 400)
	defer tt.Close()
	tt.Frame()

	// Clicking an item runs it and closes the menu.
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("第一项"); err != nil {
		t.Fatalf("menu item click: %v (%q)", err, tt.Texts())
	}
	if chosen != 1 || tt.HasText("第一项") {
		t.Fatalf("menu item click: chosen=%d open=%v", chosen, tt.HasText("第一项"))
	}

	// Clicking the trigger again closes it.
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("第一项") {
		t.Fatalf("menu did not open again: %q", tt.Texts())
	}
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("第一项") {
		t.Fatalf("second trigger click did not close menu: %q", tt.Texts())
	}
	if adjacentClicks != 0 || bottomClicks != 0 {
		t.Fatalf("trigger click activated another control: adjacent=%d bottom=%d", adjacentClicks, bottomClicks)
	}

	// Escape closes it.
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("第一项") {
		t.Fatalf("menu did not open before Escape: %q", tt.Texts())
	}
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	if tt.HasText("第一项") {
		t.Fatalf("Escape did not close the menu: %q", tt.Texts())
	}
	if err := tt.Click("相邻按钮"); err != nil {
		t.Fatal(err)
	}
	if adjacentClicks != 1 {
		t.Fatalf("click after Escape did not fire adjacent button, clicks = %d", adjacentClicks)
	}
	// Once no menu is open, the clickable guard must be removed so it does not
	// cover embedded native views (such as Android WebView login pages).
	tt.Advance(time.Millisecond)
	tt.Frame()
	if activeMenuGuard != nil && activeMenuGuard.el.Valid() {
		t.Fatalf("clickable menu guard remained mounted after close")
	}

	// Keyboard opens and chooses an item.
	if err := tt.Focus("菜单"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if !tt.HasText("第一项") {
		t.Fatalf("Enter did not open the menu: %q", tt.Texts())
	}
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if chosen != 2 || tt.HasText("第一项") {
		t.Fatalf("keyboard choose: chosen=%d open=%v", chosen, tt.HasText("第一项"))
	}
}
