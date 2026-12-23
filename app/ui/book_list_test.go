package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func TestBookListEncodeAndParseJSON(t *testing.T) {
	books := []*model.Book{
		{Name: "夜雨<江南>", Author: "青灯客", Intro: "简介<一>"},
		{Name: "青山", Author: "旧人", Intro: "原简介", CustomIntro: "自定义简介"},
	}
	raw, err := encodeBookListJSON(books)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `\u003c`) {
		t.Fatalf("HTML characters were escaped: %s", raw)
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	for i, it := range items {
		if len(it) != 3 {
			t.Fatalf("item %d has %d keys, want 3 (name/author/intro): %v", i, len(it), it)
		}
	}
	if items[1]["intro"] != "自定义简介" || items[0]["name"] != "夜雨<江南>" {
		t.Fatalf("unexpected values: %v", items)
	}

	entries, skipped, err := parseBookListJSON("\ufeff[" +
		`{"name":"甲","author":"作甲","intro":"介甲","extra":"ignored"},` +
		`{"name":"","author":"无书名"},` +
		`{"author":"没名字"},` +
		`"not an object",` +
		`{"name":"乙"}` +
		`]`)
	if err != nil {
		t.Fatalf("parseBookListJSON: %v", err)
	}
	if skipped != 3 {
		t.Fatalf("skipped = %d, want 3", skipped)
	}
	if len(entries) != 2 || entries[0] != (BookListEntry{Name: "甲", Author: "作甲", Intro: "介甲"}) ||
		entries[1] != (BookListEntry{Name: "乙", Author: "", Intro: ""}) {
		t.Fatalf("entries = %+v", entries)
	}

	for _, bad := range []string{"", "{not json", `{"name":"对象不是数组"}`} {
		if _, _, err := parseBookListJSON(bad); err == nil {
			t.Fatalf("parseBookListJSON(%q) succeeded, want error", bad)
		}
	}
}

func newBookListTestServer(t *testing.T, delay time.Duration, inFlight, maxSeen *atomic.Int32) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		if inFlight != nil {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				old := maxSeen.Load()
				if cur <= old || maxSeen.CompareAndSwap(old, cur) {
					break
				}
			}
			time.Sleep(delay)
		}
		q := r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasPrefix(q, "缺书") {
			fmt.Fprint(w, `<div class="item"><a class="title" href="/b/0">`+q+`</a><span class="author">别的作者</span></div>`)
			return
		}
		if strings.HasPrefix(q, "书") {
			fmt.Fprintf(w, `<div class="item"><a class="title" href="/b/%s">%s</a><span class="author">统一作者</span></div>`, url.PathEscape(q), q)
			return
		}
		fmt.Fprint(w, `<html><body></body></html>`)
	})
	mux.HandleFunc("/list.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"name":"网址甲","author":"统一作者","intro":"i"},{"name":"","author":"无"},{"name":"缺书网","author":"统一作者"}]`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func bookListSourceJSON(name, baseURL string) string {
	return fmt.Sprintf(`[{"bookSourceName":%q,"bookSourceUrl":%q,"bookSourceType":0,"enabled":true,`+
		`"searchUrl":%q,"ruleSearch":{"bookList":".item","name":".title@text","author":".author@text","bookUrl":".title@href"}}]`,
		name, baseURL, baseURL+"/search?q={{key}}")
}

func TestBookListLoadInputFromAddress(t *testing.T) {
	srv := newBookListTestServer(t, 0, nil, nil)
	entries, skipped, err := loadBookListInput(context.Background(), srv.URL+"/list.json")
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 1 || len(entries) != 2 || entries[0].Name != "网址甲" {
		t.Fatalf("entries=%+v skipped=%d", entries, skipped)
	}
}

func TestBookListImportRunnerConcurrencyGroupAndCancel(t *testing.T) {
	dir := t.TempDir()
	var inFlight, maxSeen atomic.Int32
	srv := newBookListTestServer(t, 50*time.Millisecond, &inFlight, &maxSeen)
	app, db := newTestApp(t, filepath.Join(dir, "runner.db"), nil)
	if _, _, err := app.ImportSourcesJSON(bookListSourceJSON("书单搜索源", srv.URL)); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBook(&model.Book{URL: "https://shelf.example/old", Name: "书00", Author: "统一作者", Group: 2}); err != nil {
		t.Fatal(err)
	}

	var entries []BookListEntry
	for i := 0; i < 12; i++ {
		entries = append(entries, BookListEntry{Name: fmt.Sprintf("书%02d", i), Author: "统一作者"})
	}
	entries = append(entries,
		BookListEntry{Name: "书00", Author: "统一作者"},  // pre-existing and batch duplicate
		BookListEntry{Name: "缺书01", Author: "统一作者"}, // wrong author in result -> not matched
	)
	var emitted int
	final := runBookListImport(context.Background(), db, app.cfg.Engine, entries, 8, 3, 5*time.Second, func(p bookListProgress) {
		emitted++
		if p.Done < 0 || p.Done > p.Total {
			t.Fatalf("invalid progress Done=%d Total=%d", p.Done, p.Total)
		}
	})
	if !final.Finished || final.Cancelled || final.LoadErr != "" {
		t.Fatalf("unexpected final flags: %+v", final)
	}
	if maxSeen.Load() > 3 || maxSeen.Load() < 2 {
		t.Fatalf("max concurrent requests = %d, want 2..3", maxSeen.Load())
	}
	if emitted < 2 {
		t.Fatalf("emit called %d times, want progress updates", emitted)
	}
	if final.Added != 11 || final.Skipped != 2 || final.Missed != 1 || final.Failed != 0 {
		t.Fatalf("final counts = %+v (Misses=%v)", final, final.Misses)
	}
	if len(final.Misses) != 1 || final.Misses[0].Name != "缺书01" {
		t.Fatalf("misses = %+v", final.Misses)
	}
	if b, _ := db.BookByName("书05", "统一作者"); b == nil || b.Group != 8 || !b.CanUpdate {
		t.Fatalf("book05 in DB = %+v, want group 8 and CanUpdate", b)
	}
	if b, _ := db.BookByName("书00", "统一作者"); b == nil || b.Group != 2 || b.URL != "https://shelf.example/old" {
		t.Fatalf("pre-existing book was modified: %+v", b)
	}
	if b, _ := db.BookByName("缺书01", "统一作者"); b != nil {
		t.Fatalf("missed book was saved: %+v", b)
	}

	// Cancellation stops background searches promptly and marks Cancelled.
	slowEntries := make([]BookListEntry, 30)
	for i := range slowEntries {
		slowEntries[i] = BookListEntry{Name: fmt.Sprintf("书慢%02d", i), Author: "统一作者"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancelledRun := false
	cfinal := runBookListImport(ctx, db, app.cfg.Engine, slowEntries, 4, 2, 5*time.Second, func(p bookListProgress) {
		if p.Done >= 2 && !cancelledRun {
			cancelledRun = true
			cancel()
		}
	})
	if !cancelledRun || !cfinal.Cancelled || !cfinal.Finished {
		t.Fatalf("cancel result = %+v (triggered=%v)", cfinal, cancelledRun)
	}
	if cfinal.Added >= 10 {
		t.Fatalf("cancelled run still added %d books (want < 10)", cfinal.Added)
	}

	// No searchable source -> LoadErr, nothing fetched or saved.
	app2, db2 := newTestApp(t, filepath.Join(dir, "nosrc.db"), nil)
	nf := runBookListImport(context.Background(), db2, app2.cfg.Engine, entries[:2], 0, 2, time.Second, nil)
	if nf.LoadErr == "" || !nf.Finished || nf.Added != 0 {
		t.Fatalf("no-source result = %+v", nf)
	}
}

func TestBookListShelfExportAndImportUI(t *testing.T) {
	dir := t.TempDir()
	srv := newBookListTestServer(t, 60*time.Millisecond, nil, nil)

	pickedFile := filepath.Join(dir, "书单.json")
	if err := os.WriteFile(pickedFile, []byte(`[{"name":"书11","author":"统一作者"},{"name":"缺书文件","author":"统一作者"}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	app, db := newTestApp(t, filepath.Join(dir, "ui.db"), func(string, []string) ([]string, error) {
		return []string{pickedFile}, nil
	})
	var savedName string
	var savedData []byte
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		savedName = name
		savedData = append([]byte(nil), data...)
		return filepath.Join(dir, name), nil
	}
	var copied string
	app.cfg.Clipboard = func(s string) { copied = s }

	if _, _, err := app.ImportSourcesJSON(bookListSourceJSON("界面书单源", srv.URL)); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBookGroup(&model.BookGroup{GroupID: 8, GroupName: "精选", Show: true}); err != nil {
		t.Fatal(err)
	}
	app.reloadBookGroups()
	seed := []*model.Book{
		{Name: "组内书", Author: "甲作者", Intro: "组内简介", URL: "https://local/1", Group: 8},
		{Name: "组外书", Author: "乙作者", Intro: "组外简介", URL: "https://local/2", Group: 16},
	}
	for _, b := range seed {
		if err := db.SaveBook(b); err != nil {
			t.Fatal(err)
		}
	}
	app.reloadShelf()
	app.setActiveBookGroup(8)

	tt := myui.NewTester(app.View, 1000, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Export from shelf menu: current group -> 1 book, all shelf -> 2 books, save file.
	clickMenu(t, tt, "书架更多选项", "导出书单")
	waitUntil(t, tt, 2*time.Second, "export dialog", func() bool {
		return app.bookList.exportOpen.Peek() && tt.HasText("将导出 1 本书")
	})
	click(t, tt, "复制到剪贴板")
	waitUntil(t, tt, 2*time.Second, "clipboard has current group book", func() bool {
		return strings.Contains(copied, "组内书") && !strings.Contains(copied, "组外书")
	})

	clickMenu(t, tt, "书架更多选项", "导出书单")
	waitUntil(t, tt, 2*time.Second, "export dialog again", func() bool { return app.bookList.exportOpen.Peek() })
	click(t, tt, "全部书架")
	waitUntil(t, tt, 2*time.Second, "export count shows 2", func() bool { return tt.HasText("将导出 2 本书") })
	click(t, tt, "保存书单 JSON 文件")
	waitUntil(t, tt, 2*time.Second, "SaveFile called with 2 books", func() bool {
		return savedName == "bookshelf.json" && strings.Contains(string(savedData), "组外书")
	})

	// Import from file through shelf menu into chosen custom group 8.
	clickMenu(t, tt, "书架更多选项", "导入书单")
	waitUntil(t, tt, 2*time.Second, "import dialog phase 0", func() bool { return app.bookList.importOpen.Peek() })
	click(t, tt, "从文件读取")
	waitUntil(t, tt, 2*time.Second, "picked file content filled", func() bool {
		return strings.Contains(app.bookList.input.Peek(), "书11")
	})
	click(t, tt, "解析书单内容")
	waitUntil(t, tt, 3*time.Second, "phase 1 group choice", func() bool {
		return app.bookList.phase.Peek() == 1 && tt.HasText("识别到 2 本书")
	})
	click(t, tt, "书单分组 精选")
	click(t, tt, "开始导入书单")
	waitUntil(t, tt, 15*time.Second, "book list import finished", func() bool {
		return app.bookList.progress.Peek().Finished && tt.HasText("书单导入完成")
	})
	if b, _ := db.BookByName("书11", "统一作者"); b == nil || b.Group != 8 {
		t.Fatalf("imported book group = %+v, want Group 8", b)
	}
	if b, _ := db.BookByName("缺书文件", "统一作者"); b != nil {
		t.Fatalf("missing book was added: %+v", b)
	}
	if !tt.HasText("未找到的书（1）") || !tt.HasText("缺书文件") {
		t.Fatalf("missing list not shown: %q", tt.Texts())
	}
	click(t, tt, "复制未找到书名")
	if !strings.Contains(copied, "缺书文件") {
		t.Fatalf("copied misses = %q, want 缺书文件", copied)
	}
	click(t, tt, "关闭书单窗口")
	waitUntil(t, tt, 2*time.Second, "import dialog closed", func() bool { return !app.bookList.importOpen.Peek() })

	// Type an inline JSON list via the input field, then cancel a running import.
	clickMenu(t, tt, "书架更多选项", "导入书单")
	waitUntil(t, tt, 2*time.Second, "import dialog reopened", func() bool { return app.bookList.importOpen.Peek() && app.bookList.phase.Peek() == 0 })
	var typed strings.Builder
	typed.WriteString(`[{"name":"书50","author":"统一作者"}`)
	for i := 51; i < 80; i++ {
		fmt.Fprintf(&typed, `,{"name":"书%d","author":"统一作者"}`, i)
	}
	typed.WriteByte(']')
	setReplaceField(t, tt, "书单内容或地址", typed.String())
	click(t, tt, "解析书单内容")
	waitUntil(t, tt, 3*time.Second, "typed list parsed", func() bool { return app.bookList.phase.Peek() == 1 })
	click(t, tt, "书单分组 不分组")
	click(t, tt, "开始导入书单")
	waitUntil(t, tt, 5*time.Second, "cancel button visible while running", func() bool {
		return tt.HasText("取消导入") && !app.bookList.progress.Peek().Finished
	})
	click(t, tt, "取消导入")
	waitUntil(t, tt, 5*time.Second, "cancelled title shown", func() bool {
		return app.bookList.progress.Peek().Cancelled && tt.HasText("书单导入已取消")
	})
	click(t, tt, "关闭书单窗口")
	assertCleanTester(t, tt)
}
