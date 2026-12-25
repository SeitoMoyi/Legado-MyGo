package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/locales"
)

func openPagedAnimReader(t *testing.T, mode int) (*App, *myui.Tester) {
	t.Helper()
	app, tt := openScrollReader(t)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ScrollMode = false
		p.PageAnim = mode
		return p
	})
	settle(tt)
	waitUntil(t, tt, 3*time.Second, "paged multi-page chapter", func() bool {
		lay := app.reader.currentLayout()
		return lay != nil && len(lay.Pages) >= 3 && !app.reader.loading.Peek() && !app.prefs.Peek().ScrollMode
	})
	if app.reader.showMenu.Peek() {
		tt.ClickAt(myui.Point{X: 206, Y: 400})
		tt.Frame()
	}
	return app, tt
}

func TestPageAnimModeClampsAndDefaults(t *testing.T) {
	if got := DefaultPrefs().pageAnimMode(); got != pageAnimCover {
		t.Fatalf("default pageAnimMode = %d, want cover", got)
	}
	for _, tc := range []struct{ in, want int }{
		{pageAnimCover, pageAnimCover},
		{pageAnimSlide, pageAnimSlide},
		{pageAnimNone, pageAnimNone},
		{2, pageAnimCover},
		{3, pageAnimCover},
		{99, pageAnimCover},
		{-1, pageAnimCover},
	} {
		p := ReaderPrefs{PageAnim: tc.in}
		if got := p.pageAnimMode(); got != tc.want {
			t.Errorf("pageAnimMode(%d) = %d, want %d", tc.in, got, tc.want)
		}
		if got := p.clamped().PageAnim; got != tc.want {
			t.Errorf("clamped PageAnim(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestPageTurnAnimatesAndCommitsAtOnce(t *testing.T) {
	for _, mode := range []int{pageAnimCover, pageAnimSlide} {
		app, tt := openPagedAnimReader(t, mode)
		rs := app.reader
		if !rs.pageTurnAnimEnabled() {
			t.Fatalf("mode %d: page turn animation disabled", mode)
		}
		startPos := rs.charPos.Peek()
		rs.turnPage(1)
		if rs.pageIdx.Peek() != 1 {
			t.Fatalf("mode %d: pageIdx right after turn = %d, want 1", mode, rs.pageIdx.Peek())
		}
		if rs.charPos.Peek() == startPos {
			t.Fatalf("mode %d: charPos did not move to the committed spread", mode)
		}
		a := rs.anim
		if !a.active || !a.settling || a.from != 0 || a.to != 1 || a.dir != 1 {
			t.Fatalf("mode %d: anim state after turn: %+v", mode, a)
		}
		tt.Frame()
		p1 := a.progress
		tt.Frame()
		if a.progress <= p1 || a.progress >= 1 {
			t.Fatalf("mode %d: progress did not advance smoothly: %v -> %v", mode, p1, a.progress)
		}
		tt.Advance(80 * time.Millisecond)
		tt.Frame()
		saveTestPicture(t, tt, fmt.Sprintf("pageanim-mode%d-mid", mode))
		tt.Advance(pageTurnDuration + 100*time.Millisecond)
		if a.active || a.settling {
			t.Fatalf("mode %d: anim still active after duration: %+v", mode, a)
		}
		if rs.pageIdx.Peek() != 1 {
			t.Fatalf("mode %d: pageIdx after settle = %d, want 1", mode, rs.pageIdx.Peek())
		}
		assertCleanTester(t, tt)
	}
}

func TestPageTurnModeSegmentedControlAndNoneIsInstant(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	tt.Advance(5 * time.Second) // clear the import toast
	openTypographyPanel := func() {
		if !rs.showMenu.Peek() {
			tt.ClickAt(myui.Point{X: 206, Y: 320})
			tt.Frame()
		}
		if !rs.showConfig.Peek() || rs.configTab.Peek() != 0 {
			click(t, tt, locales.ReaderPanelTabTypography())
			settle(tt)
		}
	}
	openTypographyPanel()
	clickInReaderSettings(t, tt, locales.ReaderPageAnimNoneA11y())
	if got := app.prefs.Peek().PageAnim; got != pageAnimNone {
		t.Fatalf("prefs PageAnim after None click = %d, want %d", got, pageAnimNone)
	}
	if rs.pageTurnAnimEnabled() {
		t.Fatal("pageTurnAnimEnabled still true in None mode")
	}
	tt.ClickAt(myui.Point{X: 206, Y: 320}) // close menu and settings sheet
	tt.Frame()
	if rs.showMenu.Peek() {
		t.Fatal("menu still open after tapping body above the sheet")
	}
	tt.Key(0, myui.KeyRight)
	tt.Frame()
	if rs.pageIdx.Peek() != 1 || rs.anim.active {
		t.Fatalf("None mode turn: pageIdx=%d active=%v, want pageIdx 1 and no animation", rs.pageIdx.Peek(), rs.anim.active)
	}

	openTypographyPanel()
	clickInReaderSettings(t, tt, locales.ReaderPageAnimSlideA11y())
	if got := app.prefs.Peek().PageAnim; got != pageAnimSlide {
		t.Fatalf("prefs PageAnim after Slide click = %d, want %d", got, pageAnimSlide)
	}
	if !rs.pageTurnAnimEnabled() {
		t.Fatal("pageTurnAnimEnabled false in Slide mode")
	}
	assertCleanTester(t, tt)
}

func TestPageDragCancelAndFinishOnlyCommitOnFinish(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	r, ok := tt.Find(locales.ReaderReadingBody())
	if !ok {
		t.Fatal("no reading body rect")
	}
	y := r.Y + r.H*0.5
	startX := r.X + r.W*0.8

	// Drag left about half a view: follows the finger without committing.
	tt.FingerDown(myui.Point{X: startX, Y: y})
	steps := 5
	for i := 1; i <= steps; i++ {
		pt := myui.Point{X: startX - 40*float32(i), Y: y}
		tt.FingerMove(pt)
		tt.Frame()
	}
	a := rs.anim
	if !a.dragging || !a.active || a.dir != 1 {
		t.Fatalf("drag not engaged: %+v", a)
	}
	wantProgress := 200 / r.W
	if a.progress < wantProgress-0.05 || a.progress > wantProgress+0.05 {
		t.Fatalf("drag progress = %v, want about %v", a.progress, wantProgress)
	}
	if rs.pageIdx.Peek() != 0 {
		t.Fatalf("mid-drag pageIdx committed early: %d", rs.pageIdx.Peek())
	}

	// Cancel settles back without moving the position.
	tt.CancelPress()
	if a.dragging || !a.settling {
		t.Fatalf("after cancel: %+v", a)
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	if a.active || rs.pageIdx.Peek() != 0 {
		t.Fatalf("after cancel settle: active=%v pageIdx=%d", a.active, rs.pageIdx.Peek())
	}

	// Second drag past the finish fraction commits on release.
	tt.FingerDown(myui.Point{X: startX, Y: y})
	for i := 1; i <= 3; i++ {
		pt := myui.Point{X: startX - 60*float32(i), Y: y}
		tt.FingerMove(pt)
		tt.Frame()
	}
	end := myui.Point{X: startX - 180, Y: y}
	tt.FingerUp(end)
	if rs.pageIdx.Peek() != 1 {
		t.Fatalf("pageIdx after finishing drag = %d, want 1", rs.pageIdx.Peek())
	}
	if !a.settling || a.active == false {
		t.Fatalf("release after drag should settle forward: %+v", a)
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	if a.active || rs.pageIdx.Peek() != 1 {
		t.Fatalf("after forward settle: active=%v pageIdx=%d", a.active, rs.pageIdx.Peek())
	}
	assertCleanTester(t, tt)
}

func TestPageDragFlingVelocityThresholds(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	c := app.context()
	lay := rs.currentLayout()

	// Small progress with a fast leftward fling finishes the turn.
	rs.anim.pointerDown = true
	rs.anim.dragging = true
	rs.anim.active = true
	rs.anim.settling = false
	rs.anim.dir, rs.anim.from, rs.anim.to = 1, 0, 1
	rs.anim.progress = 0.1
	rs.anim.velX = -1200
	rs.anim.lastMoveAt = c.Now()
	if !rs.pageAnimPointerUp(c, myui.PointerEvent{X: 200, Y: 400}) {
		t.Fatal("pointerUp during drag not consumed")
	}
	if rs.pageIdx.Peek() != 1 {
		t.Fatalf("fling turn pageIdx = %d, want 1", rs.pageIdx.Peek())
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)

	// Progress past 25% pulled back fast toward the start page cancels.
	lay = rs.currentLayout()
	startPage := rs.pageIdx.Peek()
	rs.anim.pointerDown = true
	rs.anim.dragging = true
	rs.anim.active = true
	rs.anim.settling = false
	rs.anim.dir = -1 // dragging right toward previous page
	rs.anim.from, rs.anim.to = startPage, startPage-1
	rs.anim.progress = 0.5
	rs.anim.velX = -1500 // moving left: away from the drag direction, back toward start
	rs.anim.lastMoveAt = c.Now()
	// For dir = -1, backVel = velX * dir = (-1500)*(-1) = 1500 >= 800 -> cancel.
	rs.pageAnimPointerUp(c, myui.PointerEvent{X: 200, Y: 400})
	if rs.pageIdx.Peek() != startPage {
		t.Fatalf("cancelled fling back committed pageIdx = %d, want %d", rs.pageIdx.Peek(), startPage)
	}
	if lay == nil {
		t.Fatal("missing layout")
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	assertCleanTester(t, tt)
}

func TestPageDragAtChapterStartLeavesChapterSwipeToLegacyPath(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	r, _ := tt.Find(locales.ReaderReadingBody())
	y := r.Y + r.H*0.5
	startX := r.X + r.W*0.2

	tt.FingerDown(myui.Point{X: startX, Y: y})
	for i := 1; i <= 4; i++ {
		tt.FingerMove(myui.Point{X: startX + 40*float32(i), Y: y})
		tt.Frame()
	}
	if rs.anim.dragging {
		t.Fatal("previous-page drag before chapter start should not animate")
	}
	tt.FingerUp(myui.Point{X: startX + 160, Y: y})
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	if rs.chapterIdx.Peek() != 0 || rs.anim.active {
		t.Fatalf("chapter start drag: chapterIdx=%d anim.active=%v", rs.chapterIdx.Peek(), rs.anim.active)
	}
	assertCleanTester(t, tt)
}

func TestPageTurnBackAnimatesAndSavesProgress(t *testing.T) {
	for _, mode := range []int{pageAnimCover, pageAnimSlide} {
		app, tt := openPagedAnimReader(t, mode)
		rs := app.reader
		lay := rs.currentLayout()
		rs.turnPage(1)
		tt.Advance(pageTurnDuration + 100*time.Millisecond)
		if rs.pageIdx.Peek() != 1 {
			t.Fatalf("setup: pageIdx = %d, want 1", rs.pageIdx.Peek())
		}
		pos1 := rs.charPos.Peek()
		rs.turnPage(-1)
		a := rs.anim
		if rs.pageIdx.Peek() != 0 || !a.active || !a.settling || a.dir != -1 || a.from != 1 || a.to != 0 {
			t.Fatalf("mode %d back turn: pageIdx=%d anim=%+v", mode, rs.pageIdx.Peek(), a)
		}
		tt.Advance(pageTurnDuration + 100*time.Millisecond)
		if a.active || rs.pageIdx.Peek() != 0 || rs.charPos.Peek() != lay.Pages[0].StartUTF16 {
			t.Fatalf("mode %d back settled: active=%v pageIdx=%d charPos=%d", mode, a.active, rs.pageIdx.Peek(), rs.charPos.Peek())
		}
		// Going forward saves the new position to the book and store.
		rs.turnPage(1)
		tt.Advance(pageTurnDuration + 100*time.Millisecond)
		book := rs.book.Peek()
		if book.DurChapterPos != pos1 {
			t.Fatalf("mode %d: in-memory DurChapterPos = %d, want %d", mode, book.DurChapterPos, pos1)
		}
		if rs.inShelf {
			saved, err := app.cfg.Store.Book(book.URL)
			if err != nil || saved == nil || saved.DurChapterPos != pos1 {
				t.Fatalf("mode %d: saved progress = %+v, err=%v, want pos %d", mode, saved, err, pos1)
			}
		}
		assertCleanTester(t, tt)
	}
}

func TestPageTurnQuickRepeatedTapsNeverLoseOrDouble(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	r, _ := tt.Find(locales.ReaderReadingBody())
	tapX, tapY := r.X+r.W*0.85, r.Y+r.H*0.5

	tt.ClickAt(myui.Point{X: tapX, Y: tapY}) // right-middle zone: next page
	if rs.pageIdx.Peek() != 1 || rs.showMenu.Peek() {
		t.Fatalf("first right-zone tap: pageIdx=%d showMenu=%v", rs.pageIdx.Peek(), rs.showMenu.Peek())
	}
	tt.Advance(60 * time.Millisecond)
	tt.ClickAt(myui.Point{X: tapX, Y: tapY}) // second tap mid-turn
	if rs.pageIdx.Peek() != 2 {
		t.Fatalf("second tap mid-turn pageIdx = %d, want 2", rs.pageIdx.Peek())
	}
	if a := rs.anim; a.from != 1 || a.to != 2 || !a.settling {
		t.Fatalf("second turn anim = %+v, want settle 1->2", a)
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	lay := rs.currentLayout()
	if rs.pageIdx.Peek() != 2 || rs.charPos.Peek() != lay.Pages[2].StartUTF16 || rs.anim.active {
		t.Fatalf("after quick taps settle: pageIdx=%d charPos=%d active=%v", rs.pageIdx.Peek(), rs.charPos.Peek(), rs.anim.active)
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	if rs.pageIdx.Peek() != 2 {
		t.Fatalf("page drifted after settle: %d", rs.pageIdx.Peek())
	}
	assertCleanTester(t, tt)
}

func TestPageTurnAtChapterEndChangesChapterWithoutPageAnim(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	lay := rs.currentLayout()
	last := rs.alignSpreadIndex(len(lay.Pages) - 1)
	rs.commitSpread(lay, last)
	tt.Frame()
	chBefore := rs.chapterIdx.Peek()
	rs.turnPage(1)
	if rs.anim.active {
		t.Fatal("chapter-end turn started a page animation")
	}
	waitUntil(t, tt, 3*time.Second, "next chapter loaded", func() bool {
		return rs.chapterIdx.Peek() == chBefore+1 && !rs.loading.Peek()
	})
	if rs.anim.active {
		t.Fatal("chapter change left animation active")
	}
	assertCleanTester(t, tt)
}

func TestPageTurnDoublePageMovesWholeSpread(t *testing.T) {
	app, tt := openScrollReader(t)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ScrollMode = false
		p.PageAnim = pageAnimCover
		p.DoublePage = "1"
		return p
	})
	tt.Resize(1000, 740)
	waitUntil(t, tt, 3*time.Second, "double-page layout", func() bool {
		lay := app.reader.currentLayout()
		return !app.prefs.Peek().ScrollMode && app.reader.isDoubleLaid() &&
			lay != nil && len(lay.Pages) >= 4 && !app.reader.loading.Peek()
	})
	rs := app.reader
	if rs.spreadStep() != 2 {
		t.Fatalf("spreadStep = %d, want 2", rs.spreadStep())
	}
	lay := rs.currentLayout()
	rs.turnPage(1)
	if rs.pageIdx.Peek() != 2 || rs.anim.from != 0 || rs.anim.to != 2 || !rs.anim.active {
		t.Fatalf("double turn: pageIdx=%d anim=%+v, want spread 0->2", rs.pageIdx.Peek(), rs.anim)
	}
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	if rs.anim.active || rs.pageIdx.Peek() != 2 || rs.charPos.Peek() != lay.Pages[2].StartUTF16 {
		t.Fatalf("double settle: pageIdx=%d charPos=%d active=%v", rs.pageIdx.Peek(), rs.charPos.Peek(), rs.anim.active)
	}
	assertCleanTester(t, tt)
}

func TestPageTurnAutoReadAndReduceMotionSwitchInstantly(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader

	rs.auto.running.Set(true)
	if rs.pageTurnAnimEnabled() {
		t.Fatal("page turn animation enabled while auto reading")
	}
	rs.turnPage(1)
	if rs.pageIdx.Peek() != 1 || rs.anim.active {
		t.Fatalf("manual turn during auto read: pageIdx=%d active=%v, want instant", rs.pageIdx.Peek(), rs.anim.active)
	}
	rs.auto.running.Set(false)

	tt.SetReduceMotion(true)
	t.Cleanup(func() { tt.SetReduceMotion(false) })
	if rs.pageTurnAnimEnabled() {
		t.Fatal("pageTurnAnimEnabled true with reduce motion")
	}
	rs.turnPage(1)
	if rs.pageIdx.Peek() != 2 || rs.anim.active {
		t.Fatalf("reduce-motion turn: pageIdx=%d active=%v, want instant", rs.pageIdx.Peek(), rs.anim.active)
	}
	assertCleanTester(t, tt)
}

func TestPageTurnStopsCleanlyOnResizeAndThemeChange(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	rs.turnPage(1)
	if !rs.anim.active {
		t.Fatal("expected animation before resize")
	}
	tt.Resize(500, 860)
	tt.Frame()
	if rs.anim.active || rs.anim.loop.Running() {
		t.Fatal("resize did not stop animation loop")
	}
	waitUntil(t, tt, 3*time.Second, "relayout done", func() bool { return len(rs.currentLayout().Pages) >= 2 })
	rs.turnPage(1)
	if !rs.anim.active {
		t.Fatalf("expected animation after resize, pageIdx=%d", rs.pageIdx.Peek())
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.FontSize += 2
		return p
	})
	tt.Frame()
	if rs.anim.active || rs.anim.loop.Running() {
		t.Fatal("prefs/font change did not stop animation")
	}
	assertCleanTester(t, tt)
}

func TestLoadPrefsMissingPageAnimGivesCover(t *testing.T) {
	app, _ := openScrollReader(t)
	db := app.cfg.Store
	for _, tc := range []struct {
		json string
		want int
	}{
		{`{"fontSize":20}`, pageAnimCover},
		{`{"pageAnim":2}`, pageAnimCover},
		{`{"pageAnim":3}`, pageAnimCover},
		{`{"pageAnim":1}`, pageAnimSlide},
		{`{"pageAnim":4}`, pageAnimNone},
	} {
		if err := db.SetSetting(prefsSettingKey, tc.json); err != nil {
			t.Fatal(err)
		}
		got := loadPrefs(db)
		if got.PageAnim != tc.want || got.pageAnimMode() != tc.want {
			t.Errorf("loadPrefs(%s) PageAnim = %d (mode %d), want %d", tc.json, got.PageAnim, got.pageAnimMode(), tc.want)
		}
	}
}

func patchMean(img *image.RGBA, x, y, half, scale float32) (float64, float64, float64) {
	b := img.Bounds()
	x0, x1 := int((x-half)*scale), int((x+half)*scale)
	y0, y1 := int((y-half)*scale), int((y+half)*scale)
	x0 = max(x0, b.Min.X)
	y0 = max(y0, b.Min.Y)
	x1 = min(x1, b.Max.X-1)
	y1 = min(y1, b.Max.Y-1)
	var r, g, bl, n float64
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			c := color.RGBAModel.Convert(img.At(px, py)).(color.RGBA)
			r += float64(c.R)
			g += float64(c.G)
			bl += float64(c.B)
			n++
		}
	}
	if n == 0 {
		return 0, 0, 0
	}
	return r / n, g / n, bl / n
}

func assertPatchNear(t *testing.T, what string, a, b *image.RGBA, ax, ay, bx, by, half, scale float32) {
	t.Helper()
	ar, ag, ab := patchMean(a, ax, ay, half, scale)
	br, bg, bb := patchMean(b, bx, by, half, scale)
	diff := math.Max(math.Abs(ar-br), math.Max(math.Abs(ag-bg), math.Abs(ab-bb)))
	if diff > 8 {
		t.Errorf("%s patch diff %.1f at (%v,%v) vs (%v,%v): %v vs %v", what, diff, ax, ay, bx, by, []float64{ar, ag, ab}, []float64{br, bg, bb})
	}
}

func TestPageCoverBackgroundPictureIsOpaquePerPage(t *testing.T) {
	app, tt := openPagedAnimReader(t, pageAnimCover)
	rs := app.reader
	dir := app.managedBgDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "paper-bg.png")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	im := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			// Striped pattern so movement by a page offset is unmistakable.
			v := uint8(200)
			if (x/8)%2 == 0 {
				v = 240
			}
			im.SetRGBA(x, y, color.RGBA{R: v, G: uint8(180 + y%40), B: 190, A: 255})
		}
	}
	if err := png.Encode(f, im); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	name, err := importReaderBg(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.setBgImageFor("paper", name, 100)
		return p
	})
	// Force the canvas to draw once so the bitmap decode starts.
	rs.turnPage(1)
	rs.stopPageAnim()
	// Only the page asks for the picture: another size asked for here would
	// make the two take turns, and the picture would move between the shots.
	waitUntil(t, tt, 3*time.Second, "bg bitmap decoded", func() bool {
		rs.bg.mu.Lock()
		defer rs.bg.mu.Unlock()
		return rs.bg.bm != nil && rs.bg.loading == (bgBitmapKey{})
	})
	settle(tt)

	r, ok := tt.Find(locales.ReaderReadingBody())
	if !ok {
		t.Fatal("no reading body")
	}
	lay := rs.currentLayout()
	rs.commitSpread(lay, 0)
	settle(tt)
	rest0 := tt.Image()
	rs.commitSpread(lay, 1)
	settle(tt)
	rest1 := tt.Image()
	rs.commitSpread(lay, 0)
	settle(tt)

	rs.turnPage(1)
	// Advance until cover progress is between 0.25 and 0.5 so both pages are wide.
	for i := 0; i < 40; i++ {
		tt.Advance(8 * time.Millisecond)
		p := rs.anim.progress
		if rs.anim.active && p >= 0.15 && p <= 0.55 {
			break
		}
	}
	p := rs.anim.progress
	edgeLocal := (1 - p) * r.W
	if !rs.anim.active || edgeLocal < 70 || r.W-edgeLocal < 70 {
		t.Fatalf("cover progress %v not mid-turn enough (edge %.1f of %.1f, active %v)", p, edgeLocal, r.W, rs.anim.active)
	}
	mid := tt.Image()
	scale := float32(mid.Bounds().Dx()) / app.context().Size().Peek().Width
	dx := -p * r.W
	for _, frac := range []float32{0.3, 0.5, 0.7} {
		sx := r.X + edgeLocal*frac
		// Covering (old) page region matches the old page shifted left by dx,
		// never the page beneath it.
		assertPatchNear(t, "covering page", mid, rest0, sx, r.Y+r.H*0.4, sx-dx, r.Y+r.H*0.4, 6, scale)
	}
	sx := r.X + edgeLocal + (r.W-edgeLocal)*0.6
	assertPatchNear(t, "uncovered next page", mid, rest1, sx, r.Y+r.H*0.4, sx, r.Y+r.H*0.4, 6, scale)
	tt.Advance(pageTurnDuration + 100*time.Millisecond)
	assertCleanTester(t, tt)
}

// On a phone the picture reaches under the system bars. A page that moves must
// carry it in the same place and size as when it rests, or it jumps.
func TestPageTurnKeepsThePictureInPlace(t *testing.T) {
	for _, mode := range []int{pageAnimCover, pageAnimSlide} {
		app, tt := openLayoutReader(t, func(p *ReaderPrefs) { p.PageAnim = mode }, 412, 820, nil)
		rs := app.reader
		tt.SetInsets(40, 0, 24, 0)
		img := image.NewRGBA(image.Rect(0, 0, 412, 820))
		for y := range 820 {
			for x := range 412 {
				img.SetRGBA(x, y, color.RGBA{R: uint8(x / 2), G: uint8(y / 4), B: 200, A: 255})
			}
		}
		src := filepath.Join(t.TempDir(), "bg.png")
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		name, err := importReaderBg(src, app.managedBgDir())
		if err != nil {
			t.Fatal(err)
		}
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.BgImagePaper, p.BgAlphaPaper = name, 100; return p })
		tt.Advance(5 * time.Second)
		waitUntil(t, tt, 3*time.Second, "picture", func() bool { settle(tt); px := tt.Image().RGBAAt(2, 60); return px.R < 20 && px.G < 40 })
		ver := rs.bg.ver.Peek()
		rest := tt.Image()

		const shift = 100
		at := myui.Point{X: 300, Y: 400}
		tt.FingerDown(at)
		for dx := float32(20); dx <= shift; dx += 20 {
			tt.Advance(16 * time.Millisecond)
			tt.FingerMove(myui.Point{X: at.X - dx, Y: at.Y})
		}
		tt.Frame()
		if !rs.anim.dragging {
			t.Fatal("no page drag")
		}
		got := tt.Image()
		near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 3 }
		// Under the status bar, in the margin and behind the gesture bar.
		for _, y := range []int{5, 60, 812} {
			for _, x := range []int{2, 206, 305} {
				if g, w := got.RGBAAt(x, y), rest.RGBAAt(x+shift, y); !near(g.R, w.R) || !near(g.G, w.G) {
					t.Errorf("mode %d: moving page at %d,%d = %v, want %v", mode, x, y, g, w)
				}
			}
		}
		if rs.bg.ver.Peek() != ver {
			t.Errorf("mode %d: the picture was made again for a turn", mode)
		}
		tt.FingerUp(myui.Point{X: at.X - shift, Y: at.Y})
		tt.Advance(time.Second)
		assertCleanTester(t, tt)
	}
}
