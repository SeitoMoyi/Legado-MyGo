package ui

import (
	"math"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/app/typeset"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

const (
	selDragNone = iota
	selDragStart
	selDragEnd
	selDragExtend
)

const (
	longPressDelay  = 500 * time.Millisecond
	selHandleRadius = 24 // touch radius of the two selection handles
)

// selectionState is the reader's text selection. Its pointer fields are
// touched only on the UI goroutine.
type selectionState struct {
	active   *myui.Signal[bool]
	start    *myui.Signal[int]
	end      *myui.Signal[int]
	dragging *myui.Signal[bool]
	// capture shows the layer that takes a finger's drag from the scroll
	// view while it selects (selectionDragLayer).
	capture *myui.Signal[bool]

	pressing        bool
	longPressed     bool
	moved           bool
	swipeCandidate  bool
	insideSelection bool
	pressX, pressY  float32
	pressCancel     func()
	dragMode        int
	wordStart       int
	wordEnd         int
	// originX and originY are where the reading surface is in the window.
	originX, originY float32
	// handOver is the drag a canceled press was making, for the drag layer
	// to go on with.
	handOver int
}

func newSelectionState() *selectionState {
	return &selectionState{
		active:   myui.NewSignal(false),
		start:    myui.NewSignal(0),
		end:      myui.NewSignal(0),
		dragging: myui.NewSignal(false),
		capture:  myui.NewSignal(false),
	}
}

func (rs *readerState) clearSelection() {
	sel := rs.sel
	if sel == nil {
		return
	}
	sel.cancelPressTimer()
	sel.pressing = false
	sel.longPressed = false
	sel.moved = false
	sel.swipeCandidate = false
	sel.insideSelection = false
	sel.dragMode = selDragNone
	sel.handOver = selDragNone
	sel.capture.Set(false)
	sel.dragging.Set(false)
	sel.active.Set(false)
	sel.start.Set(0)
	sel.end.Set(0)
}

func (sel *selectionState) cancelPressTimer() {
	if sel.pressCancel != nil {
		sel.pressCancel()
		sel.pressCancel = nil
	}
}

func (rs *readerState) setSelection(start, end int) {
	body := rs.chapterBody.Peek()
	total := typeset.UTF16Len(body)
	if start > end {
		start, end = end, start
	}
	start = min(max(start, 0), total)
	end = min(max(end, 0), total)
	if start == end {
		return
	}
	rs.sel.start.Set(start)
	rs.sel.end.Set(end)
	rs.sel.active.Set(true)
}

func (rs *readerState) selectionText() string {
	if rs.sel == nil || !rs.sel.active.Peek() {
		return ""
	}
	return text.StripImageTags(typeset.TextRange(rs.chapterBody.Peek(), rs.sel.start.Peek(), rs.sel.end.Peek()))
}

// selectionLines returns the lines selection may cover and the offset of the
// content origin in view coordinates. Paged selection stays within the
// current page; scroll selection may span the chapter.
func (rs *readerState) selectionLines(prefs ReaderPrefs) (lay *typeset.ChapterLayout, lines []typeset.Line, originX, originY float32) {
	lay = rs.currentLayout()
	if lay == nil {
		return nil, nil, 0, 0
	}
	if prefs.ScrollMode {
		return lay, lay.ScrollLines, prefs.MarginX, scrollTextTop(prefs) - rs.scrollState.Y()
	}
	pgIdx := rs.alignSpreadIndex(min(max(rs.pageIdx.Peek(), 0), len(lay.Pages)-1))
	return lay, rs.spreadLines(lay, pgIdx), prefs.MarginX, prefs.MarginY + 26
}

// utf16AtViewPoint maps a pointer in reading-surface coordinates to a UTF-16
// offset in the shown chapter.
func (rs *readerState) utf16AtViewPoint(px, py float32, prefs ReaderPrefs) (int, bool) {
	lay, lines, originX, originY := rs.selectionLines(prefs)
	if lay == nil {
		return 0, false
	}
	return lay.HitTest(lines, px-originX, py-originY)
}

// selectionViewRects returns the highlighted rectangles in reading-surface
// coordinates.
func (rs *readerState) selectionViewRects(prefs ReaderPrefs, viewH float32) []myui.Rect {
	if rs.sel == nil || !rs.sel.active.Peek() {
		return nil
	}
	lay, lines, originX, originY := rs.selectionLines(prefs)
	if lay == nil {
		return nil
	}
	rects := lay.SelectionRects(lines, rs.sel.start.Peek(), rs.sel.end.Peek())
	out := make([]myui.Rect, 0, len(rects))
	for _, rc := range rects {
		out = append(out, myui.Rect{X: originX + rc.X, Y: originY + rc.Y, W: rc.W, H: rc.H})
	}
	return out
}

// selectionHandlePoints returns the knob centers of the start and end
// handles in reading-surface coordinates.
func (rs *readerState) selectionHandlePoints(prefs ReaderPrefs, viewH float32) (start, end myui.Point, ok bool) {
	rects := rs.selectionViewRects(prefs, viewH)
	if len(rects) == 0 {
		return start, end, false
	}
	first, last := rects[0], rects[len(rects)-1]
	start = myui.Point{X: first.X - 4, Y: first.Y + first.H + 8}
	end = myui.Point{X: last.X + last.W + 4, Y: last.Y + last.H + 8}
	return start, end, true
}

func pointInRects(p myui.Point, rects []myui.Rect, pad float32) bool {
	for _, r := range rects {
		if p.X >= r.X-pad && p.X <= r.X+r.W+pad && p.Y >= r.Y-pad && p.Y <= r.Y+r.H+pad {
			return true
		}
	}
	return false
}

func nearPoint(a, b myui.Point, radius float32) bool {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y)) <= float64(radius)
}

// wordAt starts a word selection at a view point. It reports whether there
// was text under the point.
func (rs *readerState) wordAt(px, py float32, prefs ReaderPrefs) bool {
	lay, lines, originX, originY := rs.selectionLines(prefs)
	if lay == nil {
		return false
	}
	pos, ok := lay.HitCharacter(lines, px-originX, py-originY)
	if !ok {
		return false
	}
	body := rs.chapterBody.Peek()
	start, end := typeset.WordRange(body, pos)
	if end <= start {
		if start < typeset.UTF16Len(body) {
			end = start + 1
		} else {
			return false
		}
	}
	rs.sel.wordStart, rs.sel.wordEnd = start, end
	rs.setSelection(start, end)
	return true
}

func (rs *readerState) extendSelectionToView(px, py float32, prefs ReaderPrefs) {
	pos, ok := rs.utf16AtViewPoint(px, py, prefs)
	if !ok {
		return
	}
	sel := rs.sel
	switch {
	case pos < sel.wordStart:
		rs.setSelection(pos, sel.wordEnd)
	case pos > sel.wordEnd:
		rs.setSelection(sel.wordStart, pos)
	default:
		rs.setSelection(sel.wordStart, sel.wordEnd)
	}
}

func (rs *readerState) selectionPointerDown(c *myui.Context, e myui.PointerEvent, prefs ReaderPrefs, viewH float32) {
	if e.Button != 0 {
		return
	}
	rs.noteReaderInput()
	sel := rs.sel
	sel.cancelPressTimer()
	sel.pressing = true
	sel.longPressed = false
	sel.moved = false
	sel.swipeCandidate = false
	sel.insideSelection = false
	sel.dragMode = selDragNone
	sel.pressX, sel.pressY = e.X, e.Y
	sel.originX, sel.originY = e.Window.X-e.X, e.Window.Y-e.Y
	p := myui.Point{X: e.X, Y: e.Y}
	if sel.active.Peek() {
		rects := rs.selectionViewRects(prefs, viewH)
		if start, end, ok := rs.selectionHandlePoints(prefs, viewH); ok {
			if nearPoint(p, start, selHandleRadius) {
				sel.dragMode = selDragStart
				sel.dragging.Set(true)
				sel.capture.Set(true)
				return
			}
			if nearPoint(p, end, selHandleRadius) {
				sel.dragMode = selDragEnd
				sel.dragging.Set(true)
				sel.capture.Set(true)
				return
			}
		}
		sel.insideSelection = pointInRects(p, rects, 4)
	}
	sel.pressCancel = c.After(longPressDelay, func() {
		sel.pressCancel = nil
		if !sel.pressing || sel.moved {
			return
		}
		prefs := rs.app.prefs.Peek()
		if !rs.wordAt(sel.pressX, sel.pressY, prefs) {
			return
		}
		sel.longPressed = true
		sel.dragging.Set(true)
		sel.capture.Set(true)
	})
}

func (rs *readerState) selectionPointerMove(e myui.PointerEvent, prefs ReaderPrefs, paged bool) {
	sel := rs.sel
	if !sel.pressing {
		return
	}
	dx, dy := e.X-sel.pressX, e.Y-sel.pressY
	if math.Hypot(float64(dx), float64(dy)) >= 8 {
		sel.cancelPressTimer()
		sel.moved = true
	}
	mouse := e.Pointer == myui.PointerMouse
	switch sel.dragMode {
	case selDragStart, selDragEnd:
		rs.moveSelectionHandle(e.X, e.Y, prefs)
		return
	case selDragExtend:
		rs.extendSelectionToView(e.X, e.Y, prefs)
		return
	}
	if sel.longPressed {
		sel.dragMode = selDragExtend
		rs.extendSelectionToView(e.X, e.Y, prefs)
		return
	}
	if !mouse || !sel.moved || sel.swipeCandidate {
		return
	}
	// A desktop mouse drag selects directly, except a horizontal drag in
	// paged mode, which stays a page swipe.
	if paged && math.Abs(float64(dx)) > math.Abs(float64(dy)) && math.Abs(float64(dx)) >= 24 {
		sel.swipeCandidate = true
		return
	}
	if !rs.wordAt(sel.pressX, sel.pressY, prefs) {
		return
	}
	sel.longPressed = true
	sel.dragMode = selDragExtend
	sel.dragging.Set(true)
	rs.extendSelectionToView(e.X, e.Y, prefs)
}

func (rs *readerState) moveSelectionHandle(px, py float32, prefs ReaderPrefs) {
	pos, ok := rs.utf16AtViewPoint(px, py, prefs)
	if !ok {
		return
	}
	sel := rs.sel
	start, end := sel.start.Peek(), sel.end.Peek()
	body := rs.chapterBody.Peek()
	total := typeset.UTF16Len(body)
	pos = min(max(pos, 0), total)
	if sel.dragMode == selDragStart {
		fixed := end
		if pos < fixed {
			rs.setSelection(pos, fixed)
		} else if pos > fixed {
			rs.setSelection(fixed, pos)
			sel.dragMode = selDragEnd
		} else {
			rs.setSelection(max(0, fixed-1), fixed)
		}
		return
	}
	fixed := start
	if pos > fixed {
		rs.setSelection(fixed, pos)
	} else if pos < fixed {
		rs.setSelection(pos, fixed)
		sel.dragMode = selDragStart
	} else {
		rs.setSelection(fixed, min(total, fixed+1))
	}
}

// selectionPointerUp handles the release and reports whether the selection
// consumed the gesture, so tap areas and page swipes do not also fire.
func (rs *readerState) selectionPointerUp(prefs ReaderPrefs, viewH float32) bool {
	sel := rs.sel
	if !sel.pressing {
		return false
	}
	sel.cancelPressTimer()
	sel.pressing = false
	sel.capture.Set(false)
	handled := sel.dragMode != selDragNone || sel.longPressed
	if handled {
		sel.dragMode = selDragNone
		sel.longPressed = false
		sel.dragging.Set(false)
		return true
	}
	if sel.active.Peek() {
		if !sel.insideSelection {
			rs.clearSelection()
		} else {
			sel.dragging.Set(false)
		}
		return true
	}
	return false
}

func (rs *readerState) selectionPointerCancel() {
	sel := rs.sel
	if sel == nil {
		return
	}
	sel.cancelPressTimer()
	if sel.capture.Peek() {
		// Either the drag layer takes the finger now, in this same event, or
		// the system took it away and the layer has to go.
		sel.handOver = sel.dragMode
		if sel.longPressed && sel.handOver == selDragNone {
			sel.handOver = selDragExtend
		}
		rs.app.post(func() {
			if sel.handOver != selDragNone || !sel.pressing {
				sel.handOver = selDragNone
				sel.capture.Set(false)
			}
		})
	}
	sel.pressing = false
	sel.longPressed = false
	sel.moved = false
	sel.swipeCandidate = false
	sel.dragMode = selDragNone
	if sel.active.Peek() {
		sel.dragging.Set(false)
	}
}

// selectionDragLayer lies over the text while a finger selects in scroll
// mode. The scroll view takes a finger that goes down, so this layer, which
// follows a finger both ways, takes it instead: the finger's press moves from
// the surface (PointerCancel there) to the layer (PointerPress here).
func (a *App) selectionDragLayer() {
	c := myui.Current()
	rs := a.reader
	sel := rs.sel
	myui.Box().Label(locales.ReaderSelectionDragLayer()).OnPointer(func(e myui.PointerEvent) {
		prefs := a.prefs.Peek()
		switch e.Kind {
		case myui.PointerPress:
			if sel.handOver == selDragNone {
				return
			}
			sel.dragMode, sel.handOver = sel.handOver, selDragNone
			sel.pressing, sel.longPressed, sel.moved = true, true, true
			sel.dragging.Set(true)
		case myui.PointerMove:
			e.X, e.Y = e.Window.X-sel.originX, e.Window.Y-sel.originY
			rs.selectionPointerMove(e, prefs, false)
		case myui.PointerRelease:
			rs.selectionPointerUp(prefs, c.Size().Peek().Height)
		case myui.PointerCancel:
			rs.selectionPointerCancel()
		}
	}).Draggable(nil, myui.DraggableOptions{Bounds: &myui.Rect{}}).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(0),
		s.ZIndex(5),
		s.Dynamic(func() s.Attr {
			return s.Of(s.Top(rs.scrollState.Y()), s.Height(c.Size().Get().Height))
		}),
	)
}

const (
	selMenuMaxWidth = 312 // the room the menu may take; it is narrower itself
	selMenuHeight   = 48
)

// selectionMenuPos places the room for the floating menu, w wide, near the
// selection but inside the window. align puts the menu at the end of the room
// nearest the selection.
func (rs *readerState) selectionMenuPos(winW, winH float32, prefs ReaderPrefs) (x, y, w float32, align s.Alignment) {
	w = min(selMenuMaxWidth, max(winW-16, 120))
	rects := rs.selectionViewRects(prefs, winH)
	if len(rects) == 0 {
		return 8, 8, w, s.Start
	}
	first, last := rects[0], rects[len(rects)-1]
	x, align = (first.X+last.X+last.W)/2-w/2, s.Center
	if right := winW - w - 8; x > right {
		x, align = right, s.End
	}
	if x < 8 {
		x, align = 8, s.Start
	}
	y = first.Y - selMenuHeight - 14
	if y < 8 {
		y = last.Y + last.H + 28 // below the handles
	}
	if y+selMenuHeight > winH-8 {
		y = max(float32(8), winH-selMenuHeight-8)
	}
	return x, y, w, align
}

func (a *App) readerSelectionOverlay() {
	rs := a.reader
	var canvas myui.Element
	myui.Effect(func() {
		rs.sel.active.Get()
		rs.sel.start.Get()
		rs.sel.end.Get()
		rs.sel.dragging.Get()
		rs.pageIdx.Get()
		rs.layoutVer.Get()
		rs.scrollState.Y()
		a.prefs.Get()
		canvas.Repaint()
	})
	myui.Box().Ref(&canvas).Label(locales.ReaderTextSelection()).PassThrough(true).Style(
		s.Position(s.Absolute),
		s.Top(0),
		s.Left(0),
		s.Right(0),
		s.Bottom(0),
		s.ZIndex(6),
	).Draw(func(p *myui.Painter, r myui.Rect) {
		prefs := a.prefs.Peek()
		rects := rs.selectionViewRects(prefs, r.H)
		if len(rects) == 0 {
			return
		}
		paint := s.Palette.Accent.Alpha(0.32)
		for _, rc := range rects {
			p.Fill(myui.Rect{X: r.X + rc.X, Y: r.Y + rc.Y, W: rc.W, H: rc.H}, paint, 0)
		}
		if start, end, ok := rs.selectionHandlePoints(prefs, r.H); ok {
			accent := s.Palette.Accent
			for _, pt := range []myui.Point{start, end} {
				// A small pin under the selected line: large enough to grab
				// with a finger, with its stem pointing at the selection.
				p.Fill(myui.Rect{X: r.X + pt.X - 1, Y: r.Y + pt.Y - 14, W: 2, H: 14}, accent, 0)
				p.Fill(myui.Rect{X: r.X + pt.X - 6, Y: r.Y + pt.Y, W: 12, H: 12}, accent, 6)
			}
		}
	}).Children(func() {
		myui.Show(func() bool {
			return !rs.sel.dragging.Get() && !rs.showMenu.Get() && !rs.showTOC.Get()
		}, func() {
			a.readerSelectionMenuView()
		})
	})
}

// readerSelectionMenuView is one row with the most used actions; the others are
// behind "⋯".
func (a *App) readerSelectionMenuView() {
	c := myui.Current()
	rs := a.reader
	myui.Row().PassThrough(true).Style(
		s.Position(s.Absolute),
		s.ZIndex(7),
		s.Dynamic(func() s.Attr {
			sz := c.Size().Get()
			x, y, w, align := rs.selectionMenuPos(sz.Width, sz.Height, a.prefs.Peek())
			return s.Of(s.Left(x), s.Top(y), s.Width(w), s.Justify(align))
		}),
	).Children(func() {
		myui.Row().Label(locales.ReaderSelectionActions()).Style(
			s.Background(s.Palette.Surface),
			s.Radius(kit.Radius2XL),
			s.Padding(4),
			s.MinWidth(0),
			s.Align(s.Center),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.2)}),
		).Children(func() {
			selectionMenuButton(locales.ReaderCopy(), func() {
				text := rs.selectionText()
				if text == "" {
					return
				}
				a.cfg.Clipboard(text)
				rs.clearSelection()
				a.Toast(locales.ReaderCopiedSelection(), false)
			}).Label(locales.ReaderCopySelectionLabel())
			selectionMenuButton(locales.ReaderSelectionBookmark(), func() {
				text := rs.selectionText()
				pos := rs.sel.start.Peek()
				rs.clearSelection()
				a.openBookmarkEditorAt(pos, text)
			}).Label(locales.ReaderAddBookmarkForSelectionLabel())
			selectionMenuButton(locales.ReaderDictionary(), func() {
				word := rs.selectionText()
				rs.clearSelection()
				a.openDictDialog(word)
			}).Label(locales.ReaderLookupDictionaryLabel())
			overflowMenu(locales.KitMore(), func(m *myui.Menu) {
				m.Item(locales.ReaderReplaceButton()).OnClick(func() {
					text := rs.selectionText()
					book := rs.book.Peek()
					rs.clearSelection()
					if text == "" || book == nil {
						return
					}
					rule := model.NewReplaceRule()
					rule.Pattern = text
					rule.IsRegex = false
					rule.Scope = book.Name
					rule.ScopeContent = true
					rule.ScopeTitle = false
					a.openReplaceEditor(rule, true)
				})
				m.Item(locales.ContentSearchTitle()).OnClick(func() {
					text := rs.selectionText()
					rs.clearSelection()
					if strings.TrimSpace(text) == "" {
						return
					}
					a.openContentSearch(text, true)
				})
				m.Item(locales.ReaderSearch()).OnClick(func() {
					text := rs.selectionText()
					rs.clearSelection()
					if strings.TrimSpace(text) == "" {
						return
					}
					rs.closeReader()
					a.tab.Set(TabSearch)
					a.applySearchScope("", false)
					a.searchQuery.Set(text)
					a.StartSearch(text)
				})
				m.Item(locales.ReaderBrowserSearch()).OnClick(func() {
					text := rs.selectionText()
					rs.clearSelection()
					if strings.TrimSpace(text) == "" {
						return
					}
					if a.cfg.OpenURL == nil {
						a.Toast(locales.ReaderBrowserUnavailable(), true)
						return
					}
					if err := a.cfg.OpenURL("https://www.baidu.com/s?wd=" + url.QueryEscape(text)); err != nil {
						a.Toast(locales.ReaderOpenBrowserFailed(formatError(err)), true)
					}
				})
			})
		})
	})
}

// selectionMenuButton is a flat button that gets narrower, cutting its label,
// rather than pushing the menu out of a very narrow window.
func selectionMenuButton(label string, onClick func()) myui.Element {
	return kit.Button(label, kit.Ghost, kit.MD, onClick).Style(s.Padding(9, 12), s.MinWidth(0), s.Shrink(1))
}
