package ui

import (
	"strconv"
	"time"

	mygo "github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

// autoReadTick is how often the auto-read timer fires. Progress uses Context.Now
// deltas, so Tester.Advance and wall-clock delays both advance exact durations.
const autoReadTick = 16 * time.Millisecond

// autoPanelTime is how long the controls stay after the last use.
const autoPanelTime = 5 * time.Second

const (
	autoReadMinSpeed = 1
	autoReadMaxSpeed = 600
)

type autoReadState struct {
	running  *myui.Signal[bool]
	progress *myui.Signal[float64] // 0..1 sweep fraction in paged mode
	panel    *myui.Signal[bool]    // the controls, which cover the last lines

	cancelTimer func()
	cancelPanel func()
	lastTime    time.Time
	rem         float64 // points moved but not shown yet
	gen         uint64
	keepAwake   func()
}

func newAutoReadState() *autoReadState {
	return &autoReadState{
		running:  myui.NewSignal(false),
		progress: myui.NewSignal[float64](0),
		panel:    myui.NewSignal(false),
	}
}

func (rs *readerState) startAutoRead() {
	if rs == nil || rs.auto == nil {
		return
	}
	rs.noteReaderInput()
	if rs.app.screen.Peek() != ScreenReader || !rs.open {
		return
	}
	if rs.auto.running.Peek() {
		rs.showMenu.Set(false)
		rs.showConfig.Set(false)
		return
	}
	rs.auto.gen++
	if rs.auto.cancelTimer != nil {
		rs.auto.cancelTimer()
		rs.auto.cancelTimer = nil
	}
	rs.auto.progress.Set(0)
	rs.auto.rem = 0
	rs.auto.running.Set(true)
	rs.showMenu.Set(false)
	rs.showConfig.Set(false)
	rs.overflowOpen.Set(false)
	if mygo.App.IsReady() && rs.auto.keepAwake == nil {
		rs.auto.keepAwake = mygo.Power.KeepAwake("legado-auto-read", true)
	}
	c := rs.app.currentUIContext()
	if c == nil {
		return
	}
	rs.auto.lastTime = c.Now()
	rs.scheduleAutoTick(c, rs.auto.gen)
	rs.showAutoPanel()
}

// showAutoPanel shows the controls for a while. They cover the last lines of the
// page, so they do not stay: as on Android, a tap on the menu area shows them.
func (rs *readerState) showAutoPanel() {
	c := rs.app.currentUIContext()
	if c == nil || !rs.auto.running.Peek() {
		return
	}
	if rs.auto.cancelPanel != nil {
		rs.auto.cancelPanel()
	}
	rs.auto.panel.Set(true)
	rs.auto.cancelPanel = c.After(autoPanelTime, rs.hideAutoPanel)
}

func (rs *readerState) hideAutoPanel() {
	if rs.auto.cancelPanel != nil {
		rs.auto.cancelPanel()
		rs.auto.cancelPanel = nil
	}
	rs.auto.panel.Set(false)
}

func (rs *readerState) stopAutoRead() {
	if rs == nil || rs.auto == nil {
		return
	}
	rs.auto.gen++
	if rs.auto.cancelTimer != nil {
		rs.auto.cancelTimer()
		rs.auto.cancelTimer = nil
	}
	if rs.auto.running.Peek() {
		rs.auto.running.Set(false)
	}
	rs.hideAutoPanel()
	if rs.auto.progress.Peek() != 0 {
		rs.auto.progress.Set(0)
	}
	rs.auto.rem = 0
	rs.dropNextChapter()
	if rs.auto.keepAwake != nil {
		off := rs.auto.keepAwake
		rs.auto.keepAwake = nil
		off()
	}
}

func (rs *readerState) resetAutoReadProgress() {
	if rs == nil || rs.auto == nil || !rs.auto.running.Peek() {
		return
	}
	if rs.auto.progress.Peek() != 0 {
		rs.auto.progress.Set(0)
	}
	rs.auto.rem = 0
}

func (rs *readerState) scheduleAutoTick(c *myui.Context, gen uint64) {
	if gen != rs.auto.gen || !rs.auto.running.Peek() {
		return
	}
	if rs.auto.cancelTimer != nil {
		rs.auto.cancelTimer()
	}
	rs.auto.cancelTimer = c.After(autoReadTick, func() {
		rs.autoTick(c, gen)
	})
}

// autoPaused reports overlays, selections and touches that hold auto-read
// without stopping it. Reading resumes on its own once they clear.
func (rs *readerState) autoPaused() bool {
	a := rs.app
	if rs.showMenu.Peek() || rs.showTOC.Peek() || rs.showConfig.Peek() ||
		rs.overflowOpen.Peek() || rs.effectiveOpen.Peek() || rs.preview.Peek().Open {
		return true
	}
	if rs.sel != nil && (rs.sel.active.Peek() || rs.sel.pressing || rs.sel.dragging.Peek()) {
		return true
	}
	if a.contentSearch != nil && (a.contentSearch.open.Peek() || a.contentSearch.modeOpen.Peek()) {
		return true
	}
	if a.chapterEdit != nil && a.chapterEdit.open.Peek() {
		return true
	}
	if a.tapZones != nil && a.tapZones.dialog.Peek() {
		return true
	}
	if a.bookmarks != nil && a.bookmarks.dialogOpen.Peek() {
		return true
	}
	if a.login.Peek() != nil || a.verify.prompt.Peek() != nil || a.sourceSwitchOpen.Peek() {
		return true
	}
	if rs.pay != nil && (rs.pay.open.Peek() || rs.pay.busy.Peek()) {
		return true
	}
	if a.dictRules != nil && a.dictRules.dialogOpen.Peek() {
		return true
	}
	if a.progressSync != nil && a.progressSync.confirmOpen.Peek() {
		return true
	}
	if a.extLinks != nil && (a.extLinks.confirmOpen.Peek() || a.extLinks.noticeOpen.Peek()) {
		return true
	}
	if a.sourceImport != nil && a.sourceImport.open.Peek() {
		return true
	}
	if a.replace != nil && (a.replace.manageOpen.Peek() || a.replace.formOpen.Peek() ||
		a.replace.deleteOpen.Peek() || a.replace.groupOpen.Peek()) {
		return true
	}
	return false
}

func (rs *readerState) autoTick(c *myui.Context, gen uint64) {
	if gen != rs.auto.gen || !rs.auto.running.Peek() {
		return
	}
	now := c.Now()
	elapsed := now.Sub(rs.auto.lastTime)
	rs.auto.lastTime = now
	if !rs.open || rs.app.screen.Peek() != ScreenReader || rs.errMsg.Peek() != "" {
		rs.stopAutoRead()
		return
	}
	if elapsed <= 0 || elapsed > time.Second {
		elapsed = autoReadTick
	}
	if rs.loading.Peek() || rs.autoPaused() {
		rs.scheduleAutoTick(c, gen)
		return
	}
	// Active auto-reading counts as reading for the 5-minute idle cutoff.
	rs.noteReaderInput()

	prefs := rs.app.prefs.Peek()
	if !prefs.ScrollMode && !rs.readyNextChapter() {
		// The next chapter's first page is still to come: uncover it from the
		// top once it is here.
		rs.resetAutoReadProgress()
		rs.scheduleAutoTick(c, gen)
		return
	}
	speed := min(max(prefs.AutoReadSpeed, autoReadMinSpeed), autoReadMaxSpeed)
	elapsedMs := float64(elapsed) / float64(time.Millisecond)
	viewH := rs.viewportH
	if viewH <= 0 {
		viewH = c.Size().Peek().Height
	}
	if viewH <= 0 {
		viewH = 600
	}
	// Android AutoPager.computeOffset: height / (speed*1000) * elapsedMillis.
	deltaPx := float64(viewH) / (float64(speed) * 1000) * elapsedMs

	// Steps below a quarter of a point do not show, even on phones.
	rs.auto.rem += deltaPx
	if step := rs.auto.rem; step >= 0.25 {
		rs.auto.rem = 0
		if prefs.ScrollMode {
			if !rs.scrollBy(float32(step)) {
				rs.autoAdvanceChapter()
			}
		} else if prog := rs.auto.progress.Peek() + step/float64(viewH); prog >= 1 {
			rs.auto.progress.Set(0)
			rs.autoTurnNextSpread()
		} else {
			rs.auto.progress.Set(prog)
		}
	}
	rs.scheduleAutoTick(c, gen)
}

func (rs *readerState) autoAdvanceChapter() bool {
	chs := rs.chapters.Peek()
	cur := rs.chapterIdx.Peek()
	if cur+1 >= len(chs) {
		rs.stopAutoRead()
		return false
	}
	rs.load(cur+1, 0, false, false, rs.shownNextChapter())
	rs.scrollState.ScrollTo(0, 0)
	rs.auto.progress.Set(0)
	rs.auto.rem = 0
	return true
}

func (rs *readerState) autoTurnNextSpread() {
	lay := rs.currentLayout()
	if lay == nil || len(lay.Pages) == 0 {
		rs.stopAutoRead()
		return
	}
	next := rs.alignSpreadIndex(rs.pageIdx.Peek()) + rs.spreadStep()
	if next < len(lay.Pages) {
		rs.pageIdx.Set(next)
		rs.charPos.Set(lay.Pages[next].StartUTF16)
		rs.persistProgress()
		return
	}
	rs.autoAdvanceChapter()
}

func (rs *readerState) changeAutoReadSpeed(delta int) {
	rs.noteReaderInput()
	rs.showAutoPanel()
	rs.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.AutoReadSpeed = min(max(p.AutoReadSpeed+delta, autoReadMinSpeed), autoReadMaxSpeed)
		return p
	})
}

// autoReveal returns the spread that page-sweep auto reading is revealing and
// how much of the view's height it covers. The height is 0 when nothing shows.
// On the last spread of a chapter next is past the pages: autoRevealChapter
// gives the chapter whose first spread shows.
func (rs *readerState) autoReveal(lay *typeset.ChapterLayout, viewH float32) (next int, h float32) {
	if rs.auto == nil || !rs.auto.running.Peek() || rs.app.prefs.Peek().ScrollMode {
		return 0, 0
	}
	h = float32(min(max(rs.auto.progress.Peek(), 0), 1)) * viewH
	return rs.alignSpreadIndex(rs.pageIdx.Peek()) + rs.spreadStep(), h
}

// drawAutoSweep draws spread cur with spread next revealed over its top h
// points and an accent line between them, matching Android's non-e-ink
// AutoPager.onDraw. Only the visible part of each spread is drawn.
func (rs *readerState) drawAutoSweep(p *myui.Painter, r myui.Rect, lay *typeset.ChapterLayout, cur, next int, h, leftX, bodyTopY float32, rt ReaderTheme) {
	nextLay := lay
	if next >= len(lay.Pages) {
		ch, _ := rs.autoRevealChapter(lay, r.H)
		if ch == nil {
			// Nothing follows, so nothing is uncovered: the time for the page
			// runs out unseen.
			rs.drawSpreadAt(p, r, lay, cur, leftX, bodyTopY, rt)
			return
		}
		nextLay, next = ch.lay, 0
	}
	p.Clip(myui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}, 0, func() {
		rs.drawSpreadAt(p, r, nextLay, next, leftX, bodyTopY, rt)
	})
	p.Clip(myui.Rect{X: r.X, Y: r.Y + h, W: r.W, H: r.H - h}, 0, func() {
		rs.drawSpreadAt(p, r, lay, cur, leftX, bodyTopY, rt)
	})
	p.Fill(myui.Rect{X: r.X, Y: r.Y + h - 1, W: r.W, H: 2}, s.Palette.Accent, 0)
}

func (a *App) readerAutoReadPanel() myui.Element {
	rs := a.reader
	panelBtn := func(visible, label string, onClick func()) myui.Element {
		el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
			s.Grow(1), s.MinWidth(0), s.MinHeight(38), s.Padding(6, 8),
			s.Radius(kit.RadiusPill), s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				rt := readerThemeGet(a)
				return s.Of(
					s.Background(rt.FG.Alpha(0.08)), s.TextColor(rt.FG),
					s.Hover(s.Background(rt.FG.Alpha(0.14))),
					s.Pressed(s.Background(rt.FG.Alpha(0.2))),
				)
			}),
		)
		el.Children(func() {
			myui.Text(visible).Style(s.FontSize(13), s.SingleLine(true), s.Dynamic(func() s.Attr {
				return s.TextColor(readerThemeGet(a).FG)
			}))
		})
		return el
	}
	panel := myui.Column().Label(locales.RlAutoPanelLabel()).Style(
		s.Position(s.Absolute), s.Bottom(16), s.Left(12), s.Right(12), s.ZIndex(12), s.Gap(8),
		s.Padding(10, 14), s.Radius(kit.Radius2XL),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			return s.Of(
				s.Background(rt.BarBG), s.TextColor(rt.FG),
				s.BorderWidth(1), s.BorderColor(rt.Muted.Alpha(0.35)),
				s.Shadow(s.BoxShadow{Y: -2, Blur: 14, Color: s.RGBA(0, 0, 0, 0.22)}),
			)
		}),
	)
	panel.Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			panelBtn(locales.RlAutoSlower(), locales.RlAutoSlower(), func() { rs.changeAutoReadSpeed(1) })
			myui.Text(func() string {
				return locales.RlAutoSpeedValue(strconv.Itoa(a.prefs.Get().AutoReadSpeed))
			}).Style(s.FontSize(13), s.NoShrink(true), s.Dynamic(func() s.Attr {
				return s.TextColor(readerThemeGet(a).FG)
			}))
			panelBtn(locales.RlAutoFaster(), locales.RlAutoFaster(), func() { rs.changeAutoReadSpeed(-1) })
		})
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			panelBtn(locales.ReaderToc(), locales.RlAutoPanelToc(), func() {
				rs.noteReaderInput()
				rs.showTOC.Set(true)
			})
			panelBtn(locales.ReaderMenu(), locales.RlAutoPanelMenu(), func() {
				rs.noteReaderInput()
				rs.showMenu.Set(true)
			})
			panelBtn(locales.RlAutoStop(), locales.RlAutoStop(), func() {
				rs.stopAutoRead()
			})
		})
	})
	return panel
}
