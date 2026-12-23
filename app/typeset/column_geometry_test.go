package typeset

import (
	"fmt"
	"testing"
)

func TestSpreadColumnHitAndSelection(t *testing.T) {
	var body string
	for i := range 30 {
		body += fmt.Sprintf("第%02d行：山路蜿蜒而上，雾气从谷底漫起，远处传来钟声，老人提灯而行。\n", i)
	}
	cfg := Config{Width: 220, Height: 160, FontSize: 18, LineHeight: 1.6, ParaGap: 8, IndentChars: 2}
	lay := Layout("双页标题", body, cfg)
	if len(lay.Pages) < 2 {
		t.Fatalf("need at least 2 half-pages, got %d", len(lay.Pages))
	}
	const colStep = 260
	left := lay.Pages[0].Lines
	right := lay.Pages[1].Lines
	lines := make([]Line, 0, len(left)+len(right))
	for _, l := range left {
		l.X = 0
		lines = append(lines, l)
	}
	for _, l := range right {
		l.X = colStep
		lines = append(lines, l)
	}

	// Find a body line on each half-page and probe inside its text area.
	var leftLine, rightLine *Line
	for i := range lines {
		l := &lines[i]
		if l.IsTitle || l.IsImage || l.Layout == nil || l.LineIndex < 0 || l.LineIndex >= len(l.Layout.Lines) {
			continue
		}
		if l.X == 0 && leftLine == nil {
			leftLine = l
		}
		if l.X == colStep && rightLine == nil {
			rightLine = l
		}
	}
	if leftLine == nil || rightLine == nil {
		t.Fatal("missing body lines in one of the columns")
	}

	// y relative to lines top: use middle of each line.
	rx, ry := float32(colStep+20), rightLine.Y+rightLine.Height/2
	rpos, ok := lay.HitTest(lines, rx, ry)
	if !ok {
		t.Fatal("HitTest on right column failed")
	}
	cpos, ok := lay.HitCharacter(lines, rx, ry)
	if !ok || cpos < lay.Pages[1].StartUTF16 || cpos > lay.Pages[1].EndUTF16 {
		t.Fatalf("right column HitCharacter pos = %d (ok=%v), want in page 1", cpos, ok)
	}
	p0End := lay.Pages[0].EndUTF16
	if rpos < lay.Pages[1].StartUTF16 || rpos > lay.Pages[1].EndUTF16 {
		t.Fatalf("right column hit pos = %d, want within [%d, %d] (page0 end %d)", rpos, lay.Pages[1].StartUTF16, lay.Pages[1].EndUTF16, p0End)
	}
	lpos, ok := lay.HitTest(lines, 10, leftLine.Y+leftLine.Height/2)
	if !ok || lpos >= p0End {
		t.Fatalf("left column hit pos = %d (ok=%v), want < page0 end %d", lpos, ok, p0End)
	}

	// Selection spanning the seam produces rects in both columns, right ones
	// shifted by colStep (>= colStep) and left ones before it.
	rects := lay.SelectionRects(lines, lay.Pages[0].EndUTF16-4, lay.Pages[1].StartUTF16+8)
	if len(rects) == 0 {
		t.Fatal("no selection rects across spread seam")
	}
	hasLeft, hasRight := false, false
	for _, r := range rects {
		if r.X < colStep {
			hasLeft = true
		} else {
			hasRight = true
		}
	}
	if !hasLeft || !hasRight {
		t.Fatalf("selection rects missing a column: %+v", rects)
	}
}

func TestSpreadImageHitUsesColumnX(t *testing.T) {
	lines := []Line{
		{IsImage: true, X: 260, Y: 10, ImageX: 12, ImageW: 40, ImageH: 30, ImageSrc: "right.png"},
		{Y: 10, X: 260, InlineImages: []InlineImage{{Src: "inline.png", X: 60, Y: 2, W: 16, H: 16}}},
	}
	if l := HitImage(lines, 20, 20); l != nil {
		t.Fatalf("left column probe hit right page image: %+v", l)
	}
	if l := HitImage(lines, 280, 20); l == nil || l.ImageSrc != "right.png" {
		t.Fatalf("right column image miss: %+v", l)
	}
	if im := InlineImageAt(lines, 75, 15); im != nil {
		t.Fatalf("left column probe hit right page inline image: %+v", im)
	}
	if im := InlineImageAt(lines, 325, 20); im == nil || im.Src != "inline.png" {
		t.Fatalf("right column inline image miss: %+v", im)
	}
}
