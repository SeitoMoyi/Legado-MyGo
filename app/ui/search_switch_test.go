package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// site is a small web site with one book, 书甲.
type site struct {
	toc    []string
	author string
	search func(w http.ResponseWriter, r *http.Request) bool // true: handled
}

func (x *site) serve(t *testing.T) *httptest.Server {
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
		for i, c := range x.toc {
			fmt.Fprintf(w, `<li><a href="/c/%d">%s</a></li>`, i, c)
		}
	})
	mux.HandleFunc("/c/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<div id="content">正文</div>`)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func siteSource(u, name string, paged bool) *model.BookSource {
	q := "/search?q={{key}}"
	if paged {
		q += "&page={{page}}"
	}
	return &model.BookSource{URL: u, Name: name, Enabled: true, SearchURL: q,
		Search:  &model.ListRule{BookList: "div.item", Name: "a@text", BookURL: "a@href", Author: "i@text"},
		Toc:     &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
		Content: &model.ContentRule{Content: "#content@html"}}
}

func startWith(t *testing.T, ss ...*model.BookSource) (*App, *store.Store, *myui.Tester) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "r.db"), nil)
	if err := db.SaveSources(ss...); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	return app, db, tt
}

func shelfBook(t *testing.T, app *App, db *store.Store, tt *myui.Tester, u string) {
	b := &model.Book{URL: u + "/b", Origin: u, OriginName: "甲", Name: "书甲", Author: "作者", Group: 4,
		DurChapterIndex: 2, DurChapterTitle: "第三章", CustomCoverURL: "http://x/c.png"}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	app.openDetail(b, true)
	waitUntil(t, tt, 5*time.Second, "toc", func() bool { return !app.detailBusy.Peek() && len(app.detailChapters.Peek()) > 0 })
}

var toc3 = []string{"第一章", "第二章", "第三章", "第四章"}

func switchSourceFromDetail(t *testing.T, tt *myui.Tester) {
	t.Helper()
	click(t, tt, "详情更多选项")
	click(t, tt, "整书换源")
}

func shelfState(t *testing.T, db *store.Store, u string) *model.Book {
	t.Helper()
	b, err := db.Book(u + "/b")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSwitchSourceReplacesShelfBook(t *testing.T) {
	a := (&site{toc: toc3, author: "作者"}).serve(t)
	// The search of this source tells no author, and it has a page more.
	b := (&site{toc: append([]string{"公告"}, toc3...)}).serve(t)
	app, db, tt := startWith(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	shelfBook(t, app, db, tt, a.URL)
	switchSourceFromDetail(t, tt)
	waitUntil(t, tt, 5*time.Second, "candidate", func() bool { return tt.HasText("使用") })
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "switch", func() bool { return !app.sourceSwitchOpen.Peek() })
	if shelfState(t, db, a.URL) != nil {
		t.Error("the old book is still on the shelf")
	}
	n := shelfState(t, db, b.URL)
	if n == nil {
		t.Fatal("the new book is not on the shelf")
	}
	if n.DurChapterIndex != 3 || n.DurChapterTitle != "第三章" || n.Group != 4 || n.CustomCoverURL != "http://x/c.png" || n.Author != "作者" {
		t.Errorf("not carried over: %+v", n)
	}
	if chs, _ := db.Chapters(n.URL); len(chs) != 5 {
		t.Errorf("%d chapters stored", len(chs))
	}
	if !app.detailInShelf.Peek() || len(app.books.Peek()) != 1 || app.books.Peek()[0].URL != n.URL {
		t.Error("the screen does not follow")
	}
	assertCleanTester(t, tt)
}

func TestSwitchSourceFailureKeepsBook(t *testing.T) {
	a := (&site{toc: toc3, author: "作者"}).serve(t)
	b := (&site{author: "作者"}).serve(t) // no chapters
	app, db, tt := startWith(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	shelfBook(t, app, db, tt, a.URL)
	switchSourceFromDetail(t, tt)
	waitUntil(t, tt, 5*time.Second, "candidate", func() bool { return tt.HasText("使用") })
	click(t, tt, "使用书源:乙")
	waitUntil(t, tt, 5*time.Second, "failure", func() bool { return app.sourceSwitchErr.Peek() != "" })
	if shelfState(t, db, a.URL) == nil || shelfState(t, db, b.URL) != nil || app.detailBook.Peek().Origin != a.URL {
		t.Error("the old book did not stay")
	}
	if chs, _ := db.Chapters(a.URL + "/b"); len(chs) != 4 {
		t.Errorf("%d chapters left of the old book", len(chs))
	}
}

func TestSwitchSourceDialogClosedWhileSearching(t *testing.T) {
	var hits atomic.Int32
	a := (&site{toc: toc3}).serve(t)
	b := (&site{toc: toc3, search: func(http.ResponseWriter, *http.Request) bool {
		hits.Add(1)
		time.Sleep(150 * time.Millisecond)
		return false
	}}).serve(t)
	app, db, tt := startWith(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	shelfBook(t, app, db, tt, a.URL)
	switchSourceFromDetail(t, tt)
	waitUntil(t, tt, 2*time.Second, "request", func() bool { return hits.Load() == 1 })
	click(t, tt, "关闭")
	settle(tt)
	if app.sourceSwitchBusy.Peek() {
		t.Error("still searching after the dialog closed")
	}
	switchSourceFromDetail(t, tt)
	waitUntil(t, tt, 3*time.Second, "candidate", func() bool { return tt.HasText("使用") })
	if n := len(app.sourceSwitchCandidates.Peek()); n != 1 {
		t.Errorf("%d candidates", n)
	}
}

func TestSwitchSourceTellsErrors(t *testing.T) {
	a := (&site{toc: toc3}).serve(t)
	b := (&site{search: func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(500); return true }}).serve(t)
	app, db, tt := startWith(t, siteSource(a.URL, "甲", true), siteSource(b.URL, "乙", true))
	shelfBook(t, app, db, tt, a.URL)
	switchSourceFromDetail(t, tt)
	waitUntil(t, tt, 5*time.Second, "end", func() bool { return !app.sourceSwitchBusy.Peek() })
	if msg := app.sourceSwitchErr.Peek(); !strings.Contains(msg, "500") || !strings.Contains(msg, "乙") {
		t.Errorf("message %q", msg)
	}
}

func TestRefreshKeepsProgressWithRepeatedTitles(t *testing.T) {
	a := (&site{toc: []string{"第一卷", "第一章", "第二章", "第二卷", "第一章", "第二章"}}).serve(t)
	app, db, tt := startWith(t, siteSource(a.URL, "甲", true))
	b := &model.Book{URL: a.URL + "/b", Origin: a.URL, Name: "书甲", Author: "作者", DurChapterIndex: 4, DurChapterTitle: "第一章"}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	app.openDetail(b, true)
	// Read on while the details load.
	if err := db.SaveProgress(b.URL, 5, 7, "第二章"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "toc", func() bool { return !app.detailBusy.Peek() })
	if s := shelfState(t, db, a.URL); s.DurChapterIndex != 5 || s.DurChapterPos != 7 {
		t.Errorf("progress is chapter %d at %d", s.DurChapterIndex, s.DurChapterPos)
	}
}
func paged(status func(page string) int) func(w http.ResponseWriter, r *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		p := r.URL.Query().Get("page")
		if s := status(p); s != 200 {
			w.WriteHeader(s)
			return true
		}
		for i := range 3 {
			fmt.Fprintf(w, `<div class="item"><a href="/b?%s-%s-%d">%s-%s-%d</a></div>`, r.URL.Query().Get("q"), p, i, r.URL.Query().Get("q"), p, i)
		}
		return true
	}
}

func resultNames(app *App) string {
	var l []string
	for _, b := range app.searchResults.Peek() {
		l = append(l, b.Name)
	}
	return strings.Join(l, " ")
}

func searchIdle(t *testing.T, tt *myui.Tester, app *App) {
	waitUntil(t, tt, 8*time.Second, "idle", func() bool { return !app.searchBusy.Peek() })
}

func ok(string) int { return 200 }

func TestLoadMoreKeepsSearchedKey(t *testing.T) {
	a := (&site{search: paged(ok)}).serve(t)
	app, _, tt := startWith(t, siteSource(a.URL, "甲", true))
	app.StartSearch("foo")
	app.searchQuery.Set("bar")
	searchIdle(t, tt, app)
	app.loadMoreSearch()
	searchIdle(t, tt, app)
	if got := resultNames(app); got != "foo-1-0 foo-1-1 foo-1-2 foo-2-0 foo-2-1 foo-2-2" {
		t.Errorf("results %q", got)
	}
}

func TestStopThenLoadMore(t *testing.T) {
	a := (&site{search: paged(func(p string) int {
		if p != "1" {
			time.Sleep(100 * time.Millisecond)
		}
		return 200
	})}).serve(t)
	app, _, tt := startWith(t, siteSource(a.URL, "甲", true))
	app.StartSearch("foo")
	searchIdle(t, tt, app)
	app.loadMoreSearch()
	time.Sleep(30 * time.Millisecond)
	app.stopSearch()
	if app.searchBusy.Peek() || !app.searchCanLoadMore.Peek() {
		t.Error("cannot go on after a stop")
	}
	app.loadMoreSearch() // while the stopped request may still answer
	time.Sleep(250 * time.Millisecond)
	searchIdle(t, tt, app)
	if got := resultNames(app); got != "foo-1-0 foo-1-1 foo-1-2 foo-2-0 foo-2-1 foo-2-2" {
		t.Errorf("results %q", got)
	}
}

func TestFailedPageCanBeRetried(t *testing.T) {
	var n atomic.Int32
	a := (&site{search: paged(func(p string) int {
		if p == "2" && n.Add(1) == 1 {
			return 500
		}
		if p == "3" {
			return 404
		}
		return 200
	})}).serve(t)
	app, _, tt := startWith(t, siteSource(a.URL, "甲", true))
	app.StartSearch("foo")
	searchIdle(t, tt, app)
	app.loadMoreSearch()
	searchIdle(t, tt, app)
	if !app.searchCanLoadMore.Peek() || len(app.searchErrors.Peek()) != 1 {
		t.Errorf("after an error: more %v, errors %q", app.searchCanLoadMore.Peek(), app.searchErrors.Peek())
	}
	app.loadMoreSearch()
	searchIdle(t, tt, app)
	if len(app.searchResults.Peek()) != 6 || len(app.searchErrors.Peek()) != 0 {
		t.Errorf("after the retry: %q, errors %q", resultNames(app), app.searchErrors.Peek())
	}
	app.loadMoreSearch() // 404: past the last page
	searchIdle(t, tt, app)
	if app.searchCanLoadMore.Peek() || len(app.searchErrors.Peek()) != 0 {
		t.Errorf("at the end: more %v, errors %q", app.searchCanLoadMore.Peek(), app.searchErrors.Peek())
	}
}

func TestSourceWithoutPagesEnds(t *testing.T) {
	a := (&site{}).serve(t)
	app, _, tt := startWith(t, siteSource(a.URL, "甲", false))
	app.StartSearch("foo")
	searchIdle(t, tt, app)
	app.loadMoreSearch()
	searchIdle(t, tt, app)
	if len(app.searchResults.Peek()) != 1 || app.searchCanLoadMore.Peek() {
		t.Errorf("results %q, more %v", resultNames(app), app.searchCanLoadMore.Peek())
	}
}

func TestSlowSourceDoesNotHoldResults(t *testing.T) {
	hold := make(chan struct{})
	fast := (&site{search: paged(ok)}).serve(t)
	slow := (&site{search: func(http.ResponseWriter, *http.Request) bool { <-hold; return false }}).serve(t)
	defer close(hold)
	app, _, tt := startWith(t, siteSource(fast.URL, "快", true), siteSource(slow.URL, "慢", true))
	app.StartSearch("foo")
	waitUntil(t, tt, 5*time.Second, "first result", func() bool { return len(app.searchResults.Peek()) == 3 })
	app.searchEndReached() // the fast source goes on without the slow one
	waitUntil(t, tt, 5*time.Second, "page 2", func() bool { return len(app.searchResults.Peek()) == 6 })
	if !app.searchBusy.Peek() {
		t.Error("the slow source was not waited for")
	}
	app.stopSearch()
}

func TestScrollingToEndLoadsNextPage(t *testing.T) {
	var asked atomic.Int32
	a := (&site{search: func(w http.ResponseWriter, r *http.Request) bool {
		asked.Add(1)
		p := r.URL.Query().Get("page")
		if p == "3" {
			return true // empty
		}
		for i := range 20 {
			fmt.Fprintf(w, `<div class="item"><a href="/b?%s-%d">第%s页%d</a></div>`, p, i, p, i)
		}
		return true
	}}).serve(t)
	app, _, tt := startWith(t, siteSource(a.URL, "甲", true))
	click(t, tt, "底部:搜索")
	app.searchQuery.Set("foo")
	tt.Frame()
	click(t, tt, "搜索")
	searchIdle(t, tt, app)
	settle(tt)
	if asked.Load() != 1 {
		t.Fatalf("%d pages without scrolling", asked.Load())
	}
	for i, want := range []int{40, 40} {
		for range 60 {
			tt.Scroll(myui.Point{X: 200, Y: 400}, 0, 200)
			tt.Frame()
			if int(asked.Load()) == i+2 {
				break
			}
		}
		searchIdle(t, tt, app)
		settle(tt)
		if int(asked.Load()) != i+2 || len(app.searchResults.Peek()) != want {
			t.Fatalf("scroll %d: %d pages asked, %d results", i, asked.Load(), len(app.searchResults.Peek()))
		}
	}
	if app.searchCanLoadMore.Peek() {
		t.Error("more after an empty page")
	}
	assertCleanTester(t, tt)
}

func TestEndReachedWhileLoadingLoadsOnce(t *testing.T) {
	var asked atomic.Int32
	a := (&site{search: paged(func(string) int { asked.Add(1); time.Sleep(50 * time.Millisecond); return 200 })}).serve(t)
	app, _, tt := startWith(t, siteSource(a.URL, "甲", true))
	app.StartSearch("foo")
	app.searchEndReached()
	waitUntil(t, tt, 5*time.Second, "page 2", func() bool { return !app.searchBusy.Peek() && len(app.searchResults.Peek()) == 6 })
	time.Sleep(100 * time.Millisecond)
	settle(tt)
	if asked.Load() != 2 || app.searchBusy.Peek() {
		t.Errorf("%d pages asked, busy %v", asked.Load(), app.searchBusy.Peek())
	}
}

func TestShortResultsFillTheList(t *testing.T) {
	var asked atomic.Int32
	for _, c := range []struct {
		name    string
		fail    string
		minimum int
	}{{"until it can scroll", "", 6}, {"an error waits", "2", 3}} {
		asked.Store(0)
		a := (&site{search: paged(func(p string) int {
			asked.Add(1)
			if p == c.fail {
				return 500
			}
			return 200
		})}).serve(t)
		app, _, tt := startWith(t, siteSource(a.URL, "甲", true))
		click(t, tt, "底部:搜索")
		app.StartSearch("foo")
		waitUntil(t, tt, 5*time.Second, c.name, func() bool {
			return !app.searchBusy.Peek() && len(app.searchResults.Peek()) >= c.minimum && (c.fail == "" || len(app.searchErrors.Peek()) == 1)
		})
		for range 30 {
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
		}
		n := asked.Load()
		if c.fail != "" && n != 2 || n > 6 {
			t.Errorf("%s: %d pages asked", c.name, n)
		}
		for range 30 {
			tt.Frame()
			time.Sleep(5 * time.Millisecond)
		}
		if asked.Load() != n {
			t.Errorf("%s: goes on loading", c.name)
		}
		assertCleanTester(t, tt)
	}
}
