package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func tocHTML(base string, n int) string {
	var b strings.Builder
	b.WriteString(`<ul id="chapters">`)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `<li><a href="%s/c/%d">第%d章</a></li>`, base, i, i)
	}
	b.WriteString(`</ul>`)
	return b.String()
}

func saveShelfSource(t *testing.T, app *App, db *store.Store, src *model.BookSource) {
	t.Helper()
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
}

func TestShelfRefreshKeepsProgressAndGroupChangedDuringFetch(t *testing.T) {
	tocStarted := make(chan struct{}, 4)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/toc/keep" {
			select {
			case tocStarted <- struct{}{}:
			default:
			}
			<-releaseCh
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, tocHTML(srv.URL, 10))
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-keep.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "书架刷新源", Enabled: true,
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)

	bookURL := srv.URL + "/book/keep"
	b := &model.Book{
		URL: bookURL, TocURL: srv.URL + "/toc/keep", Origin: srv.URL, OriginName: src.Name,
		Name: "保留书", Author: "作者", Type: model.BookText, CanUpdate: true,
		TotalChapterNum: 1, DurChapterIndex: 0, DurChapterTitle: "第1章",
	}
	saveShelfBook(t, app, db, b)

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	click(t, tt, "刷新目录")

	select {
	case <-tocStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("TOC request did not start")
	}

	// While the server holds the TOC response, the reader and group editor write to DB.
	if err := db.SaveProgress(bookURL, 7, 321, "第八章"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits(bookURL, 64); err != nil {
		t.Fatal(err)
	}
	release()

	waitUntil(t, tt, 5*time.Second, "shelf refresh done", func() bool {
		return !app.shelfBusy.Peek() && app.shelfStatus.Peek() == locales.ShelfUpdateDone(1)
	})

	got, err := db.Book(bookURL)
	if err != nil || got == nil {
		t.Fatalf("book missing after refresh: %v", err)
	}
	if got.DurChapterIndex != 7 || got.DurChapterPos != 321 || got.DurChapterTitle != "第八章" || got.Group != 64 {
		t.Fatalf("DB row overwritten by refresh: idx=%d pos=%d title=%q group=%d", got.DurChapterIndex, got.DurChapterPos, got.DurChapterTitle, got.Group)
	}
	if got.TotalChapterNum != 10 || got.LatestChapterTitle != "第10章" {
		t.Fatalf("source fields not updated: total=%d latest=%q", got.TotalChapterNum, got.LatestChapterTitle)
	}
	found := false
	for _, ub := range app.books.Peek() {
		if ub.URL == bookURL {
			found = true
			if ub.DurChapterIndex != 7 || ub.Group != 64 {
				t.Errorf("shelf signal has stale progress/group: %+v", ub)
			}
		}
	}
	if !found {
		t.Fatal("refreshed book missing from shelf signal")
	}
	tt.Frame()
	if !tt.HasText(locales.ShelfProgressDetail("第八章", 8, 10)) {
		t.Fatalf("shelf UI does not show new progress: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestDetailLoadKeepsProgressAndGroupChangedDuringFetch(t *testing.T) {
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
		fmt.Fprintf(w, `<div id="name">详情保留</div><span id="author">作者</span><a id="toc" href="%s/toc/d">目录</a>`, srv.URL)
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-keep.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "详情刷新源", Enabled: true,
		Info: &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc:  &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)

	bookURL := srv.URL + "/book/d"
	b := &model.Book{
		URL: bookURL, TocURL: srv.URL + "/toc/d", Origin: srv.URL, OriginName: src.Name,
		Name: "详情保留", Author: "作者", Type: model.BookText, CanUpdate: true,
		TotalChapterNum: 1, DurChapterTitle: "第1章",
	}
	saveShelfBook(t, app, db, b)

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	app.openDetail(b, true)

	select {
	case <-tocStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("detail TOC request did not start")
	}
	if err := db.SaveProgress(bookURL, 4, 555, "第五章"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits(bookURL, 32); err != nil {
		t.Fatal(err)
	}
	release()

	waitUntil(t, tt, 5*time.Second, "detail load done", func() bool {
		return !app.detailBusy.Peek() && len(app.detailChapters.Peek()) == 10 && app.detailErr.Peek() == ""
	})

	got, err := db.Book(bookURL)
	if err != nil || got == nil {
		t.Fatalf("detail book missing: %v", err)
	}
	if got.DurChapterIndex != 4 || got.DurChapterPos != 555 || got.DurChapterTitle != "第五章" || got.Group != 32 {
		t.Fatalf("DB progress/group overwritten: idx=%d pos=%d title=%q group=%d", got.DurChapterIndex, got.DurChapterPos, got.DurChapterTitle, got.Group)
	}
	cur := app.detailBook.Peek()
	if cur == nil || cur.DurChapterIndex != 4 || cur.DurChapterPos != 555 || cur.DurChapterTitle != "第五章" || cur.Group != 32 {
		t.Fatalf("detailBook signal not given kept fields: %+v", cur)
	}
	tt.Frame()
	if !tt.HasText(locales.DetailChapterCount(10)) {
		t.Fatalf("detail chapters not rendered: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestShelfRefreshPerBookTimeoutAndParallel(t *testing.T) {
	oldTimeout := shelfRefreshTimeout
	shelfRefreshTimeout = 400 * time.Millisecond
	t.Cleanup(func() { shelfRefreshTimeout = oldTimeout })

	arrived := make(chan string, 16)
	releaseFast := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFast) }) }

	var slowStarted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- r.URL.Path
		if strings.HasPrefix(r.URL.Path, "/slow") {
			slowStarted.Add(1)
			select {
			case <-r.Context().Done():
			case <-releaseFast:
			}
			return
		}
		<-releaseFast
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/a">一</a></li><li><a href="/b">二</a></li></ul>`)
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-timeout.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "并发源", Enabled: true,
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 4; return p })

	// Slow book first on the shelf: with a shared or serial 45 s loop it blocks the rest.
	slow := &model.Book{
		URL: srv.URL + "/slow", TocURL: srv.URL + "/slow", Origin: srv.URL, OriginName: src.Name,
		Name: "慢书", Author: "作者", Type: model.BookText, CanUpdate: true,
		DurChapterTime: time.Now().UnixMilli() + 1000, DurChapterIndex: 2, Group: 8,
	}
	saveShelfBook(t, app, db, slow)
	for i := 0; i < 3; i++ {
		b := &model.Book{
			URL: fmt.Sprintf("%s/fast/%d", srv.URL, i), TocURL: fmt.Sprintf("%s/fast/%d", srv.URL, i),
			Origin: srv.URL, OriginName: src.Name, Name: fmt.Sprintf("快书%d", i), Author: "作者",
			Type: model.BookText, CanUpdate: true, DurChapterTime: int64(100 - i),
		}
		saveShelfBook(t, app, db, b)
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	click(t, tt, "刷新目录")

	// All four books must reach the server before any response is allowed.
	seen := map[string]bool{}
	deadline := time.After(3 * time.Second)
	for len(seen) < 4 {
		select {
		case p := <-arrived:
			seen[p] = true
		case <-deadline:
			t.Fatalf("books did not load in parallel, only %d reached server", len(seen))
		}
	}
	release()

	wantMsg := locales.ShelfUpdateDone(3) + locales.ShelfUpdateFailedCount(1)
	waitUntil(t, tt, 5*time.Second, "refresh summary message", func() bool {
		return !app.shelfBusy.Peek() && app.shelfStatus.Peek() == wantMsg
	})

	slowGot, _ := db.Book(slow.URL)
	if slowGot == nil || slowGot.Type&model.BookUpdateError == 0 {
		t.Fatalf("slow book should carry update error: %+v", slowGot)
	}
	if slowGot.Group != 8 || slowGot.DurChapterIndex != 2 {
		t.Errorf("failed slow book lost progress/group: %+v", slowGot)
	}
	for i := 0; i < 3; i++ {
		u := fmt.Sprintf("%s/fast/%d", srv.URL, i)
		b, _ := db.Book(u)
		if b == nil || b.TotalChapterNum != 2 || b.Type&model.BookUpdateError != 0 {
			t.Errorf("fast book %d failed or wrong: %+v", i, b)
		}
	}
	assertCleanTester(t, tt)
}

func TestShelfRefreshRespectsThreadCount(t *testing.T) {
	arrived := make(chan string, 16)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- r.URL.Path
		<-releaseCh
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/a">一</a></li></ul>`)
	}))
	t.Cleanup(func() { release(); srv.Close() })

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-threads.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "线程源", Enabled: true,
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	saveShelfSource(t, app, db, src)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 2; return p })

	for i := 0; i < 3; i++ {
		u := fmt.Sprintf("%s/b/%d", srv.URL, i)
		saveShelfBook(t, app, db, &model.Book{
			URL: u, TocURL: u, Origin: srv.URL, OriginName: src.Name,
			Name: fmt.Sprintf("书%d", i), Author: "作者", Type: model.BookText, CanUpdate: true,
		})
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	click(t, tt, "刷新目录")

	for i := 0; i < 2; i++ {
		select {
		case <-arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("fewer books started than ThreadCount")
		}
	}
	select {
	case p := <-arrived:
		t.Fatalf("a third book started despite ThreadCount=2: %s", p)
	case <-time.After(250 * time.Millisecond):
	}

	release()
	waitUntil(t, tt, 5*time.Second, "thread limited refresh done", func() bool {
		return !app.shelfBusy.Peek() && app.shelfStatus.Peek() == locales.ShelfUpdateDone(3)
	})
}

func TestShelfRefreshCountsFailedSave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/c1">一</a></li></ul>`)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-save-fail.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "重名源", Enabled: true,
		Toc: &model.TocRule{
			PreUpdateJS: `book.name = '占用的名字';`,
			ChapterList: "li a", ChapterName: "text", ChapterURL: "href",
		},
	}
	saveShelfSource(t, app, db, src)
	other := &model.Book{URL: srv.URL + "/other", Origin: srv.URL, Name: "占用的名字", Author: "作者", CanUpdate: false}
	if err := db.SaveBook(other); err != nil {
		t.Fatal(err)
	}
	// other.CanUpdate is false so only target refreshes; target preUpdateJs renames into other.
	u := srv.URL + "/target"
	saveShelfBook(t, app, db, &model.Book{
		URL: u, TocURL: u, Origin: srv.URL, OriginName: src.Name,
		Name: "目标书", Author: "作者", Type: model.BookText, CanUpdate: true,
	})

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	click(t, tt, "刷新目录")

	wantMsg := locales.ShelfUpdateDone(0) + locales.ShelfUpdateFailedCount(1)
	waitUntil(t, tt, 5*time.Second, "failed save counted in summary", func() bool {
		return !app.shelfBusy.Peek() && app.shelfStatus.Peek() == wantMsg
	})
	got, _ := db.Book(u)
	if got == nil || got.Name != "目标书" || got.Type&model.BookUpdateError == 0 {
		t.Fatalf("book row after failed save = %+v", got)
	}
}

func TestDetailPreUpdateJsAndURLChangeOnShelf(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/new-toc", "/old-toc":
			fmt.Fprint(w, tocHTML(srv.URL, 2))
		default:
			fmt.Fprintf(w, `<div id="name">URL变更书</div><span id="author">作者</span><a id="toc" href="%s/old-toc">目录</a>`, srv.URL)
		}
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-preupdate.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "钩子源", Enabled: true,
		Info: &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc: &model.TocRule{
			PreUpdateJS: fmt.Sprintf(`book.bookUrl = %q; book.tocUrl = %q;`, srv.URL+"/new-book", srv.URL+"/new-toc"),
			ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href",
		},
	}
	saveShelfSource(t, app, db, src)

	oldURL := srv.URL + "/old-book"
	b := &model.Book{
		URL: oldURL, TocURL: srv.URL + "/old-toc", Origin: srv.URL, OriginName: src.Name,
		Name: "URL变更书", Author: "作者", Type: model.BookText | model.BookUpdateError, CanUpdate: true,
		Group: 16, DurChapterIndex: 1, DurChapterPos: 50, DurChapterTitle: "第二章", TotalChapterNum: 1,
	}
	saveShelfBook(t, app, db, b)
	ch1 := &model.Chapter{BookURL: oldURL, URL: srv.URL + "/c/1", Title: "第一章", Index: 0}
	if err := db.ReplaceChapters(oldURL, []*model.Chapter{ch1}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(ch1, "缓存的第一章正文"); err != nil {
		t.Fatal(err)
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	app.openDetail(b, true)

	newURL := srv.URL + "/new-book"
	waitUntil(t, tt, 5*time.Second, "detail URL migrated by preUpdateJs", func() bool {
		cur := app.detailBook.Peek()
		return !app.detailBusy.Peek() && cur != nil && cur.URL == newURL && app.detailErr.Peek() == ""
	})

	if oldRow, _ := db.Book(oldURL); oldRow != nil {
		t.Fatal("old URL row still on shelf after detail preUpdateJs changed URL")
	}
	got, _ := db.Book(newURL)
	if got == nil || got.TotalChapterNum != 2 || got.Type&model.BookUpdateError != 0 {
		t.Fatalf("new URL book row = %+v", got)
	}
	if got.DurChapterIndex != 1 || got.DurChapterPos != 50 || got.Group != 16 {
		t.Errorf("progress/group lost across detail URL migration: %+v", got)
	}
	if txt, ok, _ := db.Content(&model.Chapter{BookURL: newURL, URL: srv.URL + "/c/1"}); !ok || txt != "缓存的第一章正文" {
		t.Errorf("cached chapter text not kept under new URL: %q, %v", txt, ok)
	}
	if chs, _ := db.Chapters(newURL); len(chs) != 2 {
		t.Fatalf("chapters at new URL = %d, want 2", len(chs))
	}
	if !app.detailInShelf.Peek() {
		t.Error("detailInShelf should remain true")
	}

	// A book not on the shelf must not run preUpdateJs (Android runPreUpdateJs = inBookshelf).
	app.openDetail(&model.Book{
		URL: srv.URL + "/offbook", TocURL: srv.URL + "/old-toc", Origin: srv.URL,
		Name: "不在架书", Author: "作者", Type: model.BookText,
	}, false)
	waitUntil(t, tt, 5*time.Second, "off-shelf detail load done", func() bool {
		return !app.detailBusy.Peek() && len(app.detailChapters.Peek()) == 2
	})
	if cur := app.detailBook.Peek(); cur == nil || cur.URL != srv.URL+"/offbook" {
		t.Fatalf("preUpdateJs ran for a book not on shelf: %+v", cur)
	}
	if saved, _ := db.Book(srv.URL + "/offbook"); saved != nil {
		t.Fatal("off-shelf book was written to shelf")
	}
}

func TestDetailSaveFailureShownInAppLanguage(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasPrefix(r.URL.Path, "/c/") {
			fmt.Fprint(w, "正文")
			return
		}
		if r.URL.Path == "/toc" {
			fmt.Fprint(w, tocHTML(srv.URL, 3))
			return
		}
		fmt.Fprintf(w, `<div id="name">原详情名</div><span id="author">作者</span><a id="toc" href="%s/toc">目录</a>`, srv.URL)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-save-fail.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "冲突源", Enabled: true,
		Info: &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc: &model.TocRule{
			PreUpdateJS: `book.name = '占用的名字';`,
			ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href",
		},
	}
	saveShelfSource(t, app, db, src)

	other := &model.Book{URL: srv.URL + "/other", Origin: srv.URL, Name: "占用的名字", Author: "作者", CanUpdate: true}
	if err := db.SaveBook(other); err != nil {
		t.Fatal(err)
	}
	bookURL := srv.URL + "/collide"
	b := &model.Book{
		URL: bookURL, TocURL: srv.URL + "/toc", Origin: srv.URL, OriginName: src.Name,
		Name: "原详情名", Author: "作者", Type: model.BookText, CanUpdate: true,
		DurChapterIndex: 2, DurChapterTitle: "第三章",
	}
	saveShelfBook(t, app, db, b)
	if err := db.ReplaceChapters(bookURL, []*model.Chapter{{URL: srv.URL + "/old-c", Title: "旧章"}}); err != nil {
		t.Fatal(err)
	}

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("en")
	tt.Frame()

	app.openDetail(b, true)
	wantErr := locales.In("en").DetailSaveFailed(locales.In("en").ErrDuplicateBook())
	waitUntil(t, tt, 5*time.Second, "localized detail save error", func() bool {
		return !app.detailBusy.Peek() && app.detailErr.Peek() == wantErr
	})
	if wantErr != locales.In("zh-Hans").DetailSaveFailed(locales.In("zh-Hans").ErrDuplicateBook()) {
		tt.Frame()
		if !tt.HasText(wantErr) {
			t.Fatalf("English save error banner not on screen: %q", tt.Texts())
		}
	}

	got, _ := db.Book(bookURL)
	if got == nil || got.Name != "原详情名" || got.DurChapterIndex != 2 {
		t.Fatalf("book row modified by failed save: %+v", got)
	}
	if chs, _ := db.Chapters(bookURL); len(chs) != 1 || chs[0].Title != "旧章" {
		t.Fatalf("old chapters replaced despite failed save: %+v", chs)
	}
}
