package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// switchSite is a small book site serving the same book name for source
// switching tests. Each site has its own chapters and text.
type switchSite struct {
	label   string
	toc     []string
	author  string
	bodies  map[string]string
	search  func(w http.ResponseWriter, r *http.Request) bool
	page    func(w http.ResponseWriter, r *http.Request) bool
	content func(w http.ResponseWriter, r *http.Request) bool
}

func (x *switchSite) serve(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if x.search != nil && x.search(w, r) {
			return
		}
		fmt.Fprintf(w, `<div class="item"><a href="/b">书甲</a><i>%s</i></div>`, x.author)
	})
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if x.page != nil && x.page(w, r) {
			return
		}
		for i, title := range x.toc {
			fmt.Fprintf(w, `<li><a href="/c/%d">%s</a></li>`, i, title)
		}
	})
	mux.HandleFunc("/c/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if x.content != nil && x.content(w, r) {
			return
		}
		body := x.bodies[r.URL.Path]
		if body == "" {
			body = x.label + "正文:" + r.URL.Path
		}
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func startSwitchApp(t *testing.T, ss ...*model.BookSource) (*App, *store.Store, *myui.Tester) {
	t.Helper()
	app, db, tt := startWith(t, ss...)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.PreDownloadNum = 0
		return p
	})
	tt.Frame()
	return app, db, tt
}

func switchChapters(bookURL, origin string, toc []string) []*model.Chapter {
	chs := make([]*model.Chapter, len(toc))
	for i, title := range toc {
		chs[i] = &model.Chapter{
			BookURL: bookURL,
			BaseURL: origin + "/b",
			URL:     fmt.Sprintf("%s/c/%d", origin, i),
			Title:   title,
			Index:   i,
		}
	}
	return chs
}

func saveSwitchBook(t *testing.T, db *store.Store, origin string, toc []string, idx int) *model.Book {
	t.Helper()
	title := ""
	if idx >= 0 && idx < len(toc) {
		title = toc[idx]
	}
	b := &model.Book{
		URL: origin + "/b", Origin: origin, OriginName: "甲", Name: "书甲", Author: "作者",
		Type: model.BookText, CanUpdate: true, Group: 4,
		DurChapterIndex: idx, DurChapterTitle: title, TotalChapterNum: len(toc),
	}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(b.URL, switchChapters(b.URL, origin, toc)); err != nil {
		t.Fatal(err)
	}
	return b
}

func openShelfSwitchReader(t *testing.T, app *App, db *store.Store, tt *myui.Tester, origin string, toc []string, idx int, wantBody string) *model.Book {
	t.Helper()
	b := saveSwitchBook(t, db, origin, toc, idx)
	app.reloadShelf()
	tt.Frame()
	click(t, tt, "打开书籍:书甲")
	waitUntil(t, tt, 5*time.Second, "reader chapter", func() bool {
		rs := app.reader
		return app.screen.Peek() == ScreenReader && rs.open && rs.inShelf &&
			!rs.loading.Peek() && rs.chapterIdx.Peek() == idx &&
			strings.Contains(rs.chapterBody.Peek(), wantBody)
	})
	return b
}

func openReaderMenuAt(t *testing.T, app *App, tt *myui.Tester, p myui.Point) {
	t.Helper()
	tt.Frame()
	tt.ClickAt(p)
	waitUntil(t, tt, 2*time.Second, "reader menu", func() bool { return app.reader.showMenu.Peek() })
}

func openReaderMenu(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	openReaderMenuAt(t, app, tt, myui.Point{X: 210, Y: 380})
}

func openChapterSwitchDialog(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	openReaderMenu(t, app, tt)
	click(t, tt, "阅读更多选项")
	click(t, tt, "单章换源")
	waitUntil(t, tt, 3*time.Second, "chapter switch dialog", func() bool {
		return app.sourceSwitchOpen.Peek() && !app.reader.showMenu.Peek() &&
			app.sourceSwitch.mode == sourceSwitchChapter && tt.HasText("单章换源")
	})
}

func waitSourceCandidate(t *testing.T, app *App, tt *myui.Tester, name string) {
	t.Helper()
	waitUntil(t, tt, 5*time.Second, "candidate source "+name, func() bool {
		return !app.sourceSwitchBusy.Peek() && tt.HasText("使用书源:"+name)
	})
}

func TestChapterSwitchFromReaderOverwritesCacheAndRefreshRestores(t *testing.T) {
	orig := &switchSite{
		label: "甲", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/2": "原站第三章原文"},
	}
	cand := &switchSite{
		label: "乙", author: "作者",
		toc:    []string{"公告", "第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/2": "乙站第二章正文", "/c/3": "乙站替换第三章正文"},
	}
	a, b := orig.serve(t), cand.serve(t)
	app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	book := openShelfSwitchReader(t, app, db, tt, a.URL, orig.toc, 2, "原站第三章原文")
	rs := app.reader
	curCh := rs.currentChapter()
	if curCh == nil || curCh.Title != "第三章" {
		t.Fatalf("current chapter = %+v", curCh)
	}
	if raw, ok, err := db.Content(curCh); err != nil || !ok || !strings.Contains(raw, "原站第三章原文") {
		t.Fatalf("original chapter cache = %q, ok=%v, err=%v", raw, ok, err)
	}

	openChapterSwitchDialog(t, app, tt)
	if !tt.HasText("当前章节：第三章") || !tt.HasText("书甲") {
		t.Fatalf("chapter switch dialog texts = %q", tt.Texts())
	}
	waitSourceCandidate(t, app, tt, "乙")
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "candidate toc picker", func() bool {
		return app.sourceSwitch.tocOpen.Peek() && app.sourceSwitch.matchIdx.Peek() == 3 &&
			tt.HasText("返回书源列表") && tt.HasText("已定位到匹配章节") && tt.HasExactText("匹配")
	})
	if raw, _, _ := db.Content(curCh); !strings.Contains(raw, "原站第三章原文") {
		t.Fatalf("content changed before picking a chapter: %q", raw)
	}
	click(t, tt, "选择章节:第三章")
	waitUntil(t, tt, 5*time.Second, "chapter content switched", func() bool {
		return !app.sourceSwitchOpen.Peek() && !rs.loading.Peek() &&
			strings.Contains(rs.chapterBody.Peek(), "乙站替换第三章正文")
	})
	if app.screen.Peek() != ScreenReader || !rs.open || rs.chapterIdx.Peek() != 2 {
		t.Fatalf("reader moved: screen=%v open=%v idx=%d", app.screen.Peek(), rs.open, rs.chapterIdx.Peek())
	}
	if rs.chapterTitlePeek() != "第三章" {
		t.Errorf("reader title = %q, want original chapter title", rs.chapterTitlePeek())
	}
	waitUntil(t, tt, 2*time.Second, "switch toast", func() bool {
		return tt.HasText("已使用「乙」替换本章正文")
	})

	raw, ok, err := db.Content(curCh)
	if err != nil || !ok || !strings.Contains(raw, "乙站替换第三章正文") || strings.Contains(raw, "原站第三章原文") {
		t.Fatalf("switched chapter cache = %q, ok=%v, err=%v", raw, ok, err)
	}
	saved, err := db.Book(book.URL)
	if err != nil || saved == nil {
		t.Fatalf("book after switch = %+v, %v", saved, err)
	}
	if saved.Origin != a.URL || saved.URL != book.URL || saved.TocURL != "" || saved.OriginName != "甲" ||
		saved.DurChapterIndex != 2 || saved.DurChapterTitle != "第三章" {
		t.Errorf("single chapter switch changed book: %+v", saved)
	}
	chs, err := db.Chapters(book.URL)
	if err != nil || len(chs) != len(orig.toc) {
		t.Fatalf("chapters after switch = %d, %v", len(chs), err)
	}
	for i, ch := range chs {
		if ch.Index != i || ch.Title != orig.toc[i] || ch.URL != fmt.Sprintf("%s/c/%d", a.URL, i) {
			t.Errorf("chapter %d changed: %+v", i, ch)
		}
	}

	// Refreshing asks the original source again and keeps the book as it was.
	openReaderMenu(t, app, tt)
	click(t, tt, "刷新本章")
	waitUntil(t, tt, 5*time.Second, "refresh restored original text", func() bool {
		body := rs.chapterBody.Peek()
		return !rs.loading.Peek() && strings.Contains(body, "原站第三章原文") && !strings.Contains(body, "乙站")
	})
	raw, ok, err = db.Content(curCh)
	if err != nil || !ok || !strings.Contains(raw, "原站第三章原文") || strings.Contains(raw, "乙站") {
		t.Fatalf("cache after refresh = %q, ok=%v, err=%v", raw, ok, err)
	}
	saved, err = db.Book(book.URL)
	if err != nil || saved == nil || saved.Origin != a.URL || saved.URL != book.URL || saved.TocURL != "" {
		t.Fatalf("book after refresh = %+v, %v", saved, err)
	}
	assertCleanTester(t, tt)
}

func TestChapterSwitchUnshelvedStaysInMemory(t *testing.T) {
	orig := &switchSite{
		label: "甲", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/0": "原站第一章原文"},
	}
	cand := &switchSite{
		label: "乙", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/0": "乙站第一章正文"},
	}
	a, b := orig.serve(t), cand.serve(t)
	origSrc := siteSource(a.URL, "甲", true)
	candSrc := siteSource(b.URL, "乙", true)
	app, db, tt := startSwitchApp(t, origSrc)

	click(t, tt, "底部:搜索")
	app.searchQuery.Set("书甲")
	tt.Frame()
	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("搜索结果:书甲")
	})
	click(t, tt, "搜索结果:书甲")
	waitUntil(t, tt, 5*time.Second, "unshelved detail", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() &&
			len(app.detailChapters.Peek()) > 0 && tt.HasText("开始阅读")
	})
	click(t, tt, "开始阅读")
	waitUntil(t, tt, 5*time.Second, "unshelved reader", func() bool {
		rs := app.reader
		return app.screen.Peek() == ScreenReader && rs.open && !rs.inShelf && !rs.loading.Peek() &&
			strings.Contains(rs.chapterBody.Peek(), "原站第一章原文")
	})
	rs := app.reader
	book := rs.book.Peek()
	if book == nil {
		t.Fatal("no reader book")
	}
	if saved, err := db.Book(book.URL); err != nil || saved != nil {
		t.Fatalf("book on shelf before switch = %+v, %v", saved, err)
	}
	curCh := rs.currentChapter()
	if curCh == nil {
		t.Fatal("no current chapter")
	}
	if err := db.SaveSources(origSrc, candSrc); err != nil {
		t.Fatal(err)
	}

	openChapterSwitchDialog(t, app, tt)
	waitSourceCandidate(t, app, tt, "乙")
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "unshelved candidate toc", func() bool {
		return app.sourceSwitch.tocOpen.Peek() && app.sourceSwitch.matchIdx.Peek() == 0 &&
			tt.HasExactText("匹配")
	})
	click(t, tt, "选择章节:第一章")
	waitUntil(t, tt, 5*time.Second, "unshelved chapter switched", func() bool {
		return !app.sourceSwitchOpen.Peek() && !rs.loading.Peek() &&
			strings.Contains(rs.chapterBody.Peek(), "乙站第一章正文")
	})
	if app.sourceSwitchErr.Peek() != "" {
		t.Fatalf("switch error: %s", app.sourceSwitchErr.Peek())
	}
	if saved, err := db.Book(book.URL); err != nil || saved != nil {
		t.Fatalf("unshelved switch saved book to shelf: %+v, %v", saved, err)
	}
	if _, ok, err := db.Content(curCh); err != nil || ok {
		t.Fatalf("unshelved switch wrote chapter cache: ok=%v err=%v", ok, err)
	}
	if chs, err := db.Chapters(book.URL); err != nil || len(chs) != 0 {
		t.Fatalf("unshelved switch saved chapters: %+v, %v", chs, err)
	}
	if rs.book.Peek().Origin != a.URL || rs.book.Peek().URL != book.URL ||
		rs.currentChapter().URL != curCh.URL || rs.currentChapter().Title != curCh.Title {
		t.Errorf("unshelved switch changed book/chapter state: book=%+v chapter=%+v",
			rs.book.Peek(), rs.currentChapter())
	}

	// Refreshing an unshelved book reloads the original source in memory only.
	openReaderMenu(t, app, tt)
	click(t, tt, "刷新本章")
	waitUntil(t, tt, 5*time.Second, "unshelved refresh", func() bool {
		body := rs.chapterBody.Peek()
		return !rs.loading.Peek() && strings.Contains(body, "原站第一章原文") && !strings.Contains(body, "乙站")
	})
	if _, ok, err := db.Content(curCh); err != nil || ok {
		t.Fatalf("unshelved refresh wrote chapter cache: ok=%v err=%v", ok, err)
	}
	assertCleanTester(t, tt)
}

func TestReaderBookSwitchUpdatesOriginAndReloadsMatchedChapter(t *testing.T) {
	orig := &switchSite{
		label: "甲", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/2": "原站第三章原文"},
	}
	cand := &switchSite{
		label: "乙", author: "作者",
		toc:    []string{"公告", "第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/3": "乙站第三章正文"},
	}
	a, b := orig.serve(t), cand.serve(t)
	app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	book := saveSwitchBook(t, db, a.URL, orig.toc, 2)
	app.reloadShelf()
	app.openDetail(book, true)
	waitUntil(t, tt, 5*time.Second, "detail chapters", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() &&
			len(app.detailChapters.Peek()) == len(orig.toc)
	})
	oldURL := book.URL

	click(t, tt, "详情更多选项")
	click(t, tt, "整书换源")
	waitUntil(t, tt, 3*time.Second, "book switch dialog", func() bool {
		return app.sourceSwitchOpen.Peek() && app.sourceSwitch.mode == sourceSwitchBook &&
			tt.HasText("整书换源") && tt.HasText("书甲")
	})
	waitSourceCandidate(t, app, tt, "乙")
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "book switched from detail", func() bool {
		cur := app.detailBook.Peek()
		return !app.sourceSwitchOpen.Peek() && app.screen.Peek() == ScreenDetail &&
			cur != nil && cur.URL == b.URL+"/b" && cur.DurChapterIndex == 3 &&
			len(app.detailChapters.Peek()) == len(cand.toc) && app.detailInShelf.Peek()
	})
	if old, err := db.Book(oldURL); err != nil || old != nil {
		t.Fatalf("old book still stored: %+v, %v", old, err)
	}
	nb, err := db.Book(b.URL + "/b")
	if err != nil || nb == nil {
		t.Fatalf("new book = %+v, %v", nb, err)
	}
	if nb.Origin != b.URL || nb.URL != b.URL+"/b" || nb.OriginName != "乙" ||
		nb.DurChapterIndex != 3 || nb.DurChapterTitle != "第三章" || nb.Group != 4 || nb.Author != "作者" {
		t.Errorf("new book fields = %+v", nb)
	}
	chs, err := db.Chapters(nb.URL)
	if err != nil || len(chs) != len(cand.toc) {
		t.Fatalf("new chapters = %d, %v", len(chs), err)
	}
	for i, ch := range chs {
		if ch.Index != i || ch.Title != cand.toc[i] || ch.URL != fmt.Sprintf("/c/%d", i) ||
			!strings.HasPrefix(ch.BaseURL, b.URL) {
			t.Errorf("new chapter %d = %+v", i, ch)
		}
	}
	if app.detailBook.Peek() == nil || app.detailBook.Peek().URL != nb.URL ||
		app.detailBook.Peek().Origin != b.URL || len(app.detailChapters.Peek()) != len(cand.toc) ||
		!app.detailInShelf.Peek() {
		t.Errorf("detail not refreshed: book=%+v chapters=%d inShelf=%v",
			app.detailBook.Peek(), len(app.detailChapters.Peek()), app.detailInShelf.Peek())
	}
	if books := app.books.Peek(); len(books) != 1 || books[0].URL != nb.URL {
		t.Errorf("shelf books = %+v", books)
	}
	click(t, tt, "继续阅读")
	waitUntil(t, tt, 5*time.Second, "reader loads switched book", func() bool {
		rs := app.reader
		return app.screen.Peek() == ScreenReader && rs.open && rs.inShelf &&
			!rs.loading.Peek() && rs.chapterIdx.Peek() == 3 &&
			rs.chapterTitlePeek() == "第三章" &&
			strings.Contains(rs.chapterBody.Peek(), "乙站第三章正文")
	})
	waitUntil(t, tt, 2*time.Second, "book switch toast", func() bool {
		return tt.HasText("已切换到「乙」")
	})
	assertCleanTester(t, tt)
}

func TestChapterSwitchTOCPickerScrollsToMatchAndAcceptsAdjacent(t *testing.T) {
	toc := make([]string, 60)
	for i := range toc {
		toc[i] = fmt.Sprintf("第%d章", i+1)
	}
	orig := &switchSite{
		label: "甲", author: "作者", toc: toc,
		bodies: map[string]string{"/c/29": "原站第三十章原文"},
	}
	cand := &switchSite{
		label: "乙", author: "作者", toc: toc,
		bodies: map[string]string{"/c/29": "乙站第三十章正文", "/c/30": "乙站第三十一章正文"},
	}
	a, b := orig.serve(t), cand.serve(t)
	app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	book := openShelfSwitchReader(t, app, db, tt, a.URL, toc, 29, "原站第三十章原文")
	rs := app.reader
	curCh := rs.currentChapter()
	if curCh == nil || curCh.Title != "第30章" {
		t.Fatalf("current chapter = %+v", curCh)
	}

	openChapterSwitchDialog(t, app, tt)
	waitSourceCandidate(t, app, tt, "乙")
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "long toc picker at match", func() bool {
		return app.sourceSwitch.tocOpen.Peek() && app.sourceSwitch.matchIdx.Peek() == 29 &&
			tt.HasText("已定位到匹配章节「第30章」") && tt.HasExactText("匹配")
	})
	if !tt.HasExactText("第30章") {
		t.Fatalf("row texts missing matched chapter: %q", tt.Texts())
	}
	r, ok := tt.Find("选择章节:第30章")
	if !ok {
		t.Fatalf("matched chapter row not mounted/scrolled into view: %q", tt.Texts())
	}
	if r.Center().X < 0 || r.Center().X > 420 || r.Center().Y < 0 || r.Center().Y > 760 {
		t.Fatalf("matched row not reachable: %+v", r)
	}
	click(t, tt, "选择章节:第31章")
	waitUntil(t, tt, 5*time.Second, "adjacent chapter switched", func() bool {
		return !app.sourceSwitchOpen.Peek() && !rs.loading.Peek() &&
			strings.Contains(rs.chapterBody.Peek(), "乙站第三十一章正文")
	})
	if rs.chapterIdx.Peek() != 29 || rs.chapterTitlePeek() != "第30章" {
		t.Errorf("adjacent switch changed reading chapter: idx=%d title=%q",
			rs.chapterIdx.Peek(), rs.chapterTitlePeek())
	}
	raw, ok, err := db.Content(curCh)
	if err != nil || !ok || !strings.Contains(raw, "乙站第三十一章正文") {
		t.Fatalf("adjacent chapter cache = %q, ok=%v, err=%v", raw, ok, err)
	}
	saved, err := db.Book(book.URL)
	if err != nil || saved == nil || saved.Origin != a.URL || saved.URL != book.URL {
		t.Fatalf("book changed by adjacent switch: %+v, %v", saved, err)
	}
	assertCleanTester(t, tt)
}

func TestChapterSwitchCancelTOCFetchDropsLateResult(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	orig := &switchSite{
		label: "甲", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/2": "原站第三章原文"},
	}
	cand := &switchSite{
		label: "乙", author: "作者",
		toc:    []string{"公告", "第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/3": "乙站迟到的第三章正文"},
		page: func(w http.ResponseWriter, r *http.Request) bool {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return false
		},
	}
	a, b := orig.serve(t), cand.serve(t)
	app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	openShelfSwitchReader(t, app, db, tt, a.URL, orig.toc, 2, "原站第三章原文")
	rs := app.reader
	curCh := rs.currentChapter()
	beforeBody := rs.chapterBody.Peek()

	openChapterSwitchDialog(t, app, tt)
	waitSourceCandidate(t, app, tt, "乙")
	click(t, tt, "使用书源:乙")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("candidate toc request did not start")
	}
	waitUntil(t, tt, 2*time.Second, "toc fetching", func() bool {
		return app.sourceSwitch.moving.Peek() && tt.HasText("正在获取新书源的目录...")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "dialog closed during toc", func() bool {
		return !app.sourceSwitchOpen.Peek() && !app.sourceSwitch.moving.Peek() && !app.sourceSwitchBusy.Peek()
	})
	unblock()
	time.Sleep(150 * time.Millisecond)
	for range 4 {
		tt.Frame()
	}
	st := app.sourceSwitch
	if st.open.Peek() || st.tocOpen.Peek() || st.moving.Peek() || st.busy.Peek() {
		t.Errorf("late toc answer changed dialog state: open=%v tocOpen=%v moving=%v busy=%v",
			st.open.Peek(), st.tocOpen.Peek(), st.moving.Peek(), st.busy.Peek())
	}
	if rs.chapterBody.Peek() != beforeBody {
		t.Errorf("late toc answer changed chapter text: %q", rs.chapterBody.Peek())
	}
	if raw, _, _ := db.Content(curCh); !strings.Contains(raw, "原站第三章原文") {
		t.Errorf("late toc answer changed cache: %q", raw)
	}
	assertCleanTester(t, tt)
}

func TestChapterSwitchCancelContentFetchDropsLateResult(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	orig := &switchSite{
		label: "甲", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/2": "原站第三章原文"},
	}
	cand := &switchSite{
		label: "乙", author: "作者",
		toc: []string{"公告", "第一章", "第二章", "第三章", "第四章"},
		content: func(w http.ResponseWriter, r *http.Request) bool {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			fmt.Fprint(w, `<html><body><div id="content">乙站迟到的第三章正文</div></body></html>`)
			return true
		},
	}
	a, b := orig.serve(t), cand.serve(t)
	app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	book := openShelfSwitchReader(t, app, db, tt, a.URL, orig.toc, 2, "原站第三章原文")
	rs := app.reader
	curCh := rs.currentChapter()
	beforeBody := rs.chapterBody.Peek()

	openChapterSwitchDialog(t, app, tt)
	waitSourceCandidate(t, app, tt, "乙")
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "candidate toc", func() bool {
		return app.sourceSwitch.tocOpen.Peek() && app.sourceSwitch.matchIdx.Peek() == 3
	})
	click(t, tt, "选择章节:第三章")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("candidate content request did not start")
	}
	waitUntil(t, tt, 2*time.Second, "content fetching", func() bool {
		return app.sourceSwitch.moving.Peek() && tt.HasText("正在获取章节正文...")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "dialog closed during content", func() bool {
		return !app.sourceSwitchOpen.Peek() && !app.sourceSwitch.moving.Peek() && !app.sourceSwitchBusy.Peek()
	})
	unblock()
	time.Sleep(150 * time.Millisecond)
	for range 4 {
		tt.Frame()
	}
	st := app.sourceSwitch
	if st.open.Peek() || st.tocOpen.Peek() || st.moving.Peek() {
		t.Errorf("late content answer changed dialog state: open=%v tocOpen=%v moving=%v",
			st.open.Peek(), st.tocOpen.Peek(), st.moving.Peek())
	}
	if rs.chapterBody.Peek() != beforeBody || strings.Contains(rs.chapterBody.Peek(), "迟到") {
		t.Errorf("late content answer changed reader text: %q", rs.chapterBody.Peek())
	}
	if raw, _, _ := db.Content(curCh); !strings.Contains(raw, "原站第三章原文") || strings.Contains(raw, "迟到") {
		t.Errorf("late content answer changed cache: %q", raw)
	}
	saved, err := db.Book(book.URL)
	if err != nil || saved == nil || saved.Origin != a.URL || saved.URL != book.URL {
		t.Errorf("late content answer changed book: %+v, %v", saved, err)
	}
	assertCleanTester(t, tt)
}

func TestChapterSwitchErrorsStayInDialog(t *testing.T) {
	t.Run("toc", func(t *testing.T) {
		orig := &switchSite{
			label: "甲", author: "作者",
			toc:    []string{"第一章", "第二章", "第三章", "第四章"},
			bodies: map[string]string{"/c/2": "原站第三章原文"},
		}
		cand := &switchSite{
			label: "乙", author: "作者",
			toc: []string{"第一章", "第二章", "第三章", "第四章"},
			page: func(w http.ResponseWriter, r *http.Request) bool {
				w.WriteHeader(500)
				return true
			},
		}
		a, b := orig.serve(t), cand.serve(t)
		app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
		openShelfSwitchReader(t, app, db, tt, a.URL, orig.toc, 2, "原站第三章原文")
		rs := app.reader
		beforeBody := rs.chapterBody.Peek()

		openChapterSwitchDialog(t, app, tt)
		waitSourceCandidate(t, app, tt, "乙")
		click(t, tt, "使用书源:乙")
		waitUntil(t, tt, 5*time.Second, "toc error shown", func() bool {
			msg := app.sourceSwitchErr.Peek()
			return !app.sourceSwitch.moving.Peek() && strings.Contains(msg, "获取新书源目录失败")
		})
		if !app.sourceSwitchOpen.Peek() || app.sourceSwitch.tocOpen.Peek() {
			t.Errorf("dialog state after toc error: open=%v tocOpen=%v",
				app.sourceSwitchOpen.Peek(), app.sourceSwitch.tocOpen.Peek())
		}
		if !tt.HasText("获取新书源目录失败") {
			t.Errorf("error not shown in dialog: %q", tt.Texts())
		}
		if rs.chapterBody.Peek() != beforeBody || !rs.open || app.screen.Peek() != ScreenReader {
			t.Errorf("toc error changed reader: body=%q", rs.chapterBody.Peek())
		}
		click(t, tt, "关闭")
		waitUntil(t, tt, 2*time.Second, "dialog closed after toc error", func() bool {
			return !app.sourceSwitchOpen.Peek()
		})
		if rs.chapterBody.Peek() != beforeBody {
			t.Errorf("reader text changed after toc error: %q", rs.chapterBody.Peek())
		}
		if raw, _, _ := db.Content(rs.currentChapter()); !strings.Contains(raw, "原站第三章原文") {
			t.Errorf("cache changed after toc error: %q", raw)
		}
		assertCleanTester(t, tt)
	})

	t.Run("content", func(t *testing.T) {
		orig := &switchSite{
			label: "甲", author: "作者",
			toc:    []string{"第一章", "第二章", "第三章", "第四章"},
			bodies: map[string]string{"/c/2": "原站第三章原文"},
		}
		cand := &switchSite{
			label: "乙", author: "作者",
			toc: []string{"公告", "第一章", "第二章", "第三章", "第四章"},
			content: func(w http.ResponseWriter, r *http.Request) bool {
				w.WriteHeader(500)
				return true
			},
		}
		a, b := orig.serve(t), cand.serve(t)
		app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
		openShelfSwitchReader(t, app, db, tt, a.URL, orig.toc, 2, "原站第三章原文")
		rs := app.reader
		beforeBody := rs.chapterBody.Peek()

		openChapterSwitchDialog(t, app, tt)
		waitSourceCandidate(t, app, tt, "乙")
		click(t, tt, "使用书源:乙")
		waitUntil(t, tt, 5*time.Second, "candidate toc before content error", func() bool {
			return app.sourceSwitch.tocOpen.Peek() && app.sourceSwitch.matchIdx.Peek() == 3
		})
		click(t, tt, "选择章节:第三章")
		waitUntil(t, tt, 5*time.Second, "content error shown", func() bool {
			msg := app.sourceSwitchErr.Peek()
			return !app.sourceSwitch.moving.Peek() && strings.Contains(msg, "获取章节正文失败") && strings.Contains(msg, "500")
		})
		if !app.sourceSwitchOpen.Peek() || !app.sourceSwitch.tocOpen.Peek() {
			t.Errorf("dialog state after content error: open=%v tocOpen=%v",
				app.sourceSwitchOpen.Peek(), app.sourceSwitch.tocOpen.Peek())
		}
		if !tt.HasText("获取章节正文失败") {
			t.Errorf("error not shown in dialog: %q", tt.Texts())
		}
		if rs.chapterBody.Peek() != beforeBody || !rs.open || app.screen.Peek() != ScreenReader {
			t.Errorf("content error changed reader: body=%q", rs.chapterBody.Peek())
		}
		if raw, _, _ := db.Content(rs.currentChapter()); !strings.Contains(raw, "原站第三章原文") {
			t.Errorf("cache changed after content error: %q", raw)
		}
		click(t, tt, "返回书源列表")
		waitUntil(t, tt, 2*time.Second, "back to candidates", func() bool {
			return !app.sourceSwitch.tocOpen.Peek() && tt.HasText("使用书源:乙")
		})
		if !app.sourceSwitchOpen.Peek() {
			t.Error("back to candidates closed the dialog")
		}
		click(t, tt, "关闭")
		waitUntil(t, tt, 2*time.Second, "dialog closed after content error", func() bool {
			return !app.sourceSwitchOpen.Peek()
		})
		if rs.chapterBody.Peek() != beforeBody {
			t.Errorf("reader text changed after content error: %q", rs.chapterBody.Peek())
		}
		assertCleanTester(t, tt)
	})
}

func TestReaderSourceSwitchControlsFitNarrowScreenAndCancelKeepsPosition(t *testing.T) {
	orig := &switchSite{
		label: "甲", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/0": strings.Repeat("这是一个很长的段落用于翻页测试。", 80)},
	}
	cand := &switchSite{
		label: "乙", author: "作者",
		toc:    []string{"第一章", "第二章", "第三章", "第四章"},
		bodies: map[string]string{"/c/0": "乙站第一章正文"},
	}
	a, b := orig.serve(t), cand.serve(t)
	app, db, tt := startSwitchApp(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	tt.Resize(360, 760)
	tt.Frame()
	openShelfSwitchReader(t, app, db, tt, a.URL, orig.toc, 0, "这是一个很长的段落")
	rs := app.reader
	if lay := rs.currentLayout(); lay == nil || len(lay.Pages) < 2 {
		t.Fatalf("narrow reader layout pages = %v", lay)
	}
	rs.turnPage(1)
	waitUntil(t, tt, 2*time.Second, "turned page", func() bool { return rs.pageIdx.Peek() > 0 })
	page, pos := rs.pageIdx.Peek(), rs.charPos.Peek()

	checkMenu := func(width, height float32) {
		openReaderMenuAt(t, app, tt, myui.Point{X: width / 2, Y: height / 2})
		for _, label := range []string{"返回书架", "刷新本章", "阅读更多选项", "上一章", "下一章", "目录", "日夜", "排版", "净化"} {
			if !tt.HasText(label) {
				t.Fatalf("%.0fx%.0f reader chrome missing %q: %q", width, height, label, tt.Texts())
			}
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%.0fx%.0f reader chrome cannot find %q", width, height, label)
			}
			if r.W <= 0 || r.H <= 0 || r.X < -1 || r.X+r.W > width+1 || r.Y < -1 || r.Y+r.H > height+1 {
				t.Errorf("%.0fx%.0f %q box %+v is outside the screen", width, height, label, r)
			}
			c := r.Center()
			if c.X < 0 || c.X >= width || c.Y < 0 || c.Y >= height {
				t.Errorf("%.0fx%.0f %q center %+v is unreachable", width, height, label, c)
			}
		}
		click(t, tt, "阅读更多选项")
		waitUntil(t, tt, 2*time.Second, "reader overflow", func() bool { return tt.HasText("单章换源") })
		if tt.HasText("整书换源") || tt.HasText("离线缓存") || tt.HasText("缓存这本书") {
			t.Errorf("%.0fx%.0f reader overflow still shows moved actions: %q", width, height, tt.Texts())
		}
		var rects []myui.Rect
		for _, label := range []string{"单章换源", "添加书签", "书籍详情"} {
			if !tt.HasText(label) {
				t.Fatalf("%.0fx%.0f overflow missing %q: %q", width, height, label, tt.Texts())
			}
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%.0fx%.0f overflow cannot find %q", width, height, label)
			}
			if r.W <= 0 || r.H <= 0 || r.X < -1 || r.X+r.W > width+1 || r.Y < -1 || r.Y+r.H > height+1 {
				t.Errorf("%.0fx%.0f %q box %+v is outside the screen", width, height, label, r)
			}
			rects = append(rects, r)
		}
		for i := range rects {
			for j := i + 1; j < len(rects); j++ {
				if inter := rects[i].Intersect(rects[j]); !inter.Empty() {
					t.Errorf("%.0fx%.0f overflow items overlap: %+v and %+v", width, height, rects[i], rects[j])
				}
			}
		}
	}

	checkMenu(360, 760)
	click(t, tt, "单章换源")
	waitUntil(t, tt, 3*time.Second, "narrow chapter switch dialog", func() bool {
		return app.sourceSwitchOpen.Peek() && !app.reader.showMenu.Peek() && tt.HasText("关闭")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "narrow dialog closed", func() bool {
		return !app.sourceSwitchOpen.Peek()
	})
	settle(tt)
	if app.screen.Peek() != ScreenReader || !rs.open {
		t.Fatalf("cancel left reader: screen=%v open=%v", app.screen.Peek(), rs.open)
	}
	if rs.pageIdx.Peek() != page || rs.charPos.Peek() != pos {
		t.Errorf("cancel changed position: page %d->%d, pos %d->%d",
			page, rs.pageIdx.Peek(), pos, rs.charPos.Peek())
	}

	tt.Resize(1000, 700)
	tt.Frame()
	checkMenu(1000, 700)
	widePage, widePos := rs.pageIdx.Peek(), rs.charPos.Peek()
	// Tapping the center again closes the overlay without changing the place.
	tt.ClickAt(myui.Point{X: 500, Y: 350})
	waitUntil(t, tt, 2*time.Second, "wide menu closed", func() bool { return !rs.showMenu.Peek() })
	if rs.pageIdx.Peek() != widePage || rs.charPos.Peek() != widePos {
		t.Errorf("closing menu changed position: page %d->%d, pos %d->%d",
			widePage, rs.pageIdx.Peek(), widePos, rs.charPos.Peek())
	}
	assertCleanTester(t, tt)
}

func TestReaderSourceSwitchHiddenForLocalBook(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "本地书.txt")
	if err := os.WriteFile(path, []byte("第一章 开头\n本地正文内容。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "local-switch.db"), nil)
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	app.ImportLocalFiles([]string{path})
	waitUntil(t, tt, 3*time.Second, "local book imported", func() bool { return len(app.books.Peek()) == 1 })
	click(t, tt, "打开书籍:本地书")
	waitUntil(t, tt, 3*time.Second, "local reader", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.open &&
			!app.reader.loading.Peek() && app.reader.chapterBody.Peek() != ""
	})
	openReaderMenu(t, app, tt)
	click(t, tt, "阅读更多选项")
	settle(tt)
	if tt.HasText("单章换源") || tt.HasText("整书换源") || tt.HasText("离线缓存") {
		t.Fatalf("local reader shows source switch or cache controls: %q", tt.Texts())
	}
	if !tt.HasText("目录") || !tt.HasText("排版") || !tt.HasText("净化") || !tt.HasText("日夜") {
		t.Fatalf("local reader lost normal controls: %q", tt.Texts())
	}
	app.openReaderChapterSourceSwitch()
	app.openReaderBookSourceSwitch()
	if app.sourceSwitchOpen.Peek() {
		t.Error("local book opened source switch dialog")
	}
	assertCleanTester(t, tt)
}
