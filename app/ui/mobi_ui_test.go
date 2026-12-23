package ui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/local"

	"legado-mygo/internal/mobitest"
)

func mobiTestBody0Inner() string {
	return `<h1>第一章 月出</h1>` +
		`<p>正文<span style="display:none">不该显示</span><ruby>月<rt>つき</rt></ruby>。 <img src="kindle:embed:0001" alt="月图"/></p>`
}

func TestMOBIReaderFlow(t *testing.T) {
	dir := t.TempDir()
	azw3Path := filepath.Join(dir, "月辉物语.azw3")
	cover := mobitest.PNG(60, 90, color.RGBA{R: 90, G: 20, B: 140, A: 255})
	img := mobitest.PNG(64, 32, color.RGBA{R: 200, G: 80, A: 255})
	data := mobitest.Build(mobitest.Options{
		Title: "月辉物语", Author: "测试作者", Description: "月下简介",
		KF8: true, Compression: 2, ChunkSize: 80,
		CoverPNG: cover, Images: [][]byte{img},
		KF8Sections: []mobitest.KF8SectionSpec{
			{Parts: []string{"<html><body>", mobiTestBody0Inner(), "</body></html>", "<p>第一章后半段</p>"}, FIDs: []int{100, 101}},
			{Parts: []string{"<html><body>", "<p>第二章正文内容</p></body></html>"}, FIDs: []int{110}},
		},
		TOC: []mobitest.TOCEntry{
			{Title: "第一章 月出", FID: 100, Off: 0},
			{Title: "第二章 月明", FID: 110, Off: 0},
		},
	}).Data
	if err := os.WriteFile(azw3Path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	var pickedExts []string
	pickedPath := azw3Path
	app, db := newTestApp(t, filepath.Join(dir, "mobi.db"), func(_ string, exts []string) ([]string, error) {
		pickedExts = append([]string(nil), exts...)
		return []string{pickedPath}, nil
	})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)

	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "MOBI imported onto shelf", func() bool {
		return tt.HasText("月辉物语")
	})
	hasMobiExt := false
	for _, e := range pickedExts {
		if e == "mobi" || e == "azw3" || e == "azw" {
			hasMobiExt = true
		}
	}
	if !hasMobiExt || !containsAll(pickedExts, "mobi", "azw3", "azw") {
		t.Fatalf("picker extensions missing MOBI formats: %v", pickedExts)
	}

	saved, err := db.BookByName("月辉物语", "测试作者")
	if err != nil || saved == nil {
		t.Fatalf("saved book missing: %v", err)
	}
	// Embedded cover reaches the shelf cover cache.
	ref := coverRefForBook(saved)
	tt.Frame()
	waitUntil(t, tt, 5*time.Second, "MOBI cover decoded on shelf", func() bool {
		tt.Frame()
		_, ok := app.covers.cached(ref, coverListMaxSide)
		return ok
	})

	if err := tt.Click("打开书籍:月辉物语"); err != nil {
		t.Fatal(err)
	}
	const src0 = "mobi://0"
	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		tt.Frame()
		body := app.reader.chapterBody.Peek()
		hasRuby := false
		for _, r := range app.reader.content.ruby {
			if r.Text == "つき" {
				hasRuby = true
			}
		}
		if !hasRuby || !strings.Contains(body, "月") || strings.Contains(body, "不该显示") ||
			!strings.Contains(body, src0) || !strings.Contains(body, "第一章后半段") {
			continue
		}
		book := app.reader.book.Peek()
		lay := app.reader.currentLayout()
		imgLine := layoutImage(lay, src0)
		if book == nil || imgLine == nil || imgLine.ImageH <= 0 {
			continue
		}
		w, h, ok := app.reader.images.cachedDims(book.URL, src0)
		if !ok || w != 64 || h != 32 {
			continue
		}
		bm, st, _ := app.reader.images.lookup(book.URL, src0)
		if st == readerImageReady && bm != nil {
			ready = true
			break
		}
	}
	if !ready {
		book := app.reader.book.Peek()
		lay := app.reader.currentLayout()
		var dimsInfo string
		if book != nil {
			w, h, ok := app.reader.images.cachedDims(book.URL, src0)
			_, st, msg := app.reader.images.lookup(book.URL, src0)
			dimsInfo = fmt.Sprintf("dims=%dx%d ok=%v st=%v msg=%s", w, h, ok, st, msg)
		}
		t.Fatalf("MOBI chapter/image not ready: errMsg=%q body=%q layNil=%v %s", app.reader.errMsg.Peek(), app.reader.chapterBody.Peek(), lay == nil, dimsInfo)
	}
	tt.Frame()

	// Tap the image in paged mode -> preview opens -> close via button.
	prefs := app.prefs.Peek()
	rs := app.reader
	lay := rs.currentLayout()
	pg := min(max(rs.pageIdx.Peek(), 0), len(lay.Pages)-1)
	imgLine := visiblePageImage(lay, pg, src0)
	if imgLine == nil {
		t.Fatalf("image line not visible on page %d", pg)
	}
	tt.ClickAt(myui.Point{X: prefs.MarginX + imgLine.ImageX + imgLine.ImageW/2, Y: prefs.MarginY + 26 + imgLine.Y + imgLine.ImageH/2})
	waitUntil(t, tt, 3*time.Second, "MOBI image preview opens", func() bool {
		p := rs.preview.Peek()
		return p.Open && p.Src == src0 && p.W == 64 && p.H == 32
	})
	if err := tt.Click("关闭图片预览"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "MOBI image preview closes", func() bool {
		return !rs.preview.Peek().Open
	})

	// Layout at 360 px and wide window (>= 720 px) still lays out the image.
	for _, size := range []myui.Size{{Width: 360, Height: 780}, {Width: 840, Height: 720}} {
		tt.Resize(size.Width, size.Height)
		tt.Frame()
		waitUntil(t, tt, 3*time.Second, "layout valid after resize", func() bool {
			lay := rs.currentLayout()
			return lay != nil && layoutImage(lay, src0) != nil
		})
	}
	tt.Resize(412, 820)
	tt.Frame()

	// Next chapter through reader menu.
	tt.Key(0, myui.KeyEnter)
	waitUntil(t, tt, 3*time.Second, "reader menu opens", func() bool { return rs.showMenu.Peek() })
	if err := tt.Click("下一章"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "second chapter loaded", func() bool {
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "第二章正文内容")
	})

	// Re-import the same title/author from a fresh picker path preserves reading progress.
	reimportSrc := filepath.Join(dir, "reimport.azw3")
	if err := os.WriteFile(reimportSrc, data, 0o644); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "progress for chapter 2 persisted", func() bool {
		b, err := db.Book(saved.URL)
		return err == nil && b != nil && b.DurChapterIndex == 1
	})
	if err := tt.Click("返回书架"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "back on shelf", func() bool { return tt.HasText("导入本地") })
	pickedPath = reimportSrc
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "re-import finished", func() bool {
		tt.Frame()
		return !strings.Contains(app.shelfStatus.Peek(), "正在导入")
	})
	after, err := db.Book(saved.URL)
	if err != nil || after == nil || after.DurChapterIndex != 1 {
		t.Fatalf("re-import lost reading progress: after=%+v err=%v", after, err)
	}
}

func containsAll(list []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, s := range list {
			if s == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestMOBIDRMImportRefusedUI(t *testing.T) {
	dir := t.TempDir()
	drmPath := filepath.Join(dir, "protected.mobi")
	if err := os.WriteFile(drmPath, mobitest.BuildBytes(mobitest.Options{
		Title: "加密禁书标题", Author: "某人", Encryption: 2, HTML: "<p>secret</p>",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := 0
	app, db := newTestApp(t, filepath.Join(dir, "drm.db"), func(_ string, _ []string) ([]string, error) {
		calls++
		if calls == 1 {
			return []string{drmPath}, nil
		}
		p2 := filepath.Join(dir, "protected2.azw")
		if err := os.WriteFile(p2, mobitest.BuildBytes(mobitest.Options{
			Title: "第二本加密书", Encryption: 1, HTML: "<p>secret</p>",
		}), 0o644); err != nil {
			t.Error(err)
		}
		return []string{p2}, nil
	})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)

	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "DRM refusal shown in Chinese", func() bool {
		return strings.Contains(app.shelfStatus.Peek(), local.ErrMOBIDRM.Error())
	})
	tt.Frame()
	if tt.HasText("加密禁书标题") {
		t.Fatal("DRM book title must not appear on shelf")
	}
	if b, err := db.BookByName("加密禁书标题", "某人"); err != nil || b != nil {
		t.Fatalf("DRM book saved to DB: %v %+v", err, b)
	}

	tt.SetLocale("en")
	defer tt.SetLocale("")
	if err := tt.Click("Import Local"); err != nil {
		t.Fatalf("click import in English locale: %v", err)
	}
	waitUntil(t, tt, 5*time.Second, "DRM refusal shown in English", func() bool {
		s := app.shelfStatus.Peek()
		return strings.Contains(s, "DRM-protected") && !strings.Contains(s, "这本书受")
	})
	if b, err := db.BookByName("第二本加密书", "某人"); err != nil || b != nil {
		t.Fatalf("second DRM book saved to DB: %v %+v", err, b)
	}
}
