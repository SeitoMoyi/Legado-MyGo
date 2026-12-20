package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// openScrollReader opens a book of three chapters in continuous scroll as a
// phone does: no focus and no mouse over the text.
func openScrollReader(t *testing.T) (*App, *myui.Tester) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "江南夜雨.txt")
	var b strings.Builder
	for _, title := range []string{"第一章 起", "第二章 承", "第三章 转"} {
		b.WriteString(title + "\n")
		for i := range 60 {
			fmt.Fprintf(&b, "山路蜿蜒而上，雾气从谷底漫起，远处传来钟声，老人提灯而行 %d。\n", i)
		}
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "k.db"), nil)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = true; return p })
	app.ImportLocalFiles([]string{file})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 3*time.Second, "imported", func() bool { return len(app.books.Peek()) == 1 })
	app.openReaderFromShelf(app.books.Peek()[0])
	waitUntil(t, tt, 3*time.Second, "laid out", func() bool { return app.reader.scrollState.MaxY() > 2000 })
	return app, tt
}

func settle(tt *myui.Tester) {
	for range 5 {
		tt.Frame()
	}
}

func TestScrollModeKeysWithoutFocus(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	press := func(mods myui.Modifiers, key myui.Key) float32 {
		y := rs.scrollState.Y()
		tt.Key(mods, key)
		settle(tt)
		return rs.scrollState.Y() - y
	}
	for _, k := range []struct {
		name     string
		mods     myui.Modifiers
		key      myui.Key
		min, max float32
	}{
		{"PageDown", 0, myui.KeyPageDown, 700, 790},
		{"Space", 0, myui.KeySpace, 700, 790},
		{"Down", 0, myui.KeyDown, 40, 40},
		{"Up", 0, myui.KeyUp, -40, -40},
		{"PageUp", 0, myui.KeyPageUp, -790, -700},
		{"Shift+Space", myui.Shift, myui.KeySpace, -790, -700},
	} {
		if d := press(k.mods, k.key); d < k.min || d > k.max {
			t.Errorf("%s scrolled %v, want %v to %v", k.name, d, k.min, k.max)
		}
	}

	// With the mouse over the text MyGo scrolls by itself: never both.
	tt.MoveTo(myui.Point{X: 200, Y: 400})
	if d := press(0, myui.KeyDown); d != 40 {
		t.Errorf("Down under the mouse scrolled %v, want 40", d)
	}

	// A page turner reads on into the next chapter, and back to its end.
	for range 20 {
		if rs.chapterIdx.Peek() != 0 {
			break
		}
		press(0, myui.KeyPageDown)
	}
	waitUntil(t, tt, 3*time.Second, "chapter 2 at its top", func() bool {
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek() && rs.scrollState.Y() == 0
	})
	settle(tt)
	press(0, myui.KeyPageUp)
	waitUntil(t, tt, 3*time.Second, "chapter 1 near its end", func() bool {
		return rs.chapterIdx.Peek() == 0 && !rs.loading.Peek() && rs.scrollState.Y() > rs.scrollState.MaxY()-900
	})
	assertCleanTester(t, tt)
}

func TestScrollModeTabKeepsPlace(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	rs.scrollState.ScrollTo(0, 1500)
	settle(tt)
	y, pos := rs.scrollState.Y(), rs.charPos.Peek()
	if pos <= 0 {
		t.Fatalf("position %d after scrolling", pos)
	}
	for _, mods := range []myui.Modifiers{0, 0, 0, myui.Shift, myui.Shift} {
		tt.Key(mods, myui.KeyTab)
		settle(tt)
	}
	if rs.scrollState.Y() != y || rs.charPos.Peek() != pos {
		t.Fatalf("Tab moved y %v -> %v, position %d -> %d", y, rs.scrollState.Y(), pos, rs.charPos.Peek())
	}
	books, err := app.cfg.Store.Books()
	if err != nil || books[0].DurChapterPos != pos {
		t.Fatalf("saved position %d, want %d (%v)", books[0].DurChapterPos, pos, err)
	}

	// The keyboard still reaches the menu and, in it, the buttons.
	tt.Key(0, myui.KeyEnter)
	settle(tt)
	if !rs.showMenu.Peek() || !tt.HasText("下一章") {
		t.Fatal("Enter did not open the menu")
	}
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	if rs.showMenu.Peek() || app.screen.Peek() != ScreenReader || rs.scrollState.Y() != y {
		t.Fatalf("Escape: menu %v, screen %v, y %v", rs.showMenu.Peek(), app.screen.Peek(), rs.scrollState.Y())
	}
}

// Clicking a button in the text leaves Space to scroll, not press it again.
func TestScrollModeButtonsLeaveSpace(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	rs.scrollState.ScrollTo(0, math.MaxFloat32)
	settle(tt)
	if err := tt.Click("下一章"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "chapter 2", func() bool {
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek() && rs.scrollState.Y() == 0
	})
	settle(tt)
	tt.Key(0, myui.KeySpace)
	settle(tt)
	if rs.chapterIdx.Peek() != 1 || rs.scrollState.Y() <= 0 {
		t.Fatalf("Space after the click: chapter %d, y %v", rs.chapterIdx.Peek()+1, rs.scrollState.Y())
	}
}

// Source names and controls fit cleanly at every width with the compact header.
func TestSourceRowFitsNarrowWindow(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "n.db"), nil)
	if _, _, err := app.ImportSourcesJSON(makeTestSourceJSON("http://127.0.0.1:18765")); err != nil {
		t.Fatal(err)
	}
	if err := app.cfg.Store.SetAllowBadCert("http://127.0.0.1:18765", true); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	app.tab.Set(TabSources)
	tt := myui.NewTester(app.View, 1000, 760)
	t.Cleanup(tt.Close)
	for _, w := range []float32{1000, 760, 720, 700, 560, 480, 411, 360, 1000} {
		tt.Resize(w, 760)
		settle(tt)
		for _, text := range []string{"本地测试书源", "http://127.0.0.1:18765"} {
			r, ok := tt.Find(text)
			if !ok {
				t.Fatalf("width %v: no %q", w, text)
			}
			if r.H > 30 {
				t.Errorf("width %v: %q wraps, %v high", w, text, r)
			}
		}
		overflow, ok := tt.Find("书源更多选项")
		if !ok {
			t.Fatalf("width %v: no header overflow", w)
		}
		search, ok := tt.Find("筛选书源")
		if !ok {
			t.Fatalf("width %v: no search input", w)
		}
		name, _ := tt.Find("本地测试书源")
		url, _ := tt.Find("http://127.0.0.1:18765")
		toggle, ok := tt.Find("启用书源")
		if !ok {
			t.Fatalf("width %v: no enable switch", w)
		}
		more, ok := tt.Find("书源操作:本地测试书源")
		if !ok {
			t.Fatalf("width %v: no source menu", w)
		}
		if overflow.X < 0 || overflow.X+overflow.W > w+0.5 || more.X+more.W > w+0.5 {
			t.Errorf("width %v: header overflow %v or source menu %v outside window", w, overflow, more)
		}
		if url.W < 130 {
			t.Errorf("width %v: address only %v wide", w, url.W)
		}
		if name.Y < search.Y+search.H || url.Y < search.Y+search.H {
			t.Errorf("width %v: source row overlaps search bar", w)
		}
		if name.X+name.W > toggle.X+0.5 || url.X+url.W > toggle.X+0.5 {
			t.Errorf("width %v: text overlaps controls: name=%v url=%v toggle=%v", w, name, url, toggle)
		}
		if toggle.X+toggle.W > more.X+0.5 {
			t.Errorf("width %v: controls overlap: toggle=%v more=%v", w, toggle, more)
		}
	}
	assertCleanTester(t, tt)
}

// Turning back past the first page opens the last page of the chapter before,
// though its text is read in the background.
func TestPagedTurnBackOpensLastPage(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = false; return p })
	rs.nextChapter()
	ready := func(idx int) func() bool {
		return func() bool { return rs.chapterIdx.Peek() == idx && !rs.loading.Peek() }
	}
	waitUntil(t, tt, 3*time.Second, "chapter 2", ready(1))
	settle(tt)
	tt.Key(0, myui.KeyLeft)
	waitUntil(t, tt, 3*time.Second, "chapter 1", ready(0))
	settle(tt)
	if last := len(rs.currentLayout().Pages) - 1; last < 2 || rs.pageIdx.Peek() != last {
		t.Fatalf("opened page %d, want the last, %d", rs.pageIdx.Peek(), last)
	}
}
