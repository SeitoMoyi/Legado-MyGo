package ui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/locales"
)

// Android's pageAnim values; simulation (2) and scroll (3) are not offered and
// behave as cover.
const (
	pageAnimCover = 0
	pageAnimSlide = 1
	pageAnimNone  = 4
)

const (
	pageTurnDuration   = 270 * time.Millisecond
	pageTouchSlop      = 10
	pageMouseSlop      = 24
	pageTurnFinishFrac = 0.25
	pageFlingVelocity  = 450 // DIPs/s toward the turn
	pageFlingBackVel   = 800 // DIPs/s back toward the starting page
	pageHoldStillLimit = 120 * time.Millisecond
	pageAnimShadowW    = 28
)

func (p ReaderPrefs) pageAnimMode() int {
	switch p.PageAnim {
	case pageAnimCover, pageAnimSlide, pageAnimNone:
		return p.PageAnim
	default:
		return pageAnimCover
	}
}

// pageTurnAnim holds only what an animated turn draws. The logical position is
// committed once when a turn is taken (turnPage at once, a finished drag on
// release); a cancelled drag never commits anything.
type pageTurnAnim struct {
	active      bool
	dragging    bool
	settling    bool
	pointerDown bool

	dir      int // +1 next spread, -1 previous spread
	from     int // spread start the finger or turn starts from
	to       int // spread start being entered
	progress float32
	viewW    float32

	animFrom float32
	animTo   float32
	startAt  time.Time
	duration time.Duration

	downX, downY float32
	lastX        float32
	lastMoveAt   time.Time
	velX         float32 // DIPs/s, smoothed
	hadDrag      bool    // page drag engaged during this press

	loop    *myui.FrameLoop
	repaint func()
}

func newPageTurnAnim() *pageTurnAnim {
	return &pageTurnAnim{}
}

func (rs *readerState) now() time.Time {
	if c := rs.app.currentUIContext(); c != nil {
		return c.Now()
	}
	return time.Now()
}

func (rs *readerState) pageTurnAnimEnabled() bool {
	prefs := rs.app.prefs.Peek()
	if prefs.ScrollMode || prefs.pageAnimMode() == pageAnimNone {
		return false
	}
	if rs.auto != nil && rs.auto.running.Peek() {
		return false
	}
	if c := rs.app.currentUIContext(); c != nil && c.Preferences().ReduceMotion {
		return false
	}
	return true
}

func (rs *readerState) stopPageAnim() {
	a := rs.anim
	if a == nil {
		return
	}
	a.active, a.dragging, a.settling = false, false, false
	a.pointerDown, a.hadDrag, a.progress = false, false, 0
	if a.loop != nil {
		a.loop.Stop()
	}
	if a.repaint != nil {
		a.repaint()
	}
}

func (rs *readerState) commitSpread(lay *typeset.ChapterLayout, spread int) {
	if lay == nil || spread < 0 || spread >= len(lay.Pages) {
		return
	}
	rs.pageIdx.Set(spread)
	rs.charPos.Set(lay.Pages[spread].StartUTF16)
	rs.persistProgress()
}

func (rs *readerState) ensurePageAnimLoop() {
	a := rs.anim
	if a == nil {
		return
	}
	if a.loop == nil {
		if !a.dragging {
			// Surface is not mounted to animate on: show the resting page.
			rs.stopPageAnim()
		}
		return
	}
	if !a.loop.Running() {
		a.loop.Start()
	}
}

// startSpreadTurn commits the turn and animates from the from spread to to.
func (rs *readerState) startSpreadTurn(lay *typeset.ChapterLayout, from, to int, now time.Time) {
	if lay == nil || from < 0 || to < 0 || from >= len(lay.Pages) || to >= len(lay.Pages) {
		return
	}
	rs.commitSpread(lay, to)
	dir := 1
	if to < from {
		dir = -1
	}
	rs.beginSettle(from, to, dir, 0, 1, now)
}

// beginSettle eases progress from animFrom to animTo without changing position.
func (rs *readerState) beginSettle(from, to, dir int, progress, target float32, now time.Time) {
	a := rs.anim
	dist := float32(math.Abs(float64(target - progress)))
	dur := time.Duration(float64(pageTurnDuration) * float64(dist))
	dur = min(max(dur, 90*time.Millisecond), pageTurnDuration)
	if dist <= 0.001 {
		a.progress = target
		a.active, a.dragging, a.settling, a.hadDrag = false, false, false, false
		if a.loop != nil {
			a.loop.Stop()
		}
		if a.repaint != nil {
			a.repaint()
		}
		return
	}
	a.from, a.to, a.dir = from, to, dir
	a.progress = progress
	a.animFrom, a.animTo = progress, target
	a.startAt, a.duration = now, dur
	a.settling, a.active = true, true
	a.dragging, a.hadDrag = false, false
	if a.repaint != nil {
		a.repaint()
	}
	rs.ensurePageAnimLoop()
}

func (rs *readerState) stepPageTurn(now time.Time) bool {
	a := rs.anim
	if a == nil || !a.active || a.dragging || !a.settling {
		return false
	}
	dur := a.duration
	if dur <= 0 {
		dur = pageTurnDuration
	}
	u := float32(now.Sub(a.startAt)) / float32(dur)
	if u >= 1 {
		a.progress = a.animTo
		a.active, a.settling = false, false
		if a.repaint != nil {
			a.repaint()
		}
		return false
	}
	if u > 0 {
		inv := 1 - u
		u = 1 - inv*inv*inv
	}
	a.progress = a.animFrom + (a.animTo-a.animFrom)*u
	if a.repaint != nil {
		a.repaint()
	}
	return true
}

func (rs *readerState) pageAnimPointerDown(c *myui.Context, e myui.PointerEvent) {
	if e.Button != 0 {
		return
	}
	prefs := rs.app.prefs.Peek()
	if prefs.ScrollMode || prefs.pageAnimMode() == pageAnimNone || rs.showMenu.Peek() {
		return
	}
	a := rs.anim
	if a == nil {
		return
	}
	// Touching during a turn finishes it at once: its page is already committed.
	if a.settling {
		rs.stopPageAnim()
	}
	a.pointerDown = true
	a.downX, a.downY = e.X, e.Y
	a.lastX = e.X
	a.lastMoveAt = c.Now()
	a.velX = 0
	a.hadDrag = false
}

func (rs *readerState) pageAnimPointerMove(c *myui.Context, e myui.PointerEvent) {
	a := rs.anim
	if a == nil || !a.pointerDown {
		return
	}
	if !rs.pageTurnAnimEnabled() {
		if a.dragging {
			rs.stopPageAnim()
		}
		return
	}
	if rs.showMenu.Peek() || rs.sel.active.Peek() || rs.sel.dragMode != selDragNone || rs.sel.longPressed {
		if a.dragging {
			rs.stopPageAnim()
		}
		return
	}
	lay := rs.currentLayout()
	viewW := a.viewW
	if viewW <= 0 {
		viewW = c.Size().Peek().Width
	}
	if lay == nil || len(lay.Pages) == 0 || viewW <= 0 {
		return
	}
	slop := float32(pageTouchSlop)
	if e.Pointer == myui.PointerMouse {
		slop = pageMouseSlop
	}
	dx, dy := e.X-a.downX, e.Y-a.downY
	if !a.dragging {
		if math.Abs(float64(dx)) < float64(slop) || math.Abs(float64(dx)) <= math.Abs(float64(dy)) {
			return
		}
	}
	dir := a.dir
	if dx < 0 {
		dir = 1
	} else if dx > 0 {
		dir = -1
	}
	from := rs.alignSpreadIndex(rs.pageIdx.Peek())
	to := from + dir*rs.spreadStep()
	if to < 0 || to >= len(lay.Pages) {
		// Chapter edges never animate: leave no page movement for a chapter turn.
		if a.dragging {
			a.dragging, a.active, a.progress = false, false, 0
			if a.repaint != nil {
				a.repaint()
			}
		}
		return
	}
	now := c.Now()
	if dt := now.Sub(a.lastMoveAt); dt > 0 {
		instVel := (e.X - a.lastX) / float32(dt.Seconds())
		if a.dragging {
			a.velX = 0.5*a.velX + 0.5*instVel
		} else {
			a.velX = instVel
		}
	}
	a.lastX, a.lastMoveAt = e.X, now

	a.dragging, a.active, a.settling = true, true, false
	a.hadDrag = true
	a.dir, a.from, a.to = dir, from, to
	a.progress = min(max(float32(math.Abs(float64(dx)))/viewW, 0), 1)
	if a.repaint != nil {
		a.repaint()
	}
}

// pageAnimPointerUp finishes or cancels a page drag. It reports whether the
// release belongs to the page drag, so tap zones and swipe do not fire too.
func (rs *readerState) pageAnimPointerUp(c *myui.Context, e myui.PointerEvent) bool {
	a := rs.anim
	if a == nil || !a.pointerDown {
		return false
	}
	a.pointerDown = false
	if !a.dragging {
		had := a.hadDrag
		a.hadDrag = false
		return had
	}
	a.dragging = false
	lay := rs.currentLayout()
	if lay == nil || a.to < 0 || a.to >= len(lay.Pages) {
		rs.stopPageAnim()
		return true
	}
	now := c.Now()
	velX := a.velX
	if now.Sub(a.lastMoveAt) > pageHoldStillLimit {
		velX = 0
	}
	fdir := float32(a.dir)
	turnVel := -velX * fdir
	backVel := velX * fdir
	finish := turnVel > pageFlingVelocity || (a.progress >= pageTurnFinishFrac && backVel < pageFlingBackVel)

	if finish {
		rs.resetAutoReadProgress()
		rs.commitSpread(lay, a.to)
	}
	if !rs.pageTurnAnimEnabled() {
		// Mode, reduce-motion or auto read changed under the finger: go at once.
		a.active, a.settling, a.progress = false, false, 0
		if a.loop != nil {
			a.loop.Stop()
		}
		if a.repaint != nil {
			a.repaint()
		}
		return true
	}
	target := float32(0)
	if finish {
		target = 1
	}
	rs.beginSettle(a.from, a.to, a.dir, a.progress, target, now)
	return true
}

func (rs *readerState) pageAnimPointerCancel() {
	a := rs.anim
	if a == nil || (!a.pointerDown && !a.dragging) {
		return
	}
	wasDragging := a.dragging
	a.pointerDown, a.hadDrag = false, false
	if !wasDragging || !a.active {
		return
	}
	if !rs.pageTurnAnimEnabled() {
		rs.stopPageAnim()
		return
	}
	a.dragging = false
	rs.beginSettle(a.from, a.to, a.dir, a.progress, 0, rs.now())
}

// drawPageTurn draws an in-flight turn or drag and reports whether it drew.
func (rs *readerState) drawPageTurn(p *myui.Painter, r myui.Rect, lay *typeset.ChapterLayout, prefs ReaderPrefs, bodyTopY float32, rt ReaderTheme) bool {
	a := rs.anim
	if a == nil || !a.active || a.from < 0 || a.to < 0 || a.from >= len(lay.Pages) || a.to >= len(lay.Pages) || a.from == a.to {
		return false
	}
	if r.W <= 0 {
		return false
	}
	// The sheet that moves is the whole window, as readerBackground draws it:
	// under the status bar too, with the picture in the same place and size.
	sheet := r
	if c := rs.app.currentUIContext(); c != nil {
		in := c.SafeArea().Peek()
		sheet = myui.Rect{X: r.X - in.Left, Y: r.Y - in.Top, W: r.W + in.Left + in.Right, H: r.H + in.Top + in.Bottom}
	}
	a.viewW = sheet.W
	leftX := r.X + prefs.MarginX
	t := min(max(a.progress, 0), 1)
	mode := prefs.pageAnimMode()

	drawOne := func(spread int, dx float32) {
		p.Transform(myui.Translation(dx, 0), func() {
			// Unshifted rect inside the transform moves and clips with the page.
			p.Clip(sheet, 0, func() {
				p.Fill(sheet, rt.BG, 0)
				rs.drawBgImage(p, sheet, rt)
				rs.drawSpreadAt(p, r, lay, spread, leftX, bodyTopY, rt)
				rs.app.drawSpreadChrome(p, r, prefs, lay, spread, rt)
			})
		})
	}

	var edge float32
	p.Clip(sheet, 0, func() {
		if mode == pageAnimSlide {
			fromDx := -t * float32(a.dir) * sheet.W
			toDx := (1 - t) * float32(a.dir) * sheet.W
			drawOne(a.from, fromDx)
			drawOne(a.to, toDx)
			return
		}
		// Cover: the covering page sits on top of the page it uncovers.
		if a.dir > 0 {
			edge = (1 - t) * sheet.W
			drawOne(a.to, 0)
			drawOne(a.from, -t*sheet.W)
		} else {
			edge = t * sheet.W
			drawOne(a.from, 0)
			drawOne(a.to, -(1-t)*sheet.W)
		}
		if edge > 0.5 && edge < sheet.W-0.5 {
			p.FillGradient(myui.Rect{X: sheet.X + edge, Y: sheet.Y, W: pageAnimShadowW, H: sheet.H}, myui.LinearGradient{
				From:  s.RGBA(0, 0, 0, 0.42),
				To:    s.RGBA(0, 0, 0, 0),
				Angle: 90,
			}, 0)
		}
	})
	return true
}

func (a *App) drawSpreadChrome(p *myui.Painter, r myui.Rect, prefs ReaderPrefs, lay *typeset.ChapterLayout, pgIdx int, rt ReaderTheme) {
	rs := a.reader
	leftX := r.X + prefs.MarginX
	topHeaderY := r.Y + 6
	// Top subtle header (chapter title)
	header := func(title string) {
		if title == "" {
			return
		}
		hdr := p.ShapeText(title, s.Of(s.FontSize(11), s.Font(a.readerHeaderFont(prefs))), max(r.W-2*prefs.MarginX-80, 60))
		p.Text(hdr, leftX, topHeaderY, rt.Muted)
	}
	if next, h := rs.autoRevealChapter(lay, r.H); next != nil {
		p.Clip(myui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}, 0, func() { header(next.title()) })
		p.Clip(myui.Rect{X: r.X, Y: r.Y + h, W: r.W, H: r.H - h}, 0, func() { header(rs.chapterTitlePeek()) })
	} else {
		header(rs.chapterTitlePeek())
	}
	if rs.fromCache.Peek() {
		badge := p.ShapeText(locales.ReaderOfflineCache(), s.FontSize(10), 0)
		p.Text(badge, r.X+r.W-prefs.MarginX-badge.Width, topHeaderY+1, rt.Muted)
	}

	// Bottom footer (page progress & chapter progress)
	totalChs := len(rs.chapters.Peek())
	chNum := rs.chapterIdx.Peek() + 1
	pageNum, pageTotal := rs.pageFooterNumbers(lay, pgIdx)
	footerText := locales.ReaderPageChapterProgress(pageNum, pageTotal, chNum, totalChs)
	foot := p.ShapeText(footerText, s.FontSize(11), 0)
	p.Text(foot, r.X+r.W-prefs.MarginX-foot.Width, r.Y+r.H-20, rt.Muted)
}
