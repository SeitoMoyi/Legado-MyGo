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
	"legado-mygo/locales"
)

func TestDetailAddToShelfWhileOnlineLoadRunning(t *testing.T) {
	tocStarted := make(chan struct{}, 4)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/toc/d" {
			select {
			case tocStarted <- struct{}{}:
			default:
			}
			<-releaseCh
			fmt.Fprint(w, tocHTML(srv.URL, 10))
			return
		}
		fmt.Fprintf(w, `<div id="name">详情中途上架</div><span id="author">作者</span><a id="toc" href="%s/toc/d">目录</a>`, srv.URL)
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-add-online.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "详情上架源", Enabled: true,
		Info: &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc:  &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)

	b := &model.Book{
		URL: srv.URL + "/book/d", TocURL: srv.URL + "/toc/d", Origin: srv.URL, OriginName: src.Name,
		Name: "详情中途上架", Author: "作者", Type: model.BookText,
	}
	app.openDetail(b, false)
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	select {
	case <-tocStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("TOC request did not start")
	}
	// Tap "Add to bookshelf" while the chapter request is still in flight.
	click(t, tt, locales.DetailAddShelf())
	if !app.detailInShelf.Peek() {
		t.Fatal("book was not added to shelf before release")
	}
	release()

	waitUntil(t, tt, 5*time.Second, "detail load and shelf save done", func() bool {
		return !app.detailBusy.Peek()
	})
	saved, err := db.Book(b.URL)
	if err != nil || saved == nil {
		t.Fatalf("shelf book missing: %v", err)
	}
	if saved.TotalChapterNum != 10 {
		t.Fatalf("shelf book TotalChapterNum = %d, want 10 (book saved before chapters arrived)", saved.TotalChapterNum)
	}
	if chs, _ := db.Chapters(b.URL); len(chs) != 10 {
		t.Fatalf("shelf book has %d chapters in DB, want 10", len(chs))
	}
	assertCleanTester(t, tt)
}

func TestDetailLocalAddToShelfWhileLoadRunning(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 6000; i++ {
		fmt.Fprintf(&sb, "第%d章 标题%d\n%s\n", i, i, strings.Repeat("正文内容", 120))
	}
	path := filepath.Join(t.TempDir(), "local-untracked.txt")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-add-local.db"), nil)
	b := &model.Book{
		URL: path, Origin: model.LocalOrigin, Name: "本地中途上架",
		Type: model.BookLocal | model.BookText,
	}
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	app.openDetail(b, false)
	app.toggleDetailShelf()
	waitUntil(t, tt, 10*time.Second, "local detail chapters loaded and saved", func() bool {
		return !app.detailBusy.Peek()
	})
	wantCount := len(app.detailChapters.Peek())
	if wantCount < 100 {
		t.Fatalf("expected many local chapters, got %d", wantCount)
	}
	saved, err := db.Book(path)
	if err != nil || saved == nil {
		t.Fatalf("local shelf book missing: %v", err)
	}
	if saved.TotalChapterNum != wantCount {
		t.Fatalf("local shelf book TotalChapterNum = %d, want %d", saved.TotalChapterNum, wantCount)
	}
	if chs, _ := db.Chapters(path); len(chs) != wantCount {
		t.Fatalf("local shelf book has %d chapters in DB, want %d", len(chs), wantCount)
	}
}

func TestDetailRemoveFromShelfWhileLoadRunning(t *testing.T) {
	tocStarted := make(chan struct{}, 4)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/toc/rm" {
			select {
			case tocStarted <- struct{}{}:
			default:
			}
			<-releaseCh
			fmt.Fprint(w, tocHTML(srv.URL, 8))
			return
		}
		fmt.Fprintf(w, `<div id="name">详情中途移除</div><span id="author">作者</span><a id="toc" href="%s/toc/rm">目录</a>`, srv.URL)
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-remove.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "详情移除源", Enabled: true,
		Info: &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc:  &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)
	b := &model.Book{
		URL: srv.URL + "/book/rm", TocURL: srv.URL + "/toc/rm", Origin: srv.URL, OriginName: src.Name,
		Name: "详情中途移除", Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	saveShelfBook(t, app, db, b)

	app.openDetail(b, true)
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	select {
	case <-tocStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("TOC request did not start")
	}
	app.deleteBookFromShelf(b, true)
	release()

	waitUntil(t, tt, 5*time.Second, "detail load after removal done", func() bool {
		return !app.detailBusy.Peek()
	})
	if got, _ := db.Book(b.URL); got != nil {
		t.Fatalf("removed book came back on shelf: %+v", got)
	}
	if app.detailInShelf.Peek() {
		t.Fatal("detailInShelf true after book removed")
	}
}

func TestShelfRefreshRateLimitWaitNotCountedInBookTimeout(t *testing.T) {
	oldTimeout := shelfRefreshTimeout
	shelfRefreshTimeout = 120 * time.Millisecond
	t.Cleanup(func() { shelfRefreshTimeout = oldTimeout })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/c1">一</a></li><li><a href="/c2">二</a></li></ul>`)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-rate-limit.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "限速书源", Enabled: true, ConcurrentRate: "400",
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 3; return p })

	for i := 0; i < 3; i++ {
		u := fmt.Sprintf("%s/book/%d", srv.URL, i)
		saveShelfBook(t, app, db, &model.Book{
			URL: u, TocURL: u, Origin: srv.URL, OriginName: src.Name,
			Name: fmt.Sprintf("限速书%d", i), Author: "作者", Type: model.BookText, CanUpdate: true,
		})
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	app.refreshShelfTOC()

	waitUntil(t, tt, 5*time.Second, "rate-limited shelf refresh done", func() bool {
		return !app.shelfBusy.Peek()
	})
	if want := locales.ShelfUpdateDone(3); app.shelfStatus.Peek() != want {
		t.Fatalf("status = %q, want %q", app.shelfStatus.Peek(), want)
	}
	for i := 0; i < 3; i++ {
		u := fmt.Sprintf("%s/book/%d", srv.URL, i)
		got, _ := db.Book(u)
		if got == nil || got.Type&model.BookUpdateError != 0 || got.TotalChapterNum != 2 {
			t.Fatalf("rate-limited book %d failed: %+v", i, got)
		}
	}
}

func TestShelfRefreshSkipsDeletedAndOriginChangedBooks(t *testing.T) {
	arrived := make(chan string, 8)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- r.URL.Path
		<-releaseCh
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/c1">一</a></li></ul>`)
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-skip.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "跳过源", Enabled: true,
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 3; return p })

	urls := make([]string, 3)
	for i := 0; i < 3; i++ {
		u := fmt.Sprintf("%s/toc/%d", srv.URL, i)
		urls[i] = u
		saveShelfBook(t, app, db, &model.Book{
			URL: u, TocURL: u, Origin: srv.URL, OriginName: src.Name,
			Name: fmt.Sprintf("书%d", i), Author: "作者", Type: model.BookText, CanUpdate: true,
		})
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	click(t, tt, "刷新目录")
	for i := 0; i < 3; i++ {
		select {
		case <-arrived:
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d TOC requests started", i)
		}
	}

	if err := db.DeleteBook(urls[1]); err != nil {
		t.Fatal(err)
	}
	switched := &model.Book{
		URL: urls[2], TocURL: urls[2], Origin: srv.URL + "/other-origin", OriginName: "别的源",
		Name: "书2", Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	if err := db.SwitchBook(urls[2], switched, nil); err != nil {
		t.Fatal(err)
	}
	release()

	waitUntil(t, tt, 5*time.Second, "skip refresh done", func() bool {
		return !app.shelfBusy.Peek()
	})
	if want := locales.ShelfUpdateDone(1); app.shelfStatus.Peek() != want {
		t.Fatalf("summary = %q, want %q (deleted/origin-changed books counted)", app.shelfStatus.Peek(), want)
	}
	if got, _ := db.Book(urls[1]); got != nil {
		t.Fatal("deleted book resurrected")
	}
	if got, _ := db.Book(urls[2]); got == nil || got.Origin != switched.Origin {
		t.Fatalf("origin-switched book modified: %+v", got)
	}
}

func TestShelfRefreshURLChangeMovesOpenReaderAndDetail(t *testing.T) {
	tocStarted := make(chan struct{}, 2)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/new-toc" {
			select {
			case tocStarted <- struct{}{}:
			default:
			}
			<-releaseCh
		}
		if strings.HasPrefix(r.URL.Path, "/c/") {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprint(w, "章节正文")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, tocHTML(srv.URL, 5))
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-url-move.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "书架URL源", Enabled: true,
		Toc: &model.TocRule{
			PreUpdateJS: fmt.Sprintf(`book.bookUrl = %q; book.tocUrl = %q;`, srv.URL+"/new-book", srv.URL+"/new-toc"),
			ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href",
		},
	}
	saveShelfSource(t, app, db, src)

	oldURL := srv.URL + "/old-book"
	newURL := srv.URL + "/new-book"
	b := &model.Book{
		URL: oldURL, TocURL: srv.URL + "/old-toc", Origin: srv.URL, OriginName: src.Name,
		Name: "URL迁移书", Author: "作者", Type: model.BookText, CanUpdate: true,
		DurChapterIndex: 0, DurChapterPos: 0, DurChapterTitle: "第1章",
	}
	saveShelfBook(t, app, db, b)
	chs := make([]*model.Chapter, 5)
	for i := range chs {
		chs[i] = &model.Chapter{BookURL: oldURL, URL: fmt.Sprintf("%s/c/%d", srv.URL, i+1), Title: fmt.Sprintf("第%d章", i+1), Index: i}
	}
	if err := db.ReplaceChapters(oldURL, chs); err != nil {
		t.Fatal(err)
	}
	for _, ch := range chs {
		if err := db.SaveContent(ch, "缓存正文"); err != nil {
			t.Fatal(err)
		}
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	app.detailBook.Set(cloneBook(b))
	app.detailChapters.Set(chs)
	app.openReader(b, chs, 0, 0, true)

	app.refreshShelfTOC()
	select {
	case <-tocStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not reach new TOC")
	}
	release()

	// Wait until the DB row moved to newURL, without pumping UI posts yet.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := db.Book(newURL); got != nil {
			if old, _ := db.Book(oldURL); old == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := db.Book(newURL); got == nil {
		t.Fatal("DB row did not move to new URL")
	}

	// Reader turns to chapter 4 (index 3) in the gap after DB migration and before
	// the UI callback moves the reader: SaveProgress on oldURL updates 0 rows.
	rs := app.reader
	rs.chapterIdx.Set(3)
	rs.charPos.Set(777)
	rs.persistProgress()

	waitUntil(t, tt, 5*time.Second, "shelf refresh finished", func() bool {
		return !app.shelfBusy.Peek()
	})
	if rb := rs.book.Peek(); rb == nil || rb.URL != newURL {
		t.Fatalf("open reader book URL not moved: %+v", rb)
	}

	got, _ := db.Book(newURL)
	if got == nil || got.DurChapterIndex != 3 || got.DurChapterPos != 777 || got.DurChapterTitle != "第4章" {
		t.Fatalf("reader progress lost across URL migration: %+v", got)
	}
	for i, ch := range rs.chapters.Peek() {
		if ch == nil || ch.BookURL != newURL {
			t.Fatalf("reader chapter %d BookURL not moved: %+v", i, ch)
		}
	}
	if dbChs, _ := db.Chapters(newURL); len(dbChs) != 5 {
		t.Fatalf("DB chapters at new URL = %d, want 5", len(dbChs))
	}
	for i, ch := range app.detailChapters.Peek() {
		if ch != nil && ch.BookURL != newURL {
			t.Fatalf("detail chapter %d BookURL not moved: %+v", i, ch)
		}
	}
	if cur := app.detailBook.Peek(); cur == nil || cur.URL != newURL {
		t.Fatalf("open detail book URL not moved: %+v", cur)
	}
}

func TestDetailURLChangeMovesOpenReader(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasPrefix(r.URL.Path, "/c/") {
			fmt.Fprint(w, "缓存正文")
			return
		}
		if r.URL.Path == "/toc/new" || r.URL.Path == "/toc/old" {
			fmt.Fprint(w, tocHTML(srv.URL, 4))
			return
		}
		fmt.Fprintf(w, `<div id="name">详情迁移书</div><span id="author">作者</span><a id="toc" href="%s/toc/old">目录</a>`, srv.URL)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-url-reader.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "详情URL源", Enabled: true,
		Info: &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc: &model.TocRule{
			PreUpdateJS: fmt.Sprintf(`book.bookUrl = %q; book.tocUrl = %q;`, srv.URL+"/new-book", srv.URL+"/toc/new"),
			ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href",
		},
	}
	saveShelfSource(t, app, db, src)

	oldURL := srv.URL + "/old-book"
	newURL := srv.URL + "/new-book"
	b := &model.Book{
		URL: oldURL, TocURL: srv.URL + "/toc/old", Origin: srv.URL, OriginName: src.Name,
		Name: "详情迁移书", Author: "作者", Type: model.BookText, CanUpdate: true,
		DurChapterIndex: 0, DurChapterPos: 0, DurChapterTitle: "第1章",
	}
	saveShelfBook(t, app, db, b)
	chs := make([]*model.Chapter, 4)
	for i := range chs {
		chs[i] = &model.Chapter{BookURL: oldURL, URL: fmt.Sprintf("%s/c/%d", srv.URL, i+1), Title: fmt.Sprintf("第%d章", i+1), Index: i}
	}
	if err := db.ReplaceChapters(oldURL, chs); err != nil {
		t.Fatal(err)
	}
	for _, ch := range chs {
		if err := db.SaveContent(ch, "缓存正文"); err != nil {
			t.Fatal(err)
		}
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	app.openReader(b, chs, 0, 0, true)
	app.openDetail(b, true)
	tt.Frame() // runs the post-network UI check, which starts the background save

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := db.Book(newURL); got != nil {
			break
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := db.Book(newURL); got == nil {
		t.Fatalf("detail save did not migrate row to new URL: err=%q busy=%v inShelf=%v", app.detailErr.Peek(), app.detailBusy.Peek(), app.detailInShelf.Peek())
	}
	rs := app.reader
	rs.chapterIdx.Set(1)
	rs.charPos.Set(66)
	rs.persistProgress()

	waitUntil(t, tt, 5*time.Second, "detail load done", func() bool {
		return !app.detailBusy.Peek()
	})
	if rb := rs.book.Peek(); rb == nil || rb.URL != newURL {
		t.Fatalf("open reader book URL not moved after detail load: %+v", rb)
	}
	got, _ := db.Book(newURL)
	if got == nil || got.DurChapterIndex != 1 || got.DurChapterPos != 66 || got.DurChapterTitle != "第2章" {
		t.Fatalf("reader progress not saved to migrated URL after detail load: %+v", got)
	}
	if cur := app.detailBook.Peek(); cur == nil || cur.URL != newURL {
		t.Fatalf("detailBook URL = %+v, want %s", cur, newURL)
	}
}
