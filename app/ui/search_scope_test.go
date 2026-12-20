package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
)

type scopeServer struct {
	srv   *httptest.Server
	mu    sync.Mutex
	hits  map[string]int
	books map[string]string
}

func newScopeServer(t *testing.T, books map[string]string) *scopeServer {
	t.Helper()
	x := &scopeServer{hits: map[string]int{}, books: books}
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("src")
		x.mu.Lock()
		x.hits[id]++
		x.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		book := x.books[id]
		if book == "" {
			fmt.Fprint(w, `<html><body></body></html>`)
			return
		}
		fmt.Fprintf(w, `<div class="item"><a href="/book/%s">%s</a><i>作者</i></div>`, id, book)
	})
	x.srv = httptest.NewServer(mux)
	t.Cleanup(x.srv.Close)
	return x
}

func (x *scopeServer) count(id string) int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.hits[id]
}

func scopeSource(base, id, name, group string) *model.BookSource {
	return &model.BookSource{
		URL:            base + "/" + id,
		Name:           name,
		Group:          group,
		Type:           model.SourceText,
		Enabled:        true,
		EnabledExplore: true,
		EnabledCookies: true,
		ExploreURL:     fmt.Sprintf(`[{"title":"最新","url":"/list?src=%s"}]`, id),
		SearchURL:      "/search?src=" + id + "&q={{key}}&page={{page}}",
		Search: &model.ListRule{
			BookList: "div.item",
			Name:     "a@text",
			Author:   "i@text",
			BookURL:  "a@href",
		},
	}
}

func startScopeAppAt(t *testing.T, dbPath string, sources ...*model.BookSource) (*App, *store.Store, *myui.Tester) {
	t.Helper()
	app, db := newTestApp(t, dbPath, nil)
	if err := db.SaveSources(sources...); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	return app, db, tt
}

func searchFor(t *testing.T, tt *myui.Tester, query string) {
	t.Helper()
	if err := tt.Focus("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tt.Key(myui.Ctrl, myui.KeyA)
	tt.Key(0, myui.KeyBackspace)
	if query != "" {
		tt.Type(query)
	}
	click(t, tt, "搜索")
}

func TestSearchScopeDialogMultiGroupPersistsAndResets(t *testing.T) {
	srv := newScopeServer(t, map[string]string{"a": "甲书", "b": "乙书", "c": "丙书"})
	a := scopeSource(srv.srv.URL, "a", "甲源", "玄幻")
	b := scopeSource(srv.srv.URL, "b", "乙源", "轻小说")
	c := scopeSource(srv.srv.URL, "c", "丙源", "都市")
	dbPath := filepath.Join(t.TempDir(), "scope.db")
	app, db, tt := startScopeAppAt(t, dbPath, a, b, c)

	click(t, tt, "底部:搜索")
	waitUntil(t, tt, 2*time.Second, "all scope bar", func() bool { return tt.HasText("范围：全部书源") })

	// The scope dialog must also fit a 360 px phone window.
	tt.Resize(360, 760)
	settle(tt)
	click(t, tt, "选择搜索范围")
	waitUntil(t, tt, 2*time.Second, "scope dialog", func() bool {
		return tt.HasText("按分组（多选）") && tt.HasText("按书源（单选）") &&
			tt.HasText("玄幻") && tt.HasText("轻小说") && tt.HasText("都市") && tt.HasText("全部书源")
	})
	click(t, tt, "玄幻")
	click(t, tt, "轻小说")
	settle(tt)
	if !tt.Checked("玄幻") || !tt.Checked("轻小说") || tt.Checked("都市") {
		t.Fatalf("group checkboxes did not follow clicks: %q", tt.Texts())
	}
	click(t, tt, "确定")
	waitUntil(t, tt, 2*time.Second, "group scope applied", func() bool {
		return tt.HasText("范围：分组（玄幻、轻小说）") && !tt.HasText("按分组（多选）")
	})
	if raw, _, _ := db.Setting(model.SearchScopeSetting); raw != "玄幻,轻小说" {
		t.Fatalf("saved searchScope = %q", raw)
	}

	searchFor(t, tt, "寻书")
	waitUntil(t, tt, 5*time.Second, "scoped results", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("甲书") && tt.HasText("乙书")
	})
	if srv.count("a") == 0 || srv.count("b") == 0 || srv.count("c") != 0 {
		t.Fatalf("group search hits: a=%d b=%d c=%d", srv.count("a"), srv.count("b"), srv.count("c"))
	}
	if tt.HasText("丙书") {
		t.Fatal("a source outside the selected groups returned a result")
	}

	// A fresh app instance loads the saved scope from SQLite on startup.
	app2 := New(Config{Store: db, Engine: source.New(db)})
	if got := model.ParseSearchScope(app2.searchScope.Peek()); string(got) != "玄幻,轻小说" {
		t.Fatalf("reloaded scope = %q", got)
	}
	tt2 := myui.NewTester(app2.View, 420, 760)
	t.Cleanup(tt2.Close)
	click(t, tt2, "底部:搜索")
	waitUntil(t, tt2, 2*time.Second, "reloaded scope bar", func() bool {
		return tt2.HasText("范围：分组（玄幻、轻小说）")
	})

	// The dialog's 全部书源 button clears the scope and re-runs the search.
	click(t, tt, "选择搜索范围")
	waitUntil(t, tt, 2*time.Second, "scope dialog reopened", func() bool { return tt.HasText("全部书源") })
	click(t, tt, "全部书源")
	waitUntil(t, tt, 5*time.Second, "all sources after reset", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("范围：全部书源") &&
			tt.HasText("甲书") && tt.HasText("乙书") && tt.HasText("丙书")
	})
	if raw, _, _ := db.Setting(model.SearchScopeSetting); raw != "" {
		t.Fatalf("reset searchScope = %q, want empty", raw)
	}
	if srv.count("c") == 0 {
		t.Fatal("reset to all did not query the other source")
	}
	assertCleanTester(t, tt)
}

func TestSearchScopeDialogSingleSourceFilterAndQuickReset(t *testing.T) {
	srv := newScopeServer(t, map[string]string{"a": "甲书", "b": "乙书"})
	a := scopeSource(srv.srv.URL, "a", "甲源", "玄幻")
	b := scopeSource(srv.srv.URL, "b", "乙源", "轻小说")
	app, db, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "scope.db"), a, b)

	click(t, tt, "底部:搜索")
	click(t, tt, "选择搜索范围")
	waitUntil(t, tt, 2*time.Second, "scope dialog", func() bool { return tt.HasText("按书源（单选）") })
	click(t, tt, "按书源（单选）")
	waitUntil(t, tt, 2*time.Second, "source mode", func() bool {
		return tt.HasText("筛选书源") && tt.HasText("甲源") && tt.HasText("乙源")
	})
	fill(t, tt, "筛选书源", "乙")
	waitUntil(t, tt, 2*time.Second, "filtered sources", func() bool {
		return tt.HasText("乙源") && !tt.HasText("甲源")
	})
	click(t, tt, "乙源")
	settle(tt)
	if !tt.Checked("乙源") {
		t.Fatal("the chosen source radio is not checked")
	}
	click(t, tt, "确定")
	waitUntil(t, tt, 2*time.Second, "single source applied", func() bool {
		return tt.HasText("范围：仅搜索 乙源")
	})
	wantScope := string(model.SourceSearchScope(b))
	if raw, _, _ := db.Setting(model.SearchScopeSetting); raw != wantScope {
		t.Fatalf("saved searchScope = %q, want %q", raw, wantScope)
	}

	searchFor(t, tt, "寻书")
	waitUntil(t, tt, 5*time.Second, "single source result", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("乙书")
	})
	if srv.count("a") != 0 || srv.count("b") == 0 {
		t.Fatalf("single source hits: a=%d b=%d", srv.count("a"), srv.count("b"))
	}

	// The quick 全部 button beside the scope bar resets and re-searches.
	click(t, tt, "搜索全部书源")
	waitUntil(t, tt, 5*time.Second, "quick reset re-search", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("范围：全部书源") &&
			tt.HasText("甲书") && tt.HasText("乙书")
	})
	if raw, _, _ := db.Setting(model.SearchScopeSetting); raw != "" {
		t.Fatalf("quick reset searchScope = %q", raw)
	}
	assertCleanTester(t, tt)
}

func TestExploreScopedSearchUsesMainScope(t *testing.T) {
	srv := newScopeServer(t, map[string]string{"a": "甲书", "b": "乙书"})
	a := scopeSource(srv.srv.URL, "a", "甲源", "玄幻")
	b := scopeSource(srv.srv.URL, "b", "乙源", "轻小说")
	app, db, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "scope.db"), a, b)

	click(t, tt, "底部:发现")
	waitUntil(t, tt, 2*time.Second, "explore sources", func() bool { return tt.HasText("发现书源:甲源") })
	click(t, tt, "书源菜单:甲源")
	waitUntil(t, tt, 2*time.Second, "explore search item", func() bool { return tt.HasText("仅搜此书源") })
	click(t, tt, "仅搜此书源")
	waitUntil(t, tt, 2*time.Second, "explore sets scope", func() bool {
		return tt.HasText("范围：仅搜索 甲源")
	})
	wantScope := string(model.SourceSearchScope(a))
	if raw, _, _ := db.Setting(model.SearchScopeSetting); raw != wantScope {
		t.Fatalf("explore saved searchScope = %q, want %q", raw, wantScope)
	}

	searchFor(t, tt, "寻书")
	waitUntil(t, tt, 5*time.Second, "explore scoped result", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("甲书")
	})
	if srv.count("a") == 0 || srv.count("b") != 0 {
		t.Fatalf("explore scoped hits: a=%d b=%d", srv.count("a"), srv.count("b"))
	}
	if tt.HasText("乙书") {
		t.Fatal("explore-scoped search used another source")
	}
	assertCleanTester(t, tt)
}

func TestScopedEmptySearchOffersAllSources(t *testing.T) {
	srv := newScopeServer(t, map[string]string{"a": "", "b": "乙书"})
	a := scopeSource(srv.srv.URL, "a", "甲源", "玄幻")
	b := scopeSource(srv.srv.URL, "b", "乙源", "都市")
	app, db, tt := startScopeAppAt(t, filepath.Join(t.TempDir(), "scope.db"), a, b)

	click(t, tt, "底部:搜索")
	click(t, tt, "选择搜索范围")
	waitUntil(t, tt, 2*time.Second, "scope dialog", func() bool { return tt.HasText("玄幻") })
	click(t, tt, "玄幻")
	click(t, tt, "确定")
	waitUntil(t, tt, 2*time.Second, "group scope applied", func() bool {
		return tt.HasText("范围：分组（玄幻）")
	})

	searchFor(t, tt, "找不到")
	waitUntil(t, tt, 5*time.Second, "scoped empty state", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("当前搜索范围内没有找到书籍") &&
			tt.HasText("在全部书源中搜索")
	})
	if srv.count("a") == 0 || srv.count("b") != 0 {
		t.Fatalf("empty scoped hits: a=%d b=%d", srv.count("a"), srv.count("b"))
	}

	click(t, tt, "在全部书源中搜索")
	waitUntil(t, tt, 5*time.Second, "broadened result", func() bool {
		return !app.searchBusy.Peek() && tt.HasText("范围：全部书源") && tt.HasText("乙书")
	})
	if raw, _, _ := db.Setting(model.SearchScopeSetting); raw != "" {
		t.Fatalf("broadened searchScope = %q, want empty", raw)
	}
	if srv.count("b") == 0 {
		t.Fatal("broadening to all sources did not query the second source")
	}
	assertCleanTester(t, tt)
}
