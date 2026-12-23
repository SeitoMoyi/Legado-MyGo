package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"math"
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

	"legado-mygo/app/typeset"
	"legado-mygo/core/download"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

type onlineImgFixture struct {
	app    *App
	db     *store.Store
	srv    *httptest.Server
	src    *model.BookSource
	book   *model.Book
	chs    []*model.Chapter
	tt     *myui.Tester
	base   string
	copied string

	pngBlock []byte
	pngOpt   []byte
	pngFlaky []byte
	pngOff   []byte
	pngOff2  []byte
	pngText  []byte

	gate     chan struct{}
	gateOnce sync.Once
	flakyOK  atomic.Bool

	mu        sync.Mutex
	picHits   map[string]int
	badHeader atomic.Int32
	webPages  atomic.Int32
}

func (f *onlineImgFixture) closeGate() {
	f.gateOnce.Do(func() { close(f.gate) })
}

func (f *onlineImgFixture) hits(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.picHits[path]
}

func (f *onlineImgFixture) totalPicHits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, v := range f.picHits {
		if strings.HasPrefix(k, "/pic/") {
			n += v
		}
	}
	return n
}

func newOnlineImgFixture(t *testing.T, imgStyle string, chapter1HTML string, chapterCount int) *onlineImgFixture {
	t.Helper()
	f := &onlineImgFixture{
		gate:     make(chan struct{}),
		pngBlock: solidPNG(t, 600, 300, color.RGBA{R: 30, G: 140, B: 90, A: 255}),
		pngOpt:   solidPNG(t, 400, 400, color.RGBA{R: 200, G: 80, B: 40, A: 255}),
		pngFlaky: solidPNG(t, 500, 250, color.RGBA{R: 60, G: 90, B: 190, A: 255}),
		pngOff:   solidPNG(t, 360, 180, color.RGBA{R: 150, G: 60, B: 130, A: 255}),
		pngOff2:  solidPNG(t, 320, 160, color.RGBA{R: 70, G: 160, B: 150, A: 255}),
		pngText:  solidPNG(t, 240, 80, color.RGBA{R: 120, G: 120, B: 30, A: 255}),
		picHits:  map[string]int{},
	}
	if chapterCount < 1 {
		chapterCount = 1
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ch/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, chapter1HTML)
	})
	for i := 2; i <= chapterCount; i++ {
		i := i
		mux.HandleFunc(fmt.Sprintf("/ch/%d", i), func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><body><div id="content"><p>第%d章纯文本正文，没有插图。</p></div></body></html>`, i)
		})
	}
	mux.HandleFunc("/pic/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.picHits[r.URL.Path]++
		f.mu.Unlock()
		cookieOK := false
		for _, c := range r.Cookies() {
			if c.Name == "sid" && c.Value == "42" {
				cookieOK = true
			}
		}
		if r.Header.Get("X-Source") != "src-header" || !cookieOK {
			f.badHeader.Add(1)
			http.Error(w, "missing source credentials", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/pic/opt.png" || r.URL.Path == "/pic/inline.png" {
			if r.Header.Get("X-Opt") != "opt-value" {
				f.badHeader.Add(1)
				http.Error(w, "missing option header", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Content-Type", "image/png")
		switch r.URL.Path {
		case "/pic/block.png":
			select {
			case <-f.gate:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(f.pngBlock)
		case "/pic/opt.png":
			select {
			case <-f.gate:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(f.pngOpt)
		case "/pic/inline.png":
			_, _ = w.Write(f.pngText)
		case "/pic/flaky.png":
			if !f.flakyOK.Load() {
				http.Error(w, "temporary failure", http.StatusForbidden)
				return
			}
			_, _ = w.Write(f.pngFlaky)
		case "/pic/off.png":
			_, _ = w.Write(f.pngOff)
		case "/pic/off2.png":
			_, _ = w.Write(f.pngOff2)
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.srv = srv
	f.base = srv.URL
	t.Cleanup(f.closeGate)

	dir := t.TempDir()
	app, db := newTestApp(t, filepath.Join(dir, "online-img.db"), nil)
	app.cfg.Engine.CacheDir = filepath.Join(dir, "cache")
	app.cfg.Clipboard = func(s string) { f.copied = s }
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		f.webPages.Add(1)
		return nil, errors.New("verification page forbidden in test")
	}
	app.cfg.Engine.Net.Cookies.Set(srv.URL, "sid=42")

	src := &model.BookSource{
		URL: srv.URL, Name: "插图测试源", Enabled: true, EnabledCookies: true,
		Header:   `{"X-Source":"src-header"}`,
		LoginURL: srv.URL + "/login",
		Info:     &model.InfoRule{Name: "#name@text"},
		Toc:      &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
		Content: &model.ContentRule{
			Content:    "#content@html",
			ImageStyle: imgStyle,
		},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	book := &model.Book{
		URL: srv.URL + "/book", Origin: src.URL, OriginName: src.Name, Name: "图文测试书", Author: "作者",
		Type: model.BookText, TotalChapterNum: chapterCount, CanUpdate: true,
	}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	chs := make([]*model.Chapter, chapterCount)
	for i := 0; i < chapterCount; i++ {
		chs[i] = &model.Chapter{
			BookURL: book.URL, URL: fmt.Sprintf("%s/ch/%d", srv.URL, i+1),
			Title: fmt.Sprintf("第%d章", i+1), Index: i,
		}
	}
	if err := db.ReplaceChapters(book.URL, chs); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	f.app, f.db, f.src, f.book, f.chs, f.tt = app, db, src, book, chs, tt
	return f
}

func (f *onlineImgFixture) openFromShelf(t *testing.T) {
	t.Helper()
	if err := f.tt.Click("打开书籍:图文测试书"); err != nil {
		t.Fatalf("open book from shelf: %v", err)
	}
}

func turnToPageForImgTest(t *testing.T, app *App, tt *myui.Tester, pi int) {
	t.Helper()
	rs := app.reader
	for i := 0; i < 30 && rs.pageIdx.Peek() != pi; i++ {
		d := 1
		if rs.pageIdx.Peek() > pi {
			d = -1
		}
		rs.turnPage(d)
		tt.Frame()
	}
	if rs.pageIdx.Peek() != pi {
		t.Fatalf("could not reach page %d (at %d)", pi, rs.pageIdx.Peek())
	}
}

func pageIndexOfBlockImage(lay *typeset.ChapterLayout, src string) int {
	if lay == nil {
		return -1
	}
	for pi := range lay.Pages {
		if visiblePageImage(lay, pi, src) != nil {
			return pi
		}
	}
	return -1
}

func scrollBlockLine(lay *typeset.ChapterLayout, src string) *typeset.Line {
	if lay == nil {
		return nil
	}
	for i := range lay.ScrollLines {
		l := &lay.ScrollLines[i]
		if l.IsImage && l.ImageSrc == src {
			return l
		}
	}
	return nil
}

func selectionAroundFirstTag(body string) (start, end int) {
	tags := text.FindImageTags(body)
	if len(tags) == 0 {
		return 0, 0
	}
	all := []rune(body)
	r0 := len([]rune(body[:tags[0].Start]))
	r1 := len([]rune(body[:tags[0].End]))
	s := max(r0-8, 0)
	e := min(r1+10, len(all))
	return typeset.UTF16Len(string(all[:s])), typeset.UTF16Len(string(all[:e]))
}

func TestOnlineImagesPagedScrollLoadAndSelectionClean(t *testing.T) {
	html := `<p>` + strings.Repeat("渡口夜雨落在青石板上，灯影轻轻摇晃。", 4) + `</p>` +
		`<p><img src="/pic/block.png"/></p>` +
		`<p><img src="/pic/opt.png,{&quot;headers&quot;:{&quot;X-Opt&quot;:&quot;opt-value&quot;},&quot;webView&quot;:true}"/></p>` +
		`<p>` + strings.Repeat("插图之后的段落用来核对阅读位置保持不变。", 14) + `</p>`
	f := newOnlineImgFixture(t, "", html, 2)
	app, tt, rs := f.app, f.tt, f.app.reader
	bookURL := f.book.URL

	f.openFromShelf(t)
	waitUntil(t, tt, 5*time.Second, "chapter with online img tags laid out", func() bool {
		b := rs.chapterBody.Peek()
		return !rs.loading.Peek() && strings.Contains(b, `<img src="`+f.base+`/pic/block.png">`) &&
			strings.Contains(b, `webView":true`) && rs.currentLayout() != nil && len(rs.currentLayout().Pages) >= 2
	})
	body := rs.chapterBody.Peek()
	srcs := text.ImageSrcs(body)
	if len(srcs) != 2 {
		t.Fatalf("expected 2 online image srcs, got %v", srcs)
	}
	blockSrc, optSrc := srcs[0], srcs[1]

	_, stBlock, _ := rs.images.lookup(bookURL, blockSrc)
	_, stOpt, _ := rs.images.lookup(bookURL, optSrc)
	if stBlock != readerImageLoading || stOpt != readerImageLoading {
		t.Fatalf("expected loading placeholders before gate opens, got %v %v", stBlock, stOpt)
	}

	// Turn past the placeholder images; loading them later must not move charPos.
	lay := rs.currentLayout()
	outroPage := min(pageIndexOfBlockImage(lay, blockSrc)+1, len(lay.Pages)-1)
	turnToPageForImgTest(t, app, tt, outroPage)
	posBefore := rs.charPos.Peek()

	f.closeGate()
	waitUntil(t, tt, 5*time.Second, "online images decoded and sized", func() bool {
		_, s1, _ := rs.images.lookup(bookURL, blockSrc)
		_, s2, _ := rs.images.lookup(bookURL, optSrc)
		dw1, dh1, ok1 := rs.images.cachedDims(bookURL, blockSrc)
		dw2, dh2, ok2 := rs.images.cachedDims(bookURL, optSrc)
		return s1 == readerImageReady && s2 == readerImageReady && ok1 && ok2 && dw1 == 600 && dh1 == 300 && dw2 == 400 && dh2 == 400
	})
	waitUntil(t, tt, 3*time.Second, "relayout settled with natural dims", func() bool {
		l := rs.currentLayout()
		img := layoutImage(l, blockSrc)
		return img != nil && math.Abs(float64(img.ImageW/img.ImageH-2)) < 0.05
	})
	tt.Frame()
	if got := rs.charPos.Peek(); got != posBefore {
		t.Fatalf("reading position moved when images loaded: got %d, want %d", got, posBefore)
	}
	if f.badHeader.Load() != 0 {
		t.Fatalf("%d image requests missed source header, cookie or option header", f.badHeader.Load())
	}
	if f.webPages.Load() != 0 {
		t.Fatalf("image loading opened %d browser/webview pages", f.webPages.Load())
	}

	// Tap block image in paged mode to preview, then close via its labeled button.
	lay = rs.currentLayout()
	pi := pageIndexOfBlockImage(lay, blockSrc)
	if pi < 0 {
		t.Fatal("block image missing after decode")
	}
	turnToPageForImgTest(t, app, tt, pi)
	tt.Frame()
	prefs := app.prefs.Peek()
	img := visiblePageImage(rs.currentLayout(), rs.pageIdx.Peek(), blockSrc)
	tt.ClickAt(myui.Point{X: prefs.MarginX + img.ImageX + img.ImageW/2, Y: prefs.MarginY + 26 + img.Y + img.ImageH/2})
	waitUntil(t, tt, 3*time.Second, "paged online image preview opens", func() bool {
		p := rs.preview.Peek()
		return p.Open && p.Src == blockSrc && tt.HasText(locales.ReaderCloseImagePreview())
	})
	if err := tt.Click(locales.ReaderCloseImagePreview()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "paged preview closed", func() bool { return !rs.preview.Peek().Open })

	// Selection copy and bookmark covering an <img> tag never expose markup.
	selStart, selEnd := selectionAroundFirstTag(body)
	rs.setSelection(selStart, selEnd)
	tt.Frame()
	wantSel := rs.selectionText()
	if wantSel == "" || strings.Contains(wantSel, "<img") || strings.Contains(wantSel, "X-Opt") {
		t.Fatalf("selection text contains markup: %q", wantSel)
	}
	if err := tt.Click(locales.ReaderCopySelectionLabel()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "clean selection copied", func() bool {
		return f.copied == wantSel && !rs.sel.active.Peek()
	})

	rs.setSelection(selStart, selEnd)
	tt.Frame()
	if err := tt.Click(locales.ReaderAddBookmarkForSelectionLabel()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "bookmark editor opens", func() bool {
		return app.bookmarks.dialogOpen.Peek()
	})
	if q := app.bookmarks.dialogText.Peek(); strings.Contains(q, "<img") || strings.TrimSpace(q) == "" {
		t.Fatalf("bookmark dialog quote is dirty or empty: %q", q)
	}
	if err := tt.Click(locales.BookmarkSave()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "bookmark saved to database", func() bool {
		if app.bookmarks.dialogOpen.Peek() {
			return false
		}
		bms, err := f.db.Bookmarks()
		return err == nil && len(bms) == 1 && !strings.Contains(bms[0].BookText, "<img")
	})
	bms, _ := f.db.Bookmarks()
	if pos := resolveBookmarkPos(body, bms[0].BookText, 0); pos < 0 || pos > typeset.UTF16Len(body) {
		t.Fatalf("resolveBookmarkPos out of range: %d", pos)
	}

	// currentPageText on a page with images is also clean.
	piImg := pageIndexOfBlockImage(rs.currentLayout(), blockSrc)
	if piImg >= 0 {
		turnToPageForImgTest(t, app, tt, piImg)
		if pgText := rs.currentPageText(); strings.Contains(pgText, "<img") {
			t.Fatalf("currentPageText leaked img tag: %q", pgText)
		}
	}

	// Switch to continuous scroll through the reader menu and tap the image there.
	tt.Frame()
	tt.Key(0, myui.KeyEnter)
	waitUntil(t, tt, 3*time.Second, "reader menu opens", func() bool { return rs.showMenu.Peek() })
	if err := tt.Click("排版"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("滚动"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "scroll mode enabled", func() bool { return app.prefs.Peek().ScrollMode })
	if err := tt.Click("收起阅读设置"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "reader menu closed in scroll mode", func() bool {
		return !rs.showMenu.Peek() && !rs.showConfig.Peek()
	})
	waitUntil(t, tt, 3*time.Second, "scroll layout has block image", func() bool {
		return scrollBlockLine(rs.currentLayout(), blockSrc) != nil
	})
	var tapPt myui.Point
	visible := false
	for i := 0; i < 50; i++ {
		tt.Frame()
		prefs = app.prefs.Peek()
		l := scrollBlockLine(rs.currentLayout(), blockSrc)
		y := scrollTextTop(prefs) - rs.scrollState.Y() + l.Y + l.ImageH/2
		if y > 120 && y < 700 {
			tapPt = myui.Point{X: prefs.MarginX + l.ImageX + l.ImageW/2, Y: y}
			visible = true
			break
		}
		dy := float32(300)
		if y > 700 {
			dy = 300
		} else {
			dy = -300
		}
		tt.SendScroll(myui.Point{X: 200, Y: 380}, myui.ScrollEvent{DY: dy, Precise: true})
	}
	if !visible {
		t.Fatal("could not scroll online image into view")
	}
	tt.ClickAt(tapPt)
	waitUntil(t, tt, 3*time.Second, "scroll online image preview opens", func() bool {
		p := rs.preview.Peek()
		return p.Open && p.Src == blockSrc
	})
	if err := tt.Click(locales.ReaderCloseImagePreview()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "scroll preview closes", func() bool { return !rs.preview.Peek().Open })
	assertCleanTester(t, tt)
}

func TestOnlineImagesFailedPreviewRetrySilentAndFull(t *testing.T) {
	html := `<p>失败插图之前的前言正文，足够排版一行以上。</p><p><img src="/pic/flaky.png"/></p><p>` +
		strings.Repeat("失败插图之后的正文，保证书籍正常阅读。", 12) + `</p>`
	f := newOnlineImgFixture(t, "FULL", html, 1)
	app, tt, rs := f.app, f.tt, f.app.reader
	bookURL := f.book.URL
	flakySrc := f.base + "/pic/flaky.png"

	f.openFromShelf(t)
	waitUntil(t, tt, 5*time.Second, "flaky image reaches failed state", func() bool {
		_, st, _ := rs.images.lookup(bookURL, flakySrc)
		return st == readerImageFailed
	})
	if f.badHeader.Load() != 0 || f.webPages.Load() != 0 {
		t.Fatalf("unexpected bad headers (%d) or web pages (%d) on 403 image", f.badHeader.Load(), f.webPages.Load())
	}

	pi := -1
	waitUntil(t, tt, 5*time.Second, "failed image keeps its block line", func() bool {
		pi = pageIndexOfBlockImage(rs.currentLayout(), flakySrc)
		return pi >= 0
	})
	turnToPageForImgTest(t, app, tt, pi)
	tt.Frame()
	prefs := app.prefs.Peek()
	img := visiblePageImage(rs.currentLayout(), rs.pageIdx.Peek(), flakySrc)
	tt.ClickAt(myui.Point{X: prefs.MarginX + img.ImageX + img.ImageW/2, Y: prefs.MarginY + 26 + img.Y + img.ImageH/2})
	waitUntil(t, tt, 3*time.Second, "failed preview opens with retry button", func() bool {
		p := rs.preview.Peek()
		return p.Open && p.Src == flakySrc && tt.HasText(locales.ReaderImageRetry())
	})
	beforeRetryHits := f.hits("/pic/flaky.png")
	f.flakyOK.Store(true)
	if err := tt.Click(locales.ReaderImageRetry()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "retry loads image and hides retry button", func() bool {
		_, st, _ := rs.images.lookup(bookURL, flakySrc)
		w, h, ok := rs.images.cachedDims(bookURL, flakySrc)
		return rs.preview.Peek().Open && st == readerImageReady && ok && w == 500 && h == 250 && !tt.HasText(locales.ReaderImageRetry())
	})
	if f.hits("/pic/flaky.png") <= beforeRetryHits {
		t.Fatal("retry did not re-request the failed image")
	}
	if err := tt.Click(locales.ReaderCloseImagePreview()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "preview closes after retry", func() bool { return !rs.preview.Peek().Open })
	// FULL style scales the 500x250 picture to full text width once decoded.
	waitUntil(t, tt, 3*time.Second, "FULL image fills text width", func() bool {
		l := rs.currentLayout()
		bi := layoutImage(l, flakySrc)
		return bi != nil && math.Abs(float64(bi.ImageW-l.Config.Width)) < 1.5 &&
			math.Abs(float64(bi.ImageH-bi.ImageW/2)) < 1.5
	})
	if f.webPages.Load() != 0 {
		t.Fatalf("verification/login window opened during image retry: %d", f.webPages.Load())
	}
}

func TestOnlineImageStyleTextInlineFromSourceRule(t *testing.T) {
	html := `<p>` + strings.Repeat("前文雨声轻落，", 3) +
		`<img src="/pic/inline.png,{&quot;headers&quot;:{&quot;X-Opt&quot;:&quot;opt-value&quot;}}"/>` +
		strings.Repeat("后文灯影晃动，", 3) + `</p><p>` + strings.Repeat("后续段落文字充实版面。", 25) + `</p>`
	f := newOnlineImgFixture(t, "TEXT", html, 1)
	app, tt, rs := f.app, f.tt, f.app.reader
	bookURL := f.book.URL

	f.openFromShelf(t)
	var inlineSrc string
	waitUntil(t, tt, 5*time.Second, "source TEXT imageStyle applied with inline object", func() bool {
		l := rs.currentLayout()
		if l == nil || l.Config.ImageStyle != "TEXT" {
			return false
		}
		for i := range l.ScrollLines {
			ln := &l.ScrollLines[i]
			for _, im := range ln.InlineImages {
				_, st, _ := rs.images.lookup(bookURL, im.Src)
				if st == readerImageReady {
					inlineSrc = im.Src
					return true
				}
			}
		}
		return false
	})
	if !strings.Contains(inlineSrc, `,{`) || !strings.Contains(inlineSrc, "X-Opt") {
		t.Fatalf("inline image src lost ,{options}: %q", inlineSrc)
	}
	if !strings.Contains(rs.chapterBody.Peek(), "<img src=") {
		t.Fatal("chapterBody was rewritten to drop <img> tag")
	}
	if f.badHeader.Load() != 0 {
		t.Fatal("inline image request missed option header")
	}

	// Find the inline image on a page and tap its exact rect to preview it.
	lay := rs.currentLayout()
	pi, lineIdx := -1, -1
	for pIdx := range lay.Pages {
		for lIdx := range lay.Pages[pIdx].Lines {
			if len(lay.Pages[pIdx].Lines[lIdx].InlineImages) > 0 {
				pi, lineIdx = pIdx, lIdx
				break
			}
		}
		if pi >= 0 {
			break
		}
	}
	if pi < 0 {
		t.Fatal("paged lines have no InlineImages for TEXT style")
	}
	turnToPageForImgTest(t, app, tt, pi)
	tt.Frame()
	prefs := app.prefs.Peek()
	ln := rs.currentLayout().Pages[rs.pageIdx.Peek()].Lines[lineIdx]
	im := ln.InlineImages[0]
	tt.ClickAt(myui.Point{X: prefs.MarginX + im.X + im.W/2, Y: prefs.MarginY + 26 + ln.Y + im.Y + im.H/2})
	waitUntil(t, tt, 3*time.Second, "inline image preview opens from tap", func() bool {
		p := rs.preview.Peek()
		return p.Open && p.Src == inlineSrc
	})
	if err := tt.Click(locales.ReaderCloseImagePreview()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "inline preview closes", func() bool { return !rs.preview.Peek().Open })

	body := rs.chapterBody.Peek()
	selStart, selEnd := selectionAroundFirstTag(body)
	rs.setSelection(selStart, selEnd)
	tt.Frame()
	selText := rs.selectionText()
	if selText == "" || strings.Contains(selText, "<img") || !strings.Contains(selText, "前文") || !strings.Contains(selText, "后文") {
		t.Fatalf("selection around inline image = %q", selText)
	}
}

func TestOnlineImagesOfflineDownloadAndUICacheClear(t *testing.T) {
	html := `<p>离线缓存章节正文，图片应该随章节一起保存。</p><p><img src="/pic/off.png"/></p>` +
		`<p>第二段正文继续描述江湖夜雨。</p><p><img src="/pic/off2.png"/></p><p>本章结尾。</p>`
	f := newOnlineImgFixture(t, "", html, 2)
	app, tt, rs := f.app, f.tt, f.app.reader
	bookURL := f.book.URL
	off1 := f.base + "/pic/off.png"
	off2 := f.base + "/pic/off2.png"

	// Open the offline cache screen via Settings and start caching from its button.
	if err := tt.Click("底部:设置"); err != nil {
		t.Fatal(err)
	}
	tt.Scroll(myui.Point{X: 200, Y: 400}, 0, 200) // the row can start behind the bottom bar
	tt.Frame()
	if err := tt.Click(locales.SettingsOpenOfflineCache()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "offline cache screen open", func() bool {
		return app.screen.Peek() == ScreenCache && !app.cache.loading.Peek() && tt.HasText("图文测试书")
	})
	if err := tt.Click(locales.CacheStartCacheA11y("图文测试书")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 15*time.Second, "book cached including its pictures", func() bool {
		st, ok := app.download.State(bookURL)
		return ok && st.Status == download.StatusDone && app.download.ImageStore().Exists(bookURL, off1) && app.download.ImageStore().Exists(bookURL, off2)
	})
	ch1Cached, ok, err := f.db.Content(f.chs[0])
	if err != nil || !ok || !strings.Contains(ch1Cached, `<img src="`+off1+`">`) {
		t.Fatalf("cached chapter body does not share reader image URL: ok=%v err=%v body=%q", ok, err, ch1Cached)
	}

	// Online open shows the cached pictures too.
	app.screen.Set(ScreenMain)
	app.tab.Set(TabShelf)
	tt.Frame()
	f.openFromShelf(t)
	waitUntil(t, tt, 5*time.Second, "reader shows downloaded images", func() bool {
		_, s1, _ := rs.images.lookup(bookURL, off1)
		_, s2, _ := rs.images.lookup(bookURL, off2)
		return s1 == readerImageReady && s2 == readerImageReady
	})
	rs.closeReader()
	tt.Frame()

	// Go offline completely: pictures and chapters must come from local storage.
	f.srv.Close()
	app.screen.Set(ScreenMain)
	app.tab.Set(TabShelf)
	tt.Frame()
	f.openFromShelf(t)
	waitUntil(t, tt, 5*time.Second, "offline reader renders cached pictures from disk", func() bool {
		_, s1, _ := rs.images.lookup(bookURL, off1)
		_, s2, _ := rs.images.lookup(bookURL, off2)
		dw1, dh1, ok1 := rs.images.cachedDims(bookURL, off1)
		dw2, dh2, ok2 := rs.images.cachedDims(bookURL, off2)
		return rs.fromCache.Peek() && s1 == readerImageReady && s2 == readerImageReady &&
			ok1 && ok2 && dw1 == 360 && dh1 == 180 && dw2 == 320 && dh2 == 160
	})
	// A fresh store instance reads the exact bytes from disk with network gone.
	freshStore := source.NewImageStore(app.cfg.Engine, nil)
	gotBytes, err := freshStore.Get(context.Background(), nil, f.book, off2)
	if err != nil || !bytes.Equal(gotBytes, f.pngOff2) {
		t.Fatalf("offline fresh ImageStore Get = len %d, err %v", len(gotBytes), err)
	}
	if raw, err := os.ReadFile(app.download.ImageStore().Path(bookURL, off1)); err != nil || !bytes.Equal(raw, f.pngOff) {
		t.Fatalf("cached image file on disk mismatch: err=%v", err)
	}

	// Clear the book's cache through the cache screen's own buttons.
	rs.closeReader()
	tt.Frame()
	if err := tt.Click("底部:设置"); err != nil {
		t.Fatal(err)
	}
	tt.Scroll(myui.Point{X: 200, Y: 400}, 0, 200) // the row can start behind the bottom bar
	tt.Frame()
	if err := tt.Click(locales.SettingsOpenOfflineCache()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "cache screen reopened offline", func() bool {
		return app.screen.Peek() == ScreenCache && !app.cache.loading.Peek()
	})
	if err := tt.Click(locales.CacheClearBookA11y("图文测试书")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "clear-book confirm dialog opens", func() bool {
		return app.cache.confirmOpen.Peek()
	})
	if err := tt.Click(locales.CacheConfirmClear()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "book cache and picture files cleared", func() bool {
		if app.cache.busy.Peek() {
			return false
		}
		_, contentOK, _ := f.db.Content(f.chs[0])
		return !contentOK && !app.download.ImageStore().Exists(bookURL, off1) && !app.download.ImageStore().Exists(bookURL, off2)
	})
	// In-memory reader bitmaps/dims were also dropped.
	if _, _, ok := rs.images.cachedDims(bookURL, off1); ok {
		t.Fatal("reader in-memory image dims survived cache clear")
	}
}

func TestBookmarkPosWithInlineImageTags(t *testing.T) {
	tag1 := `<img src="https://img.example/p.png,{"a":1}">`
	tag2 := `<img src="https://img.example/q.png">`
	body := "第一章夜雨。" + tag1 + "后文灯影继续。\n" + tag2 + "\n末段文字结尾。"
	if got := resolveBookmarkPos(body, "夜雨。后文灯影", 0); got != typeset.UTF16Len("第一章") {
		t.Fatalf("inline tag quote resolved to offset %d, want %d", got, typeset.UTF16Len("第一章"))
	}
	wantPos := typeset.UTF16Len(body[:strings.Index(body, "末段文字结尾")])
	if got := resolveBookmarkPos(body, "末段文字结尾", typeset.UTF16Len(body)); got != wantPos {
		t.Fatalf("bookmark after dropped tag line resolved to %d, want %d", got, wantPos)
	}
}

func TestOnlineImagesInBookNotOnShelf(t *testing.T) {
	f := newOnlineImgFixture(t, "", `<p>正文。</p><p><img src="/pic/off.png"/></p>`, 1)
	if err := f.db.DeleteBook(f.book.URL); err != nil {
		t.Fatal(err)
	}
	f.app.openReader(f.book, f.chs, 0, 0, false)
	waitUntil(t, f.tt, 5*time.Second, "picture of an unshelved book", func() bool {
		_, st, _ := f.app.reader.images.lookup(f.book.URL, f.base+"/pic/off.png")
		return st == readerImageReady
	})
}
