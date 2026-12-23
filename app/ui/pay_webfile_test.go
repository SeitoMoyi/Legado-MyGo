package ui

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func payTestSite(t *testing.T, payAction string) (*httptest.Server, *model.BookSource, *atomic.Int32, *atomic.Int32, *atomic.Bool) {
	t.Helper()
	var buyHits, ch2Hits atomic.Int32
	var purchased atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/book/1", func(w http.ResponseWriter, r *http.Request) {
		payFlag := "false"
		if purchased.Load() {
			payFlag = "true"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><h1 class="t">付费测试书</h1>
			<div class="toc"><ul>
				<li><a class="c" href="/book/1/c1" data-vip="false" data-pay="false">第一章 免费</a></li>
				<li><a class="c" href="/book/1/c2" data-vip="true" data-pay="%s">第二章 付费</a></li>
				<li><a class="c" href="/book/1/c3" data-vip="true" data-pay="true">第三章 已购</a></li>
			</ul></div></body></html>`, payFlag)
	})
	mux.HandleFunc("/book/1/c1", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><div id="content">第一章免费正文</div></body></html>`))
	})
	mux.HandleFunc("/book/1/c2", func(w http.ResponseWriter, r *http.Request) {
		ch2Hits.Add(1)
		body := "未购买预览正文"
		if purchased.Load() {
			body = "购买后的完整正文，已经足够长了可以正常阅读排版。"
		}
		_, _ = fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, body)
	})
	mux.HandleFunc("/book/1/c3", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><div id="content">第三章已购正文</div></body></html>`))
	})
	mux.HandleFunc("/buy", func(w http.ResponseWriter, r *http.Request) {
		buyHits.Add(1)
		purchased.Store(true)
		_, _ = w.Write([]byte("true"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	src := &model.BookSource{
		URL: srv.URL, Name: "付费测试源", Type: model.SourceText, Enabled: true,
		SearchURL: srv.URL + "/s?q={{key}}",
		Search:    &model.ListRule{BookList: ".book", Name: ".n@text", BookURL: ".n@href"},
		Toc: &model.TocRule{
			ChapterList: "li", ChapterName: "a@text", ChapterURL: "a@href",
			IsVip: "a@data-vip", IsPay: "a@data-pay",
		},
		Info:    &model.InfoRule{Name: ".t@text", TocURL: ".toc@text"},
		Content: &model.ContentRule{Content: "#content@text", PayAction: payAction},
	}
	return srv, src, &buyHits, &ch2Hits, &purchased
}

func openPaidReaderAt(t *testing.T, app *App, db *store.Store, tt *myui.Tester, src *model.BookSource, srvURL string, idx int) (*model.Book, []*model.Chapter) {
	t.Helper()
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{URL: srvURL + "/book/1", Origin: src.URL, OriginName: src.Name, Name: "付费测试书", Author: "作者", Type: model.BookText}
	chs, err := app.cfg.Engine.Toc(t.Context(), src, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(b.URL, chs); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(chs[1], "数据库缓存的旧预览正文"); err != nil {
		t.Fatal(err)
	}
	// The detail page leaves the contents page in the book it opens.
	b.TocURL = b.URL
	b.TocHTML = `<ul><li><a href="/book/1/c1">第一章 免费</a></li><li><a href="/book/1/c2" data-vip="true">第二章 付费</a></li>` +
		`<li><a href="/book/1/c3" data-vip="true" data-pay="true">第三章 已购</a></li></ul>`
	app.openReader(b, chs, idx, 0, true)
	waitUntil(t, tt, 5*time.Second, "chapter loaded", func() bool {
		return app.screen.Peek() == ScreenReader && !app.reader.loading.Peek() && app.reader.chapterBody.Peek() != ""
	})
	waitUntil(t, tt, 5*time.Second, "source loaded for pay", func() bool {
		return app.reader.pay.src.Peek() != nil
	})
	return b, chs
}

func ensurePayReaderMenu(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	if !app.reader.showMenu.Peek() {
		openReaderMenu(t, app, tt)
	}
}

func openPayReaderOverflow(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	if app.reader.overflowOpen.Peek() {
		return
	}
	ensurePayReaderMenu(t, app, tt)
	click(t, tt, "阅读更多选项")
	settle(tt)
}

func TestReaderPayConfirmAsksFirstAndRefreshesChapter(t *testing.T) {
	srv, src, buyHits, ch2Hits, _ := payTestSite(t, "placeholder")
	src.Content.PayAction = `java.post('` + srv.URL + `/buy', 'c='+chapter.index, {}).body()`
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "pay.db"), nil)
	tt := myui.NewTester(app.View, 420, 800)
	defer tt.Close()
	tt.Frame()

	b, _ := openPaidReaderAt(t, app, db, tt, src, srv.URL, 1)

	// TOC marks the unpaid VIP chapter and not the bought one.
	ensurePayReaderMenu(t, app, tt)
	click(t, tt, "目录")
	waitUntil(t, tt, 3*time.Second, "toc drawer", func() bool { return tt.HasText("关闭目录") })
	badges := 0
	for _, s := range tt.Texts() {
		if s == locales.PayChapterLockedBadge() {
			badges++
		}
	}
	if badges != 1 {
		t.Fatalf("expected 1 unpaid badge in TOC, got %d; texts=%q", badges, tt.Texts())
	}
	click(t, tt, "关闭目录")

	// Paid chapter offers no purchase action.
	rs := app.reader
	rs.loadChapter(2, 0, false)
	waitUntil(t, tt, 5*time.Second, "chapter 3 loaded", func() bool {
		return rs.chapterIdx.Peek() == 2 && !rs.loading.Peek()
	})
	openPayReaderOverflow(t, app, tt)
	settle(tt)
	if tt.HasText(locales.PayChapterMenu()) {
		t.Fatalf("paid chapter should not offer 购买本章: %q", tt.Texts())
	}
	rs.loadChapter(1, 0, false)
	waitUntil(t, tt, 5*time.Second, "back on chapter 2", func() bool {
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek()
	})
	openPayReaderOverflow(t, app, tt)
	settle(tt)
	if !tt.HasText(locales.PayChapterMenu()) {
		t.Fatalf("unpaid VIP chapter should offer 购买本章: %q", tt.Texts())
	}
	click(t, tt, locales.PayChapterMenu())
	waitUntil(t, tt, 3*time.Second, "pay confirm dialog", func() bool {
		return tt.HasText(locales.PayChapterConfirmBody("付费测试书", "第二章 付费"))
	})
	settle(tt)
	if buyHits.Load() != 0 || ch2Hits.Load() > 1 {
		t.Fatalf("purchase rule or chapter fetch ran before confirm: buy=%d ch2=%d", buyHits.Load(), ch2Hits.Load())
	}
	if app.volumeKeyCaptureActivePeek() {
		t.Fatal("volume keys must not turn pages while pay dialog is open")
	}

	// Confirming never buys a chapter other than the one the dialog named.
	rs.pay.chapter = "another chapter"
	click(t, tt, locales.PayChapterConfirm())
	waitUntil(t, tt, 3*time.Second, "dialog closed for a moved page", func() bool { return !rs.pay.open.Peek() })
	settle(tt)
	if buyHits.Load() != 0 {
		t.Fatal("bought a chapter the user was not asked about")
	}
	app.openReaderPayDialog()
	waitUntil(t, tt, 3*time.Second, "pay confirm dialog again", func() bool {
		return tt.HasText(locales.PayChapterConfirmBody("付费测试书", "第二章 付费"))
	})
	settle(tt)

	beforeCh2Hits := ch2Hits.Load()
	click(t, tt, locales.PayChapterConfirm())
	waitUntil(t, tt, 10*time.Second, "purchase and refresh finished", func() bool {
		return buyHits.Load() == 1 && !rs.pay.busy.Peek() && !rs.pay.open.Peek() &&
			rs.chapterIdx.Peek() == 1 && strings.Contains(rs.chapterBody.Peek(), "购买后的完整正文")
	})
	if ch2Hits.Load() <= beforeCh2Hits {
		t.Fatalf("chapter 2 was not fetched again after purchase, hits=%d", ch2Hits.Load())
	}
	savedChs, err := db.Chapters(b.URL)
	if err != nil || len(savedChs) != 3 || !savedChs[1].IsPay {
		t.Fatalf("DB chapter isPay after purchase = %+v, %v", savedChs, err)
	}
	cached, ok, err := db.Content(savedChs[1])
	if err != nil || !ok || !strings.Contains(cached, "购买后的完整正文") {
		t.Fatalf("cached content after purchase = %q ok=%v err=%v", cached, ok, err)
	}
	openPayReaderOverflow(t, app, tt)
	settle(tt)
	if tt.HasText(locales.PayChapterMenu()) {
		t.Fatal("purchase menu should disappear once chapter is paid")
	}
	assertCleanTester(t, tt)
}

func TestReaderPayURLResultOpensSourceBrowserPage(t *testing.T) {
	srv, src, buyHits, _, purchased := payTestSite(t, "placeholder")
	// Rule returns a purchase page address on this site.
	src.Content.PayAction = fmt.Sprintf(`"%s/payweb"`, srv.URL)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "payurl.db"), nil)
	page := &fakeBrowserPage{html: "<html><body>pay page</body></html>", jar: "sid=paycookie"}
	optsCh := make(chan BrowserPageOptions, 2)
	app.cfg.OpenBrowserPage = func(_ context.Context, o BrowserPageOptions, _ LoginPageEvents) (BrowserPage, error) {
		optsCh <- o
		return page, nil
	}
	tt := myui.NewTester(app.View, 420, 800)
	defer tt.Close()
	tt.Frame()

	openPaidReaderAt(t, app, db, tt, src, srv.URL, 1)
	openPayReaderOverflow(t, app, tt)
	settle(tt)
	click(t, tt, locales.PayChapterMenu())
	waitUntil(t, tt, 3*time.Second, "pay dialog", func() bool {
		return tt.HasText(locales.PayChapterConfirmBody("付费测试书", "第二章 付费"))
	})
	settle(tt)
	if app.verify.prompt.Peek() != nil {
		t.Fatal("browser page opened before user confirmed")
	}
	click(t, tt, locales.PayChapterConfirm())
	waitUntil(t, tt, 5*time.Second, "source browser page opened", func() bool {
		return len(optsCh) > 0
	})
	got := <-optsCh
	if got.URL != srv.URL+"/payweb" || got.SourceURL != src.URL {
		t.Fatalf("browser options = %+v", got)
	}
	waitUntil(t, tt, 5*time.Second, "browser prompt visible", func() bool {
		return app.verify.prompt.Peek() != nil && tt.HasText("关闭验证页面")
	})
	if buyHits.Load() != 0 {
		t.Fatal("URL payAction should not hit /buy endpoint")
	}
	// User finishes paying in the opened page and closes it; contents then report paid.
	purchased.Store(true)
	click(t, tt, locales.VerifyComplete())
	waitUntil(t, tt, 10*time.Second, "refresh after browser closed", func() bool {
		return !app.reader.pay.busy.Peek() && app.verify.prompt.Peek() == nil &&
			app.reader.chapterIdx.Peek() == 1 && strings.Contains(app.reader.chapterBody.Peek(), "购买后的完整正文")
	})
	savedChs, err := app.cfg.Store.Chapters(srv.URL + "/book/1")
	if err != nil || len(savedChs) != 3 || !savedChs[1].IsPay {
		t.Fatalf("DB chapter isPay after web page purchase = %+v, %v", savedChs, err)
	}
	assertCleanTester(t, tt)
}

func TestWebFileSearchDetailChooseDownloadAndImport(t *testing.T) {
	txtA := "第一章 甲文件开篇\n\n甲文件的正文内容，足够多的文字。\n"
	txtB := "第一章 乙文件开篇\n\n乙文件的正文内容，用来区分下载的是第二个链接。\n"
	var tocHits, aHits, bHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<div class="item"><a class="n" href="/book/w1">文件书甲</a><span class="au">作者甲</span></div>`))
	})
	mux.HandleFunc("/book/w1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "wf_sess=cookie123; Path=/")
		_, _ = w.Write([]byte(`<html><body>
			<div class="t">文件书甲</div><div class="au">作者甲</div>
			<p class="intro">线上简介内容</p><img class="cv" src="/cover.png"/>
			<a class="f" href="/files/part-a.txt">一</a>
			<a class="f" href="/files/part-b.txt">二</a>
		</body></html>`))
	})
	checkDL := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-File-Token") != "tok-9" || !strings.Contains(r.Header.Get("Cookie"), "wf_sess=cookie123") {
			http.Error(w, "missing source headers or cookies", 403)
			return false
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		return true
	}
	mux.HandleFunc("/files/part-a.txt", func(w http.ResponseWriter, r *http.Request) {
		aHits.Add(1)
		if checkDL(w, r) {
			_, _ = w.Write([]byte(txtA))
		}
	})
	mux.HandleFunc("/files/part-b.txt", func(w http.ResponseWriter, r *http.Request) {
		bHits.Add(1)
		if checkDL(w, r) {
			_, _ = w.Write([]byte(txtB))
		}
	})
	mux.HandleFunc("/toc-never", func(w http.ResponseWriter, r *http.Request) { tocHits.Add(1) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	src := &model.BookSource{
		URL: srv.URL, Name: "网盘下载源", Type: model.SourceFile, Enabled: true, EnabledCookies: true,
		Header:    `{"X-File-Token":"tok-9"}`,
		SearchURL: srv.URL + "/search?q={{key}}",
		Search: &model.ListRule{
			BookList: ".item", Name: ".n@text", BookURL: ".n@href", Author: ".au@text",
		},
		Info: &model.InfoRule{
			Name: ".t@text", Author: ".au@text", Intro: ".intro@text", CoverURL: ".cv@src",
			DownloadURLs: "a.f@href", TocURL: ".toc-never@text",
		},
	}
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "wf.db"), nil)
	userDir := filepath.Join(t.TempDir(), "userdata")
	app.cfg.UserDataDir = userDir
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.cfg.Engine.Net.Cookies.Set(src.URL, "wf_sess=cookie123")

	tt := myui.NewTester(app.View, 420, 800)
	defer tt.Close()
	tt.Frame()

	click(t, tt, "底部:搜索")
	app.searchQuery.Set("文件书")
	tt.Frame()
	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "file search result", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("搜索结果:文件书甲")
	})
	click(t, tt, "搜索结果:文件书甲")
	waitUntil(t, tt, 10*time.Second, "web file detail loaded with 2 files", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() &&
			len(app.webFile.files.Peek()) == 2 && app.webFile.files.Peek()[0].Name == "part-a.txt" &&
			app.webFile.files.Peek()[1].Name == "part-b.txt"
	})
	if tocHits.Load() != 0 || tt.HasText(locales.DetailEmptyToc()) {
		t.Fatalf("webFile detail must not load chapter TOC: tocHits=%d texts=%q", tocHits.Load(), tt.Texts())
	}
	if !tt.HasText(locales.WebFileDownloadRead()) || tt.HasText(locales.DetailStartReading()) {
		t.Fatalf("webFile detail should offer download-and-read: %q", tt.Texts())
	}

	click(t, tt, locales.WebFileDownloadRead())
	waitUntil(t, tt, 3*time.Second, "file choice dialog", func() bool {
		return app.webFile.choiceOpen.Peek() && tt.HasText(locales.WebFileChooseTitle()) && tt.HasText("part-a.txt") && tt.HasText("part-b.txt")
	})
	if aHits.Load() != 0 || bHits.Load() != 0 {
		t.Fatalf("file downloaded before choosing: a=%d b=%d", aHits.Load(), bHits.Load())
	}
	click(t, tt, "part-b.txt")
	waitUntil(t, tt, 15*time.Second, "download imported and opened in reader", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.book.Peek() != nil && local.IsLocal(app.reader.book.Peek()) &&
			!app.reader.loading.Peek()
	})
	if bHits.Load() != 1 || aHits.Load() != 0 {
		t.Fatalf("expected only file B downloaded: a=%d b=%d", aHits.Load(), bHits.Load())
	}
	localBook := app.reader.book.Peek()
	if localBook.Name != "文件书甲" || localBook.Author != "作者甲" || localBook.Intro != "线上简介内容" || localBook.CoverURL != srv.URL+"/cover.png" {
		t.Fatalf("merged metadata wrong: %+v", localBook)
	}
	if localBook.Origin != model.LocalOrigin && !strings.Contains(localBook.Origin, "loc_book") {
		// Import uses LocalOrigin; verify IsLocal above and origin preserved on DB read.
		t.Logf("local origin = %q", localBook.Origin)
	}
	chs, err := db.Chapters(localBook.URL)
	if err != nil || len(chs) == 0 {
		t.Fatalf("imported local book has no chapters in DB: %d, %v", len(chs), err)
	}
	body, err := local.Content(localBook, chs[0])
	if err != nil || !strings.Contains(body, "乙文件的正文内容") {
		t.Fatalf("local chapter content = %q err=%v", body, err)
	}
	dbBooks, err := db.Books()
	if err != nil || len(dbBooks) != 1 || !local.IsLocal(dbBooks[0]) {
		t.Fatalf("shelf should have 1 local book, got %+v err=%v", dbBooks, err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(userDir, "webfiles", "dl-*")); len(dirs) != 0 {
		t.Fatalf("temporary download dirs not cleaned: %v", dirs)
	}
	assertCleanTester(t, tt)
}

func TestWebFileZipChoiceUnsupportedAndCancel(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for name, text := range map[string]string{
		"第一本.txt": "第一章 第一本内容\n\n这是第一本书的正文段落。\n",
		"第二本.txt": "第一章 第二本内容\n\n这是第二本书的正文段落。\n",
	} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(text))
	}
	_ = zw.Close()

	pdfBytes := []byte("%PDF-1.4 fake pdf bytes for external open")
	slowStarted := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/book/z", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<div class="t">压缩包文件书</div><a class="f" href="/dl/pack.zip">包</a>`))
	})
	mux.HandleFunc("/book/p", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<div class="t">PDF书</div><a class="f" href="/dl/read.pdf">pdf</a>`))
	})
	mux.HandleFunc("/book/s", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<div class="t">慢速文件书</div><a class="f" href="/dl/slow.txt">慢</a>`))
	})
	mux.HandleFunc("/dl/pack.zip", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBuf.Bytes())
	})
	mux.HandleFunc("/dl/read.pdf", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(pdfBytes)
	})
	mux.HandleFunc("/dl/slow.txt", func(w http.ResponseWriter, r *http.Request) {
		fl, _ := w.(http.Flusher)
		w.Header().Set("Content-Length", "500000")
		buf := bytes.Repeat([]byte("x"), 4096)
		for i := 0; i < 122; i++ {
			if _, err := w.Write(buf); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
			if i == 2 {
				select {
				case slowStarted <- struct{}{}:
				default:
				}
			}
			time.Sleep(30 * time.Millisecond)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	src := &model.BookSource{
		URL: srv.URL, Name: "压缩下载源", Type: model.SourceFile, Enabled: true,
		Info: &model.InfoRule{Name: ".t@text", DownloadURLs: "a.f@href"},
	}
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "wfx.db"), nil)
	userDir := t.TempDir()
	app.cfg.UserDataDir = userDir
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}

	// 1. ZIP with multiple entries -> entry chooser -> import selected entry.
	bZip := &model.Book{URL: srv.URL + "/book/z", Origin: src.URL, Name: "压缩包文件书", Author: "作者Z", Type: model.BookText | model.BookWebFile}
	app.openDetail(bZip, false)
	tt := myui.NewTester(app.View, 420, 800)
	defer tt.Close()
	waitUntil(t, tt, 10*time.Second, "zip detail files resolved", func() bool {
		return !app.detailBusy.Peek() && len(app.webFile.files.Peek()) == 1
	})
	click(t, tt, locales.WebFileDownloadShelf())
	waitUntil(t, tt, 10*time.Second, "zip entry chooser open", func() bool {
		return app.webFile.zipOpen.Peek() && tt.HasText(locales.ArchiveZipEntryA11y("第一本.txt")) && tt.HasText(locales.ArchiveZipEntryA11y("第二本.txt"))
	})
	if books, _ := db.Books(); len(books) != 0 {
		t.Fatalf("no book should be imported before choosing zip entry: %+v", books)
	}
	click(t, tt, locales.ArchiveZipEntryA11y("第二本.txt"))
	waitUntil(t, tt, 10*time.Second, "second zip entry imported", func() bool {
		b := app.detailBook.Peek()
		return !app.webFile.downloading.Peek() && b != nil && local.IsLocal(b) && app.detailInShelf.Peek() && len(app.detailChapters.Peek()) > 0
	})
	lb := app.detailBook.Peek()
	if lb.Name != "压缩包文件书" || lb.Author != "作者Z" {
		t.Fatalf("zip imported book not merged: %+v", lb)
	}
	body, err := local.Content(lb, app.detailChapters.Peek()[0])
	if err != nil || !strings.Contains(body, "第二本书的正文段落") {
		t.Fatalf("imported entry content = %q, %v", body, err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(userDir, "webfiles", "dl-*")); len(dirs) != 0 {
		t.Fatalf("zip work dir not cleaned: %v", dirs)
	}

	// 2. Unsupported format -> clear message, Open externally and Save to local work.
	bPDF := &model.Book{URL: srv.URL + "/book/p", Origin: src.URL, Name: "PDF书", Author: "丙", Type: model.BookText | model.BookWebFile}
	openedCh := make(chan string, 1)
	app.cfg.OpenFile = func(path string) error {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, pdfBytes) {
			return fmt.Errorf("opened file mismatch: %v", err)
		}
		openedCh <- path
		return nil
	}
	savedCh := make(chan string, 2)
	app.cfg.SaveFilePath = func(name, path string) (string, error) {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, pdfBytes) {
			return "", fmt.Errorf("save source mismatch: %v", err)
		}
		dst := filepath.Join(userDir, "saved-copy.pdf")
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return "", err
		}
		savedCh <- dst
		return dst, nil
	}
	app.openDetail(bPDF, false)
	waitUntil(t, tt, 10*time.Second, "pdf detail loaded", func() bool {
		return !app.detailBusy.Peek() && len(app.webFile.files.Peek()) == 1
	})
	click(t, tt, "下载并阅读")
	waitUntil(t, tt, 10*time.Second, "unsupported format dialog", func() bool {
		return app.webFile.unsupOpen.Peek() && tt.HasText(locales.WebFileUnsupportedTitle())
	})
	if books, _ := db.BookByName("PDF书", "丙"); books != nil && local.IsLocal(books) {
		t.Fatal("unsupported file must not be imported as a local book")
	}
	click(t, tt, locales.WebFileOpenExternal())
	select {
	case p := <-openedCh:
		if !strings.HasPrefix(p, filepath.Join(userDir, "webfiles")) {
			t.Fatalf("external open path outside webfiles dir: %s", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OpenFile callback not called")
	}

	// Save path via a fresh download's Save button.
	app.openDetail(bPDF, false)
	waitUntil(t, tt, 10*time.Second, "pdf detail reloaded", func() bool {
		return !app.detailBusy.Peek() && len(app.webFile.files.Peek()) == 1
	})
	click(t, tt, "下载并阅读")
	waitUntil(t, tt, 10*time.Second, "unsupported dialog again", func() bool { return app.webFile.unsupOpen.Peek() })
	click(t, tt, locales.WebFileSaveToLocal())
	select {
	case dst := <-savedCh:
		if data, err := os.ReadFile(dst); err != nil || !bytes.Equal(data, pdfBytes) {
			t.Fatalf("saved copy bytes wrong: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SaveFilePath callback not called")
	}

	// 3. Cancel mid-download leaves no half file and no imported book.
	bSlow := &model.Book{URL: srv.URL + "/book/s", Origin: src.URL, Name: "慢速文件书", Type: model.BookText | model.BookWebFile}
	app.openDetail(bSlow, false)
	waitUntil(t, tt, 10*time.Second, "slow book detail loaded", func() bool {
		return !app.detailBusy.Peek() && len(app.webFile.files.Peek()) == 1
	})
	click(t, tt, locales.WebFileDownloadShelf())
	<-slowStarted
	waitUntil(t, tt, 5*time.Second, "progress text shown", func() bool { return app.webFile.downloading.Peek() })
	click(t, tt, locales.WebFileCancel())
	waitUntil(t, tt, 5*time.Second, "download canceled", func() bool { return !app.webFile.downloading.Peek() })
	if dirs, _ := filepath.Glob(filepath.Join(userDir, "webfiles", "dl-*")); len(dirs) != 0 {
		for _, d := range dirs {
			entries, _ := os.ReadDir(d)
			t.Fatalf("leftover work dir after cancel: %s (%d entries)", d, len(entries))
		}
	}
	if books, _ := db.BookByName("慢速文件书", ""); books != nil {
		t.Fatal("canceled download must not add a book")
	}
	assertCleanTester(t, tt)
}

func TestRestoredAndroidBackupWebFileBookDownloadsInDetail(t *testing.T) {
	txt := "第一章 备份文件\n\n从 Android 备份恢复的下载书正文。\n"
	mux := http.NewServeMux()
	mux.HandleFunc("/book/b", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<div class="t">备份网盘书</div><div class="au">备份作者</div><a class="f" href="/dl/b.txt">下载</a>`))
	})
	mux.HandleFunc("/dl/b.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(txt))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	srcJSON := fmt.Sprintf(`[{
		"bookSourceUrl": %q, "bookSourceName": "备份下载源", "bookSourceType": 3,
		"enabled": true, "searchUrl": "/s?q={{key}}",
		"ruleBookInfo": {"name": ".t", "author": ".au", "downloadUrls": "a.f@href"}
	}]`, srv.URL)
	booksJSON := `[{"bookUrl": "REPLACE/book/b", "origin": "REPLACE", "name": "备份网盘书", "author": "备份作者", "type": 3}]`
	booksJSON = strings.ReplaceAll(booksJSON, "REPLACE", srv.URL)

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for name, body := range map[string]string{"bookSource.json": srcJSON, "bookshelf.json": booksJSON} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "restore.db"), nil)
	app.cfg.UserDataDir = t.TempDir()
	parsed, err := backup.Parse(zbuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(db, parsed, backup.RestoreOptions{DeviceID: "ui-test"}); err != nil {
		t.Fatal(err)
	}
	restored, err := db.Book(srv.URL + "/book/b")
	if err != nil || restored == nil || restored.Type&model.BookWebFile == 0 {
		t.Fatalf("restored legacy type 3 book = %+v, %v", restored, err)
	}
	src, err := db.Source(srv.URL)
	if err != nil || src == nil || src.Unsupported() != "" {
		t.Fatalf("restored source not usable: %+v, %v", src, err)
	}
	app.reloadShelf()

	tt := myui.NewTester(app.View, 420, 800)
	defer tt.Close()
	tt.Frame()
	app.openDetail(restored, true)
	waitUntil(t, tt, 10*time.Second, "restored detail ready", func() bool {
		return !app.detailBusy.Peek() && len(app.webFile.files.Peek()) == 1
	})
	click(t, tt, locales.WebFileDownloadRead())
	waitUntil(t, tt, 15*time.Second, "restored webFile downloaded and read", func() bool {
		return app.screen.Peek() == ScreenReader && !app.reader.loading.Peek() &&
			app.reader.book.Peek() != nil && local.IsLocal(app.reader.book.Peek())
	})
	body, err := local.Content(app.reader.book.Peek(), app.detailChapters.Peek()[0])
	if err != nil || !strings.Contains(body, "从 Android 备份恢复的下载书正文") {
		t.Fatalf("restored book content = %q, %v", body, err)
	}
}
