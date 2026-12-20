package ui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// openDesktopReader opens a long local book in paged mode at desktop size.
func openDesktopReader(t *testing.T) (*App, *myui.Tester) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "长卷.txt")
	var sb strings.Builder
	sb.WriteString("第一章 长卷\n")
	for i := range 400 {
		fmt.Fprintf(&sb, "第%d段，雨落在青石板上，檐下灯笼轻轻摇曳，老船夫三更准时开船。\n", i)
	}
	if err := os.WriteFile(file, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "d.db"), func(string, []string) ([]string, error) {
		return []string{file}, nil
	})
	tt := myui.NewTester(app.View, 1040, 740)
	t.Cleanup(tt.Close)
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "book imported", func() bool { return tt.HasText("长卷") })
	if err := tt.Click("打开书籍:长卷"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "reader laid out", func() bool {
		lay := app.reader.currentLayout()
		return lay != nil && len(lay.Pages) >= 10
	})
	return app, tt
}

func TestPagedReaderWheelAndTouchpad(t *testing.T) {
	app, tt := openDesktopReader(t)
	at := myui.Point{X: 520, Y: 370}
	page := func() int { return app.reader.pageIdx.Peek() }
	expect := func(what string, want int) {
		t.Helper()
		if got := page(); got != want {
			t.Fatalf("%s: page index = %d, want %d", what, got, want)
		}
	}
	swipe := func(dy float32, moves int) {
		tt.SendScroll(at, myui.ScrollEvent{DY: dy, Precise: true, Phase: myui.ScrollBegan})
		for range moves {
			tt.SendScroll(at, myui.ScrollEvent{DY: dy, Precise: true, Phase: myui.ScrollMoved})
		}
		tt.SendScroll(at, myui.ScrollEvent{Precise: true, Phase: myui.ScrollEnded})
	}

	tt.SendScroll(at, myui.ScrollEvent{DY: 50})
	expect("one wheel notch", 1)
	tt.SendScroll(at, myui.ScrollEvent{DY: 50})
	expect("second wheel notch", 2)
	tt.SendScroll(at, myui.ScrollEvent{DY: -50})
	expect("wheel notch back", 1)

	swipe(12, 30)
	expect("one long touchpad swipe turns one page", 2)
	for range 10 {
		tt.SendScroll(at, myui.ScrollEvent{DY: 15, Precise: true, Momentum: true})
	}
	expect("momentum turns nothing", 2)
	swipe(-12, 30)
	expect("swipe back", 1)
	swipe(1, 5)
	expect("resting fingers turn nothing", 1)

	// A high-resolution wheel sends a notch as fractions without a phase.
	for range 4 {
		tt.SendScroll(at, myui.ScrollEvent{DY: 12.5, Precise: true})
	}
	expect("four quarter notches", 2)
}

// TestSelectedButtonsKeepAccentOnHover guards the label contrast: the stock
// button hover replaced the accent with light grey under white text.
func TestSelectedButtonsKeepAccentOnHover(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "h.db"), nil)
	tt := myui.NewTester(app.View, 1040, 740)
	t.Cleanup(tt.Close)
	if err := tt.Click("导航:设置"); err != nil {
		t.Fatal(err)
	}
	luma := func(c color.RGBA) float64 {
		return (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)) / 255
	}
	show := func(label string) {
		t.Helper()
		for range 40 {
			tt.Frame()
			if r, ok := tt.Find(label); ok && r.Y >= 56 && r.Y+r.H <= 720 {
				return
			}
			tt.Scroll(myui.Point{X: 620, Y: 420}, 0, 120)
			tt.Frame()
		}
		t.Fatalf("%s never scrolled into view", label)
	}
	imgScale := func() float32 {
		img := tt.Image()
		return float32(img.Bounds().Dx()) / 1040
	}
	bg := func(label string) color.RGBA {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s not found", label)
		}
		img := tt.Image()
		scale := imgScale()
		return img.RGBAAt(int((r.X+6)*scale), int((r.Y+r.H/2)*scale))
	}
	hoverContrast := func(label string) color.RGBA {
		t.Helper()
		if err := tt.Hover(label); err != nil {
			t.Fatal(err)
		}
		time.Sleep(250 * time.Millisecond) // let a color transition finish
		tt.Frame()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s not found", label)
		}
		img := tt.Image()
		scale := imgScale()
		minL, maxL := 1.0, 0.0
		for y := int((r.Y + 3) * scale); y <= int((r.Y+r.H-3)*scale); y++ {
			for x := int((r.X + 3) * scale); x <= int((r.X+r.W-3)*scale); x++ {
				l := luma(img.RGBAAt(x, y))
				if l < minL {
					minL = l
				}
				if l > maxL {
					maxL = l
				}
			}
		}
		if maxL-minL < 0.55 {
			t.Errorf("%s hovered: contrast range %.2f is too low", label, maxL-minL)
		}
		return bg(label)
	}
	// The active sidebar pill keeps a readable accent label on hover.
	hoverContrast("导航:设置")

	if err := tt.Click("打开默认阅读排版"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"左右翻页", "配色:夜间"} {
		show(label)
		// A segment's active pill is light with dark text.
		if c := hoverContrast(label); label != "左右翻页" && luma(c) > 0.6 {
			t.Errorf("%s hovered: background %v is too light for its light label", label, c)
		}
	}
}
