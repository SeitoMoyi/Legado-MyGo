package ui

import (
	"archive/zip"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
)

const testEPUBImageSrc = "epub://OEBPS/images/pic.png"
const testEPUBBrokenSrc = "epub://OEBPS/images/broken.png"

func writeImageEPUBForUITest(t *testing.T, dst string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	addText := func(name, content string) { add(name, []byte(content)) }
	addText("mimetype", "application/epub+zip")
	addText("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	addText("OEBPS/content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>插图样书</dc:title><dc:creator>作者乙</dc:creator></metadata><manifest><item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/><item id="pic" href="images/pic.png" media-type="image/png"/><item id="broken" href="images/broken.png" media-type="image/png"/></manifest><spine><itemref idref="c1"/></spine></package>`)
	addText("OEBPS/c1.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body>
  <h1>第一章 竹林插图</h1>
  <p>正文开头，插图就在下方。</p>
  <img src="images/pic.png" alt="竹林图"/>
  <img src="images/missing.png" alt="缺失图"/>
  <img src="images/broken.png" alt="坏图"/>
  <p>插图之后的结尾段落。</p>
</body></html>`)
	add("OEBPS/images/pic.png", solidPNG(t, 600, 300, color.RGBA{R: 30, G: 140, B: 90, A: 255}))
	add("OEBPS/images/broken.png", []byte("not an image"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func layoutImage(lay *typeset.ChapterLayout, src string) *typeset.Line {
	if lay == nil {
		return nil
	}
	for pi := range lay.Pages {
		for li := range lay.Pages[pi].Lines {
			l := &lay.Pages[pi].Lines[li]
			if l.IsImage && l.ImageSrc == src {
				return l
			}
		}
	}
	return nil
}

func visiblePageImage(lay *typeset.ChapterLayout, pageIdx int, src string) *typeset.Line {
	if lay == nil || pageIdx < 0 || pageIdx >= len(lay.Pages) {
		return nil
	}
	for li := range lay.Pages[pageIdx].Lines {
		l := &lay.Pages[pageIdx].Lines[li]
		if l.IsImage && l.ImageSrc == src {
			return l
		}
	}
	return nil
}

func TestEPUBIllustrationsFlow(t *testing.T) {
	dir := t.TempDir()
	epubFile := filepath.Join(dir, "插图样书.epub")
	writeImageEPUBForUITest(t, epubFile)

	app, _ := newTestApp(t, filepath.Join(dir, "images.db"), func(_ string, _ []string) ([]string, error) {
		return []string{epubFile}, nil
	})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)

	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "EPUB imported", func() bool {
		return tt.HasText("插图样书")
	})
	if err := tt.Click("打开书籍:插图样书"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "EPUB chapter and images loaded", func() bool {
		body := app.reader.chapterBody.Peek()
		if !strings.Contains(body, "正文开头") || !strings.Contains(body, "[插图：缺失图]") || !strings.Contains(body, testEPUBImageSrc) {
			return false
		}
		book := app.reader.book.Peek()
		lay := app.reader.currentLayout()
		img := layoutImage(lay, testEPUBImageSrc)
		if book == nil || img == nil || img.ImageH <= 0 {
			return false
		}
		w, h, ok := app.reader.images.cachedDims(book.URL, testEPUBImageSrc)
		if !ok || w != 600 || h != 300 {
			return false
		}
		if math.Abs(float64(img.ImageW/img.ImageH-2)) > 0.05 {
			return false
		}
		bm, st, _ := app.reader.images.lookup(book.URL, testEPUBImageSrc)
		if st != readerImageReady || bm == nil {
			return false
		}
		_, brokenState, _ := app.reader.images.lookup(book.URL, testEPUBBrokenSrc)
		return brokenState == readerImageFailed
	})
	tt.Frame()

	// Tap the illustration in paged mode to open the preview, then close it.
	prefs := app.prefs.Peek()
	rs := app.reader
	lay := rs.currentLayout()
	pg := min(max(rs.pageIdx.Peek(), 0), len(lay.Pages)-1)
	img := visiblePageImage(lay, pg, testEPUBImageSrc)
	if img == nil {
		t.Fatalf("image line not visible on page %d", pg)
	}
	tapImage := func(x, y float32) {
		tt.ClickAt(myui.Point{X: x, Y: y})
	}
	tapImage(prefs.MarginX+img.ImageX+img.ImageW/2, prefs.MarginY+26+img.Y+img.ImageH/2)
	waitUntil(t, tt, 3*time.Second, "image preview opens", func() bool {
		p := rs.preview.Peek()
		return p.Open && p.Src == testEPUBImageSrc && p.W == 600 && p.H == 300 && tt.HasText("竹林图")
	})
	if err := tt.Click("关闭图片预览"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "image preview closes by button", func() bool {
		return !rs.preview.Peek().Open
	})

	// While auto reading, taps are for its controls, not for pictures.
	cx, cy := prefs.MarginX+img.ImageX+img.ImageW/2, prefs.MarginY+26+img.Y+img.ImageH/2
	for _, running := range []bool{true, false} {
		rs.auto.running.Set(running)
		if _, _, ok := rs.imageTargetAtViewPoint(cx, cy, prefs); ok == running {
			t.Fatalf("auto reading %v: picture takes the tap = %v", running, ok)
		}
	}

	// Esc closes an open preview without closing the reader.
	tapImage(prefs.MarginX+img.ImageX+img.ImageW/2, prefs.MarginY+26+img.Y+img.ImageH/2)
	waitUntil(t, tt, 3*time.Second, "image preview reopens", func() bool {
		return rs.preview.Peek().Open
	})
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "Esc closes preview only", func() bool {
		return !rs.preview.Peek().Open && rs.open && app.screen.Peek() == ScreenReader
	})

	// Switch to continuous scroll through the reader menu.
	tt.Frame()
	tt.Key(0, myui.KeyEnter)
	waitUntil(t, tt, 3*time.Second, "reader menu opens", func() bool {
		return rs.showMenu.Peek()
	})
	if err := tt.Click("排版"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("滚动"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "scroll mode enabled", func() bool {
		return app.prefs.Peek().ScrollMode
	})
	if err := tt.Click("收起阅读设置"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "reader menu closes", func() bool {
		return !rs.showMenu.Peek()
	})
	waitUntil(t, tt, 3*time.Second, "scroll layout keeps image", func() bool {
		lay := rs.currentLayout()
		return lay != nil && layoutImage(lay, testEPUBImageSrc) != nil
	})
	tt.Frame()

	prefs = app.prefs.Peek()
	lay = rs.currentLayout()
	scrollImg := layoutImage(lay, testEPUBImageSrc)
	tapImage(
		prefs.MarginX+scrollImg.ImageX+scrollImg.ImageW/2,
		scrollTextTop(prefs)-rs.scrollState.Y()+scrollImg.Y+scrollImg.ImageH/2,
	)
	waitUntil(t, tt, 3*time.Second, "scroll image preview opens", func() bool {
		return rs.preview.Peek().Open && rs.preview.Peek().Src == testEPUBImageSrc
	})
	if err := tt.Click("关闭图片预览"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "scroll image preview closes", func() bool {
		return !rs.preview.Peek().Open
	})

	// Change font size from the typography sheet; progress and image stay intact.
	posBefore, chBefore := rs.charPos.Peek(), rs.chapterIdx.Peek()
	fontBefore := app.prefs.Peek().FontSize
	tt.Frame()
	tt.Key(0, myui.KeyEnter)
	waitUntil(t, tt, 3*time.Second, "reader menu reopens", func() bool {
		return rs.showMenu.Peek()
	})
	if err := tt.Click("排版"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "typography sheet opens", func() bool {
		return rs.showConfig.Peek()
	})
	if err := tt.Click("增大字号"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "font size increases and layout stays valid", func() bool {
		lay := rs.currentLayout()
		return app.prefs.Peek().FontSize == fontBefore+1 && rs.open &&
			rs.chapterIdx.Peek() == chBefore && rs.charPos.Peek() == posBefore &&
			lay != nil && layoutImage(lay, testEPUBImageSrc) != nil
	})
	tt.Frame()
	assertCleanTester(t, tt)
}
