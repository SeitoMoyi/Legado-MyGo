package typeset

import (
	"math"
	"strings"
	"testing"
)

func almost(a, b float32) bool {
	d := float64(a - b)
	if d < 0 {
		d = -d
	}
	return d < 0.05
}

func TestParseImageTag(t *testing.T) {
	src, alt, ok := ParseImageTag(`<img src="epub://OEBPS/a%20b.png" alt="图 &amp; 文">`)
	if !ok || src != "epub://OEBPS/a%20b.png" || alt != "图 & 文" {
		t.Fatalf("ParseImageTag = %q, %q, %v", src, alt, ok)
	}
	if src, alt, ok = ParseImageTag(`  <img alt='说明' src='epub://x.png'/>  `); !ok || src != "epub://x.png" || alt != "说明" {
		t.Fatalf("single-quoted ParseImageTag = %q, %q, %v", src, alt, ok)
	}
	for _, bad := range []string{"", "文字 <img src=\"x\">", "<img alt=\"no src\">", "<img src=\"\">", "<img src=\"x\"", "before <img src=\"x\">"} {
		if _, _, ok := ParseImageTag(bad); ok {
			t.Errorf("ParseImageTag(%q) should fail", bad)
		}
	}
}

func findImageLine(lines []Line) *Line {
	for i := range lines {
		if lines[i].IsImage {
			return &lines[i]
		}
	}
	return nil
}

func TestLayoutImageLineSizingPaginationAndRanges(t *testing.T) {
	body := "前文\n<img src=\"epub://a.png\" alt=\"插图\">\n后文"
	c := Config{
		Width:  300,
		Height: 400,
		ImageSize: func(src string) (int, int, bool) {
			if src == "epub://a.png" {
				return 600, 300, true
			}
			return 0, 0, false
		},
	}
	lay := Layout("标题", body, c)
	img := findImageLine(lay.ScrollLines)
	if img == nil {
		t.Fatal("scroll layout missing image line")
	}
	if !almost(img.ImageW, 300) || !almost(img.ImageH, 150) || !almost(img.ImageX, 0) || !almost(img.Height, 150) {
		t.Errorf("image box = X%.2f W%.2f H%.2f Height%.2f, want X0 W300 H150", img.ImageX, img.ImageW, img.ImageH, img.Height)
	}
	if img.ImageSrc != "epub://a.png" || img.ImageAlt != "插图" || img.Layout != nil {
		t.Errorf("image line = %+v", img)
	}
	// "前文\n" is 3 runes / 3 UTF-16 units.
	if img.StartRune != 3 || img.EndRune != 3+len([]rune(`<img src="epub://a.png" alt="插图">`)) {
		t.Errorf("image rune range = [%d,%d)", img.StartRune, img.EndRune)
	}
	if img.StartUTF16 != 3 || img.EndUTF16 != 3+UTF16Len(`<img src="epub://a.png" alt="插图">`) {
		t.Errorf("image UTF-16 range = [%d,%d)", img.StartUTF16, img.EndUTF16)
	}
	if img.ParaRuneStart != -1 {
		t.Errorf("image ParaRuneStart = %d, want -1", img.ParaRuneStart)
	}
	// Reading position round trip and page lookup through the image paragraph.
	mid := (img.StartUTF16 + img.EndUTF16) / 2
	if got := lay.UTF16AtRune(lay.RuneAtUTF16(mid)); got != mid {
		t.Errorf("UTF16AtRune(RuneAtUTF16(%d)) = %d", mid, got)
	}
	if pg := lay.PageForUTF16(mid); pg < 0 || pg >= len(lay.Pages) || !findPageImage(lay.Pages[pg]) {
		t.Errorf("PageForUTF16(%d) = %d, image page not found", mid, pg)
	}

	// Small image is not enlarged beyond natural size and stays centered.
	small := Layout("", `<img src="epub://small.png">`, Config{
		Width: 300, Height: 400,
		ImageSize: func(string) (int, int, bool) { return 100, 50, true },
	})
	si := findImageLine(small.ScrollLines)
	if si == nil || !almost(si.ImageW, 100) || !almost(si.ImageH, 50) || !almost(si.ImageX, 100) {
		t.Fatalf("small image = %+v", si)
	}

	// Unknown dimensions use the fallback box.
	fallback := Layout("", `<img src="epub://unknown.png">`, Config{Width: 300, Height: 400})
	fi := findImageLine(fallback.ScrollLines)
	if fi == nil || !almost(fi.ImageW, 240) || !almost(fi.ImageH, 160) || !almost(fi.ImageX, 30) {
		t.Fatalf("fallback image = %+v", fi)
	}

	// Tall image is clamped to the available page height, keeping ratio.
	tall := Layout("", `<img src="epub://tall.png">`, Config{
		Width: 300, Height: 300,
		ImageSize: func(string) (int, int, bool) { return 100, 1000, true },
	})
	ti := findImageLine(tall.ScrollLines)
	if ti == nil || !almost(ti.ImageH, 288) || !almost(ti.ImageW, 28.8) || !almost(ti.ImageX, (300-28.8)/2) {
		t.Fatalf("tall image = %+v", ti)
	}
}

func findPageImage(pg Page) bool {
	for _, l := range pg.Lines {
		if l.IsImage {
			return true
		}
	}
	return false
}

func TestLayoutImagePageBreakAndScrollSpacing(t *testing.T) {
	body := strings.Repeat("短段落。\n", 5) + `<img src="epub://a.png">` + "\n结尾"
	lay := Layout("", body, Config{
		Width: 240, Height: 160, FontSize: 16, LineHeight: 1.5, ParaGap: 10,
		ImageSize: func(string) (int, int, bool) { return 200, 200, true },
	})
	var img *Line
	for pi := range lay.Pages {
		for li := range lay.Pages[pi].Lines {
			if lay.Pages[pi].Lines[li].IsImage {
				img = &lay.Pages[pi].Lines[li]
				if li != 0 {
					t.Errorf("image line starts at index %d on page %d, want new page", li, pi)
				}
				if img.Y+img.ImageH > lay.Config.Height+0.01 {
					t.Errorf("image clipped: Y=%.2f H=%.2f pageH=%.2f", img.Y, img.ImageH, lay.Config.Height)
				}
			}
		}
	}
	if img == nil {
		t.Fatal("image line not found in pages")
	}
	// Paged and scroll image boxes match; ParaGap sits between image and next paragraph.
	simg := findImageLine(lay.ScrollLines)
	if simg == nil {
		t.Fatal("image line not found in scroll lines")
	}
	if !almost(img.ImageW, simg.ImageW) || !almost(img.ImageH, simg.ImageH) {
		t.Errorf("paged and scroll image sizes differ: %.2f×%.2f vs %.2f×%.2f", img.ImageW, img.ImageH, simg.ImageW, simg.ImageH)
	}
	idx := -1
	for i := range lay.ScrollLines {
		if lay.ScrollLines[i].IsImage {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(lay.ScrollLines) {
		t.Fatalf("scroll lines around image missing: idx=%d len=%d", idx, len(lay.ScrollLines))
	}
	next := lay.ScrollLines[idx+1]
	if !almost(next.Y, simg.Y+simg.Height+10) {
		t.Errorf("line after image Y = %.2f, want %.2f", next.Y, simg.Y+simg.Height+10)
	}
	last := lay.ScrollLines[len(lay.ScrollLines)-1]
	if !almost(lay.TotalHeight, last.Y+last.Height) {
		t.Errorf("TotalHeight = %.2f, want %.2f", lay.TotalHeight, last.Y+last.Height)
	}
}

func TestImageGeometrySafetyAndHitImage(t *testing.T) {
	lay := Layout("", `<img src="epub://a.png">`+"\n正文", Config{
		Width: 300, Height: 400,
		ImageSize: func(string) (int, int, bool) { return 200, 100, true },
	})
	lines := lay.ScrollLines
	img := findImageLine(lines)
	if img == nil {
		t.Fatal("image line missing")
	}
	// Image-only line must not panic in text hit testing or selection.
	if _, ok := lay.HitTest(lines[:1], 10, 10); ok {
		t.Error("HitTest should fail on image-only lines")
	}
	if rects := lay.SelectionRects(lines[:1], 0, 10); len(rects) != 0 {
		t.Errorf("SelectionRects on image line = %+v", rects)
	}
	// Text hit testing after an image works and selection skips the image.
	if _, ok := lay.HitTest(lines, 10, img.Y+img.Height+5); !ok {
		t.Error("HitTest should find text below image")
	}
	if rects := lay.SelectionRects(lines, 0, lay.TotalUTF16); len(rects) == 0 {
		t.Error("SelectionRects should cover body text")
	}
	hit := HitImage(lines, img.ImageX+img.ImageW/2, img.Y+img.ImageH/2)
	if hit == nil || hit.ImageSrc != "epub://a.png" {
		t.Fatalf("HitImage center = %+v", hit)
	}
	if lay.HitImage(lines, 1, 1) != nil {
		t.Error("HitImage should miss outside the image box")
	}
	if HitImage(lines, img.ImageX-2, img.Y+img.ImageH/2) != nil {
		t.Error("HitImage should miss left of the image box")
	}
	if math.Abs(float64(hit.ImageH-100)) > 0.05 {
		t.Errorf("image height = %.2f, want 100", hit.ImageH)
	}
}
