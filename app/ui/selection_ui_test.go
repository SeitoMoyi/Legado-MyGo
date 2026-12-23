package ui

import (
	"net/url"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
)

func charPoint(t *testing.T, app *App, lineIdx, offset int, scroll bool) (myui.Point, int) {
	t.Helper()
	prefs := app.prefs.Peek()
	lay := app.reader.currentLayout()
	if lay == nil {
		t.Fatal("no layout")
	}
	var lines []typeset.Line
	if scroll {
		lines = lay.ScrollLines
	} else {
		idx := min(max(app.reader.pageIdx.Peek(), 0), len(lay.Pages)-1)
		lines = lay.Pages[idx].Lines
	}
	var body []typeset.Line
	for _, l := range lines {
		if !l.IsTitle {
			body = append(body, l)
		}
	}
	if lineIdx >= len(body) {
		t.Fatalf("only %d body lines, want %d", len(body), lineIdx)
	}
	l := body[lineIdx]
	ln := l.Layout.Lines[l.LineIndex]
	local := min(max(ln.Start+offset, ln.Start), ln.End-1)
	x0, cy, ch := l.Layout.Caret(local)
	x1, _, _ := l.Layout.Caret(local + 1)
	px := x0 + (x1-x0)/2
	py := (l.Y - ln.Y) + cy + ch/2
	var view myui.Point
	if scroll {
		view = myui.Point{X: prefs.MarginX + px, Y: scrollTextTop(prefs) + py - app.reader.scrollState.Y()}
	} else {
		view = myui.Point{X: prefs.MarginX + px, Y: prefs.MarginY + 26 + py}
	}
	pos := lay.UTF16AtRune(l.ParaRuneStart + l.LeadRunes + local)
	return view, pos
}

func longPressAt(tt *myui.Tester, p myui.Point, touch bool) {
	if touch {
		tt.UsePointer(myui.PointerTouch, 0.5)
	}
	tt.PressButton(p, 0, 1)
	tt.Advance(550 * time.Millisecond)
	tt.ReleaseButton(p, 0)
	tt.UsePointer(myui.PointerMouse, 0)
	settle(tt)
}

// visibleScrollPoint returns a view point on the first body line whose top is
// at least minY below the top of the scroll viewport.
func visibleScrollPoint(t *testing.T, app *App, minY float32) (myui.Point, int) {
	t.Helper()
	prefs := app.prefs.Peek()
	lay := app.reader.currentLayout()
	sy := app.reader.scrollState.Y()
	for _, l := range lay.ScrollLines {
		if l.IsTitle {
			continue
		}
		vy := scrollTextTop(prefs) + l.Y - sy
		if vy < minY {
			continue
		}
		ln := l.Layout.Lines[l.LineIndex]
		local := ln.Start + min(3, max(ln.End-ln.Start-1, 0))
		x0, cy, ch := l.Layout.Caret(local)
		x1, _, _ := l.Layout.Caret(local + 1)
		px := x0 + (x1-x0)/2
		py := (l.Y - ln.Y) + cy + ch/2
		view := myui.Point{X: prefs.MarginX + px, Y: scrollTextTop(prefs) + py - sy}
		return view, lay.UTF16AtRune(l.ParaRuneStart + l.LeadRunes + local)
	}
	t.Fatal("no visible scroll line")
	return myui.Point{}, 0
}

func TestSelectionLongPressShowsWordAndMenuInPagedReader(t *testing.T) {
	for _, touch := range []bool{false, true} {
		name := "mouse"
		if touch {
			name = "touch"
		}
		t.Run(name, func(t *testing.T) {
			app, tt := openDesktopReader(t)
			rs := app.reader
			p, pos := charPoint(t, app, 0, 4, false)
			beforePage := rs.pageIdx.Peek()
			longPressAt(tt, p, touch)
			if !rs.sel.active.Peek() {
				t.Fatalf("long press did not select text; texts=%q", tt.Texts())
			}
			body := rs.chapterBody.Peek()
			start, end := typeset.WordRange(body, pos)
			want := typeset.TextRange(body, start, end)
			if got := rs.selectionText(); got != want {
				t.Fatalf("selected %q, want word %q at %d", got, want, pos)
			}
			if rs.pageIdx.Peek() != beforePage {
				t.Fatalf("long press turned page from %d to %d", beforePage, rs.pageIdx.Peek())
			}
			for _, label := range []string{"复制选中文字", "为选中文字添加书签", "查字典", "更多"} {
				if !tt.HasText(label) {
					t.Errorf("selection menu missing %q; texts=%q", label, tt.Texts())
				}
			}
			// Escape clears the selection first, without leaving the reader.
			tt.Key(0, myui.KeyEscape)
			settle(tt)
			if rs.sel.active.Peek() || app.screen.Peek() != ScreenReader {
				t.Fatalf("escape: selection=%v screen=%v", rs.sel.active.Peek(), app.screen.Peek())
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestMouseDragSelectsWithoutTurningPage(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	from, _ := charPoint(t, app, 0, 4, false)
	to, _ := charPoint(t, app, 2, 6, false)
	tt.PressButton(from, 0, 1)
	tt.MoveTo(to)
	tt.ReleaseButton(to, 0)
	settle(tt)
	if !rs.sel.active.Peek() {
		t.Fatalf("mouse drag did not select; texts=%q", tt.Texts())
	}
	got := rs.selectionText()
	if !strings.Contains(got, "雨落") || !strings.Contains(got, "老船夫") {
		t.Fatalf("drag selection = %q", got)
	}
	if rs.pageIdx.Peek() != 0 {
		t.Fatalf("vertical mouse drag turned page to %d", rs.pageIdx.Peek())
	}
	assertCleanTester(t, tt)
}

func TestSelectionHandlesAdjustRange(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	p, _ := charPoint(t, app, 0, 2, false)
	longPressAt(tt, p, false)
	prefs := app.prefs.Peek()
	if _, _, ok := rs.selectionHandlePoints(prefs, 740); !ok {
		t.Fatal("no handles shown")
	}
	before := rs.selectionText()
	_, endHandle, _ := rs.selectionHandlePoints(prefs, 740)
	target, _ := charPoint(t, app, 1, 8, false)
	// Grab the end handle and drag it down to a later line.
	tt.PressButton(endHandle, 0, 1)
	tt.MoveTo(target)
	tt.ReleaseButton(target, 0)
	settle(tt)
	after := rs.selectionText()
	if len([]rune(after)) <= len([]rune(before)) || !strings.HasPrefix(after, strings.TrimSuffix(before, "")) {
		t.Fatalf("handle drag did not extend selection: before=%q after=%q", before, after)
	}
	if rs.pageIdx.Peek() != 0 {
		t.Fatalf("handle drag turned page to %d", rs.pageIdx.Peek())
	}
	// Drag the start handle earlier on the first line.
	beforeStart := rs.sel.start.Peek()
	startHandle, endHandle, ok := rs.selectionHandlePoints(prefs, 740)
	if !ok || startHandle.X == endHandle.X {
		t.Fatal("handles disappeared after drag")
	}
	earlier, earlierPos := charPoint(t, app, 0, 0, false)
	tt.PressButton(startHandle, 0, 1)
	tt.MoveTo(earlier)
	tt.ReleaseButton(earlier, 0)
	settle(tt)
	if rs.sel.start.Peek() > beforeStart || rs.sel.start.Peek() > earlierPos {
		t.Fatalf("start handle did not move earlier: start=%d before=%d target=%d", rs.sel.start.Peek(), beforeStart, earlierPos)
	}
	assertCleanTester(t, tt)
}

func TestSelectionMenuActions(t *testing.T) {
	t.Run("copy", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		var copied string
		app.cfg.Clipboard = func(text string) { copied = text }
		p, _ := charPoint(t, app, 0, 4, false)
		longPressAt(tt, p, false)
		want := app.reader.selectionText()
		click(t, tt, "复制选中文字")
		settle(tt)
		if copied != want || copied == "" {
			t.Fatalf("copied %q, want %q", copied, want)
		}
		if app.reader.sel.active.Peek() {
			t.Fatal("selection remained after copy")
		}
	})

	t.Run("ctrl-c", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		var copied string
		app.cfg.Clipboard = func(text string) { copied = text }
		p, _ := charPoint(t, app, 0, 4, false)
		longPressAt(tt, p, false)
		want := app.reader.selectionText()
		tt.Key(myui.Cmd, myui.KeyC)
		settle(tt)
		if copied != want || copied == "" {
			t.Fatalf("ctrl+c copied %q, want %q", copied, want)
		}
		if !app.reader.sel.active.Peek() {
			t.Fatal("ctrl+c should keep the selection")
		}
	})

	t.Run("replace", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		p, _ := charPoint(t, app, 0, 4, false)
		longPressAt(tt, p, false)
		want := app.reader.selectionText()
		clickMenu(t, tt, "更多", "替换")
		settle(tt)
		if !app.replace.formOpen.Peek() || app.replace.form == nil {
			t.Fatal("replace editor did not open")
		}
		f := app.replace.form
		if f.pattern.Peek() != want || f.regex.Peek() || !f.content.Peek() {
			t.Fatalf("replace form pattern=%q regex=%v content=%v, want literal %q", f.pattern.Peek(), f.regex.Peek(), f.content.Peek(), want)
		}
		book := app.reader.book.Peek()
		if book == nil || f.scope.Peek() != book.Name {
			t.Fatalf("replace form scope=%q, want %q", f.scope.Peek(), book.Name)
		}
	})

	t.Run("search", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		p, _ := charPoint(t, app, 0, 4, false)
		longPressAt(tt, p, false)
		want := app.reader.selectionText()
		clickMenu(t, tt, "更多", "搜索")
		settle(tt)
		if app.screen.Peek() != ScreenMain || app.tab.Peek() != TabSearch || app.searchQuery.Peek() != want {
			t.Fatalf("search state: screen=%v tab=%v query=%q want %q", app.screen.Peek(), app.tab.Peek(), app.searchQuery.Peek(), want)
		}
	})

	t.Run("browser", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		var opened string
		app.cfg.OpenURL = func(u string) error { opened = u; return nil }
		p, _ := charPoint(t, app, 0, 4, false)
		longPressAt(tt, p, false)
		want := app.reader.selectionText()
		clickMenu(t, tt, "更多", "浏览器搜索")
		settle(tt)
		if !strings.Contains(opened, url.QueryEscape(want)) {
			t.Fatalf("browser URL = %q, want query %q", opened, want)
		}
	})
}

func TestTapOutsideClearsSelectionAndSwipesStillWork(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	p, _ := charPoint(t, app, 0, 4, false)
	longPressAt(tt, p, false)
	if !rs.sel.active.Peek() {
		t.Fatal("no selection")
	}
	// A tap far from the word clears it and does not trigger the tap zone.
	tt.ClickAt(myui.Point{X: 100, Y: 700})
	settle(tt)
	if rs.sel.active.Peek() {
		t.Fatal("tap outside did not clear selection")
	}
	if rs.pageIdx.Peek() != 0 {
		t.Fatalf("clearing selection also turned page to %d", rs.pageIdx.Peek())
	}
	// Plain tap and swipe still turn pages.
	tt.ClickAt(tapPointForZone(8, 1040, 740))
	settle(tt)
	if rs.pageIdx.Peek() != 1 {
		t.Fatalf("tap zone page = %d, want 1", rs.pageIdx.Peek())
	}
	tt.Drag(myui.Point{X: 900, Y: 370}, myui.Point{X: 500, Y: 370})
	settle(tt)
	if rs.pageIdx.Peek() != 2 {
		t.Fatalf("horizontal swipe page = %d, want 2", rs.pageIdx.Peek())
	}
	assertCleanTester(t, tt)
}

func TestSelectionInScrollModeAndScrollingStillWorks(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	p, _ := charPoint(t, app, 1, 4, true)
	longPressAt(tt, p, false)
	if !rs.sel.active.Peek() {
		t.Fatalf("scroll long press did not select; texts=%q", tt.Texts())
	}
	before := rs.selectionText()
	to, _ := charPoint(t, app, 2, 10, true)
	tt.PressButton(p, 0, 1)
	tt.MoveTo(to)
	tt.ReleaseButton(to, 0)
	settle(tt)
	after := rs.selectionText()
	if len([]rune(after)) <= len([]rune(before)) {
		t.Fatalf("scroll drag did not extend selection: before=%q after=%q", before, after)
	}
	if !tt.HasText("复制选中文字") {
		t.Fatal("selection menu missing in scroll mode")
	}
	// Clear with Escape, then wheel scrolling still works.
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	if rs.sel.active.Peek() {
		t.Fatal("escape did not clear scroll selection")
	}
	tt.SendScroll(myui.Point{X: 206, Y: 410}, myui.ScrollEvent{DY: 500, Precise: true})
	settle(tt)
	if rs.scrollState.Y() <= 0 {
		t.Fatal("scrolling stopped working after selection")
	}
	// A long press after scrolling still selects the word under the pointer,
	// which proves the scroll offset is applied to hit testing.
	tt.SendScroll(myui.Point{X: 206, Y: 410}, myui.ScrollEvent{DY: 500, Precise: true})
	settle(tt)
	p, pos := visibleScrollPoint(t, app, 150)
	longPressAt(tt, p, false)
	if !rs.sel.active.Peek() {
		t.Fatal("long press after scrolling did not select")
	}
	body := rs.chapterBody.Peek()
	start, end := typeset.WordRange(body, pos)
	if got, want := rs.selectionText(), typeset.TextRange(body, start, end); got != want {
		t.Fatalf("scrolled selection = %q, want %q at %d", got, want, pos)
	}
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	assertCleanTester(t, tt)
}

func TestSelectionMenuStaysInPhoneWindow(t *testing.T) {
	app, tt := openDesktopReader(t)
	app.cfg.Clipboard = func(string) {}
	tt.Resize(360, 740)
	settle(tt)
	waitUntil(t, tt, 2*time.Second, "phone layout", func() bool {
		lay := app.reader.currentLayout()
		return lay != nil && len(lay.Pages) > 0
	})
	lay := app.reader.currentLayout()
	bodyLines := 0
	for _, l := range lay.Pages[app.reader.pageIdx.Peek()].Lines {
		if !l.IsTitle {
			bodyLines++
		}
	}
	p, _ := charPoint(t, app, bodyLines-1, 2, false)
	longPressAt(tt, p, false)
	if !app.reader.sel.active.Peek() {
		t.Fatal("no selection near the bottom of the phone page")
	}
	for _, label := range []string{"复制选中文字", "更多"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 361 || r.Y+r.H > 741 {
			t.Fatalf("menu item %q outside phone window: %+v %v", label, r, ok)
		}
	}
	click(t, tt, "复制选中文字")
	settle(tt)
	assertCleanTester(t, tt)
}

// Pressing either side of a character selects that character.
func TestLongPressSelectsTheCharacterUnderTheFinger(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	body := rs.chapterBody.Peek()
	middle, pos := charPoint(t, app, 0, 4, false)
	want := typeset.TextRange(body, pos, pos+1)
	size := app.prefs.Peek().FontSize
	for _, dx := range []float32{-0.35 * size, 0, 0.35 * size} {
		longPressAt(tt, myui.Point{X: middle.X + dx, Y: middle.Y}, true)
		if got := rs.selectionText(); got != want {
			t.Errorf("pressed %.0f from the middle of %q: selected %q", dx, want, got)
		}
		tt.Key(0, myui.KeyEscape)
		settle(tt)
	}
	assertCleanTester(t, tt)
}

// The menu is one row of flat buttons inside the window, near the selection, in
// both languages and wherever the selection is. The rest opens from "⋯".
func TestSelectionMenuIsOneFlatRow(t *testing.T) {
	for _, lang := range []struct{ code, copy, more, last, bar string }{
		{"zh-Hans", "复制选中文字", "更多", "浏览器搜索", "选区操作"},
		{"en", "Copy selected text", "More", "Browser search", "Selection actions"},
	} {
		for _, width := range []float32{360, 320, 250} {
			app, tt := openDesktopReader(t)
			tt.SetLocale(lang.code)
			tt.Resize(width, 740)
			settle(tt)
			line := app.reader.currentLayout().Pages[0].Lines
			body := 0
			for _, l := range line {
				if !l.IsTitle {
					body++
				}
			}
			for _, at := range [][2]int{{0, 3}, {1, 0}, {1, 12}, {body - 1, 2}} {
				p, _ := charPoint(t, app, at[0], at[1], false)
				longPressAt(tt, p, true)
				bar, ok := tt.Find(lang.bar)
				if !ok || !app.reader.sel.active.Peek() {
					t.Fatalf("%s %v %v: no menu", lang.code, width, at)
				}
				if bar.X < 8 || bar.X+bar.W > width-8 || bar.Y < 0 || bar.Y+bar.H > 740 || bar.H != selMenuHeight {
					t.Errorf("%s %v %v: menu at %+v", lang.code, width, at, bar)
				}
				if p.X < bar.X-24 || p.X > bar.X+bar.W+24 {
					t.Errorf("%s %v %v: menu at %+v is away from the word at %v", lang.code, width, at, bar, p.X)
				}
				first, _ := tt.Find(lang.copy)
				more, ok := tt.Find(lang.more)
				if !ok || first.Y != more.Y || first.X < bar.X || more.X+more.W > bar.X+bar.W {
					t.Errorf("%s %v %v: %+v and %+v are not one row in %+v", lang.code, width, at, first, more, bar)
				}
				if tt.HasText(lang.last) {
					t.Errorf("%s: %q shows before the menu opens", lang.code, lang.last)
				}
				click(t, tt, lang.more)
				settle(tt)
				last, ok := tt.Find(lang.last)
				if !ok || last.X < 0 || last.X+last.W > width || last.Y < 0 || last.Y+last.H > 740 {
					t.Errorf("%s %v %v: %q at %+v %v", lang.code, width, at, lang.last, last, ok)
				}
				tt.Key(0, myui.KeyEscape)
				settle(tt)
				if tt.HasText(lang.last) || !app.reader.sel.active.Peek() {
					t.Errorf("%s: Escape should close the menu and keep the selection", lang.code)
				}
				tt.Key(0, myui.KeyEscape)
				settle(tt)
			}
			assertCleanTester(t, tt)
		}
	}
}

// Near the top of the screen the menu goes below the selection, clear of the
// two handles.
func TestSelectionMenuBelowKeepsClearOfHandles(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = true; return p })
	settle(tt)
	rs.scrollState.ScrollTo(0, 200)
	settle(tt)
	p, _ := visibleScrollPoint(t, app, 10)
	longPressAt(tt, p, false)
	_, end, ok := rs.selectionHandlePoints(app.prefs.Peek(), 740)
	bar, shown := tt.Find("选区操作")
	if !ok || !shown {
		t.Fatalf("no selection menu; texts=%q", tt.Texts())
	}
	surface := float32(rs.sel.originY)
	if bar.Y < surface+end.Y+12 {
		t.Errorf("menu at %+v covers the handle at %v", bar, surface+end.Y)
	}
	assertCleanTester(t, tt)
}
