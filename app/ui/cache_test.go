package ui

import (
	"fmt"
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

	"legado-mygo/core/download"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

type cacheFixture struct {
	app      *App
	db       *store.Store
	tt       *myui.Tester
	srv      *httptest.Server
	src      *model.BookSource
	book     *model.Book
	chapters []*model.Chapter
	cacheDir string
}

func newCacheFixture(t *testing.T, chapters int, content http.HandlerFunc) *cacheFixture {
	t.Helper()
	if content == nil {
		content = func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `<div id="content">缓存正文 %s</div>`, filepath.Base(r.URL.Path))
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/book", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><h1 id="name">缓存测试书</h1><div id="author">作者</div><a id="toc" href="/toc">目录</a></body></html>`)
	})
	mux.HandleFunc("/toc", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><ul id="chapters">`)
		for i := 1; i <= chapters; i++ {
			fmt.Fprintf(w, `<li><a href="/ch/%d">第%d章</a></li>`, i, i)
		}
		fmt.Fprint(w, `</ul></body></html>`)
	})
	mux.HandleFunc("/ch/", content)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "cache-ui.db"), nil)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	app.cfg.Engine.CacheDir = cacheDir
	src := &model.BookSource{
		URL: srv.URL, Name: "缓存书源", Enabled: true, EnabledCookies: true,
		Info:    &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc:     &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
		Content: &model.ContentRule{Content: "#content@html"},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBook(&model.Book{
		URL: srv.URL + "/book", Origin: src.URL, OriginName: src.Name, Name: "缓存测试书", Author: "作者",
		Type: model.BookText, TotalChapterNum: chapters, CanUpdate: true,
	}); err != nil {
		t.Fatal(err)
	}
	chs := make([]*model.Chapter, chapters)
	for i := 1; i <= chapters; i++ {
		chs[i-1] = &model.Chapter{BookURL: srv.URL + "/book", URL: fmt.Sprintf("%s/ch/%d", srv.URL, i), Title: fmt.Sprintf("第%d章", i), Index: i - 1}
	}
	if err := db.ReplaceChapters(srv.URL+"/book", chs); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveProgress(srv.URL+"/book", 1, 12, "第2章"); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	return &cacheFixture{app: app, db: db, tt: tt, srv: srv, src: src, book: &model.Book{URL: srv.URL + "/book"}, chapters: chs, cacheDir: cacheDir}
}

func cacheState(t *testing.T, app *App, url string) download.BookState {
	t.Helper()
	state, _ := app.download.State(url)
	return state
}

func waitCacheState(t *testing.T, f *cacheFixture, url string, status download.Status) download.BookState {
	t.Helper()
	var state download.BookState
	waitUntil(t, f.tt, 8*time.Second, "cache state "+string(status), func() bool {
		state = cacheState(t, f.app, url)
		return state.Status == status
	})
	return state
}

func countVisibleText(tt *myui.Tester, text string) int {
	n := 0
	for _, shown := range tt.Texts() {
		if strings.Contains(shown, text) {
			n++
		}
	}
	return n
}

func replaceField(t *testing.T, tt *myui.Tester, label, text string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Type(text)
}

func TestCachePreferenceBounds(t *testing.T) {
	p := DefaultPrefs()
	if p.ThreadCount != 8 || p.PreDownloadNum != 1 {
		t.Fatalf("defaults = %+v", p)
	}
	p.ThreadCount = 0
	p.PreDownloadNum = -1
	p = p.clamped()
	if p.ThreadCount != 1 || p.PreDownloadNum != 0 {
		t.Fatalf("low clamp = %+v", p)
	}
	p.ThreadCount = 99
	p.PreDownloadNum = 99
	p = p.clamped()
	if p.ThreadCount != 16 || p.PreDownloadNum != 20 {
		t.Fatalf("high clamp = %+v", p)
	}
}

func openShelfCache(t *testing.T, tt *myui.Tester) {
	t.Helper()
	click(t, tt, "书架更多选项")
	click(t, tt, "离线缓存")
	tt.Frame()
}

func TestCacheScreenProgressPauseResumeAndClearBook(t *testing.T) {
	var hits atomic.Int32
	f := newCacheFixture(t, 4, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(300 * time.Millisecond) // slower than the screen refreshes twice
		fmt.Fprintf(w, `<div id="content">正文 %s</div>`, filepath.Base(r.URL.Path))
	})
	f.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ThreadCount = 1
		p.PreDownloadNum = 0
		return p
	})
	openShelfCache(t, f.tt)
	waitUntil(t, f.tt, 5*time.Second, "cache screen", func() bool {
		return f.app.screen.Peek() == ScreenCache && f.tt.HasText("0/4 章")
	})
	click(t, f.tt, "开始缓存:缓存测试书")
	waitUntil(t, f.tt, 5*time.Second, "progress update", func() bool {
		rows := f.app.cache.rows.Peek()
		return len(rows) == 1 && rows[0].Stats.Cached >= 1 && rows[0].Stats.Cached < 4 && f.tt.HasText("缓存中")
	})
	click(t, f.tt, "暂停:缓存测试书")
	waitCacheState(t, f, f.book.URL, download.StatusPaused)
	waitUntil(t, f.tt, 5*time.Second, "paused state shown", func() bool {
		return f.tt.HasText("已暂停") && cacheState(t, f.app, f.book.URL).Active == 0
	})
	// Account for a request that was already in flight when Pause was pressed.
	waitUntil(t, f.tt, 2*time.Second, "settled cached count", func() bool {
		f.tt.Frame()
		return f.app.cache.rows.Peek()[0].Stats.Cached >= 1
	})
	pausedAt := f.app.cache.rows.Peek()[0].Stats.Cached
	time.Sleep(180 * time.Millisecond)
	for range 4 {
		f.tt.Frame()
	}
	if got := f.app.cache.rows.Peek()[0].Stats.Cached; got != pausedAt {
		t.Fatalf("cached chapters changed while paused: %d -> %d", pausedAt, got)
	}
	click(t, f.tt, "继续缓存:缓存测试书")
	waitCacheState(t, f, f.book.URL, download.StatusDone)
	waitUntil(t, f.tt, 5*time.Second, "done visible", func() bool { return f.tt.HasText("4/4 章") && f.tt.HasText("已完成") })
	if hits.Load() < 4 {
		t.Fatalf("only %d content requests", hits.Load())
	}

	// Clearing one book leaves its shelf row and progress in place.
	click(t, f.tt, "清理此书的缓存:缓存测试书")
	if !f.tt.HasText("只会删除这本书已缓存的章节") {
		t.Fatalf("book confirmation missing: %q", f.tt.Texts())
	}
	click(t, f.tt, "确认清理")
	waitUntil(t, f.tt, 5*time.Second, "book cache cleared", func() bool {
		return f.tt.HasText("0/4 章")
	})
	if b, err := f.db.Book(f.book.URL); err != nil || b == nil || b.DurChapterIndex != 1 || b.DurChapterPos != 12 {
		t.Fatalf("book or progress changed after clear: %+v, %v", b, err)
	}
	if _, ok, err := f.db.Content(f.chapters[0]); err != nil || ok {
		t.Fatalf("chapter content survived book clear: %v, %v", ok, err)
	}
	assertCleanTester(t, f.tt)
}

func TestCacheScreenCancelStopsQueue(t *testing.T) {
	started := make(chan struct{}, 8)
	f := newCacheFixture(t, 4, func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		time.Sleep(250 * time.Millisecond)
		fmt.Fprint(w, `<div id="content">迟到的正文</div>`)
	})
	f.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 1; p.PreDownloadNum = 0; return p })
	openShelfCache(t, f.tt)
	waitUntil(t, f.tt, 5*time.Second, "cache screen", func() bool { return f.tt.HasText("开始缓存:缓存测试书") })
	click(t, f.tt, "开始缓存:缓存测试书")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("content request did not start")
	}
	waitUntil(t, f.tt, 5*time.Second, "running button", func() bool {
		rows := f.app.cache.rows.Peek()
		return len(rows) == 1 && rows[0].HasState && rows[0].State.Status == download.StatusRunning && f.tt.HasText("缓存中")
	})
	click(t, f.tt, "取消:缓存测试书")
	waitCacheState(t, f, f.book.URL, download.StatusCancelled)
	waitUntil(t, f.tt, 5*time.Second, "canceled visible", func() bool { return f.tt.HasText("已取消") })
	time.Sleep(320 * time.Millisecond)
	for range 4 {
		f.tt.Frame()
		if len(started) > 0 {
			t.Fatal("cancel started another request")
		}
	}
	if cached := countCached(f.db); cached != 0 {
		t.Fatalf("cancel cached %d chapters", cached)
	}
	assertCleanTester(t, f.tt)
}

func TestCacheScreenFitsPhoneAndDesktop(t *testing.T) {
	f := newCacheFixture(t, 4, nil)
	for _, size := range []struct{ w, h float32 }{{360, 760}, {1000, 700}} {
		f.tt.Resize(size.w, size.h)
		openShelfCache(t, f.tt)
		waitUntil(t, f.tt, 5*time.Second, "responsive cache screen", func() bool {
			return f.tt.HasText("开始缓存:缓存测试书") && f.tt.HasText("清理全部缓存") && f.tt.HasText("0/4 章")
		})
		click(t, f.tt, "返回设置")
		waitUntil(t, f.tt, 3*time.Second, "back to shelf", func() bool { return f.app.screen.Peek() == ScreenMain })
	}
	assertCleanTester(t, f.tt)
}

func TestCacheScreenFetchesMissingTOCBeforeDownload(t *testing.T) {
	f := newCacheFixture(t, 4, nil)
	if err := f.db.ReplaceChapters(f.book.URL, nil); err != nil {
		t.Fatal(err)
	}
	b, _ := f.db.Book(f.book.URL)
	b.TotalChapterNum = 0
	b.TocURL = ""
	if err := f.db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	f.app.reloadShelf()
	f.tt.Frame()
	openShelfCache(t, f.tt)
	waitUntil(t, f.tt, 5*time.Second, "empty cache screen", func() bool { return f.tt.HasText("开始缓存:缓存测试书") })
	click(t, f.tt, "开始缓存:缓存测试书")
	waitUntil(t, f.tt, 8*time.Second, "prepared and downloaded", func() bool {
		return f.tt.HasText("4/4 章") && f.tt.HasText("已完成")
	})
	if chs, _ := f.db.Chapters(f.book.URL); len(chs) != 4 || countCached(f.db) != 4 {
		t.Fatalf("prepared chapters=%d cached=%d", len(chs), countCached(f.db))
	}
	assertCleanTester(t, f.tt)
}

func countCached(db *store.Store) int {
	stats, _ := db.AllCacheStats()
	n := 0
	for _, st := range stats {
		n += st.Cached
	}
	return n
}

func TestClearAllCachePreservesAppDataAndReaderStillLoads(t *testing.T) {
	f := newCacheFixture(t, 4, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<div id="content">清理后正文 %s</div>`, filepath.Base(r.URL.Path))
	})
	token, _, _ := f.db.CacheToken(f.book.URL)
	if saved, err := f.db.SaveCachedContent(token, f.chapters[0], "缓存一"); err != nil || !saved {
		t.Fatalf("seed 1 = %v, %v", saved, err)
	}
	if saved, err := f.db.SaveCachedContent(token, f.chapters[1], "缓存二"); err != nil || !saved {
		t.Fatalf("seed 2 = %v, %v", saved, err)
	}
	if err := f.db.SetCookie("example.test", "sid=keep"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetSetting("login_keep", "yes"); err != nil {
		t.Fatal(err)
	}
	cover := filepath.Join(f.cacheDir, "covers", "cover.jpg")
	if err := os.MkdirAll(filepath.Dir(cover), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cover, []byte("cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	openShelfCache(t, f.tt)
	waitUntil(t, f.tt, 5*time.Second, "cached counts", func() bool { return f.tt.HasText("2/4 章") })
	click(t, f.tt, "清理全部缓存")
	if !f.tt.HasText("不会影响书架、阅读进度、登录和 Cookie") {
		t.Fatalf("confirmation message missing: %q", f.tt.Texts())
	}
	click(t, f.tt, "确认清理")
	waitUntil(t, f.tt, 8*time.Second, "all cache cleared", func() bool {
		return countCached(f.db) == 0 && f.tt.HasText("0/4 章")
	})
	if _, err := os.Stat(cover); !os.IsNotExist(err) {
		t.Fatalf("cache file survived clear: %v", err)
	}
	b, err := f.db.Book(f.book.URL)
	if err != nil || b == nil || b.DurChapterIndex != 1 || b.DurChapterPos != 12 {
		t.Fatalf("book/progress changed: %+v, %v", b, err)
	}
	if f.db.Cookie("example.test") != "sid=keep" {
		t.Fatal("cookie was cleared")
	}
	if v, ok, _ := f.db.Setting("login_keep"); !ok || v != "yes" {
		t.Fatal("setting was cleared")
	}

	// The reader still fetches the chapter after the cache was removed.
	click(t, f.tt, "返回设置")
	waitUntil(t, f.tt, 5*time.Second, "shelf", func() bool { return f.app.screen.Peek() == ScreenMain })
	click(t, f.tt, "打开书籍:缓存测试书")
	waitUntil(t, f.tt, 5*time.Second, "chapter online", func() bool {
		return f.app.screen.Peek() == ScreenReader && !f.app.reader.loading.Peek() && strings.Contains(f.app.reader.chapterBody.Peek(), "清理后正文")
	})
	assertCleanTester(t, f.tt)
}

func TestOfflineCacheTotalExcludesCovers(t *testing.T) {
	f := newCacheFixture(t, 4, nil)
	coverDir := filepath.Join(f.cacheDir, "covers")
	if err := os.MkdirAll(coverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coverDir, "cover.img"), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cacheDir, "scripts.dat"), make([]byte, 1024), 0o600); err != nil {
		t.Fatal(err)
	}
	openShelfCache(t, f.tt)
	waitUntil(t, f.tt, 5*time.Second, "cache size refresh", func() bool {
		return f.app.screen.Peek() == ScreenCache && !f.app.cache.loading.Peek()
	})
	if got := f.app.cache.totalSize.Peek(); got != 1024 {
		t.Fatalf("offline cache total = %d, want 1024 without the 4096-byte cover", got)
	}
	assertCleanTester(t, f.tt)
}

func TestReaderCacheRangeAndTOCUpdatesLive(t *testing.T) {
	gate := make(chan struct{})
	var gateClosed atomic.Bool
	var gateOnce sync.Once
	releaseGate := func() {
		gateOnce.Do(func() {
			close(gate)
			gateClosed.Store(true)
		})
	}
	f := newCacheFixture(t, 4, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ch/1" && !gateClosed.Load() {
			<-gate
		}
		fmt.Fprintf(w, `<div id="content">正文 %s</div>`, filepath.Base(r.URL.Path))
	})
	t.Cleanup(releaseGate)
	f.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 2; p.PreDownloadNum = 0; return p })
	if err := f.db.SaveProgress(f.book.URL, 0, 0, "第1章"); err != nil {
		t.Fatal(err)
	}
	f.app.reloadShelf()
	f.tt.Frame()
	longPressBook(t, f.tt, "缓存测试书")
	waitUntil(t, f.tt, 3*time.Second, "detail shown", func() bool {
		return f.app.screen.Peek() == ScreenDetail && !f.app.detailBusy.Peek()
	})
	click(t, f.tt, "详情更多选项")
	waitUntil(t, f.tt, 3*time.Second, "detail overflow menu", func() bool { return f.tt.HasText("离线缓存") })
	click(t, f.tt, "离线缓存")
	waitUntil(t, f.tt, 3*time.Second, "choices", func() bool { return f.tt.HasText("后面 50 章") && f.tt.HasText("指定范围") })
	click(t, f.tt, "指定范围")
	replaceField(t, f.tt, "输入起始章", "2")
	replaceField(t, f.tt, "输入结束章", "3")
	click(t, f.tt, "开始缓存")
	waitUntil(t, f.tt, 2*time.Second, "cache choice closed", func() bool { return !f.tt.HasText("选择缓存范围") })
	click(t, f.tt, "返回")
	waitUntil(t, f.tt, 2*time.Second, "back to shelf", func() bool { return f.app.screen.Peek() == ScreenMain })
	// Open the reader and TOC before the delayed requests finish, then watch badges appear.
	click(t, f.tt, "打开书籍:缓存测试书")
	waitUntil(t, f.tt, 5*time.Second, "reader chapter", func() bool {
		return f.app.screen.Peek() == ScreenReader && !f.app.reader.loading.Peek()
	})
	f.tt.ClickAt(myui.Point{X: 210, Y: 380})
	waitUntil(t, f.tt, 3*time.Second, "reader menu again", func() bool { return f.app.reader.showMenu.Peek() })
	click(t, f.tt, "目录")
	waitUntil(t, f.tt, 3*time.Second, "toc", func() bool { return f.app.reader.showTOC.Peek() })
	before := countVisibleText(f.tt, "已缓存")
	releaseGate()
	waitUntil(t, f.tt, 6*time.Second, "live cached badges", func() bool {
		return countVisibleText(f.tt, "已缓存") >= before+2
	})
	// Detail refreshes the TOC, so its stored relative chapter URLs replace the
	// fixture's initial absolute ones.
	stored, err := f.db.Chapters(f.book.URL)
	if err != nil || len(stored) != 4 {
		t.Fatalf("stored chapters = %d, %v", len(stored), err)
	}
	for _, i := range []int{1, 2} {
		if _, ok, err := f.db.Content(stored[i]); err != nil || !ok {
			t.Fatalf("chapter %d not cached: %v, %v", i+1, ok, err)
		}
	}
	if _, ok, _ := f.db.Content(stored[3]); ok {
		t.Fatal("range download cached a chapter outside the range")
	}
	assertCleanTester(t, f.tt)
}

func TestDetailCacheAfter50(t *testing.T) {
	f := newCacheFixture(t, 4, nil)
	f.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount = 2; return p })
	longPressBook(t, f.tt, "缓存测试书")
	waitUntil(t, f.tt, 6*time.Second, "detail", func() bool {
		return f.app.screen.Peek() == ScreenDetail && !f.app.detailBusy.Peek() && f.tt.HasText("共 4 章")
	})
	click(t, f.tt, "详情更多选项")
	click(t, f.tt, "离线缓存")
	waitUntil(t, f.tt, 3*time.Second, "choices", func() bool { return f.tt.HasText("后面 50 章") })
	click(t, f.tt, "后面 50 章")
	waitCacheState(t, f, f.book.URL, download.StatusDone)
	// Detail refreshes the TOC, so its stored relative chapter URLs replace the
	// fixture's initial absolute ones.
	stored, err := f.db.Chapters(f.book.URL)
	if err != nil || len(stored) != 4 {
		t.Fatalf("stored chapters = %d, %v", len(stored), err)
	}
	// Progress is chapter 2, so "after" starts at chapter 3.
	if _, ok, _ := f.db.Content(stored[1]); ok {
		t.Fatal("after-current cached the current chapter")
	}
	for _, i := range []int{2, 3} {
		if _, ok, err := f.db.Content(stored[i]); err != nil || !ok {
			t.Fatalf("chapter %d not cached: %v, %v", i+1, ok, err)
		}
	}
	assertCleanTester(t, f.tt)
}

func TestCacheSettingsPersistAndReaderPrefetchesConfiguredCount(t *testing.T) {
	f := newCacheFixture(t, 4, nil)
	click(t, f.tt, "底部:设置")
	click(t, f.tt, "打开默认阅读排版")
	waitUntil(t, f.tt, 3*time.Second, "settings", func() bool { return f.tt.HasText("下载线程") && f.tt.HasText("预读章数") })
	if f.app.prefs.Peek().ThreadCount != 8 || f.app.prefs.Peek().PreDownloadNum != 1 || !f.tt.HasExactText("8") || !f.tt.HasExactText("1") {
		t.Fatalf("defaults not shown: %+v texts=%q", f.app.prefs.Peek(), f.tt.Texts())
	}
	for i := 0; f.tt.Click("增加下载线程") != nil; i++ {
		if i == 30 {
			t.Fatalf("download threads never came into view: %q", f.tt.Texts())
		}
		f.tt.Scroll(myui.Point{X: 30, Y: 400}, 0, 100)
		f.tt.Frame()
	}
	for i := 0; f.tt.Click("增加预读章数") != nil; i++ {
		if i == 30 {
			t.Fatalf("prefetch count never came into view: %q", f.tt.Texts())
		}
		f.tt.Scroll(myui.Point{X: 30, Y: 400}, 0, 100)
		f.tt.Frame()
	}
	waitUntil(t, f.tt, 3*time.Second, "settings changed", func() bool {
		p := f.app.prefs.Peek()
		return p.ThreadCount == 9 && p.PreDownloadNum == 2 && f.tt.HasExactText("9") && f.tt.HasExactText("2")
	})
	if got := f.app.download.Threads(); got != 9 {
		t.Fatalf("manager threads = %d, want 9", got)
	}
	saved := loadPrefs(f.db)
	if saved.ThreadCount != 9 || saved.PreDownloadNum != 2 {
		t.Fatalf("saved prefs = %+v", saved)
	}

	// Opening chapter 2 silently preloads chapters 3 and 4, the configured two.
	click(t, f.tt, "底部:书架")
	waitUntil(t, f.tt, 3*time.Second, "shelf", func() bool { return f.tt.HasText("打开书籍:缓存测试书") })
	click(t, f.tt, "打开书籍:缓存测试书")
	waitUntil(t, f.tt, 6*time.Second, "prefetch two", func() bool {
		_, ok2, _ := f.db.Content(f.chapters[2])
		_, ok3, _ := f.db.Content(f.chapters[3])
		return ok2 && ok3
	})
	assertCleanTester(t, f.tt)
}
