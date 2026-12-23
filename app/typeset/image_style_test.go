package typeset

import (
	"strings"
	"testing"
)

func TestImageStyleBlockSizingAndSinglePage(t *testing.T) {
	body := "前文\n<img src=\"https://a/p.png\" alt=\"图\">\n后文"
	sizeFn := func(src string) (int, int, bool) { return 200, 100, true }

	def := Layout("标题", body, Config{Width: 300, Height: 400, FontSize: 18, ImageSize: sizeFn, ImageStyle: "DEFAULT"})
	dim := findImageLine(def.Pages[0].Lines)
	if dim == nil || !almost(dim.ImageW, 200) || !almost(dim.ImageH, 100) {
		t.Fatalf("DEFAULT box = %+v, want 200x100", dim)
	}

	full := Layout("标题", body, Config{Width: 300, Height: 400, FontSize: 18, ImageSize: sizeFn, ImageStyle: "full"})
	fullImg := findImageLine(full.Pages[0].Lines)
	if fullImg == nil || !almost(fullImg.ImageW, 300) || !almost(fullImg.ImageH, 150) || !almost(fullImg.ImageX, 0) {
		t.Fatalf("FULL box = %+v, want 300x150 at x=0", fullImg)
	}

	single := Layout("", body, Config{Width: 300, Height: 400, FontSize: 18, ImageSize: sizeFn, ImageStyle: "SINGLE"})
	if len(single.Pages) != 3 {
		t.Fatalf("SINGLE pages = %d, want 3", len(single.Pages))
	}
	sl := findImageLine(single.Pages[1].Lines)
	if sl == nil || len(single.Pages[1].Lines) != 1 {
		t.Fatalf("SINGLE image page lines = %+v", single.Pages[1].Lines)
	}
	if !almost(sl.Y, (400-sl.ImageH)/2) || !almost(sl.ImageW, 300) {
		t.Fatalf("SINGLE centered image = %+v, want Y=%v", sl, (400-sl.ImageH)/2)
	}
	// Scroll mode stays continuous for SINGLE.
	imgScrollLines := 0
	for _, l := range single.ScrollLines {
		if l.IsImage {
			imgScrollLines++
		}
	}
	if imgScrollLines != 1 {
		t.Fatalf("SINGLE scroll image lines = %d, want 1", imgScrollLines)
	}

	tall := Layout("", `<img src="https://a/tall.png">`, Config{
		Width: 300, Height: 400, ImageStyle: "FULL",
		ImageSize: func(string) (int, int, bool) { return 100, 1000, true },
	})
	ti := findImageLine(tall.Pages[0].Lines)
	if ti == nil || ti.ImageH > 400 {
		t.Fatalf("FULL tall image not capped to page height: %+v", ti)
	}
}

func TestImageStyleMixedParagraphBlockImagesAndHitTest(t *testing.T) {
	pic := `https://a/p.png`
	body := `　　前文内容<img src="` + pic + `" alt="插">后文内容`
	lay := Layout("", body, Config{Width: 300, Height: 600, FontSize: 18, ImageStyle: "DEFAULT"})
	lines := lay.Pages[0].Lines
	imgIdx := -1
	for i, l := range lines {
		if l.IsImage {
			imgIdx = i
			if l.ImageSrc != pic || l.ImageAlt != "插" {
				t.Fatalf("mixed image line = %+v", l)
			}
		}
	}
	if imgIdx < 0 {
		t.Fatal("mixed paragraph produced no block image line")
	}
	// Text before and after the tag shapes cleanly with no raw tag glyphs.
	before, after := lines[:imgIdx], lines[imgIdx+1:]
	if len(before) == 0 || len(after) == 0 {
		t.Fatalf("missing text around image: lines=%d before=%d after=%d", len(lines), len(before), len(after))
	}
	for _, l := range append(append([]Line{}, before...), after...) {
		txt := string([]rune(body)[l.StartRune:l.EndRune])
		if strings.Contains(txt, "<img") {
			t.Fatalf("line range covers raw tag: %q", txt)
		}
	}
	// Hit test on the text after the image maps back to 后.
	var afterLine *Line
	for i := range after {
		if after[i].ParaRuneStart >= 0 {
			afterLine = &after[i]
			break
		}
	}
	if afterLine == nil {
		t.Fatal("no text line after image")
	}
	ln := afterLine.Layout.Lines[afterLine.LineIndex]
	pos, ok := lay.HitTest(lines, 1, afterLine.Y+ln.Height/2)
	if !ok || string([]rune(body)[lay.RuneAtUTF16(pos)]) != "后" {
		t.Fatalf("hit test on post-image text = pos %d ok %v rune %q", pos, ok, string([]rune(body)[lay.RuneAtUTF16(pos)]))
	}
}

func TestImageStyleTextInlineObjectsAndBoundaryMapping(t *testing.T) {
	raw := `https://img.example/p.png,{"headers":{"X-Note":"a\"b"}}`
	body := `　　甲<img src="` + raw + `" alt="内嵌">乙` + strings.Repeat("丙丁戊己庚辛壬癸", 20)
	lay := Layout("", body, Config{
		Width: 180, Height: 400, FontSize: 18, LineHeight: 1.5, ImageStyle: "TEXT",
		ImageSize: func(src string) (int, int, bool) {
			if src == raw {
				return 120, 60, true
			}
			return 0, 0, false
		},
	})
	found := 0
	var firstInline *InlineImage
	var firstLine *Line
	for i := range lay.Pages {
		for j := range lay.Pages[i].Lines {
			l := &lay.Pages[i].Lines[j]
			if l.IsImage {
				t.Fatal("TEXT style must not emit block image lines")
			}
			if len(l.InlineImages) > 0 {
				found += len(l.InlineImages)
				if firstInline == nil {
					firstInline = &l.InlineImages[0]
					firstLine = l
				}
			}
		}
	}
	if found != 1 || firstInline == nil {
		t.Fatalf("inline images found = %d, want 1", found)
	}
	if firstInline.Src != raw || firstInline.Alt != "内嵌" {
		t.Fatalf("inline src/alt = %q / %q", firstInline.Src, firstInline.Alt)
	}
	if firstInline.H < 18 || firstInline.W <= firstInline.H {
		t.Fatalf("inline box = %+v, want 2:1 aspect around font height", firstInline)
	}
	hit := InlineImageAt(lay.ScrollLines, firstInline.X+firstInline.W/2, firstLine.Y+firstInline.Y+firstInline.H/2)
	if hit == nil || hit.Src != raw {
		t.Fatal("InlineImageAt did not find inline picture")
	}
	if InlineImageAt(lay.ScrollLines, firstInline.X-20, firstLine.Y+firstInline.Y+2) != nil {
		t.Fatal("InlineImageAt false positive outside box")
	}

	// HitTest before and after the object glyph maps past the raw <img...> tag.
	var objGlyph *struct{ cluster int }
	for _, g := range firstLine.Layout.Lines[firstLine.LineIndex].Glyphs {
		if g.Object {
			c := g.Cluster
			objGlyph = &struct{ cluster int }{c}
			break
		}
	}
	if objGlyph == nil {
		t.Fatal("no object glyph in shaped line")
	}
	// Find chapter rune positions of '<' and '>'.
	runes := []rune(body)
	ltRune := -1
	for i, r := range runes {
		if r == '<' && ltRune < 0 {
			ltRune = i
		}
	}
	gtRune := ltRune
	for gtRune < len(runes) && runes[gtRune] != '>' {
		gtRune++
	}
	gtRune++
	wantBefore := UTF16Len(string(runes[:ltRune]))
	wantAfter := UTF16Len(string(runes[:gtRune]))

	// Position at right edge of the object box maps to just after the tag.
	afterPos, ok := lay.HitTest(lay.Pages[0].Lines, firstInline.X+firstInline.W-0.5, firstLine.Y+firstInline.H/2)
	if !ok || afterPos != wantAfter {
		t.Fatalf("hit after object = %d (ok=%v), want %d (after tag)", afterPos, ok, wantAfter)
	}
	beforePos, ok := lay.HitTest(lay.Pages[0].Lines, firstInline.X+1, firstLine.Y+firstInline.H/2)
	if !ok || beforePos < wantBefore || beforePos > wantAfter {
		t.Fatalf("hit at object = %d (ok=%v), want between %d and %d", beforePos, ok, wantBefore, wantAfter)
	}
	// Selection across text containing the image never panics and returns rects.
	sel := lay.SelectionRects(lay.Pages[0].Lines, UTF16Len(string(runes[:ltRune])), UTF16Len(string(runes[:gtRune+3])))
	if len(sel) == 0 {
		t.Fatal("SelectionRects across inline image returned nothing")
	}
}
