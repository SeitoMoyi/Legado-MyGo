package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	coresource "legado-mygo/core/source"
)

func manageSource(url, name, group string, order int) *model.BookSource {
	return &model.BookSource{
		URL:            url,
		Name:           name,
		Group:          group,
		Enabled:        true,
		EnabledExplore: false,
		EnabledCookies: true,
		CustomOrder:    order,
		SearchURL:      "/s?q={{key}}",
	}
}

func sourceOrder(t *testing.T, app *App) []string {
	t.Helper()
	list, err := app.cfg.Store.Sources()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(list))
	for i, src := range list {
		out[i] = src.Name
	}
	return out
}

func mustSource(t *testing.T, app *App, url string) *model.BookSource {
	t.Helper()
	src, err := app.cfg.Store.Source(url)
	if err != nil || src == nil {
		t.Fatalf("Source(%q) = %+v, %v", url, src, err)
	}
	return src
}

func chooseOption(t *testing.T, tt *myui.Tester, selectLabel, option string) {
	t.Helper()
	click(t, tt, selectLabel)
	click(t, tt, option)
	tt.Frame()
}

func sourceMore(t *testing.T, tt *myui.Tester, name, action string) {
	t.Helper()
	click(t, tt, "书源操作:"+name)
	click(t, tt, action)
	tt.Frame()
}

func sourceOverflow(t *testing.T, tt *myui.Tester, action string) {
	t.Helper()
	click(t, tt, "书源更多选项")
	click(t, tt, action)
	tt.Frame()
}

func openSourceSortFilter(t *testing.T, tt *myui.Tester) {
	t.Helper()
	sourceOverflow(t, tt, "排序与筛选")
	waitUntil(t, tt, 3*time.Second, "sort and filter dialog", func() bool { return tt.HasText("排序方向") })
}

func sourceBatch(t *testing.T, tt *myui.Tester, action string) {
	t.Helper()
	click(t, tt, "批量操作")
	click(t, tt, action)
	tt.Frame()
}

func replaceText(t *testing.T, tt *myui.Tester, label, text string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Key(0, myui.KeyBackspace)
	tt.Type(text)
}

func TestSourceSortModesAndDirections(t *testing.T) {
	mk := func(name, url string, weight int, update, respond int64, enabled bool) *model.BookSource {
		return &model.BookSource{Name: name, URL: url, Weight: weight, LastUpdateTime: update, RespondTime: respond, Enabled: enabled}
	}
	base := []*model.BookSource{
		mk("Alpha", "https://z.test", 2, 100, 300, true),
		mk("Bravo", "https://a.test", 1, 300, 100, false),
		mk("Charlie", "https://m.test", 3, 200, 200, true),
	}
	names := func(list []*model.BookSource) string {
		out := make([]string, len(list))
		for i, src := range list {
			out[i] = src.Name
		}
		return strings.Join(out, ",")
	}
	tests := []struct {
		by   string
		asc  bool
		want string
	}{
		{"manual", true, "Alpha,Bravo,Charlie"},
		{"manual", false, "Charlie,Bravo,Alpha"},
		{"weight", true, "Bravo,Alpha,Charlie"},
		{"weight", false, "Charlie,Alpha,Bravo"},
		{"name", true, "Alpha,Bravo,Charlie"},
		{"name", false, "Charlie,Bravo,Alpha"},
		{"url", true, "Bravo,Charlie,Alpha"},
		{"url", false, "Alpha,Charlie,Bravo"},
		{"update", true, "Bravo,Charlie,Alpha"},
		{"update", false, "Alpha,Charlie,Bravo"},
		{"respond", true, "Bravo,Charlie,Alpha"},
		{"respond", false, "Alpha,Charlie,Bravo"},
		{"enabled", true, "Alpha,Charlie,Bravo"},
		{"enabled", false, "Bravo,Alpha,Charlie"},
	}
	for _, tc := range tests {
		got := append([]*model.BookSource(nil), base...)
		sortSources(got, tc.by, tc.asc)
		if names(got) != tc.want {
			t.Errorf("%s ascending=%v = %s, want %s", tc.by, tc.asc, names(got), tc.want)
		}
	}
}

func TestDebugCollectorBatchesRapidLogs(t *testing.T) {
	app := &App{}
	c := &debugCollector{app: app, run: 1, source: "https://source.test", start: time.Now()}
	for i := range 2000 {
		c.add(coresource.Message{Source: "https://source.test", Text: fmt.Sprintf("line %d", i), State: coresource.StateInfo})
	}
	if len(app.pendingPosts) != 1 {
		t.Fatalf("scheduled %d UI deliveries for 2000 lines, want 1", len(app.pendingPosts))
	}
	if batch := c.take(); len(batch) != 2000 {
		t.Fatalf("batch has %d lines, want 2000", len(batch))
	}
}

func TestSourceSortPersistsAfterRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sort.db")
	app, db := newTestApp(t, dbPath, nil)
	for i, name := range []string{"Delta", "Bravo", "Charlie", "Alpha"} {
		if err := db.SaveSources(manageSource(fmt.Sprintf("https://%d.test", i), name, "", i)); err != nil {
			t.Fatal(err)
		}
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	click(t, tt, "导航:书源")
	openSourceSortFilter(t, tt)
	chooseOption(t, tt, "排序字段", "名称")
	click(t, tt, "关闭")
	waitUntil(t, tt, 3*time.Second, "name sort", func() bool {
		a, _ := tt.Find("Alpha")
		b, _ := tt.Find("Bravo")
		return a.Y < b.Y
	})
	openSourceSortFilter(t, tt)
	click(t, tt, "降序")
	click(t, tt, "关闭")
	waitUntil(t, tt, 3*time.Second, "descending sort", func() bool {
		d, _ := tt.Find("Delta")
		a, _ := tt.Find("Alpha")
		return d.Y < a.Y
	})
	tt.Close()

	app2 := New(Config{Store: db, Engine: app.cfg.Engine, DBPath: dbPath})
	tt2 := myui.NewTester(app2.View, 1000, 700)
	t.Cleanup(tt2.Close)
	click(t, tt2, "导航:书源")
	if !tt2.HasText("降序") || !tt2.HasText("名称") {
		t.Fatalf("sort controls not restored: %q", tt2.Texts())
	}
	d, _ := tt2.Find("Delta")
	a, _ := tt2.Find("Alpha")
	if d.Y >= a.Y {
		t.Fatalf("descending name order was not restored: Delta.y=%v Alpha.y=%v", d.Y, a.Y)
	}
	assertCleanTester(t, tt2)
}

func TestSourceManualMovePersistsAfterRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "manual.db")
	app, db := newTestApp(t, dbPath, nil)
	a := manageSource("https://a.test", "A", "", 0)
	b := manageSource("https://b.test", "B", "", 1)
	c := manageSource("https://c.test", "C", "", 2)
	if err := db.SaveSources(a, b, c); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	click(t, tt, "导航:书源")
	sourceMore(t, tt, "B", "上移")
	waitUntil(t, tt, 3*time.Second, "move up", func() bool {
		return !app.sourceManage.busy.Peek() && slices.Equal(sourceOrder(t, app), []string{"B", "A", "C"})
	})
	rb, _ := tt.Find("B")
	ra, _ := tt.Find("A")
	if rb.Y >= ra.Y {
		t.Fatalf("B did not move above A: B=%v A=%v", rb, ra)
	}
	tt.Close()

	app2 := New(Config{Store: db, Engine: app.cfg.Engine, DBPath: dbPath})
	tt2 := myui.NewTester(app2.View, 1000, 700)
	t.Cleanup(tt2.Close)
	click(t, tt2, "导航:书源")
	rb, _ = tt2.Find("B")
	ra, _ = tt2.Find("A")
	if rb.Y >= ra.Y || !slices.Equal(sourceOrder(t, app2), []string{"B", "A", "C"}) {
		t.Fatalf("manual order was not restored: B=%v A=%v sources=%v", rb, ra, sourceOrder(t, app2))
	}
	assertCleanTester(t, tt2)
}

func TestSourceFiltersGroupsAndExploreSwitch(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "filters.db"), nil)
	a := manageSource("https://a.test", "Alpha", "武侠,免费", 0)
	a.Comment = "备注甲"
	b := manageSource("https://b.test", "Bravo", "免费", 1)
	b.Enabled = false
	b.EnabledExplore = true
	b.LoginURL = "/login"
	b.Comment = "另一条备注"
	c := manageSource("https://c.test", "Charlie", "", 2)
	c.EnabledExplore = true
	d := manageSource("https://d.test", "Delta", "未分组", 3)
	d.EnabledExplore = true
	e := manageSource("https://e.test", "Echo", "", 4)
	e.EnabledExplore = true
	if err := db.SaveSources(a, b, c, d, e); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")

	checks := []struct {
		option string
		want   []string
		hide   []string
	}{
		{"已启用", []string{"Alpha", "Charlie", "Delta", "Echo"}, []string{"Bravo"}},
		{"已停用", []string{"Bravo"}, []string{"Alpha", "Charlie"}},
		{"需登录", []string{"Bravo"}, []string{"Alpha", "Charlie"}},
		{"未分组", []string{"Charlie", "Delta", "Echo"}, []string{"Alpha", "Bravo"}},
		{"已启用发现", []string{"Bravo", "Charlie", "Delta", "Echo"}, []string{"Alpha"}},
		{"已停用发现", []string{"Alpha"}, []string{"Bravo", "Charlie"}},
		{"分组：免费", []string{"Alpha", "Bravo"}, []string{"Charlie", "Delta"}},
		{"全部", []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo"}, nil},
	}
	for _, tc := range checks {
		openSourceSortFilter(t, tt)
		chooseOption(t, tt, "筛选条件", tc.option)
		click(t, tt, "关闭")
		tt.Frame()
		for _, name := range tc.want {
			if !tt.HasText(name) {
				t.Fatalf("%s: missing %s: %q", tc.option, name, tt.Texts())
			}
		}
		for _, name := range tc.hide {
			if tt.HasText(name) {
				t.Fatalf("%s: unexpectedly shows %s: %q", tc.option, name, tt.Texts())
			}
		}
	}

	fill(t, tt, "筛选书源", "备注甲")
	tt.Frame()
	if !tt.HasText("Alpha") || tt.HasText("Bravo") {
		t.Fatalf("comment filter failed: %q", tt.Texts())
	}
	click(t, tt, "清除搜索")
	tt.Frame()
	if !tt.HasText("Alpha") || !tt.HasText("Bravo") {
		t.Fatalf("clearing search did not restore rows: %q", tt.Texts())
	}

	sourceMore(t, tt, "Charlie", "停用发现") // currently on
	waitUntil(t, tt, 3*time.Second, "disable explore", func() bool {
		return !app.sourceManage.busy.Peek() && !mustSource(t, app, c.URL).EnabledExplore && tt.HasText("已停用发现：Charlie")
	})
	sourceMore(t, tt, "Charlie", "启用发现") // switch back on
	waitUntil(t, tt, 3*time.Second, "enable explore", func() bool {
		return !app.sourceManage.busy.Peek() && mustSource(t, app, c.URL).EnabledExplore && tt.HasText("已启用发现：Charlie")
	})

	sourceOverflow(t, tt, "分组管理")
	waitUntil(t, tt, 3*time.Second, "group dialog", func() bool { return tt.HasText("重命名分组:武侠") })
	click(t, tt, "重命名分组:武侠")
	replaceText(t, tt, "新分组名称", "仙侠")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "rename group", func() bool {
		src := mustSource(t, app, a.URL)
		return !app.sourceManage.busy.Peek() && src.HasSourceGroup("仙侠") && !src.HasSourceGroup("武侠")
	})
	click(t, tt, "删除分组:免费")
	click(t, tt, "确认删除")
	waitUntil(t, tt, 3*time.Second, "delete group", func() bool {
		return !app.sourceManage.busy.Peek() && !mustSource(t, app, a.URL).HasSourceGroup("免费") && !mustSource(t, app, b.URL).HasSourceGroup("免费")
	})
	if list, _ := db.Sources(); len(list) != 5 {
		t.Fatalf("deleting groups deleted sources: %d", len(list))
	}
	click(t, tt, "关闭")
	assertCleanTester(t, tt)
}

func TestSourceBatchSelectionHonorsFilterAndExport(t *testing.T) {
	dir := t.TempDir()
	app, db := newTestApp(t, filepath.Join(dir, "batch.db"), nil)
	g := manageSource("https://gamma.test", "Gamma", "别组", 0)
	d := manageSource("https://delta.test", "Delta", "别组", 1)
	e := manageSource("https://echo.test", "Echo", "别组", 2)
	a := manageSource("https://alpha.test", "Alpha", "原组", 3)
	a.Comment = "批次筛选"
	a.Extra = jre.NewObject()
	a.Extra.Set("customUnknownField", "preserve-me")
	b := manageSource("https://beta.test", "Beta", "原组", 4)
	b.Comment = "批次筛选"
	if err := db.SaveSources(g, d, e, a, b); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	fill(t, tt, "筛选书源", "批次筛选")
	tt.Frame()
	if tt.HasText("Gamma") || !tt.HasText("Alpha") || !tt.HasText("Beta") {
		t.Fatalf("partial filter did not hide unselected sources: %q", tt.Texts())
	}
	sourceOverflow(t, tt, "多选管理")
	click(t, tt, "全选")
	waitUntil(t, tt, 3*time.Second, "select all", func() bool { return tt.HasText("已选 2 项") })
	if !tt.Checked("选择书源:Alpha") || !tt.Checked("选择书源:Beta") {
		t.Fatal("select all did not check the visible rows")
	}
	click(t, tt, "反选")
	waitUntil(t, tt, 3*time.Second, "invert to empty", func() bool { return tt.HasText("已选 0 项") })
	if tt.Checked("选择书源:Alpha") || tt.Checked("选择书源:Beta") {
		t.Fatal("invert left visible rows checked")
	}
	click(t, tt, "反选")
	waitUntil(t, tt, 3*time.Second, "invert back", func() bool { return tt.HasText("已选 2 项") })

	sourceBatch(t, tt, "停用所选")
	waitUntil(t, tt, 3*time.Second, "batch disable", func() bool {
		return !app.sourceManage.busy.Peek() && !mustSource(t, app, a.URL).Enabled && !mustSource(t, app, b.URL).Enabled
	})
	for _, url := range []string{g.URL, d.URL, e.URL} {
		if !mustSource(t, app, url).Enabled {
			t.Fatalf("hidden source %s was affected", url)
		}
	}
	sourceBatch(t, tt, "启用所选")
	waitUntil(t, tt, 3*time.Second, "batch enable", func() bool {
		return !app.sourceManage.busy.Peek() && mustSource(t, app, a.URL).Enabled && mustSource(t, app, b.URL).Enabled
	})

	sourceBatch(t, tt, "启用所选发现")
	waitUntil(t, tt, 3*time.Second, "batch explore", func() bool {
		return !app.sourceManage.busy.Peek() && mustSource(t, app, a.URL).EnabledExplore && mustSource(t, app, b.URL).EnabledExplore
	})
	for _, url := range []string{g.URL, d.URL, e.URL} {
		if mustSource(t, app, url).EnabledExplore {
			t.Fatalf("hidden source %s explore was affected", url)
		}
	}
	sourceBatch(t, tt, "停用所选发现")
	waitUntil(t, tt, 3*time.Second, "batch explore off", func() bool {
		return !app.sourceManage.busy.Peek() && !mustSource(t, app, a.URL).EnabledExplore && !mustSource(t, app, b.URL).EnabledExplore
	})

	sourceBatch(t, tt, "加入分组…")
	fill(t, tt, "分组名称", "新组")
	click(t, tt, "确认加入")
	waitUntil(t, tt, 3*time.Second, "batch add group", func() bool {
		return !app.sourceManage.busy.Peek() && mustSource(t, app, a.URL).HasSourceGroup("新组") && mustSource(t, app, b.URL).HasSourceGroup("新组")
	})
	sourceBatch(t, tt, "移出分组…")
	click(t, tt, "移出分组:原组")
	waitUntil(t, tt, 3*time.Second, "batch remove group", func() bool {
		return !app.sourceManage.busy.Peek() && !mustSource(t, app, a.URL).HasSourceGroup("原组") && !mustSource(t, app, b.URL).HasSourceGroup("原组")
	})

	sourceBatch(t, tt, "移到顶部")
	waitUntil(t, tt, 3*time.Second, "move top", func() bool {
		return !app.sourceManage.busy.Peek() && slices.Equal(sourceOrder(t, app), []string{"Alpha", "Beta", "Gamma", "Delta", "Echo"})
	})
	sourceBatch(t, tt, "移到底部")
	waitUntil(t, tt, 3*time.Second, "move bottom", func() bool {
		return !app.sourceManage.busy.Peek() && slices.Equal(sourceOrder(t, app), []string{"Gamma", "Delta", "Echo", "Alpha", "Beta"})
	})

	var copied string
	app.cfg.Clipboard = func(text string) { copied = text }
	sourceBatch(t, tt, "导出到剪贴板")
	if !strings.Contains(copied, `"bookSourceName":"Alpha"`) || !strings.Contains(copied, `"customUnknownField":"preserve-me"`) || strings.Contains(copied, `"Gamma"`) {
		t.Fatalf("clipboard export = %q", copied)
	}
	parsed, err := model.ParseSources(copied)
	if err != nil || len(parsed) != 2 {
		t.Fatalf("exported JSON invalid: %d sources, %v", len(parsed), err)
	}

	outPath := filepath.Join(dir, "selected.json")
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		if name != "bookSource.json" {
			return "", fmt.Errorf("file name = %q", name)
		}
		return outPath, os.WriteFile(outPath, data, 0o600)
	}
	sourceBatch(t, tt, "导出到文件")
	waitUntil(t, tt, 3*time.Second, "file export", func() bool {
		raw, err := os.ReadFile(outPath)
		return err == nil && strings.Contains(string(raw), `"bookSourceName":"Beta"`)
	})
	raw, _ := os.ReadFile(outPath)
	var objects []map[string]any
	if err := json.Unmarshal(raw, &objects); err != nil || len(objects) != 2 {
		t.Fatalf("exported file = %q, %v", raw, err)
	}

	sourceBatch(t, tt, "删除所选…")
	click(t, tt, "确认删除")
	waitUntil(t, tt, 3*time.Second, "batch delete", func() bool {
		list, err := db.Sources()
		return !app.sourceManage.busy.Peek() && err == nil && len(list) == 3
	})
	for _, url := range []string{a.URL, b.URL} {
		if src, _ := db.Source(url); src != nil {
			t.Fatalf("selected source %s survived", url)
		}
	}
	for _, url := range []string{g.URL, d.URL, e.URL} {
		if src, _ := db.Source(url); src == nil {
			t.Fatalf("hidden source %s was deleted", url)
		}
	}
	assertCleanTester(t, tt)
}

func TestSourceDebugRunStopAndError(t *testing.T) {
	t.Run("run and page source", func(t *testing.T) {
		srv := newLocalNovelServer(t, false)
		all, err := model.ParseSources(makeTestSourceJSON(srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		src := all[0]
		src.Search.CheckKeyword = "江南"
		src.ExploreURL = "发现::/explore"
		app, db := newTestApp(t, filepath.Join(t.TempDir(), "debug.db"), nil)
		if err := db.SaveSources(src); err != nil {
			t.Fatal(err)
		}
		app.reloadSources()
		tt := myui.NewTester(app.View, 420, 800)
		t.Cleanup(tt.Close)
		click(t, tt, "底部:书源")
		sourceMore(t, tt, "本地测试书源", "调试")
		waitUntil(t, tt, 3*time.Second, "debug screen", func() bool { return tt.HasText("书源调试 · 本地测试书源") })
		waitUntil(t, tt, 3*time.Second, "explore preset", func() bool {
			return slices.Contains(app.sourceDebug.exploreOption.Peek(), "发现::/explore")
		})
		if !tt.HasText("使用我的搜索词") || !tt.HasText("系统") || !tt.HasText("详情页") || !tt.HasText("++ 目录页") || !tt.HasText("-- 正文页") {
			t.Fatalf("missing presets: %q", tt.Texts())
		}
		for _, width := range []float32{360, 1000, 420} {
			tt.Resize(width, 800)
			settle(tt)
			for _, label := range []string{"返回书源管理", "查看网页源码", "运行", "停止", "使用我的搜索词"} {
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.X+r.W > width+0.5 {
					t.Fatalf("debug width %v: %s at %v", width, label, r)
				}
			}
		}
		click(t, tt, "使用我的搜索词")
		waitUntil(t, tt, 5*time.Second, "debug complete", func() bool {
			return !app.sourceDebug.busy.Peek() && app.sourceDebug.status.Peek() == "调试完成"
		})
		if !tt.HasText("≡调试完成") {
			t.Fatalf("completion log missing: %q", tt.Texts())
		}
		var copied string
		app.cfg.Clipboard = func(text string) { copied = text }
		click(t, tt, "复制全部日志")
		if !strings.Contains(copied, "≡调试完成") {
			t.Fatalf("copied logs = %q", copied)
		}
		click(t, tt, "查看网页源码")
		click(t, tt, "正文页源码")
		waitUntil(t, tt, 3*time.Second, "page dialog", func() bool { return tt.HasText("网页源码 · 正文页源码") })
		click(t, tt, "复制源码")
		if !strings.Contains(copied, `<div id="content">`) {
			t.Fatalf("copied page source = %q", copied)
		}
		click(t, tt, "关闭")
		click(t, tt, "返回书源管理")
		waitUntil(t, tt, 3*time.Second, "back to sources", func() bool {
			return tt.HasText("书源更多选项") && tt.HasText("本地测试书源")
		})
		assertCleanTester(t, tt)
	})

	t.Run("stop", func(t *testing.T) {
		started := make(chan struct{}, 1)
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-unblock:
			}
		}))
		t.Cleanup(func() { close(unblock); srv.Close() })
		app, db := newTestApp(t, filepath.Join(t.TempDir(), "stop.db"), nil)
		src := &model.BookSource{URL: srv.URL, Name: "慢速源", Enabled: true, EnabledExplore: true,
			SearchURL: "/slow?q={{key}}", Search: &model.ListRule{BookList: ".item", Name: "a@text", BookURL: "a@href"}}
		if err := db.SaveSources(src); err != nil {
			t.Fatal(err)
		}
		app.reloadSources()
		tt := myui.NewTester(app.View, 420, 800)
		t.Cleanup(tt.Close)
		click(t, tt, "底部:书源")
		sourceMore(t, tt, "慢速源", "调试")
		fill(t, tt, "调试输入", "慢")
		click(t, tt, "运行")
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("debug request did not start")
		}
		click(t, tt, "停止")
		waitUntil(t, tt, 5*time.Second, "stopped", func() bool {
			return !app.sourceDebug.busy.Peek() && app.sourceDebug.status.Peek() == "已停止"
		})
		assertCleanTester(t, tt)
	})

	t.Run("error source", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "broken", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		app, db := newTestApp(t, filepath.Join(t.TempDir(), "error.db"), nil)
		src := &model.BookSource{URL: srv.URL, Name: "出错源", Enabled: true, EnabledExplore: true,
			SearchURL: "/fail?q={{key}}", Search: &model.ListRule{BookList: ".item", Name: "a@text", BookURL: "a@href"}}
		if err := db.SaveSources(src); err != nil {
			t.Fatal(err)
		}
		app.reloadSources()
		tt := myui.NewTester(app.View, 420, 800)
		t.Cleanup(tt.Close)
		click(t, tt, "底部:书源")
		sourceMore(t, tt, "出错源", "调试")
		fill(t, tt, "调试输入", "失败")
		click(t, tt, "运行")
		waitUntil(t, tt, 5*time.Second, "debug error", func() bool {
			return !app.sourceDebug.busy.Peek() && strings.HasPrefix(app.sourceDebug.status.Peek(), "调试失败")
		})
		if !tt.HasText("调试失败") || !tt.HasText("网站返回错误 500") {
			t.Fatalf("error not shown: %q", tt.Texts())
		}
		tt.Key(0, myui.KeyBack)
		settle(tt)
		if app.screen.Peek() != ScreenMain {
			t.Fatal("Back did not leave the debug screen")
		}
		assertCleanTester(t, tt)
	})
}

func TestSourcesLargeListIsVirtual(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "large.db"), nil)
	list := make([]*model.BookSource, 2000)
	for i := range list {
		list[i] = manageSource(fmt.Sprintf("https://source-%04d.test", i), fmt.Sprintf("书源%04d", i), "", i)
	}
	if err := db.SaveSources(list...); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 420, 800)
	t.Cleanup(tt.Close)
	click(t, tt, "底部:书源")
	tt.Frame()
	rendered := 0
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "书源") && len([]rune(text)) == 6 {
			rendered++
		}
	}
	if rendered == 0 || rendered >= 200 {
		t.Fatalf("virtual list rendered %d source rows", rendered)
	}
	for range 5 {
		tt.SendScroll(myui.Point{X: 210, Y: 400}, myui.ScrollEvent{DY: 100000, Precise: true})
		settle(tt)
	}
	if !tt.HasText("书源1999") {
		t.Fatalf("could not scroll to last source: %q", tt.Texts())
	}
	fill(t, tt, "筛选书源", "书源1999")
	waitUntil(t, tt, 3*time.Second, "filter large list", func() bool {
		return tt.HasText("书源1999") && !tt.HasText("书源0000")
	})
	assertCleanTester(t, tt)
}

func TestSourceDeleteRequiresConfirmation(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "delete.db"), nil)
	src := manageSource("https://delete.test", "待删书源", "武侠", 0)
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")

	sourceMore(t, tt, "待删书源", "删除书源")
	waitUntil(t, tt, 3*time.Second, "delete confirmation", func() bool {
		return tt.HasText("确定删除书源“待删书源”")
	})
	if got, _ := db.Source(src.URL); got == nil {
		t.Fatal("source was deleted before the confirmation")
	}
	click(t, tt, "取消")
	waitUntil(t, tt, 3*time.Second, "delete cancelled", func() bool {
		return !tt.HasText("确定删除书源“待删书源”") && tt.HasText("书源操作:待删书源")
	})
	if got, _ := db.Source(src.URL); got == nil {
		t.Fatal("cancel deleted the source")
	}

	sourceMore(t, tt, "待删书源", "删除书源")
	waitUntil(t, tt, 3*time.Second, "delete confirmation again", func() bool {
		return tt.HasText("确定删除书源“待删书源”")
	})
	click(t, tt, "确认删除")
	waitUntil(t, tt, 3*time.Second, "source deleted", func() bool {
		got, _ := db.Source(src.URL)
		return !app.sourceManage.busy.Peek() && got == nil && !tt.HasText("书源操作:待删书源")
	})
	if !tt.HasText("已删除书源：待删书源") {
		t.Fatalf("missing delete status: %q", tt.Texts())
	}
	click(t, tt, "关闭提示")
	waitUntil(t, tt, 3*time.Second, "status dismissed", func() bool {
		return !tt.HasText("已删除书源：待删书源")
	})
	assertCleanTester(t, tt)
}

func TestSourceCardTapTogglesSelection(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "card-select.db"), nil)
	alpha := manageSource("https://alpha.test", "Alpha", "武侠", 0)
	beta := manageSource("https://beta.test", "Beta", "武侠", 1)
	if err := db.SaveSources(alpha, beta); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	sourceOverflow(t, tt, "多选管理")
	waitUntil(t, tt, 3*time.Second, "selection bar", func() bool { return tt.HasText("已选 0 项") })

	click(t, tt, "Alpha")
	waitUntil(t, tt, 3*time.Second, "card click selects", func() bool {
		return tt.Checked("选择书源:Alpha") && tt.HasText("已选 1 项")
	})
	if tt.Checked("选择书源:Beta") {
		t.Fatal("tapping one card selected another")
	}
	click(t, tt, alpha.URL)
	waitUntil(t, tt, 3*time.Second, "url tap deselects", func() bool {
		return !tt.Checked("选择书源:Alpha") && tt.HasText("已选 0 项")
	})
	click(t, tt, "Alpha")
	waitUntil(t, tt, 3*time.Second, "card click selects again", func() bool {
		return tt.Checked("选择书源:Alpha") && tt.HasText("已选 1 项")
	})
	click(t, tt, "完成")
	waitUntil(t, tt, 3*time.Second, "selection finished", func() bool {
		return !tt.HasText("已选 1 项") && tt.HasText("启用书源")
	})
	assertCleanTester(t, tt)
}

func TestSourceAddGroupChipAppends(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "add-group.db"), nil)
	alpha := manageSource("https://alpha.test", "Alpha", "", 0)
	beta := manageSource("https://beta.test", "Beta", "武侠", 1)
	if err := db.SaveSources(alpha, beta); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	sourceOverflow(t, tt, "多选管理")
	click(t, tt, "Alpha")
	waitUntil(t, tt, 3*time.Second, "alpha selected", func() bool { return tt.Checked("选择书源:Alpha") })
	sourceBatch(t, tt, "加入分组…")
	waitUntil(t, tt, 3*time.Second, "add group dialog", func() bool {
		return tt.HasText("确认加入") && tt.HasText("使用已有分组:武侠")
	})
	fill(t, tt, "分组名称", "新组")
	click(t, tt, "使用已有分组:武侠")
	if got := app.sourceManage.addGroupText.Peek(); got != "新组,武侠" {
		t.Fatalf("group input after chip = %q", got)
	}
	click(t, tt, "使用已有分组:武侠")
	if got := app.sourceManage.addGroupText.Peek(); got != "新组,武侠" {
		t.Fatalf("duplicate chip changed group input to %q", got)
	}
	click(t, tt, "确认加入")
	waitUntil(t, tt, 3*time.Second, "groups appended", func() bool {
		got := mustSource(t, app, alpha.URL)
		return !app.sourceManage.busy.Peek() && got.HasSourceGroup("新组") && got.HasSourceGroup("武侠")
	})
	if got := mustSource(t, app, beta.URL); len(got.SourceGroups()) != 1 || !got.HasSourceGroup("武侠") {
		t.Fatalf("unselected source groups changed: %v", got.SourceGroups())
	}
	assertCleanTester(t, tt)
}

func TestSourcesHeaderAndRowsFitNarrowAndWide(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "layout.db"), nil)
	src := manageSource("http://127.0.0.1:18765", "本地测试书源", "武侠,免费", 0)
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 900, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")

	for _, width := range []float32{900, 360, 900} {
		tt.Resize(width, 760)
		settle(tt)
		if !tt.HasText("1/1") {
			t.Fatalf("width %v: source count badge missing: %q", width, tt.Texts())
		}
		if width == 900 && !tt.HasExactText("导入") {
			t.Fatalf("width %v: adaptive import label not shown: %q", width, tt.Texts())
		}
		if width == 360 && tt.HasExactText("导入") {
			t.Fatalf("width %v: adaptive import label crowds the header: %q", width, tt.Texts())
		}
		labels := []string{"书源更多选项", "筛选书源", "本地测试书源", "http://127.0.0.1:18765", "启用书源", "书源操作:本地测试书源"}
		frames := make(map[string]myui.Rect, len(labels))
		for _, label := range labels {
			r, ok := tt.Find(label)
			if !ok || r.W <= 0 || r.H <= 0 {
				t.Fatalf("width %v: missing %q", width, label)
			}
			if r.X < -0.5 || r.X+r.W > width+0.5 {
				t.Errorf("width %v: %q outside window: %v", width, label, r)
			}
			frames[label] = r
		}
		for _, label := range []string{"本地测试书源", "http://127.0.0.1:18765"} {
			if frames[label].H > 30 {
				t.Errorf("width %v: %q wraps: %v", width, label, frames[label])
			}
		}
		more := frames["书源操作:本地测试书源"]
		toggle := frames["启用书源"]
		name := frames["本地测试书源"]
		url := frames["http://127.0.0.1:18765"]
		search := frames["筛选书源"]
		overflow := frames["书源更多选项"]
		if name.Y < search.Y+search.H || url.Y < search.Y+search.H {
			t.Errorf("width %v: row overlaps search bar: name=%v url=%v search=%v", width, name, url, search)
		}
		if name.Y > overflow.Y+170 {
			t.Errorf("width %v: header and search are not compact: overflow=%v name=%v", width, overflow, name)
		}
		if name.X+name.W > toggle.X+0.5 || url.X+url.W > toggle.X+0.5 {
			t.Errorf("width %v: row text overlaps controls: name=%v url=%v toggle=%v", width, name, url, toggle)
		}
		if toggle.X+toggle.W > more.X+0.5 || more.X+more.W > width+0.5 {
			t.Errorf("width %v: row controls overlap or overflow: toggle=%v more=%v", width, toggle, more)
		}
	}

	tt.Resize(360, 760)
	settle(tt)
	openSourceSortFilter(t, tt)
	chooseOption(t, tt, "排序字段", "名称")
	click(t, tt, "关闭")
	waitUntil(t, tt, 3*time.Second, "active filter chip", func() bool { return tt.HasText("名称 升序") })
	chip, ok := tt.Find("调整排序与筛选")
	if !ok || chip.X < -0.5 || chip.X+chip.W > 360.5 {
		t.Fatalf("width 360: filter chip outside window: %v", chip)
	}
	click(t, tt, "调整排序与筛选")
	waitUntil(t, tt, 3*time.Second, "chip opens sort dialog", func() bool { return tt.HasText("排序方向") })
	click(t, tt, "重置")
	click(t, tt, "关闭")
	waitUntil(t, tt, 3*time.Second, "filter reset", func() bool { return !tt.HasText("调整排序与筛选") })
	assertCleanTester(t, tt)
}
