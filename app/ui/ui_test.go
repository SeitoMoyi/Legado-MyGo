package ui

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

func waitUntil(t *testing.T, tt *myui.Tester, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if !cond() {
		t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
	}
}

func assertCleanTester(t *testing.T, tt *myui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
	if dm := tt.DisposedMemos(); len(dm) > 0 {
		t.Errorf("disposed memos: %v", dm)
	}
}

func newLocalNovelServer(t *testing.T, tls bool) *httptest.Server {
	t.Helper()
	longBody1 := strings.Repeat("雨落在青石板上，檐下灯笼轻轻摇曳。渡口见——别带旁人，老船夫三更准时开船。\n", 30)
	longBody2 := strings.Repeat("第二章江面大雾弥漫，远山沉在墨色里，孤舟缓缓离岸，灯火明灭。\n", 25)
	longBody3 := strings.Repeat("第三章天明雾散，两岸青山迎面而来，旅途方才开始。\n", 20)

	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.Contains(q, "江南") {
			fmt.Fprint(w, `<html><body><div class="item">
				<a class="title" href="/book/1">江南夜雨录</a>
				<span class="author">青灯客</span>
				<span class="kind">武侠</span>
				<span class="latest">第三章 雾散</span>
				<p class="intro">一段关于江南渡口的旧事。</p>
			</div></body></html>`)
		} else {
			fmt.Fprint(w, `<html><body></body></html>`)
		}
	})
	mux.HandleFunc("/book/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body>
			<h1 id="name">江南夜雨录</h1>
			<div id="author">青灯客</div>
			<div id="intro">江湖夜雨十年灯，渡口一别再难逢。</div>
			<a id="toc" href="/book/1/toc">目录</a>
		</body></html>`)
	})
	mux.HandleFunc("/book/1/toc", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><ul id="chapters">
			<li><a href="/book/1/ch/1">第一章 渡口夜雨</a></li>
			<li><a href="/book/1/ch/2">第二章 江面大雾</a></li>
			<li><a href="/book/1/ch/3">第三章 天明雾散</a></li>
			<li><a href="/book/1/ch/4">第四章 远山青黛</a></li>
		</ul></body></html>`)
	})
	mux.HandleFunc("/book/1/ch/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, strings.ReplaceAll(longBody1, "\n", "<br/>"))
	})
	mux.HandleFunc("/book/1/ch/2", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, strings.ReplaceAll(longBody2, "\n", "<br/>"))
	})
	mux.HandleFunc("/book/1/ch/3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, strings.ReplaceAll(longBody3, "\n", "<br/>"))
	})
	if tls {
		srv := httptest.NewTLSServer(mux)
		t.Cleanup(srv.Close)
		return srv
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func makeTestSourceJSON(baseURL string) string {
	src := []map[string]any{
		{
			"bookSourceName": "本地测试书源",
			"bookSourceUrl":  baseURL,
			"bookSourceType": 0,
			"enabled":        true,
			"searchUrl":      baseURL + "/search?q={{key}}",
			"ruleSearch": map[string]any{
				"bookList":    ".item",
				"name":        ".title@text",
				"bookUrl":     ".title@href",
				"author":      ".author@text",
				"kind":        ".kind@text",
				"lastChapter": ".latest@text",
				"intro":       ".intro@text",
			},
			"ruleBookInfo": map[string]any{
				"name":   "#name@text",
				"author": "#author@text",
				"intro":  "#intro@text",
				"tocUrl": "#toc@href",
			},
			"ruleToc": map[string]any{
				"chapterList": "#chapters li a",
				"chapterName": "text",
				"chapterUrl":  "href",
			},
			"ruleContent": map[string]any{
				"content": "#content@html",
			},
			"customUnknownField": "preserve-me",
		},
		{
			"bookSourceName": "测试有声书源",
			"bookSourceUrl":  baseURL + "/audio",
			"bookSourceType": 1,
			"enabled":        true,
			"searchUrl":      baseURL + "/search?q={{key}}",
		},
	}
	b, _ := json.Marshal(src)
	return string(b)
}

func newTestApp(t *testing.T, dbPath string, pick func(string, []string) ([]string, error)) (*App, *store.Store) {
	t.Helper()
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	app := New(Config{
		Store:     db,
		Engine:    eng,
		DBPath:    dbPath,
		PickFiles: pick,
	})
	return app, db
}

func TestResponsiveLayoutSwitch(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "resp.db")
	app, _ := newTestApp(t, dbPath, nil)

	// Wide desktop window (>= 720) -> shows left sidebar
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	if !tt.HasText("MyGo 阅读器") || !tt.HasText("书架") {
		t.Fatalf("desktop layout missing sidebar items: %q", tt.Texts())
	}

	// Narrow mobile window (< 720) -> switches to bottom tab bar
	tt.Resize(400, 800)
	if tt.HasText("MyGo 阅读器") {
		t.Fatalf("mobile layout should hide desktop sidebar brand: %q", tt.Texts())
	}
	if err := tt.Click("底部:书源"); err != nil {
		t.Fatalf("mobile bottom nav click failed: %v", err)
	}
	if !tt.HasText("书源更多选项") || !tt.HasText("还没有书源") {
		t.Fatalf("expected sources view after bottom tab tap: %q", tt.Texts())
	}
	if err := tt.Click("底部:设置"); err != nil {
		t.Fatalf("mobile settings tab click failed: %v", err)
	}
	if !tt.HasText("阅读与外观") {
		t.Fatalf("expected settings view: %q", tt.Texts())
	}

	assertCleanTester(t, tt)
}

func TestSourceImportPasteFileAndToggle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "src.db")
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "source.json")
	if err := os.WriteFile(srcFile, []byte(`{
		"bookSourceName": "文件导入源",
		"bookSourceUrl": "http://127.0.0.1:9999",
		"bookSourceType": 0,
		"enabled": true,
		"searchUrl": "http://127.0.0.1:9999/s?q={{key}}"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	app, db := newTestApp(t, dbPath, func(_ string, _ []string) ([]string, error) {
		return []string{srcFile}, nil
	})
	tt := myui.NewTester(app.View, 960, 680)
	t.Cleanup(tt.Close)

	if err := tt.Click("导航:书源"); err != nil {
		t.Fatal(err)
	}

	// 1. Paste JSON import (1 text source + 1 unsupported audio source)
	if err := tt.Click("导入书源"); err != nil {
		t.Fatal(err)
	}
	app.sourceImport.text.Set(makeTestSourceJSON("http://127.0.0.1:18888"))
	tt.Frame()
	if err := tt.Click("解析预览"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "paste preview", func() bool {
		return tt.HasText("新增 2 · 更新 0 · 已有 0 · 跳过无效 0")
	})
	if err := tt.Click("确认导入选中的书源"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "paste sources imported", func() bool {
		if app.sourceImport.open.Peek() {
			return false
		}
		searchable, err := db.SearchableSources()
		return err == nil && len(searchable) == 1
	})
	if !tt.HasText("本地测试书源") || !tt.HasText("测试有声书源") || !tt.HasText("不支持：") {
		t.Fatalf("expected both sources with unsupported badge: %q", tt.Texts())
	}
	if tt.HasText("证书信任:测试有声书源") {
		t.Fatal("unsupported source should not expose certificate trust controls")
	}

	// Verify searchable sources exclude audio source
	searchable, err := db.SearchableSources()
	if err != nil || len(searchable) != 1 || searchable[0].Name != "本地测试书源" {
		t.Fatalf("searchable sources = %+v, err=%v", searchable, err)
	}

	// 2. Toggle switch to disable the text source
	if err := tt.Click("启用书源"); err != nil {
		t.Fatalf("toggle source switch failed: %v", err)
	}
	tt.Frame()
	src, _ := db.Source("http://127.0.0.1:18888")
	if src == nil || src.Enabled {
		t.Fatalf("expected source to be disabled in SQLite, got %+v", src)
	}

	// 3. File import via PickFiles enters the preview before saving.
	if err := tt.Click("书源更多选项"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("从文件导入"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "file preview", func() bool {
		return tt.HasText("新增 1 · 更新 0 · 已有 0 · 跳过无效 0") && tt.HasText("文件导入源")
	})
	if err := tt.Click("确认导入选中的书源"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "file source imported", func() bool {
		if app.sourceImport.open.Peek() {
			return false
		}
		src, _ := db.Source("http://127.0.0.1:9999")
		return src != nil && tt.HasText("文件导入源")
	})

	assertCleanTester(t, tt)
}

func TestOnlineFlowSearchShelfReaderReflowOfflineAndRestart(t *testing.T) {
	srv := newLocalNovelServer(t, false)
	dbPath := filepath.Join(t.TempDir(), "e2e.db")

	// --- Session 1: Import source -> Search -> Detail -> Shelf -> Read -> Reflow -> Day/Night -> Save ---
	app1, db1 := newTestApp(t, dbPath, nil)
	if n, unsup, err := app1.ImportSourcesJSON(makeTestSourceJSON(srv.URL)); err != nil || n != 2 || unsup != 1 {
		t.Fatalf("ImportSourcesJSON = (%d, %d, %v)", n, unsup, err)
	}

	tt1 := myui.NewTester(app1.View, 420, 760)
	// Navigate to search and run search
	if err := tt1.Click("底部:搜索"); err != nil {
		t.Fatal(err)
	}
	app1.searchQuery.Set("江南")
	tt1.Frame()
	if err := tt1.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt1, 5*time.Second, "search result", func() bool {
		return tt1.HasText("江南夜雨录")
	})

	// Open book detail
	if err := tt1.Click("搜索结果:江南夜雨录"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt1, 5*time.Second, "detail TOC loaded", func() bool {
		return tt1.HasText("共 4 章")
	})

	// Add to bookshelf
	if err := tt1.Click("加入书架"); err != nil {
		t.Fatal(err)
	}
	if !tt1.HasText("移出书架") {
		t.Fatalf("expected book added to shelf: %q", tt1.Texts())
	}

	// Start reading
	if err := tt1.Click("开始阅读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt1, 5*time.Second, "chapter 1 loaded and laid out", func() bool {
		lay := app1.reader.currentLayout()
		return !app1.reader.loading.Peek() && lay != nil && len(lay.Pages) >= 2
	})

	// Turn to next page using keyboard Right arrow
	tt1.Key(0, myui.KeyRight)
	tt1.Frame()
	savedPos := app1.reader.charPos.Peek()
	if app1.reader.pageIdx.Peek() != 1 || savedPos <= 0 {
		t.Fatalf("expected page 1 with positive charPos, got page=%d pos=%d", app1.reader.pageIdx.Peek(), savedPos)
	}

	// Open reader menu (center tap), open typography settings, increase font size, verify UTF-16 anchor preserved!
	tt1.ClickAt(myui.Point{X: 210, Y: 380})
	tt1.Frame()
	if err := tt1.Click("排版"); err != nil {
		t.Fatalf("open typography settings failed: %v", err)
	}
	if err := tt1.Click("增大字号"); err != nil {
		t.Fatal(err)
	}
	if err := tt1.Click("增大字号"); err != nil {
		t.Fatal(err)
	}
	if err := tt1.Click("增大行距"); err != nil {
		t.Fatal(err)
	}
	if err := tt1.Click("增大边距"); err != nil {
		t.Fatal(err)
	}
	tt1.Frame()

	// Check font-size reflow kept the exact savedPos inside the new page!
	layAfter := app1.reader.currentLayout()
	pgAfter := layAfter.Pages[app1.reader.pageIdx.Peek()]
	if savedPos < pgAfter.StartUTF16 || savedPos >= pgAfter.EndUTF16 {
		t.Errorf("font-size reflow lost position: savedPos=%d, page [%d,%d)", savedPos, pgAfter.StartUTF16, pgAfter.EndUTF16)
	}

	// Toggle continuous scroll mode and back to paged mode
	if err := tt1.Click("滚动"); err != nil {
		t.Fatal(err)
	}
	tt1.Frame()
	if !app1.prefs.Peek().ScrollMode {
		t.Fatal("expected ScrollMode=true")
	}
	if err := tt1.Click("翻页"); err != nil {
		t.Fatal(err)
	}
	tt1.Frame()
	if app1.prefs.Peek().ScrollMode {
		t.Fatal("expected ScrollMode=false")
	}

	// Switch to night theme
	if err := tt1.Click("外观"); err != nil {
		t.Fatal(err)
	}
	if err := tt1.Click("配色:夜间"); err != nil {
		t.Fatal(err)
	}
	tt1.Frame()
	if app1.prefs.Peek().DarkUI || app1.prefs.Peek().ThemeID != "night" || app1.prefs.Peek().ThemeMode != ThemeModeSystem {
		t.Fatalf("expected night reader palette without dark app mode, got %+v", app1.prefs.Peek())
	}
	if err := tt1.Click("收起阅读设置"); err != nil {
		t.Fatal(err)
	}

	// Open TOC panel from reader, toggle reverse order, jump to chapter 2, then back to chapter 1
	if err := tt1.Click("目录"); err != nil {
		t.Fatal(err)
	}
	if !tt1.HasText("第二章 江面大雾") {
		t.Fatalf("TOC missing chapter 2: %q", tt1.Texts())
	}
	if err := tt1.Click("倒序"); err != nil {
		t.Fatal(err)
	}
	if err := tt1.Click("章节:第二章 江面大雾"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt1, 5*time.Second, "chapter 2 loaded via TOC", func() bool {
		return app1.reader.chapterIdx.Peek() == 1 && strings.Contains(app1.reader.chapterBody.Peek(), "江面大雾弥漫")
	})

	// Return to chapter 1 at savedPos so restart test verifies exact UTF-16 restore
	app1.reader.loadChapter(0, savedPos, false)
	waitUntil(t, tt1, 3*time.Second, "chapter 1 restored from cache", func() bool {
		return app1.reader.chapterIdx.Peek() == 0 && app1.reader.fromCache.Peek()
	})

	// Persist & close session 1
	app1.SaveOnClose()
	assertCleanTester(t, tt1)
	tt1.Close()
	_ = db1.Close()

	// --- Shut down the HTTP server to simulate OFFLINE mode! ---
	srv.Close()

	// --- Session 2: Reopen app against same DB while OFFLINE ---
	app2, _ := newTestApp(t, dbPath, nil)
	if app2.prefs.Peek().DarkUI || app2.prefs.Peek().ThemeID != "night" || app2.prefs.Peek().FontSize != 21 {
		t.Fatalf("prefs did not persist across restart: %+v", app2.prefs.Peek())
	}
	tt2 := myui.NewTester(app2.View, 420, 760)
	t.Cleanup(tt2.Close)

	// Open the book from shelf while offline -> restores exact chapter & UTF-16 position from cache!
	if err := tt2.Click("打开书籍:江南夜雨录"); err != nil {
		t.Fatalf("open book from shelf failed: %v", err)
	}
	waitUntil(t, tt2, 3*time.Second, "offline cached chapter restored", func() bool {
		return app2.reader.currentLayout() != nil && app2.reader.fromCache.Peek()
	})
	if app2.reader.charPos.Peek() != savedPos {
		t.Errorf("restored charPos = %d, want %d", app2.reader.charPos.Peek(), savedPos)
	}

	// Jump to uncached chapter 4 while offline -> clear, understandable error message!
	app2.reader.loadChapter(3, 0, false)
	waitUntil(t, tt2, 5*time.Second, "offline error shown", func() bool {
		return tt2.HasText("章节加载失败") && app2.reader.errMsg.Peek() != ""
	})
	assertCleanTester(t, tt2)
}

func writeSampleEPUBForUITest(t *testing.T, dst string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	add := func(name, content string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	add("mimetype", "application/epub+zip")
	add("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	add("content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>本地样书EPUB</dc:title><dc:creator>作者甲</dc:creator></metadata><manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`)
	add("nav.xhtml", `<html><body><nav epub:type="toc"><ol><li><a href="c1.xhtml">第一章 开篇</a></li></ol></nav></body></html>`)
	add("c1.xhtml", `<html><body><h1>第一章 开篇</h1><p>EPUB 正文测试段落。</p><img src="a.png" alt="封面插图"/></body></html>`)
	_ = zw.Close()
}

func TestLocalTXTUTF8GBKAndEPUBFlow(t *testing.T) {
	dir := t.TempDir()
	utf8File := filepath.Join(dir, "本地UTF8.txt")
	gbkFile := filepath.Join(dir, "本地GBK.txt")
	epubFile := filepath.Join(dir, "本地样书.epub")

	sample := "第一章 晨雾\n晨雾弥漫在山谷之间。\n\n第二章 晴空\n阳光穿透云层洒向大地。\n"
	if err := os.WriteFile(utf8File, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gbkFile, gbkBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	writeSampleEPUBForUITest(t, epubFile)

	dbPath := filepath.Join(dir, "local.db")
	app, _ := newTestApp(t, dbPath, func(_ string, _ []string) ([]string, error) {
		return []string{utf8File, gbkFile, epubFile}, nil
	})
	tt := myui.NewTester(app.View, 900, 680)
	t.Cleanup(tt.Close)

	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "all 3 local books imported", func() bool {
		return tt.HasText("本地UTF8") && tt.HasText("本地GBK") && tt.HasText("本地样书EPUB")
	})

	// Open GBK TXT and verify Chinese text decoded properly
	if err := tt.Click("打开书籍:本地GBK"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "GBK chapter 1 loaded", func() bool {
		return strings.Contains(app.reader.chapterBody.Peek(), "晨雾弥漫在山谷之间")
	})

	// Return to shelf and open EPUB, verifying image placeholder text
	app.reader.closeReader()
	tt.Frame()
	if err := tt.Click("打开书籍:本地样书EPUB"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "EPUB chapter 1 loaded", func() bool {
		body := app.reader.chapterBody.Peek()
		return strings.Contains(body, "EPUB 正文测试段落") && strings.Contains(body, "[插图：封面插图]")
	})
	assertCleanTester(t, tt)
}

func TestBadCertBlockedThenTrusted(t *testing.T) {
	srv := newLocalNovelServer(t, true)
	dbPath := filepath.Join(t.TempDir(), "tls.db")
	app, db := newTestApp(t, dbPath, nil)
	if _, _, err := app.ImportSourcesJSON(makeTestSourceJSON(srv.URL)); err != nil {
		t.Fatal(err)
	}

	tt := myui.NewTester(app.View, 900, 680)
	t.Cleanup(tt.Close)

	// Open book detail directly for the self-signed HTTPS server
	app.openDetail(&model.Book{
		URL:        srv.URL + "/book/1",
		Origin:     srv.URL,
		OriginName: "本地测试书源",
		Name:       "江南夜雨录",
		Author:     "青灯客",
		Type:       model.BookText,
	}, false)
	waitUntil(t, tt, 5*time.Second, "bad cert error shown", func() bool {
		return tt.HasText("信任此书源证书并重试")
	})

	// Trust certificate for this source and retry
	if err := tt.Click("信任此书源证书并重试"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "chapters loaded after trusting cert", func() bool {
		return tt.HasText("共 4 章")
	})
	src, _ := db.Source(srv.URL)
	if src == nil || !src.AllowBadCert {
		t.Fatalf("expected AllowBadCert=true in DB, got %+v", src)
	}
	assertCleanTester(t, tt)
}

func TestVisualRenderScreens(t *testing.T) {
	snapDir := os.Getenv("LEGADO_UI_SNAP_DIR")
	saveSnap := func(name string, tt *myui.Tester) {
		img := tt.Image()
		if img == nil || img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
			t.Fatalf("empty image for %s", name)
		}
		if snapDir == "" {
			return
		}
		_ = os.MkdirAll(snapDir, 0o755)
		f, err := os.Create(filepath.Join(snapDir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	txtFile := filepath.Join(dir, "江南夜雨.txt")
	body := "第一章 江南夜雨\n" + strings.Repeat("雨从黄昏时分就开始落了下来，细细密密地打在青石板街上。檐下灯笼轻轻摇曳，把半条长街照得暖黄而模糊。陈砚收起油纸伞，低声道：“渡口见——别带旁人。”\n", 15) + "\n第二章 孤舟独影\n江面浮起薄雾，远山沉在墨色里。\n"
	if err := os.WriteFile(txtFile, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	app, _ := newTestApp(t, filepath.Join(dir, "vis.db"), func(_ string, _ []string) ([]string, error) {
		return []string{txtFile}, nil
	})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)

	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "book imported", func() bool { return tt.HasText("江南夜雨") })
	saveSnap("mobile_shelf", tt)

	if err := tt.Click("打开书籍:江南夜雨"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "reader laid out", func() bool {
		return app.reader.currentLayout() != nil && len(app.reader.currentLayout().Pages) >= 2
	})
	startPage := app.reader.pageIdx.Peek()
	tt.Key(0, myui.KeyPageDown)
	tt.Frame()
	if app.reader.pageIdx.Peek() <= startPage {
		t.Fatalf("PageDown did not advance paged reader: %d -> %d", startPage, app.reader.pageIdx.Peek())
	}
	advancedPage := app.reader.pageIdx.Peek()
	tt.Key(0, myui.KeyPageUp)
	tt.Frame()
	if app.reader.pageIdx.Peek() >= advancedPage {
		t.Fatalf("PageUp did not move paged reader back: %d -> %d", advancedPage, app.reader.pageIdx.Peek())
	}
	saveSnap("reader_day_paged", tt)

	// Open overlay menu + typography sheet + night mode
	tt.ClickAt(myui.Point{X: 206, Y: 410})
	tt.Frame()
	if err := tt.Click("排版"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("外观"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("配色:夜间"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	saveSnap("reader_night_settings", tt)

	assertCleanTester(t, tt)
}

func TestStatusBarFollowsThePageShown(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "bars.db"), nil)
	var dark []bool
	app.cfg.SetDarkScreen = func(d bool) { dark = append(dark, d) }
	b, _, _ := importLocalBookForSearchEdit(t, app, db, "夜.txt", "第一章 夜\n夜里读书。\n")
	tt := myui.NewTester(app.View, 412, 800)
	t.Cleanup(tt.Close)
	settle(tt)
	now := func(where string, want bool) {
		t.Helper()
		if len(dark) == 0 || dark[len(dark)-1] != want {
			t.Fatalf("%s: dark screen %v, want %v last", where, dark, want)
		}
	}
	now("light shelf", false)
	stored, _ := db.Book(b.URL)
	app.openReaderFromShelf(stored)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThemeID = "night"; return p })
	settle(tt)
	now("night page", true)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThemeID = "paper"; return p })
	settle(tt)
	now("paper page", false)
	app.reader.closeReader()
	settle(tt)
	now("shelf again", app.prefs.Peek().EffectiveDark(false))
}
