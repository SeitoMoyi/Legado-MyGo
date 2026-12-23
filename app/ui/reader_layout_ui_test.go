package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/locales"
)

func openLayoutReader(t *testing.T, prefsFn func(*ReaderPrefs), w, h float32, pick func(string, []string) ([]string, error)) (*App, *myui.Tester) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "双页自动测试.txt")
	var b strings.Builder
	for _, title := range []string{"第一章 起", "第二章 承", "第三章 转"} {
		b.WriteString(title + "\n")
		for i := range 90 {
			fmt.Fprintf(&b, "山路蜿蜒而上，雾气从谷底漫起，远处传来钟声，老人提灯而行，第 %d 句。\n", i)
		}
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "k.db"), pick)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ScrollMode = false
		p.ThemeID = "paper"
		p.LightTheme = "paper"
		p.ThemeMode = ThemeModeLight
		if prefsFn != nil {
			prefsFn(&p)
		}
		return p
	})
	app.ImportLocalFiles([]string{file})
	tt := myui.NewTester(app.View, w, h)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 5*time.Second, "imported book", func() bool { return len(app.books.Peek()) == 1 })
	app.openReaderFromShelf(app.books.Peek()[0])
	waitUntil(t, tt, 5*time.Second, "reader laid out", func() bool {
		lay := app.reader.currentLayout()
		return app.reader.open && !app.reader.loading.Peek() && app.reader.errMsg.Peek() == "" && lay != nil && len(lay.Pages) >= 4
	})
	return app, tt
}

func clickInSettings(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	var lastErr error
	for range 15 {
		if lastErr = tt.Click(label); lastErr == nil {
			tt.Frame()
			return
		}
		dy := float32(120)
		sx, sy := float32(180), float32(420)
		if pr, ok := tt.Find(locales.ReaderSettingsPanelLabel()); ok {
			sx = pr.Center().X
			sy = pr.Y + pr.H*0.7
			if r, ok := tt.Find(label); ok && r.Center().Y < pr.Y+70 {
				dy = -120
				sy = pr.Y + pr.H*0.4
			}
		}
		tt.Scroll(myui.Point{X: sx, Y: sy}, 0, dy)
		tt.Advance(200 * time.Millisecond)
		settle(tt)
	}
	t.Fatalf("click settings item %q: %v; texts=%q", label, lastErr, tt.Texts())
}

func TestAutoReadPagedPanelSweepPauseAndStop(t *testing.T) {
	app, tt := openLayoutReader(t, func(p *ReaderPrefs) { p.AutoReadSpeed = 10 }, 420, 820, nil)
	rs := app.reader

	openReaderMenuAt(t, app, tt, myui.Point{X: 210, Y: 400})
	click(t, tt, locales.RlAutoRead())
	settle(tt)
	if !rs.auto.running.Peek() || rs.showMenu.Peek() {
		t.Fatalf("auto-read not running after menu click: running=%v menu=%v", rs.auto.running.Peek(), rs.showMenu.Peek())
	}
	if !tt.HasText("10 秒/页") {
		t.Fatalf("auto panel speed text missing: %q", tt.Texts())
	}

	// Slower and faster change speed in whole seconds and persist to DB.
	click(t, tt, locales.RlAutoSlower())
	if got := loadPrefs(app.cfg.Store).AutoReadSpeed; got != 11 {
		t.Fatalf("after slower speed = %d, want 11 in DB", got)
	}
	click(t, tt, locales.RlAutoFaster())
	if got := loadPrefs(app.cfg.Store).AutoReadSpeed; got != 10 {
		t.Fatalf("after faster speed = %d, want 10 in DB", got)
	}
	// Set 1s per page through faster clicks for deterministic sweep timing.
	for range 9 {
		click(t, tt, locales.RlAutoFaster())
	}
	if got := loadPrefs(app.cfg.Store).AutoReadSpeed; got != 1 {
		t.Fatalf("speed = %d, want 1", got)
	}

	// Partial sweep advances progress before turning.
	pg0 := rs.pageIdx.Peek()
	tt.Advance(300 * time.Millisecond)
	if prog := rs.auto.progress.Peek(); prog < 0.15 || prog > 0.6 {
		t.Fatalf("progress after 300ms at 1s/page = %.3f, want ~0.3", prog)
	}
	if rs.pageIdx.Peek() != pg0 {
		t.Fatalf("page turned during partial sweep: %d -> %d", pg0, rs.pageIdx.Peek())
	}

	// The controls cover the last lines, so they go away by themselves, and a
	// tap on the menu area brings them back.
	showAutoPanel(t, app, tt, myui.Point{X: 210, Y: 400})

	// Panel contents button pauses auto-read and opens TOC; closing resumes.
	click(t, tt, locales.RlAutoPanelToc())
	settle(tt)
	if !rs.showTOC.Peek() {
		t.Fatal("panel contents button did not open TOC")
	}
	pgBefore, progBefore := rs.pageIdx.Peek(), rs.auto.progress.Peek()
	tt.Advance(3 * time.Second)
	if rs.pageIdx.Peek() != pgBefore || rs.auto.progress.Peek() != progBefore {
		t.Fatalf("auto-read advanced while TOC open: page %d->%d prog %.3f->%.3f", pgBefore, rs.pageIdx.Peek(), progBefore, rs.auto.progress.Peek())
	}
	if !rs.auto.running.Peek() {
		t.Fatal("auto-read stopped instead of pausing while TOC open")
	}
	// Close TOC with Back: panel returns and sweep resumes.
	tt.Key(0, myui.KeyBack)
	settle(tt)
	if rs.showTOC.Peek() {
		t.Fatal("Back did not close TOC")
	}
	tt.Advance(1200 * time.Millisecond)
	if rs.pageIdx.Peek() == pg0 {
		t.Fatalf("auto-read did not turn page after resuming (page still %d, prog %.3f)", rs.pageIdx.Peek(), rs.auto.progress.Peek())
	}

	// Continues across chapter ends without stopping.
	turnedPast := false
	for range 30 {
		tt.Advance(time.Second)
		settle(tt)
		if rs.chapterIdx.Peek() >= 1 {
			turnedPast = true
			break
		}
	}
	if !turnedPast || !rs.auto.running.Peek() {
		t.Fatalf("did not continue to next chapter: ch=%d running=%v", rs.chapterIdx.Peek(), rs.auto.running.Peek())
	}

	// Selection active pauses auto-read.
	rs.goToUTF16(40)
	rs.sel.start.Set(40)
	rs.sel.end.Set(50)
	rs.sel.active.Set(true)
	settle(tt)
	pgSel := rs.pageIdx.Peek()
	progSel := rs.auto.progress.Peek()
	tt.Advance(2 * time.Second)
	if rs.pageIdx.Peek() != pgSel || rs.auto.progress.Peek() != progSel {
		t.Fatal("auto-read advanced while selection active")
	}
	rs.clearSelection()
	settle(tt)

	// Stop button on panel stops auto-read.
	showAutoPanel(t, app, tt, myui.Point{X: 210, Y: 400})
	click(t, tt, locales.RlAutoStop())
	settle(tt)
	if rs.auto.running.Peek() {
		t.Fatal("Stop button did not stop auto-read")
	}

	// Restart from bottom bar and verify app background stops it.
	openReaderMenuAt(t, app, tt, myui.Point{X: 210, Y: 400})
	click(t, tt, locales.RlAutoRead())
	settle(tt)
	if !rs.auto.running.Peek() {
		t.Fatal("auto-read did not restart")
	}
	app.SetAppActive(false)
	settle(tt)
	if rs.auto.running.Peek() {
		t.Fatal("auto-read kept running in background")
	}

	// End of book stops auto-read on the last chapter.
	last := len(rs.chapters.Peek()) - 1
	rs.loadChapter(last, 0, false)
	waitUntil(t, tt, 5*time.Second, "last chapter loaded", func() bool {
		return rs.chapterIdx.Peek() == last && !rs.loading.Peek() && rs.currentLayout() != nil && typeset.UTF16Len(rs.chapterBody.Peek()) > 100
	})
	rs.goToUTF16(typeset.UTF16Len(rs.chapterBody.Peek()) - 5)
	settle(tt)
	rs.startAutoRead()
	settle(tt)
	for range 10 {
		if !rs.auto.running.Peek() {
			break
		}
		tt.Advance(2 * time.Second)
		settle(tt)
	}
	if rs.auto.running.Peek() {
		t.Fatal("auto-read did not stop at end of book")
	}
	if rs.chapterIdx.Peek() != last {
		t.Fatalf("chapter changed past last chapter: %d", rs.chapterIdx.Peek())
	}
	assertCleanTester(t, tt)
}

// showAutoPanel taps the menu area until the auto-read controls show.
func showAutoPanel(t *testing.T, app *App, tt *myui.Tester, at myui.Point) {
	t.Helper()
	rs := app.reader
	if !rs.auto.panel.Peek() {
		tt.ClickAt(at)
		tt.Frame()
	}
	if !rs.auto.panel.Peek() || !rs.auto.running.Peek() || rs.showMenu.Peek() {
		t.Fatalf("a tap on the menu area shows the controls: panel=%v running=%v menu=%v",
			rs.auto.panel.Peek(), rs.auto.running.Peek(), rs.showMenu.Peek())
	}
}

func TestAutoReadScrollSmoothAndSuspend(t *testing.T) {
	app, tt := openLayoutReader(t, func(p *ReaderPrefs) {
		p.ScrollMode = true
		p.AutoReadSpeed = 2
	}, 412, 820, nil)
	rs := app.reader
	y0 := rs.scrollState.Y()
	rs.startAutoRead()
	settle(tt)
	if !rs.auto.running.Peek() {
		t.Fatal("scroll auto-read did not start")
	}
	tt.Advance(500 * time.Millisecond)
	if dy := rs.scrollState.Y() - y0; dy < 40 || dy > 400 {
		t.Fatalf("scroll delta after 500ms at 2s/page = %.1f, want ~viewH/4 (~180-210)", dy)
	}

	// Menu button in auto panel pauses, then menu hides on resume.
	// Let the import toast expire so it does not cover the panel's second row.
	tt.Advance(5 * time.Second)
	settle(tt)
	if rs.auto.panel.Peek() || tt.HasText(locales.RlAutoStop()) {
		t.Fatal("the auto-read controls did not go away by themselves")
	}
	showAutoPanel(t, app, tt, myui.Point{X: 206, Y: 410})
	click(t, tt, locales.RlAutoPanelMenu())
	settle(tt)
	if !rs.showMenu.Peek() {
		t.Fatal("panel menu button did not open reader menu")
	}
	yPause := rs.scrollState.Y()
	tt.Advance(time.Second)
	if rs.scrollState.Y() != yPause {
		t.Fatal("scroll auto-read moved while menu open")
	}
	tt.Key(0, myui.KeyBack)
	settle(tt)
	if !rs.auto.running.Peek() {
		t.Fatal("auto-read stopped when closing menu")
	}

	app.SetSuspended(true)
	settle(tt)
	if rs.auto.running.Peek() {
		t.Fatal("auto-read kept running while suspended")
	}
	assertCleanTester(t, tt)
}

func TestDoublePageReaderUI(t *testing.T) {
	app, tt := openLayoutReader(t, func(p *ReaderPrefs) { p.DoublePage = "2" }, 1000, 700, nil)
	rs := app.reader
	if !rs.isDoubleLaid() || rs.pageIdx.Peek()%2 != 0 {
		t.Fatalf("wide landscape with DoublePage=2 should lay spreads: double=%v page=%d", rs.isDoubleLaid(), rs.pageIdx.Peek())
	}
	lay := rs.currentLayout()
	if lay.Config.Width >= 500 {
		t.Fatalf("half-page text width %v not narrower than half viewport %v", lay.Config.Width, 500)
	}

	// Switch DoublePage off from the settings panel using its label.
	openReaderMenuAt(t, app, tt, myui.Point{X: 500, Y: 350})
	click(t, tt, locales.ReaderPanelTabTypography())
	waitUntil(t, tt, 2*time.Second, "settings panel open", func() bool { return rs.showConfig.Peek() })
	click(t, tt, locales.ReaderPanelTabAppearance())
	waitUntil(t, tt, 2*time.Second, "double control visible", func() bool {
		_, ok := tt.Find(locales.RlDoubleAlwaysA11y())
		return rs.configTab.Peek() == 1 && ok
	})
	clickInSettings(t, tt, locales.RlDoubleAlwaysA11y())
	if got := loadPrefs(app.cfg.Store).DoublePage; got != "1" {
		t.Fatalf("DoublePage in DB = %q, want 1", got)
	}
	click(t, tt, locales.ReaderCollapseSettings())
	settle(tt)
	if rs.showMenu.Peek() {
		tt.Key(0, myui.KeyBack)
		settle(tt)
	}
	// DoublePage "1" stays on after resizing narrow.
	tt.Resize(420, 820)
	settle(tt)
	if !rs.isDoubleLaid() {
		t.Fatal("DoublePage=1 should stay double on narrow portrait window")
	}

	// Turn by one spread = two half-pages via keyboard.
	rs.goToUTF16(0)
	settle(tt)
	pg0 := rs.pageIdx.Peek()
	tt.Key(0, myui.KeyRight)
	settle(tt)
	if next := rs.pageIdx.Peek(); next != pg0+2 {
		t.Fatalf("right key in double mode moved page %d -> %d, want +2", pg0, next)
	}

	// Jump to an offset on the right half aligns to the left of the spread.
	lay = rs.currentLayout()
	if len(lay.Pages) > 1 {
		rightStart := lay.Pages[1].StartUTF16
		rs.goToUTF16(rightStart + 2)
		settle(tt)
		if rs.pageIdx.Peek() != 0 {
			t.Fatalf("goToUTF16 into right half-page set pageIdx = %d, want 0", rs.pageIdx.Peek())
		}

		// Selection and hit testing across both columns of the spread.
		prefs := app.prefs.Peek()
		rs.goToUTF16(0)
		settle(tt)
		_, lines, originX, originY := rs.selectionLines(prefs)
		var rightProbeX, rightProbeY float32
		foundRight := false
		for _, l := range lines {
			if l.X == rs.colStep && !l.IsTitle && !l.IsImage && l.Layout != nil {
				rightProbeX = originX + l.X + 20
				rightProbeY = originY + l.Y + l.Height/2
				foundRight = true
				break
			}
		}
		if !foundRight {
			t.Fatal("no body line on right half of spread")
		}
		pos, ok := rs.utf16AtViewPoint(rightProbeX, rightProbeY, prefs)
		if !ok || pos < lay.Pages[1].StartUTF16 {
			t.Fatalf("hit on right half of spread gave pos=%d ok=%v, want >= %d", pos, ok, lay.Pages[1].StartUTF16)
		}
		rs.sel.start.Set(0)
		rs.sel.end.Set(lay.Pages[1].StartUTF16 + 5)
		rs.sel.active.Set(true)
		rects := rs.selectionViewRects(prefs, rs.viewportH)
		hasRightRect := false
		for _, r := range rects {
			if r.X >= originX+rs.colStep-1 {
				hasRightRect = true
			}
		}
		if len(rects) == 0 || !hasRightRect {
			t.Fatalf("selection rects missing right page: %+v", rects)
		}
		rs.clearSelection()
		settle(tt)

		// Volume key turn also moves by a spread.
		pgBeforeVol := rs.pageIdx.Peek()
		app.HandleVolumeKey(1)
		settle(tt)
		if next := rs.pageIdx.Peek(); next != pgBeforeVol+2 {
			t.Fatalf("volume key in double mode moved page %d -> %d, want +2 (captureActive=%v, double=%v, sel=%v, menu=%v, cfg=%v)",
				pgBeforeVol, next, app.volumeKeyCaptureActivePeek(), rs.isDoubleLaid(), rs.sel.active.Peek(), rs.showMenu.Peek(), rs.showConfig.Peek())
		}
	}

	// Landscape-only mode "2": switching back to "2" turns double off on narrow portrait.
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.DoublePage = "2"; return p })
	settle(tt)
	if rs.isDoubleLaid() {
		t.Fatal("DoublePage=2 should be off in 420x820 portrait")
	}
	tt.Resize(1000, 700)
	waitUntil(t, tt, 3*time.Second, "landscape relayout double", func() bool { return rs.isDoubleLaid() })

	// Back out of reader and reopen: reading position survived double page turns.
	posBeforeClose := rs.charPos.Peek()
	rs.closeReader()
	settle(tt)
	app.openReaderFromShelf(app.books.Peek()[0])
	waitUntil(t, tt, 5*time.Second, "reopened reader", func() bool {
		return rs.open && !rs.loading.Peek() && rs.currentLayout() != nil
	})
	if got := rs.charPos.Peek(); math.Abs(float64(got-posBeforeClose)) > 100 {
		t.Fatalf("reopen charPos = %d, want near %d", got, posBeforeClose)
	}
	assertCleanTester(t, tt)
}

func TestReaderBackgroundImageUI(t *testing.T) {
	pngPath := filepath.Join(t.TempDir(), "picked-bg.png")
	writeSolidPNG(t, pngPath, 900, 500)
	var picks atomic.Int32
	pick := func(title string, exts []string) ([]string, error) {
		picks.Add(1)
		return []string{pngPath}, nil
	}
	app, tt := openLayoutReader(t, nil, 412, 820, pick)
	rs := app.reader

	openReaderMenuAt(t, app, tt, myui.Point{X: 206, Y: 410})
	click(t, tt, locales.ReaderPanelTabTypography())
	waitUntil(t, tt, 2*time.Second, "settings panel", func() bool { return rs.showConfig.Peek() })
	click(t, tt, locales.ReaderPanelTabAppearance())
	waitUntil(t, tt, 2*time.Second, "appearance tab", func() bool {
		return rs.configTab.Peek() == 1 && tt.HasText(locales.RlBgLabel())
	})

	tt.Advance(5 * time.Second)
	settle(tt)
	clickInSettings(t, tt, locales.RlBgChoose())
	waitUntil(t, tt, 3*time.Second, "paper bg imported", func() bool {
		p := loadPrefs(app.cfg.Store)
		return p.BgImagePaper != "" && !rs.bgPicking.Peek()
	})
	paperPrefs := loadPrefs(app.cfg.Store)
	if _, err := os.Stat(filepath.Join(app.managedBgDir(), paperPrefs.BgImagePaper)); err != nil {
		t.Fatalf("imported bg file missing: %v", err)
	}
	if picks.Load() != 1 {
		t.Fatalf("picker called %d times, want 1", picks.Load())
	}
	// Decoded and pre-blended bitmap arrives and is cached for drawing.
	rt := LookupReaderTheme("paper")
	waitUntil(t, tt, 3*time.Second, "paper bg bitmap cached", func() bool {
		return rs.bg.bitmap(paperPrefs.BgImagePaper, paperPrefs.BgAlphaPaper, 412, 820, rt) != nil
	})
	settle(tt)

	// Opacity stepper changes bgAlpha (image opacity) and saves it.
	clickInSettings(t, tt, locales.RlBgAlphaDec())
	choose, ok1 := tt.Find(locales.RlBgChoose())
	dec, ok2 := tt.Find(locales.RlBgAlphaDec())
	if !ok1 || !ok2 || dec.Y < choose.Y+choose.H {
		t.Fatalf("the opacity control %v covers the picture buttons %v", dec, choose)
	}
	clickInSettings(t, tt, locales.RlBgAlphaDec())
	if got := loadPrefs(app.cfg.Store).BgAlphaPaper; got != 90 {
		t.Fatalf("bgAlphaPaper = %d, want 90", got)
	}
	if !tt.HasText("90%") {
		t.Fatalf("opacity stepper did not show 90%%: %q", tt.Texts())
	}

	// Switch to night theme: paper image is not used there until chosen.
	clickInSettings(t, tt, locales.ReaderThemeA11y(LookupReaderTheme("night").DisplayLabel()))
	settle(tt)
	if got := readerThemeGet(app).ID; got != "night" {
		t.Fatalf("reader theme = %q, want night", got)
	}
	if file, _ := loadPrefs(app.cfg.Store).BgImageFor("night"); file != "" {
		t.Fatalf("night unexpectedly has bg image %q", file)
	}
	clickInSettings(t, tt, locales.RlBgChoose())
	waitUntil(t, tt, 3*time.Second, "night bg imported", func() bool {
		return loadPrefs(app.cfg.Store).BgImageNight != ""
	})
	// Removing night bg leaves paper bg alone.
	clickInSettings(t, tt, locales.RlBgClear())
	waitUntil(t, tt, 2*time.Second, "night bg cleared", func() bool {
		p := loadPrefs(app.cfg.Store)
		return p.BgImageNight == "" && p.BgImagePaper != ""
	})

	// Back on paper theme, removing restores plain colour; works in scroll mode too.
	clickInSettings(t, tt, locales.ReaderThemeA11y(LookupReaderTheme("paper").DisplayLabel()))
	settle(tt)
	clickInSettings(t, tt, locales.RlBgClear())
	waitUntil(t, tt, 2*time.Second, "paper bg cleared", func() bool {
		return loadPrefs(app.cfg.Store).BgImagePaper == ""
	})
	if left, _ := filepath.Glob(filepath.Join(app.managedBgDir(), "*")); len(left) != 0 {
		t.Fatalf("pictures no color set uses were kept: %v", left)
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ScrollMode = true
		p.BgImagePaper = paperPrefs.BgImagePaper
		return p
	})
	settle(tt)
	waitUntil(t, tt, 3*time.Second, "scroll bg surface ready", func() bool {
		return rs.currentLayout() != nil && app.prefs.Peek().ScrollMode
	})
	assertCleanTester(t, tt)
}

func TestReaderLayoutControlsEnglishNarrow360(t *testing.T) {
	app, tt := openLayoutReader(t, nil, 360, 740, nil)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("en")
	m := locales.In("en")
	rs := app.reader

	openReaderMenuAt(t, app, tt, myui.Point{X: 180, Y: 360})
	click(t, tt, m.RlAutoRead())
	settle(tt)
	if !rs.auto.running.Peek() || !tt.HasText("10s per page") {
		t.Fatalf("English auto panel not running or speed label missing: %q", tt.Texts())
	}
	click(t, tt, m.RlAutoSlower())
	if got := loadPrefs(app.cfg.Store).AutoReadSpeed; got != 11 {
		t.Fatalf("English Slower click speed = %d, want 11", got)
	}
	click(t, tt, m.RlAutoStop())
	settle(tt)
	if rs.auto.running.Peek() {
		t.Fatal("English Stop click did not stop auto-read")
	}

	openReaderMenuAt(t, app, tt, myui.Point{X: 180, Y: 360})
	click(t, tt, m.ReaderPanelTabTypography())
	waitUntil(t, tt, 2*time.Second, "English settings panel", func() bool { return rs.showConfig.Peek() })
	click(t, tt, m.ReaderPanelTabAppearance())
	waitUntil(t, tt, 2*time.Second, "English double control", func() bool {
		_, ok := tt.Find(m.RlDoubleAlwaysA11y())
		return rs.configTab.Peek() == 1 && ok
	})
	tt.Advance(5 * time.Second)
	settle(tt)
	clickInSettings(t, tt, m.RlDoubleAlwaysA11y())
	if got := loadPrefs(app.cfg.Store).DoublePage; got != "1" {
		t.Fatalf("English double option set %q, want 1", got)
	}
	if _, ok := tt.Find(m.RlBgChoose()); !ok {
		t.Fatalf("English Choose background control missing: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// During the sweep the next page shows above the line and this page below it,
// each exactly as when it is the only page drawn.
func TestAutoReadSweepShowsBothPages(t *testing.T) {
	app, tt := openLayoutReader(t, nil, 420, 820, nil)
	rs := app.reader
	tt.Advance(5 * time.Second) // the import message goes away
	settle(tt)
	cur := tt.Image()
	rs.pageIdx.Set(1)
	settle(tt)
	next := tt.Image()
	rs.pageIdx.Set(0)
	rs.auto.running.Set(true)
	rs.auto.progress.Set(0.4137)
	settle(tt)
	got := tt.Image()

	size := got.Bounds().Size()
	line, foot := int(0.4137*float64(size.Y)), size.Y*24/25
	same := func(a, b *image.RGBA, y0, y1 int) bool {
		return bytes.Equal(a.Pix[y0*a.Stride:y1*a.Stride], b.Pix[y0*b.Stride:y1*b.Stride])
	}
	if same(cur, next, 0, line-2) || same(cur, next, line+3, foot) {
		t.Fatal("the two pages look the same, so the test shows nothing")
	}
	if !same(got, next, 0, line-2) {
		t.Error("above the line is not the next page")
	}
	if !same(got, cur, line+3, foot) {
		t.Error("below the line is not this page")
	}
}

func TestReaderBackgroundReachesTheEdges(t *testing.T) {
	app, tt := openLayoutReader(t, nil, 412, 820, nil)
	rs := app.reader
	src := filepath.Join(t.TempDir(), "bg.png")
	writeSolidPNG(t, src, 400, 800) // G 100, B 150 everywhere
	name, err := importReaderBg(src, app.managedBgDir())
	if err != nil {
		t.Fatal(err)
	}
	tt.SetInsets(40, 20, 24, 30)
	for _, scroll := range []bool{false, true} {
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
			p.ScrollMode, p.BgImagePaper, p.BgAlphaPaper = scroll, name, 100
			return p
		})
		// Under the status bar, beside the text on both sides, inside the page
		// and behind the gesture bar.
		at := []image.Point{{206, 5}, {5, 410}, {408, 410}, {206, 60}, {206, 815}}
		var got []color.RGBA
		waitUntil(t, tt, 3*time.Second, "picture on every edge", func() bool {
			settle(tt)
			img := tt.Image()
			got = got[:0]
			ok := true
			for _, p := range at {
				c := img.RGBAAt(p.X, p.Y)
				got = append(got, c)
				ok = ok && c.G > 90 && c.G < 110 && c.B > 140 && c.B < 160
			}
			if !ok {
				t.Logf("scroll %v: %v", scroll, got)
			}
			return ok
		})
	}
	if rs.currentLayout() == nil {
		t.Fatal("no text")
	}
	assertCleanTester(t, tt)
}
