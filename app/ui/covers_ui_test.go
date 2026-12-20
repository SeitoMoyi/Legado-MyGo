package ui

import (
	"archive/zip"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func sampleCover(tt *myui.Tester, label string, fx, fy float32) (color.RGBA, bool) {
	r, ok := tt.Find(label)
	if !ok || r.W <= 0 || r.H <= 0 {
		return color.RGBA{}, false
	}
	img := tt.Image()
	x := int(r.X + r.W*fx)
	y := int(r.Y + r.H*fy)
	if !image.Pt(x, y).In(img.Bounds()) {
		return color.RGBA{}, false
	}
	return img.RGBAAt(x, y), true
}

func isGreenCover(c color.RGBA) bool { return c.G > 170 && c.R < 110 && c.B < 110 }

func waitGreenCover(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	waitUntil(t, tt, 5*time.Second, "cover "+label, func() bool {
		c, ok := sampleCover(tt, label, 0.5, 0.5)
		return ok && isGreenCover(c)
	})
}

func checkCoverGeometry(t *testing.T, tt *myui.Tester, coverLabel, title string) {
	t.Helper()
	cover, ok := tt.Find(coverLabel)
	if !ok || cover.W <= 0 || cover.H <= 0 {
		t.Fatalf("cover %q missing: %+v", coverLabel, cover)
	}
	ratio := cover.W / cover.H
	if ratio < 0.74 || ratio > 0.76 {
		t.Fatalf("cover %q aspect = %.3f, want 3:4", coverLabel, ratio)
	}
	titleBox, ok := tt.Find(title)
	if !ok || cover.X+cover.W > titleBox.X+1 {
		t.Fatalf("cover %v is not left of title %v", cover, titleBox)
	}
}

func TestCoversShowOnShelfSearchAndDetail(t *testing.T) {
	picture := solidPNG(t, 60, 80, color.RGBA{R: 20, G: 220, B: 40, A: 255})
	var coverHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			fmt.Fprint(w, `<div class="item"><a href="/book">封面书</a><i>作者甲</i><img src="/cover.png"></div>`)
		case "/book":
			fmt.Fprint(w, `<h1 id="name">封面书</h1><div id="author">作者甲</div><img id="cover" src="/cover.png"><a id="toc" href="/toc">目录</a>`)
		case "/toc":
			fmt.Fprint(w, `<ul id="chapters"><li><a href="/c/1">第一章</a></li></ul>`)
		case "/c/1":
			fmt.Fprint(w, `<div id="content">正文</div>`)
		case "/cover.png":
			if r.Header.Get("X-Cover") != "yes" {
				http.Error(w, "missing source header", http.StatusForbidden)
				return
			}
			cookie, err := r.Cookie("fixed")
			if err != nil || cookie.Value != "1" {
				http.Error(w, "missing cookie", http.StatusForbidden)
				return
			}
			coverHits.Add(1)
			_, _ = w.Write(picture)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "covers.db"), nil)
	app.cfg.Engine.CacheDir = filepath.Join(t.TempDir(), "cache")
	app.cfg.Engine.Net.Cookies.Set(srv.URL, "fixed=1")
	src := &model.BookSource{
		URL: srv.URL, Name: "封面源", Enabled: true, EnabledCookies: true,
		Header:    `{"X-Cover":"yes"}`,
		SearchURL: "/search?q={{key}}",
		Search:    &model.ListRule{BookList: "div.item", Name: "a@text", Author: "i@text", BookURL: "a@href", CoverURL: "img@src"},
		Info:      &model.InfoRule{Name: "#name@text", Author: "#author@text", CoverURL: "#cover@src", TocURL: "#toc@href"},
		Toc:       &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
		Content:   &model.ContentRule{Content: "#content@html"},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)

	click(t, tt, "底部:搜索")
	app.searchQuery.Set("封面")
	tt.Frame()
	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool { return tt.HasText("搜索结果:封面书") })
	waitGreenCover(t, tt, "封面:封面书")
	checkCoverGeometry(t, tt, "封面:封面书", "封面书")
	if coverHits.Load() == 0 {
		t.Fatal("search cover never reached the source")
	}

	click(t, tt, "搜索结果:封面书")
	waitUntil(t, tt, 5*time.Second, "detail", func() bool { return tt.HasText("共 1 章") })
	waitGreenCover(t, tt, "封面:封面书")
	checkCoverGeometry(t, tt, "封面:封面书", "详情标题:封面书")

	click(t, tt, "加入书架")
	waitUntil(t, tt, 3*time.Second, "added to shelf", func() bool { return tt.HasText("移出书架") })
	saved, err := db.Book(srv.URL + "/book")
	if err != nil || saved == nil || saved.Name != "封面书" || !strings.HasSuffix(saved.CoverURL, "/cover.png") {
		t.Fatalf("saved book = %+v, err=%v", saved, err)
	}

	click(t, tt, "返回")
	click(t, tt, "底部:书架")
	waitUntil(t, tt, 3*time.Second, "shelf row", func() bool { return tt.HasText("打开书籍:封面书") })
	waitGreenCover(t, tt, "封面:封面书")
	checkCoverGeometry(t, tt, "封面:封面书", "封面书")
	assertCleanTester(t, tt)
}

func TestShelfLoadsOnlyMountedCoversAndCancelsWhenScrolledAway(t *testing.T) {
	var hits, canceled atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/slow/") {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		<-r.Context().Done()
		canceled.Add(1)
	}))
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-covers.db"), nil)
	app.cfg.Engine.CacheDir = filepath.Join(t.TempDir(), "cache")
	for i := range 160 {
		b := &model.Book{
			URL: srv.URL + fmt.Sprintf("/book/%d", i), Origin: "gone-source", OriginName: "已删除书源",
			Name: fmt.Sprintf("长卷%03d", i), Author: "作者", Type: model.BookText,
			CoverURL: srv.URL + fmt.Sprintf("/slow/%d", i),
		}
		if err := db.SaveBook(b); err != nil {
			t.Fatal(err)
		}
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 5*time.Second, "visible cover download", func() bool {
		app.covers.mu.Lock()
		jobs := len(app.covers.rawJobs)
		app.covers.mu.Unlock()
		return jobs > 0 && hits.Load() > 0
	})
	settle(tt)
	app.covers.mu.Lock()
	jobs := len(app.covers.rawJobs)
	app.covers.mu.Unlock()
	if jobs == 0 || jobs >= 30 {
		t.Fatalf("mounted rows queued %d cover downloads, want only the visible few", jobs)
	}

	for range 8 {
		tt.Scroll(myui.Point{X: 210, Y: 360}, 0, 900)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	waitUntil(t, tt, 5*time.Second, "offscreen cover cancellation", func() bool { return canceled.Load() > 0 })
	if hits.Load() >= 100 {
		t.Fatalf("scrolling mounted too many covers: %d requests", hits.Load())
	}
	assertCleanTester(t, tt)
}

func TestLeavingShelfCancelsCoverWait(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-r.Context().Done()
		close(stopped)
	}))
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "leave-cover.db"), nil)
	app.cfg.Engine.CacheDir = filepath.Join(t.TempDir(), "cache")
	if err := db.SaveBook(&model.Book{
		URL: srv.URL + "/book", Origin: "gone", Name: "慢封面", Author: "作者",
		Type: model.BookText, CoverURL: srv.URL + "/slow.png",
	}); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("cover download did not start")
	}
	click(t, tt, "底部:设置")
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("leaving the shelf did not cancel the cover request")
	}
	assertCleanTester(t, tt)
}

func TestCoverFailureUsesDefaultThemeAndRefreshRetries(t *testing.T) {
	picture := solidPNG(t, 60, 80, color.RGBA{R: 20, G: 220, B: 40, A: 255})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(picture)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "failed-cover.db"), nil)
	app.cfg.Engine.CacheDir = filepath.Join(t.TempDir(), "cache")
	book := &model.Book{
		URL: srv.URL + "/book", Origin: srv.URL + "/gone", OriginName: "已删除书源",
		Name: "失败封面书", Author: "作者甲", Type: model.BookText, CanUpdate: true,
		CoverURL: srv.URL + "/cover.png",
	}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 5*time.Second, "failed cover remembered", func() bool {
		app.covers.mu.Lock()
		_, failed := app.covers.failures[coverKey{source: book.Origin, address: book.CoverURL}]
		app.covers.mu.Unlock()
		return hits.Load() == 1 && failed
	})
	for range 10 {
		tt.Frame()
	}
	if hits.Load() != 1 {
		t.Fatalf("failed cover retried on repaint: hits=%d", hits.Load())
	}
	if !tt.HasText("封面:失败封面书") || tt.HasText("封面加载失败") || tt.HasText("封面下载失败") {
		t.Fatalf("failed cover UI = %q", tt.Texts())
	}
	if titleCount := countVisibleText(tt, "失败封面书"); titleCount < 3 {
		t.Fatalf("default cover title not drawn: occurrences=%d", titleCount)
	}
	if authorCount := countVisibleText(tt, "作者甲"); authorCount < 2 {
		t.Fatalf("default cover author not drawn: occurrences=%d", authorCount)
	}
	light, ok := sampleCover(tt, "封面:失败封面书", 0.5, 0.06)
	if !ok || isGreenCover(light) {
		t.Fatalf("light default cover pixel = %+v, ok=%v", light, ok)
	}
	app.toggleDayNight()
	settle(tt)
	dark, ok := sampleCover(tt, "封面:失败封面书", 0.5, 0.06)
	if !ok || dark == light {
		t.Fatalf("night default cover pixel did not change: light=%+v dark=%+v ok=%v", light, dark, ok)
	}

	click(t, tt, "刷新目录")
	waitGreenCover(t, tt, "封面:失败封面书")
	if hits.Load() != 2 {
		t.Fatalf("refresh requests = %d, want 2", hits.Load())
	}
	if saved, err := db.Book(book.URL); err != nil || saved == nil || saved.Name != book.Name {
		t.Fatalf("saved book = %+v, err=%v", saved, err)
	}
	assertCleanTester(t, tt)
}

func writeLocalCoverEPUB(t *testing.T, dst string, cover []byte) {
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
	add("mimetype", []byte("application/epub+zip"))
	add("META-INF/container.xml", []byte(`<container version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	add("OEBPS/content.opf", []byte(`<package version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>本地封面书</dc:title><dc:creator>本地作者</dc:creator></metadata><manifest><item id="cover" href="cover.png" media-type="image/png" properties="cover-image"/><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="ch" href="ch.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`))
	add("OEBPS/nav.xhtml", []byte(`<html><body><nav epub:type="toc"><ol><li><a href="ch.xhtml">第一章</a></li></ol></nav></body></html>`))
	add("OEBPS/ch.xhtml", []byte(`<html><body><h1>第一章</h1><p>正文。</p></body></html>`))
	add("OEBPS/cover.png", cover)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLocalEPUBExtractsCoverAndTXTUsesDefault(t *testing.T) {
	dir := t.TempDir()
	epubPath := filepath.Join(dir, "本地封面书.epub")
	writeLocalCoverEPUB(t, epubPath, solidPNG(t, 60, 80, color.RGBA{R: 20, G: 220, B: 40, A: 255}))
	txtPath := filepath.Join(dir, "本地文本书.txt")
	if err := os.WriteFile(txtPath, []byte("第一章\n本地正文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "local-covers.db"), func(_ string, _ []string) ([]string, error) {
		var paths []string
		once.Do(func() { paths = []string{epubPath, txtPath} })
		return paths, nil
	})
	app.cfg.Engine.CacheDir = filepath.Join(t.TempDir(), "cache")
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)

	click(t, tt, "导入本地书籍")
	waitUntil(t, tt, 5*time.Second, "local books imported", func() bool {
		return tt.HasText("打开书籍:本地封面书") && tt.HasText("打开书籍:本地文本书")
	})
	waitGreenCover(t, tt, "封面:本地封面书")
	if c, ok := sampleCover(tt, "封面:本地文本书", 0.5, 0.06); !ok || isGreenCover(c) {
		t.Fatalf("TXT default cover pixel = %+v, ok=%v", c, ok)
	}
	books, err := db.Books()
	if err != nil || len(books) != 2 {
		t.Fatalf("stored local books = %d, err=%v", len(books), err)
	}
	assertCleanTester(t, tt)
}

func TestCoverRefPrefersCustomCover(t *testing.T) {
	b := &model.Book{Origin: "source", CoverURL: "cover", CustomCoverURL: "https://img.test/custom.jpg"}
	if got := coverRefForBook(b).address; got != "https://img.test/custom.jpg" {
		t.Fatalf("display cover = %q, want custom", got)
	}
}
