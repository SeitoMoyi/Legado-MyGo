package ui

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func exploreTestSource(base, id, name, group string) *model.BookSource {
	return &model.BookSource{
		URL:            base + "/" + id,
		Name:           name,
		Group:          group,
		Type:           model.SourceText,
		Enabled:        true,
		EnabledExplore: true,
		EnabledCookies: true,
		ExploreURL:     fmt.Sprintf(`[{"title":"最新","url":"/list?src=%s&page={{page}}"}]`, id),
		SearchURL:      "/search?src=" + id + "&q={{key}}&page={{page}}",
		Explore: &model.ListRule{
			BookList: "div.item",
			Name:     "a.title@text",
			Author:   "span.author@text",
			Intro:    "span.intro@text",
			BookURL:  "a.title@href",
		},
		Search: &model.ListRule{
			BookList: "div.item",
			Name:     "a.title@text",
			Author:   "span.author@text",
			Intro:    "span.intro@text",
			BookURL:  "a.title@href",
		},
		Info: &model.InfoRule{
			Name:   "h1@text",
			Author: "#author@text",
			Intro:  "#intro@text",
			TocURL: "#toc@href",
		},
		Toc: &model.TocRule{
			ChapterList: "#chapters a",
			ChapterName: "text",
			ChapterURL:  "href",
		},
		Content: &model.ContentRule{Content: "#content@html"},
	}
}

func exploreBookRoutes(t *testing.T, mux *http.ServeMux) {
	t.Helper()
	mux.HandleFunc("/book/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		name := strings.TrimPrefix(r.URL.Path, "/book/")
		fmt.Fprintf(w, `<html><body><h1>%s</h1><span id="author">作者</span><p id="intro">详情简介</p><a id="toc" href="/toc?name=%s">目录</a></body></html>`, name, url.QueryEscape(name))
	})
	mux.HandleFunc("/toc", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="chapters"><a href="/c/1">第一章</a></div></body></html>`)
	})
	mux.HandleFunc("/c/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">正文</div></body></html>`)
	})
}

func writeExploreBooks(w http.ResponseWriter, prefix, page string, n int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<html><body>`)
	for i := range n {
		name := fmt.Sprintf("%s-%s-%d", prefix, page, i)
		fmt.Fprintf(w, `<div class="item"><a class="title" href="/book/%s">%s</a><span class="author">作者</span><span class="intro">这是%s的简介</span></div>`,
			url.PathEscape(name), name, name)
	}
	fmt.Fprint(w, `</body></html>`)
}

func startExploreApp(t *testing.T, sources ...*model.BookSource) (*App, *store.Store, *myui.Tester) {
	t.Helper()
	app, db, tt := startWith(t, sources...)
	app.reloadSources()
	tt.Frame()
	return app, db, tt
}

func openExploreTab(t *testing.T, tt *myui.Tester, wide bool) {
	t.Helper()
	if wide {
		click(t, tt, "导航:发现")
	} else {
		click(t, tt, "底部:发现")
	}
	settle(tt)
}

func setExploreNameFilter(t *testing.T, tt *myui.Tester, text string) {
	t.Helper()
	if err := tt.Focus("筛选发现书源"); err != nil {
		t.Fatal(err)
	}
	tt.Key(myui.Ctrl, myui.KeyA)
	tt.Key(0, myui.KeyBackspace)
	if text != "" {
		tt.Type(text)
	}
	settle(tt)
}

func scrollExploreUntil(t *testing.T, tt *myui.Tester, cond func() bool) {
	t.Helper()
	for range 100 {
		tt.Frame()
		if cond() {
			return
		}
		tt.Scroll(myui.Point{X: 200, Y: 360}, 0, 220)
		tt.Frame()
		time.Sleep(8 * time.Millisecond)
	}
	t.Fatalf("did not scroll to the requested explore state; texts=%q", tt.Texts())
}

func scrollExploreToBook(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	for range 100 {
		tt.Frame()
		if r, ok := tt.Find(label); ok && r.Y >= 55 && r.Y+r.H <= 650 {
			return
		}
		tt.Scroll(myui.Point{X: 200, Y: 360}, 0, 180)
		tt.Frame()
		time.Sleep(8 * time.Millisecond)
	}
	t.Fatalf("book %q never reached the viewport; texts=%q", label, tt.Texts())
}

func TestExploreFiltersExpandsAndRefreshesKinds(t *testing.T) {
	var kindsHits atomic.Int32
	mux := http.NewServeMux()
	exploreBookRoutes(t, mux)
	mux.HandleFunc("/kinds", func(w http.ResponseWriter, _ *http.Request) {
		kindsHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"title":"分类标题","url":null,"style":{"layout_flexBasisPercent":1}},`+
			`{"title":"最新","url":"/list?src=js&page={{page}}","style":{"layout_flexBasisPercent":0.5}},`+
			`{"title":"热门","url":"/list?src=js&page=2","style":{"layout_flexBasisPercent":0.5,"layout_wrapBefore":true}}]`)
	})
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		writeExploreBooks(w, "书", r.URL.Query().Get("page"), 2)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	js := exploreTestSource(srv.URL, "js", "甲源", "玄幻,热门")
	js.ExploreURL = `@js:java.ajax('` + srv.URL + `/kinds')`
	plain := exploreTestSource(srv.URL, "plain", "乙源", "历史")
	plain.ExploreURL = `[{"title":"新书","url":"/list?src=plain&page={{page}}"},{"title":"分类标题乙"}]`
	disabled := exploreTestSource(srv.URL, "disabled", "停用源", "历史")
	disabled.Enabled = false
	noExplore := exploreTestSource(srv.URL, "noexplore", "无发现源", "历史")
	noExplore.EnabledExplore = false
	noURL := exploreTestSource(srv.URL, "nourl", "空发现源", "历史")
	noURL.ExploreURL = ""
	audio := exploreTestSource(srv.URL, "audio", "音频源", "历史")
	audio.Type = model.SourceAudio

	_, _, tt := startExploreApp(t, js, plain, disabled, noExplore, noURL, audio)
	tt.Resize(1000, 760)
	openExploreTab(t, tt, true)
	for _, absent := range []string{"停用源", "无发现源", "空发现源", "音频源"} {
		if tt.HasText(absent) {
			t.Errorf("ineligible source %q is shown", absent)
		}
	}
	if !tt.HasText("甲源") || !tt.HasText("乙源") {
		t.Fatalf("eligible sources missing: %q", tt.Texts())
	}

	click(t, tt, "发现书源:甲源")
	waitUntil(t, tt, 5*time.Second, "JS kinds", func() bool { return tt.HasText("发现分类:最新") })
	heading, ok := tt.Find("分类标题")
	latest, ok2 := tt.Find("发现分类:最新")
	hot, ok3 := tt.Find("发现分类:热门")
	if !ok || !ok2 || !ok3 {
		t.Fatalf("kind controls missing: heading=%v latest=%v hot=%v texts=%q", ok, ok2, ok3, tt.Texts())
	}
	if latest.W > heading.W*0.65 || latest.W < heading.W*0.35 {
		t.Errorf("half-width chip is %v beside full-width heading %v", latest.W, heading.W)
	}
	if hot.Y <= latest.Y {
		t.Errorf("wrapBefore chip is not on a lower row: latest=%+v hot=%+v", latest, hot)
	}
	if kindsHits.Load() != 1 {
		t.Fatalf("JS ran %d times, want once", kindsHits.Load())
	}

	click(t, tt, "发现书源:乙源")
	waitUntil(t, tt, 5*time.Second, "second source kinds", func() bool { return tt.HasText("发现分类:新书") })
	if tt.HasText("发现分类:最新") {
		t.Error("two sources are expanded at once")
	}
	click(t, tt, "发现书源:甲源")
	settle(tt)
	if kindsHits.Load() != 1 {
		t.Fatalf("switching back reran JS %d times, want session cache", kindsHits.Load())
	}
	click(t, tt, "书源菜单:甲源")
	waitUntil(t, tt, 2*time.Second, "source menu", func() bool { return tt.HasText("刷新分类") })
	click(t, tt, "刷新分类")
	waitUntil(t, tt, 5*time.Second, "refresh", func() bool { return kindsHits.Load() == 2 })
	settle(tt)

	setExploreNameFilter(t, tt, "乙")
	waitUntil(t, tt, 2*time.Second, "name filter", func() bool { return tt.HasText("发现书源:乙源") && !tt.HasText("发现书源:甲源") })
	setExploreNameFilter(t, tt, "")
	waitUntil(t, tt, 2*time.Second, "clear name filter", func() bool { return tt.HasText("发现书源:甲源") })

	click(t, tt, "按分组筛选")
	waitUntil(t, tt, 2*time.Second, "group options", func() bool { return tt.HasText("历史") })
	click(t, tt, "历史")
	waitUntil(t, tt, 2*time.Second, "group filter", func() bool { return tt.HasText("发现书源:乙源") && !tt.HasText("发现书源:甲源") })
	assertCleanTester(t, tt)
}

func TestExploreKindsErrorCanBeRetried(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	exploreBookRoutes(t, mux)
	mux.HandleFunc("/kinds", func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			fmt.Fprint(w, `[`)
			return
		}
		fmt.Fprint(w, `[{"title":"恢复","url":"/list?src=err&page={{page}}"}]`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	src := exploreTestSource(srv.URL, "err", "出错源", "测试")
	src.ExploreURL = `@js:java.ajax('` + srv.URL + `/kinds')`

	_, _, tt := startExploreApp(t, src)
	openExploreTab(t, tt, false)
	click(t, tt, "发现书源:出错源")
	waitUntil(t, tt, 5*time.Second, "kind error", func() bool { return tt.HasText("加载发现分类失败") && tt.HasText("重试") })
	click(t, tt, "重试")
	waitUntil(t, tt, 5*time.Second, "retried kinds", func() bool { return tt.HasText("发现分类:恢复") })
	if hits.Load() != 2 {
		t.Fatalf("kind script requested %d times, want 2", hits.Load())
	}
	assertCleanTester(t, tt)
}

func TestExplorePagesUntilNoNewBooksAndRetriesErrors(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	mux := http.NewServeMux()
	exploreBookRoutes(t, mux)
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		mu.Lock()
		hits[page]++
		attempt := hits[page]
		mu.Unlock()
		if page == "2" && attempt == 1 {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		switch page {
		case "1":
			writeExploreBooks(w, "分页", "1", 12)
		case "2":
			writeExploreBooks(w, "分页", "2", 4)
		default:
			writeExploreBooks(w, "分页", "2", 4) // duplicates: the end
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	src := exploreTestSource(srv.URL, "paged", "分页源", "测试")
	app, db, tt := startExploreApp(t, src)
	openExploreTab(t, tt, false)
	click(t, tt, "发现书源:分页源")
	waitUntil(t, tt, 5*time.Second, "kind", func() bool { return tt.HasText("发现分类:最新") })
	click(t, tt, "发现分类:最新")
	waitUntil(t, tt, 5*time.Second, "first page", func() bool {
		return len(app.explore.results.books.Peek()) == 12 && tt.HasText("分页-1-0")
	})

	scrollExploreUntil(t, tt, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return hits["2"] == 1
	})
	waitUntil(t, tt, 5*time.Second, "page error", func() bool { return tt.HasText("加载失败：网站返回错误 500") && tt.HasText("重试") })
	scrollExploreUntil(t, tt, func() bool { return tt.HasText("分页-1-11") })
	if !tt.HasText("分页-1-11") || len(app.explore.results.books.Peek()) != 12 {
		t.Fatal("the failed page dropped the books already shown")
	}
	click(t, tt, "重试")
	waitUntil(t, tt, 5*time.Second, "retry page 2", func() bool {
		return len(app.explore.results.books.Peek()) == 16
	})
	scrollExploreToBook(t, tt, "发现书籍:分页-2-0")

	scrollExploreUntil(t, tt, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return hits["3"] == 1
	})
	waitUntil(t, tt, 5*time.Second, "duplicate page ends", func() bool {
		return tt.HasText("已加载 16 本 · 没有更多了")
	})
	if len(app.explore.results.books.Peek()) != 16 {
		t.Fatalf("duplicate page added books: %d", len(app.explore.results.books.Peek()))
	}
	remembered, err := db.SearchBooks("分页-1-0", "作者")
	if err != nil || len(remembered) != 1 {
		t.Fatalf("explore results not saved in database: %+v, %v", remembered, err)
	}
	assertCleanTester(t, tt)
}

func TestExploreDetailBackKeepsScrollAndExpandedSource(t *testing.T) {
	mux := http.NewServeMux()
	exploreBookRoutes(t, mux)
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "1" {
			writeExploreBooks(w, "详情", "1", 16)
			return
		}
		writeExploreBooks(w, "空", "2", 0)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	src := exploreTestSource(srv.URL, "detail", "详情源", "测试")
	app, db, tt := startExploreApp(t, src)
	tt.Resize(360, 760)
	if err := db.SaveBook(&model.Book{URL: srv.URL + "/shelf", Origin: srv.URL, Name: "详情-1-0", Author: "作者"}); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	openExploreTab(t, tt, false)
	click(t, tt, "发现书源:详情源")
	waitUntil(t, tt, 5*time.Second, "kind", func() bool { return tt.HasText("发现分类:最新") })
	click(t, tt, "发现分类:最新")
	waitUntil(t, tt, 5*time.Second, "shelf marker", func() bool { return tt.HasText("已在书架") })

	scrollExploreToBook(t, tt, "发现书籍:详情-1-11")
	before := app.explore.results.scroll.Y()
	if before <= 0 {
		t.Fatalf("result list did not scroll before opening detail: %v", before)
	}
	click(t, tt, "发现书籍:详情-1-11")
	waitUntil(t, tt, 5*time.Second, "detail", func() bool { return app.screen.Peek() == ScreenDetail && tt.HasText("详情-1-11") })
	click(t, tt, "返回")
	waitUntil(t, tt, 5*time.Second, "results restored", func() bool {
		return app.screen.Peek() == ScreenMain && app.explore.results.open.Peek() && tt.HasText("详情源 · 最新")
	})
	settle(tt)
	after := app.explore.results.scroll.Y()
	if after <= 0 || math.Abs(float64(after-before)) > 20 {
		t.Fatalf("results scroll moved from %v to %v", before, after)
	}
	if _, ok := tt.Find("发现书籍:详情-1-11"); !ok {
		t.Error("the book that was open before detail is no longer visible")
	}
	click(t, tt, "返回")
	waitUntil(t, tt, 5*time.Second, "expanded source restored", func() bool {
		return tt.HasText("发现分类:最新") && tt.HasText("发现源已展开:详情源")
	})
	assertCleanTester(t, tt)
}

func TestExploreDropsStalePageWhenChangingSource(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	mux := http.NewServeMux()
	exploreBookRoutes(t, mux)
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("src") == "slow" {
			started <- struct{}{}
			select {
			case <-release:
				writeExploreBooks(w, "慢书", "1", 2)
			case <-r.Context().Done():
			}
			return
		}
		writeExploreBooks(w, "快书", "1", 1)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	slow := exploreTestSource(srv.URL, "slow", "慢源", "测试")
	fast := exploreTestSource(srv.URL, "fast", "快源", "测试")
	app, db, tt := startExploreApp(t, slow, fast)
	openExploreTab(t, tt, false)
	click(t, tt, "发现书源:慢源")
	waitUntil(t, tt, 5*time.Second, "slow kinds", func() bool { return tt.HasText("发现分类:最新") })
	click(t, tt, "发现分类:最新")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("slow page was never requested")
	}
	click(t, tt, "返回")
	waitUntil(t, tt, 3*time.Second, "back to sources", func() bool { return tt.HasText("发现书源:快源") })
	click(t, tt, "发现书源:快源")
	waitUntil(t, tt, 5*time.Second, "fast kinds", func() bool { return tt.HasText("发现分类:最新") })
	click(t, tt, "发现分类:最新")
	waitUntil(t, tt, 5*time.Second, "fast result", func() bool { return tt.HasText("快书-1-0") })
	close(release)
	time.Sleep(150 * time.Millisecond)
	settle(tt)
	if tt.HasText("慢书-1-0") {
		t.Fatal("a stale page from the previous source replaced the current results")
	}
	if !tt.HasText("快书-1-0") {
		t.Fatal("the current source result disappeared")
	}
	if app.explore.results.err.Peek() != "" || tt.HasText("加载失败：") {
		t.Fatalf("a stale page changed the current result state: %q", app.explore.results.err.Peek())
	}
	if stale, _ := db.SearchBooks("慢书-1-0", "作者"); len(stale) != 0 {
		t.Fatalf("stale page was saved to the database: %+v", stale)
	}
	assertCleanTester(t, tt)
}

func TestExploreSourceMenuReorderLoginAndScopedSearch(t *testing.T) {
	var searchA, searchB atomic.Int32
	mux := http.NewServeMux()
	exploreBookRoutes(t, mux)
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		src := r.URL.Query().Get("src")
		prefix := "搜索甲"
		if src == "b" {
			searchB.Add(1)
			prefix = "搜索乙"
		} else {
			searchA.Add(1)
		}
		writeExploreBooks(w, prefix, r.URL.Query().Get("page"), 1)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a := exploreTestSource(srv.URL, "a", "甲源", "测试")
	a.LoginURL = "https://login.test/"
	b := exploreTestSource(srv.URL, "b", "乙源", "测试")
	app, db, tt := startExploreApp(t, a, b)
	openExploreTab(t, tt, false)

	click(t, tt, "书源菜单:乙源")
	waitUntil(t, tt, 2*time.Second, "乙 menu", func() bool { return tt.HasText("置顶") && tt.HasText("仅搜此书源") })
	if tt.HasText("登录") {
		t.Error("login is offered for a source without a login flow")
	}
	click(t, tt, "置顶")
	waitUntil(t, tt, 3*time.Second, "source moved", func() bool {
		list, _ := db.Sources()
		return len(list) == 2 && list[0].Name == "乙源" && app.sources.Peek()[0].Name == "乙源"
	})
	settle(tt)
	rb, _ := tt.Find("发现书源:乙源")
	ra, _ := tt.Find("发现书源:甲源")
	if rb.Y >= ra.Y {
		t.Errorf("pinned source is not above the other: 乙=%+v 甲=%+v", rb, ra)
	}

	click(t, tt, "书源菜单:甲源")
	waitUntil(t, tt, 2*time.Second, "登录 item", func() bool { return tt.HasText("登录") })
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	if tt.HasText("登录") {
		t.Fatal("source menu did not close")
	}

	click(t, tt, "书源菜单:乙源")
	waitUntil(t, tt, 2*time.Second, "search item", func() bool { return tt.HasText("仅搜此书源") })
	click(t, tt, "仅搜此书源")
	waitUntil(t, tt, 3*time.Second, "scoped search", func() bool { return tt.HasText("范围：仅搜索 乙源") })
	if err := tt.Focus("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tt.Type("测试")
	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "scoped result", func() bool { return !app.searchBusy.Peek() && tt.HasText("搜索乙-1-0") })
	if searchA.Load() != 0 || searchB.Load() < 1 {
		t.Fatalf("scoped search requests: 甲=%d 乙=%d", searchA.Load(), searchB.Load())
	}
	if tt.HasText("搜索甲-1-0") {
		t.Fatal("scoped search asked another source")
	}
	click(t, tt, "搜索全部书源")
	waitUntil(t, tt, 2*time.Second, "scope cleared", func() bool { return !tt.HasText("范围：仅搜索 乙源") && tt.HasText("范围：全部书源") })
	assertCleanTester(t, tt)
}

func TestExploreEmptyStateAndBottomNavigationAt360(t *testing.T) {
	src := exploreTestSource("http://discover.invalid", "off", "停用发现源", "测试")
	src.Enabled = false
	_, _, tt := startExploreApp(t, src)
	tt.Resize(360, 760)
	settle(tt)
	labels := []string{"底部:书架", "底部:发现", "底部:搜索", "底部:书源", "底部:设置"}
	prevRight := float32(0)
	for i, label := range labels {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("bottom tab %q is missing: %+v", label, r)
		}
		if r.X < 0 || r.X+r.W > 360 || i > 0 && r.X < prevRight-0.5 {
			t.Errorf("bottom tab %q does not fit at 360: %+v", label, r)
		}
		prevRight = r.X + r.W
	}
	click(t, tt, "底部:发现")
	waitUntil(t, tt, 3*time.Second, "empty state", func() bool {
		return tt.HasText("没有可用的发现书源") && tt.HasText("exploreUrl") && tt.HasText("管理书源")
	})
	click(t, tt, "管理书源")
	waitUntil(t, tt, 3*time.Second, "source manager", func() bool {
		return tt.HasText("书源更多选项") && tt.HasText("书源操作:停用发现源")
	})
	assertCleanTester(t, tt)
}
