package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func redesignSearchSource(base, id, name string) *model.BookSource {
	return &model.BookSource{
		URL:            base + "/" + id,
		Name:           name,
		Type:           model.SourceText,
		Enabled:        true,
		EnabledCookies: true,
		SearchURL:      "/search?src=" + id + "&q={{key}}&page={{page}}",
		Search: &model.ListRule{
			BookList:    "div.item",
			Name:        "a.title@text",
			Author:      "span.author@text",
			LastChapter: "span.latest@text",
			Intro:       "span.intro@text",
			BookURL:     "a.title@href",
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

func countExactText(tt *myui.Tester, want string) int {
	n := 0
	for _, text := range tt.Texts() {
		if text == want {
			n++
		}
	}
	return n
}

func TestSearchAggregatesSameTitleAndAuthorAndPicksSource(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("src")
		latest := "甲源最新章节"
		intro := "甲源简介"
		if id == "b" {
			latest, intro = "乙源最新章节", "乙源简介"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div class="item"><a class="title" href="/book/%s">同名书</a><span class="author">同一作者</span><span class="latest">%s</span><span class="intro">%s</span></div></body></html>`, id, latest, intro)
	})
	mux.HandleFunc("/book/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/book/")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><h1>同名书</h1><span id="author">同一作者</span><p id="intro">%s源简介</p><a id="toc" href="/toc/%s">目录</a></body></html>`, id, id)
	})
	mux.HandleFunc("/toc/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="chapters"><a href="/c/1">第一章</a></div></body></html>`)
	})
	mux.HandleFunc("/c/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">正文</div></body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a := redesignSearchSource(srv.URL, "a", "甲源")
	b := redesignSearchSource(srv.URL, "b", "乙源")
	app, _, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "agg.db"), a, b)

	click(t, tt, "底部:搜索")
	searchFor(t, tt, "同名")
	waitUntil(t, tt, 5*time.Second, "aggregated result", func() bool {
		return !app.searchBusy.Peek() && len(app.searchResults.Peek()) == 2 && tt.HasText("来自 2 个书源")
	})
	if n := countExactText(tt, "搜索结果:同名书"); n != 1 {
		t.Fatalf("aggregated view renders %d cards, want 1; texts=%q", n, tt.Texts())
	}
	if tt.HasText("甲源最新章节") && tt.HasText("乙源最新章节") {
		t.Fatal("both sources are shown separately while aggregation is on")
	}

	click(t, tt, "聚合同名")
	waitUntil(t, tt, 3*time.Second, "raw per-source results", func() bool {
		return !tt.HasText("来自 2 个书源") && tt.HasText("甲源最新章节") && tt.HasText("乙源最新章节")
	})
	if n := countExactText(tt, "搜索结果:同名书"); n != 2 {
		t.Fatalf("raw view renders %d cards, want 2; texts=%q", n, tt.Texts())
	}
	click(t, tt, "聚合同名")
	waitUntil(t, tt, 3*time.Second, "aggregation restored", func() bool {
		return tt.HasText("来自 2 个书源") && countExactText(tt, "搜索结果:同名书") == 1
	})

	click(t, tt, "搜索结果:同名书")
	waitUntil(t, tt, 3*time.Second, "source picker", func() bool {
		return app.searchPickOpen.Peek() && tt.HasText("选择书源") &&
			tt.HasText("选择书源:甲源") && tt.HasText("选择书源:乙源") &&
			tt.HasText("最新：甲源最新章节") && tt.HasText("最新：乙源最新章节")
	})
	click(t, tt, "选择书源:甲源")
	waitUntil(t, tt, 5*time.Second, "first picked source detail", func() bool {
		book := app.detailBook.Peek()
		return !app.searchPickOpen.Peek() && app.screen.Peek() == ScreenDetail && book != nil &&
			book.Origin == a.URL && strings.HasSuffix(book.URL, "/book/a")
	})
	waitUntil(t, tt, 5*time.Second, "first detail loaded", func() bool { return !app.detailBusy.Peek() })
	click(t, tt, "返回")
	waitUntil(t, tt, 3*time.Second, "back to results", func() bool {
		return app.screen.Peek() == ScreenMain && tt.HasText("来自 2 个书源")
	})

	click(t, tt, "搜索结果:同名书")
	waitUntil(t, tt, 3*time.Second, "source picker reopened", func() bool {
		return app.searchPickOpen.Peek() && tt.HasText("选择书源:乙源")
	})
	click(t, tt, "选择书源:乙源")
	waitUntil(t, tt, 5*time.Second, "second picked source detail", func() bool {
		book := app.detailBook.Peek()
		return !app.searchPickOpen.Peek() && app.screen.Peek() == ScreenDetail && book != nil &&
			book.Origin == b.URL && strings.HasSuffix(book.URL, "/book/b")
	})
	waitUntil(t, tt, 5*time.Second, "second detail loaded", func() bool { return !app.detailBusy.Peek() })
	assertCleanTester(t, tt)
}

func TestSearchClearButtonShowsOnlyForQuery(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body></body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	_, _, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "clear.db"), redesignSearchSource(srv.URL, "a", "甲源"))

	click(t, tt, "底部:搜索")
	if tt.HasText("清空搜索词") {
		t.Fatal("clear button is visible for an empty query")
	}
	if err := tt.Focus("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tt.Type("待清空")
	waitUntil(t, tt, 2*time.Second, "clear button", func() bool {
		return tt.HasText("清空搜索词")
	})
	click(t, tt, "清空搜索词")
	waitUntil(t, tt, 2*time.Second, "query cleared", func() bool {
		return tt.HasText("输入书名或作者") && !tt.HasText("清空搜索词")
	})
	assertCleanTester(t, tt)
}

func TestSearchShowsSpinnerWhileWaitingForFirstResults(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div class="item"><a class="title" href="/book/a">等待之书</a><span class="author">同一作者</span><span class="latest">新章</span><span class="intro">简介</span></div></body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	app, _, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "loading.db"), redesignSearchSource(srv.URL, "a", "甲源"))
	click(t, tt, "底部:搜索")
	searchFor(t, tt, "等待")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("search request was never sent")
	}
	waitUntil(t, tt, 3*time.Second, "search loading state", func() bool {
		return app.searchBusy.Peek() && len(app.searchResults.Peek()) == 0 &&
			tt.HasText("正在搜索书源...") && tt.HasText("停止")
	})
	if _, ok := tt.Find("正在搜索书源"); !ok {
		t.Fatal("loading spinner is not rendered")
	}
	close(release)
	waitUntil(t, tt, 5*time.Second, "search finished", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("等待之书") && !tt.HasText("正在搜索书源...")
	})
	assertCleanTester(t, tt)
}

func TestSearchErrorDetailsDialogAndDismiss(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "offline", http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a := redesignSearchSource(srv.URL, "a", "甲源")
	b := redesignSearchSource(srv.URL, "b", "乙源")
	app, _, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "errors.db"), a, b)

	click(t, tt, "底部:搜索")
	searchFor(t, tt, "出错")
	waitUntil(t, tt, 5*time.Second, "error banner", func() bool {
		return !app.searchBusy.Peek() && len(app.searchErrors.Peek()) == 2 &&
			tt.HasText("提示：") && tt.HasText("查看全部错误")
	})
	click(t, tt, "查看全部错误")
	waitUntil(t, tt, 2*time.Second, "error details dialog", func() bool {
		return app.searchErrorsOpen.Peek() && tt.HasText("搜索错误") && tt.HasText("2 个书源加载失败") &&
			tt.HasText("[甲源]") && tt.HasText("[乙源]") && tt.HasText("500")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "error dialog closed", func() bool {
		return !app.searchErrorsOpen.Peek() && !tt.HasText("搜索错误")
	})
	click(t, tt, "关闭错误提示")
	waitUntil(t, tt, 2*time.Second, "error banner dismissed", func() bool {
		return app.searchErrDismiss.Peek() && !tt.HasText("查看全部错误") && !tt.HasText("提示：")
	})
	if len(app.searchErrors.Peek()) != 2 {
		t.Fatalf("dismissing the banner dropped the error list: %v", app.searchErrors.Peek())
	}

	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "error banner returns for a new search", func() bool {
		return !app.searchBusy.Peek() && !app.searchErrDismiss.Peek() && tt.HasText("查看全部错误")
	})
	assertCleanTester(t, tt)
}

func TestSearchHistoryDeleteAndClear(t *testing.T) {
	src := &model.BookSource{URL: "https://history.test/a", Name: "历史源", Type: model.SourceText, Enabled: true}
	app, db, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "history.db"), src)
	if err := db.AddKeyword("玄幻"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := db.AddKeyword("轻小说"); err != nil {
		t.Fatal(err)
	}
	app.reloadKeywords()
	click(t, tt, "底部:搜索")
	waitUntil(t, tt, 2*time.Second, "history chips", func() bool {
		return tt.HasText("最近搜索") && tt.HasText("玄幻") && tt.HasText("轻小说") && tt.HasText("清空历史")
	})

	click(t, tt, "删除搜索历史:玄幻")
	waitUntil(t, tt, 2*time.Second, "one keyword deleted", func() bool {
		return !tt.HasText("玄幻") && tt.HasText("轻小说")
	})
	kws, err := db.Keywords()
	if err != nil || len(kws) != 1 || kws[0] != "轻小说" {
		t.Fatalf("keywords after delete = %v, %v", kws, err)
	}

	click(t, tt, "清空历史")
	waitUntil(t, tt, 2*time.Second, "clear history dialog", func() bool {
		return app.searchClearOpen.Peek() && tt.HasText("清空搜索历史？") && tt.HasText("清空")
	})
	click(t, tt, "清空")
	waitUntil(t, tt, 2*time.Second, "history cleared", func() bool {
		return !app.searchClearOpen.Peek() && !tt.HasText("最近搜索") && !tt.HasText("轻小说")
	})
	kws, err = db.Keywords()
	if err != nil || len(kws) != 0 {
		t.Fatalf("keywords after clear = %v, %v", kws, err)
	}
	assertCleanTester(t, tt)
}

func TestExploreRedesignAccordionAndResultsLoading(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width float32
		wide  bool
	}{
		{name: "phone_360", width: 360, wide: false},
		{name: "wide_900", width: 900, wide: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releaseAll)

			mux := http.NewServeMux()
			exploreBookRoutes(t, mux)
			mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
				page := r.URL.Query().Get("page")
				if r.URL.Query().Get("kind") == "latest" && page == "1" {
					select {
					case started <- struct{}{}:
					default:
					}
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				if page == "1" {
					writeExploreBooks(w, "加载", "1", 1)
					return
				}
				writeExploreBooks(w, "加载", page, 0)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			src := exploreTestSource(srv.URL, "redesign", "折叠源", "测试")
			src.ExploreURL = `[{"title":"分类标题","url":null,"style":{"layout_flexBasisPercent":1}},` +
				`{"title":"窄格","url":"/list?src=redesign&kind=narrow&page={{page}}","style":{"layout_flexBasisPercent":0.2}},` +
				`{"title":"最新","url":"/list?src=redesign&kind=latest&page={{page}}","style":{"layout_flexBasisPercent":0.5}}]`
			app, _, tt := startExploreApp(t, src)
			tt.Resize(tc.width, 760)
			settle(tt)
			openExploreTab(t, tt, tc.wide)
			waitUntil(t, tt, 3*time.Second, "explore page", func() bool {
				return tt.HasText("发现源已收起:折叠源") && tt.HasText("刷新")
			})
			if _, ok := tt.Find("刷新"); !ok {
				t.Fatal("explore header refresh control is missing")
			}
			if tt.HasText("发现分类:最新") {
				t.Fatal("kind controls are shown before expanding the source")
			}
			if tt.HasText("点击查看发现分类") || tt.HasText("已展开") {
				t.Fatalf("old text hints are still shown: %q", tt.Texts())
			}

			click(t, tt, "发现书源:折叠源")
			waitUntil(t, tt, 5*time.Second, "accordion expanded", func() bool {
				return tt.HasText("发现源已展开:折叠源") && tt.HasText("发现分类:窄格") && tt.HasText("发现分类:最新")
			})
			narrow, ok := tt.Find("发现分类:窄格")
			if !ok || narrow.W <= 0 || narrow.H < 34 {
				t.Fatalf("narrow category button size = %+v, ok=%v; want height >= 34", narrow, ok)
			}
			if narrow.X < 0 || narrow.X+narrow.W > tc.width+0.5 {
				t.Fatalf("narrow category button %+v does not fit width %v", narrow, tc.width)
			}

			click(t, tt, "发现书源:折叠源")
			waitUntil(t, tt, 3*time.Second, "accordion collapsed", func() bool {
				return tt.HasText("发现源已收起:折叠源") && !tt.HasText("发现分类:最新")
			})
			if tt.HasText("发现源已展开:折叠源") {
				t.Fatal("expanded state label remained after collapsing")
			}

			click(t, tt, "发现书源:折叠源")
			waitUntil(t, tt, 5*time.Second, "accordion expanded again", func() bool {
				return tt.HasText("发现源已展开:折叠源") && tt.HasText("发现分类:最新")
			})
			click(t, tt, "发现分类:最新")
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("explore request was never sent")
			}
			waitUntil(t, tt, 3*time.Second, "explore initial loading", func() bool {
				return app.explore.results.open.Peek() && app.explore.results.loading.Peek() &&
					tt.HasText("正在加载发现书籍...") && !tt.HasText("继续下滑加载")
			})
			if _, ok := tt.Find("正在加载发现书籍"); !ok {
				t.Fatal("explore loading spinner is not rendered")
			}
			releaseAll()
			waitUntil(t, tt, 5*time.Second, "explore results loaded", func() bool {
				return !app.explore.results.loading.Peek() && tt.HasText("发现书籍:加载-1-0") &&
					tt.HasText("已加载 1 本 · 没有更多了")
			})
			if tt.HasText("正在加载发现书籍...") || tt.HasText("继续下滑加载") {
				t.Fatalf("stale loading status is still shown: %q", tt.Texts())
			}
			assertCleanTester(t, tt)
		})
	}
}
