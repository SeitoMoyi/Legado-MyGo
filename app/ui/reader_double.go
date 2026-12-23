package ui

import (
	"legado-mygo/app/typeset"

	myui "github.com/egoist/mygo/ui"
)

// doublePageFor mirrors ChapterProvider.upLayout for doubleHorizontalPage.
// "3" uses window width >= 600 for isPad because MyGo does not expose the
// Android tablet flag on every platform.
func doublePageFor(viewW, viewH float32, prefs ReaderPrefs) bool {
	if prefs.ScrollMode || viewW <= 0 || viewH <= 0 {
		return false
	}
	switch prefs.DoublePage {
	case "1":
		return true
	case "2":
		return viewW > viewH
	case "3":
		return viewW > viewH || viewW >= 600
	}
	return false
}

func (rs *readerState) isDoubleLaid() bool {
	return rs.laidDouble
}

// alignSpreadIndex maps a half-page index to the spread's left half-page when
// two-page layout is in use, so pageIdx always points at a spread start.
func (rs *readerState) alignSpreadIndex(pg int) int {
	pg = max(pg, 0)
	if rs.laidDouble {
		pg = pg &^ 1
	}
	return pg
}

func (rs *readerState) pageIndexForUTF16(lay *typeset.ChapterLayout, pos int) int {
	if lay == nil || len(lay.Pages) == 0 {
		return 0
	}
	pg := lay.PageForUTF16(pos)
	return min(rs.alignSpreadIndex(pg), len(lay.Pages)-1)
}

// spreadLines returns the current page's lines, or both half-pages' lines with
// each right-page line offset by Line.X so hit testing and selection rects work
// across the whole spread.
func (rs *readerState) spreadLines(lay *typeset.ChapterLayout, pgIdx int) []typeset.Line {
	if lay == nil || len(lay.Pages) == 0 {
		return nil
	}
	pgIdx = min(max(pgIdx, 0), len(lay.Pages)-1)
	if !rs.laidDouble {
		return lay.Pages[pgIdx].Lines
	}
	start := pgIdx &^ 1
	left := lay.Pages[start].Lines
	var right []typeset.Line
	if start+1 < len(lay.Pages) {
		right = lay.Pages[start+1].Lines
	}
	out := make([]typeset.Line, 0, len(left)+len(right))
	for _, l := range left {
		l.X = 0
		out = append(out, l)
	}
	for _, l := range right {
		l.X = rs.colStep
		out = append(out, l)
	}
	return out
}

// spreadStep is how many half-pages one turn moves.
func (rs *readerState) spreadStep() int {
	if rs.laidDouble {
		return 2
	}
	return 1
}

func (rs *readerState) pageFooterNumbers(lay *typeset.ChapterLayout, pgIdx int) (page, total int) {
	if lay == nil || len(lay.Pages) == 0 {
		return 1, 1
	}
	pgIdx = min(max(pgIdx, 0), len(lay.Pages)-1)
	if rs.laidDouble {
		return pgIdx/2 + 1, (len(lay.Pages) + 1) / 2
	}
	return pgIdx + 1, len(lay.Pages)
}

// drawPageBody draws a single laid-out half-page whose column's text origin is
// colLeftX, clipped horizontally to [clipX, clipX+clipW].
func (rs *readerState) drawPageBody(p *myui.Painter, lay *typeset.ChapterLayout, pgIdx int, colLeftX, bodyTopY, clipX, clipW float32, rt ReaderTheme, r myui.Rect) {
	if lay == nil || pgIdx < 0 || pgIdx >= len(lay.Pages) {
		return
	}
	p.Clip(myui.Rect{X: clipX, Y: r.Y, W: clipW, H: r.H}, 0, func() {
		for _, l := range lay.Pages[pgIdx].Lines {
			if l.IsImage {
				rect := myui.Rect{X: colLeftX + l.ImageX, Y: bodyTopY + l.Y, W: l.ImageW, H: l.ImageH}
				rs.drawImageLine(p, l, rect, rt)
				continue
			}
			if l.Layout == nil || l.LineIndex < 0 || l.LineIndex >= len(l.Layout.Lines) {
				continue
			}
			ln := l.Layout.Lines[l.LineIndex]
			y := bodyTopY + l.Y
			p.Clip(myui.Rect{X: clipX, Y: y, W: clipW, H: ln.Height + 1}, 0, func() {
				p.Text(l.Layout, colLeftX, y-ln.Y, rt.FG)
			})
			drawReadings(p, l, colLeftX, y, rt)
			rs.drawInlineImages(p, l, colLeftX, y, rt)
		}
	})
}

// drawSpreadAt draws the spread whose left half-page is start (or half-page
// start itself when double-page is off).
func (rs *readerState) drawSpreadAt(p *myui.Painter, r myui.Rect, lay *typeset.ChapterLayout, start int, leftX, bodyTopY float32, rt ReaderTheme) {
	start = min(max(start, 0), len(lay.Pages)-1)
	if rs.laidDouble {
		start = start &^ 1
		step := rs.colStep
		if step <= 0 {
			step = r.W / 2
		}
		rs.drawPageBody(p, lay, start, leftX, bodyTopY, r.X, step, rt, r)
		if start+1 < len(lay.Pages) {
			rs.drawPageBody(p, lay, start+1, leftX+step, bodyTopY, r.X+step, r.W-step, rt, r)
		}
		return
	}
	rs.drawPageBody(p, lay, start, leftX, bodyTopY, r.X, r.W, rt, r)
}
