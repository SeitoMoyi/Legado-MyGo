package ui

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

type exportSaveMock struct {
	mu       sync.Mutex
	dir      string
	names    []string
	contents [][]byte
	cancel   atomic.Bool
}

func newExportSaveMock(t *testing.T, app *App) *exportSaveMock {
	t.Helper()
	m := &exportSaveMock{dir: t.TempDir()}
	app.cfg.UserDataDir = t.TempDir()
	app.cfg.SaveFilePath = func(name, srcPath string) (string, error) {
		if m.cancel.Swap(false) {
			return "", nil
		}
		in, err := os.Open(srcPath)
		if err != nil {
			return "", err
		}
		defer in.Close()
		data, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		dst := filepath.Join(m.dir, name)
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return "", err
		}
		m.mu.Lock()
		m.names = append(m.names, name)
		m.contents = append(m.contents, data)
		m.mu.Unlock()
		return dst, nil
	}
	return m
}

func (m *exportSaveMock) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.names)
}

func (m *exportSaveMock) snapshot() ([]string, [][]byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.names...), append([][]byte(nil), m.contents...)
}

func assertNoExportTempDirs(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir user data dir: %v", err)
	}
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), "export-tmp-") {
			t.Errorf("leftover export temp dir: %s", en.Name())
		}
	}
}

// scrollClick clicks a label inside a scrollable dialog, scrolling down or up
// until the control is reachable on a small phone screen.
func scrollClick(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	for i := 0; i < 16; i++ {
		if err := tt.Click(label); err == nil {
			tt.Frame()
			return
		}
		dy := float32(180)
		if i >= 8 {
			dy = -180
		}
		tt.Scroll(myui.Point{X: 180, Y: 420}, 0, dy)
	}
	click(t, tt, label)
}

func TestExportDetailMenuMissingPromptTXT(t *testing.T) {
	f := newCacheFixture(t, 4, nil)
	sm := newExportSaveMock(t, f.app)
	book, err := f.db.Book(f.chapters[0].BookURL)
	if err != nil || book == nil {
		t.Fatalf("load book: %v", err)
	}
	f.app.openDetail(book, true)
	tt := myui.NewTester(f.app.View, 360, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	waitUntil(t, tt, 8*time.Second, "detail loaded", func() bool {
		return f.app.screen.Peek() == ScreenDetail && !f.app.detailBusy.Peek() && len(f.app.detailChapters.Peek()) == 4
	})
	settle(tt)
	dbChs, err := f.db.Chapters(book.URL)
	if err != nil || len(dbChs) != 4 {
		t.Fatalf("load chapters after detail: %v (%d)", err, len(dbChs))
	}
	if err := f.db.SaveContent(dbChs[0], "已缓存正文第一"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SaveContent(dbChs[3], "已缓存正文第四"); err != nil {
		t.Fatal(err)
	}

	clickMenu(t, tt, "详情更多选项", "导出")
	settle(tt)
	waitUntil(t, tt, 5*time.Second, "cache summary", func() bool {
		return tt.HasText("共 4 章，已缓存 2 章，未缓存 2 章")
	})
	click(t, tt, "开始导出")
	waitUntil(t, tt, 5*time.Second, "missing prompt", func() bool {
		return tt.HasText("部分章节未缓存") && tt.HasText("2 章未缓存")
	})
	click(t, tt, "直接导出")
	waitUntil(t, tt, 10*time.Second, "TXT saved", func() bool {
		return sm.count() == 1 && !f.app.export.progressOpen.Peek()
	})

	names, contents := sm.snapshot()
	if !strings.HasSuffix(names[0], ".txt") {
		t.Errorf("expected .txt file name, got %q", names[0])
	}
	txt := string(contents[0])
	for _, want := range []string{"缓存测试书", "第1章", "已缓存正文第一", "已缓存正文第四", "null"} {
		if !strings.Contains(txt, want) {
			t.Errorf("exported TXT missing %q:\n%s", want, txt)
		}
	}
	for key, want := range map[string]string{
		"exportType":          "0",
		"exportCharset":       "UTF-8",
		"exportUseReplace":    "true",
		"exportNoChapterName": "false",
		"enableCustomExport":  "false",
		"webDavCacheBackup":   "false",
	} {
		got, ok, err := f.db.Setting(key)
		if err != nil || !ok || got != want {
			t.Errorf("DB setting %s = %q, %v, %v; want %q", key, got, ok, err, want)
		}
	}
	assertNoExportTempDirs(t, f.app.cfg.UserDataDir)

	// Reopen from detail menu and cancel options dialog: nothing new is written.
	clickMenu(t, tt, "详情更多选项", "导出")
	settle(tt)
	waitUntil(t, tt, 3*time.Second, "export dialog reopened", func() bool { return tt.HasText("开始导出") })
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "options closed", func() bool { return !f.app.export.open.Peek() })
	if sm.count() != 1 {
		t.Errorf("canceling options dialog exported files")
	}
	assertCleanTester(t, tt)
}

func TestExportCacheRowEPUBSplitAndScopeValidation(t *testing.T) {
	f := newCacheFixture(t, 5, nil)
	for i, ch := range f.chapters {
		if err := f.db.SaveContent(ch, fmt.Sprintf("正文第%d章内容", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	sm := newExportSaveMock(t, f.app)
	tt := f.tt
	tt.Resize(360, 760)
	tt.Frame()
	openShelfCache(t, tt)
	waitUntil(t, tt, 5*time.Second, "cache row export button", func() bool {
		_, ok := tt.Find("导出《缓存测试书》")
		return ok
	})
	click(t, tt, "导出《缓存测试书》")
	settle(tt)
	click(t, tt, "EPUB")
	scrollClick(t, tt, "自定义导出范围")
	replaceField(t, tt, "导出范围输入框", "1-4")
	replaceField(t, tt, "每卷章节数输入框", "2")
	click(t, tt, "开始导出")
	waitUntil(t, tt, 10*time.Second, "2 EPUB parts saved", func() bool {
		return sm.count() == 2 && !f.app.export.progressOpen.Peek()
	})

	names, _ := sm.snapshot()
	var allText []string
	var totalChs int
	for i, name := range names {
		if !strings.HasSuffix(name, ".epub") {
			t.Errorf("part %d name not .epub: %q", i, name)
		}
		lb, lchs, err := local.ParseEPUB(filepath.Join(sm.dir, name))
		if err != nil {
			t.Fatalf("exported EPUB %q not readable by our reader: %v", name, err)
		}
		totalChs += len(lchs)
		var joined strings.Builder
		for _, ch := range lchs {
			body, err := local.ReadEPUBChapter(lb, ch)
			if err != nil {
				t.Fatal(err)
			}
			joined.WriteString(ch.Title + "\n" + body + "\n")
		}
		allText = append(allText, joined.String())
	}
	if totalChs != 4 {
		t.Errorf("expected 2+2 = 4 chapters across parts, got %d", totalChs)
	}
	joinedAll := strings.Join(allText, "\n")
	for _, want := range []string{"正文第1章内容", "正文第2章内容", "正文第3章内容", "正文第4章内容"} {
		if !strings.Contains(joinedAll, want) {
			t.Errorf("exported EPUBs missing %q", want)
		}
	}
	if strings.Contains(joinedAll, "正文第5章内容") {
		t.Errorf("scope 1-4 must exclude chapter 5, got: %s", joinedAll)
	}
	for key, want := range map[string]string{
		"exportType":            "1",
		"mygo_export_scope":     "1-4",
		"mygo_export_epub_size": "2",
		"enableCustomExport":    "true",
	} {
		got, ok, _ := f.db.Setting(key)
		if !ok || got != want {
			t.Errorf("DB setting %s = %q, %v; want %q", key, got, ok, want)
		}
	}

	// Invalid scope stays in dialog with a clear error and exports nothing.
	click(t, tt, "导出《缓存测试书》")
	settle(tt)
	if !f.app.export.custom.Peek() {
		scrollClick(t, tt, "自定义导出范围")
	}
	replaceField(t, tt, "导出范围输入框", "0")
	click(t, tt, "开始导出")
	settle(tt)
	if !f.app.export.open.Peek() || !tt.HasText("章节范围格式不正确") {
		t.Errorf("invalid scope did not show inline error: %q", tt.Texts())
	}
	if sm.count() != 2 {
		t.Errorf("invalid scope still exported files")
	}
	assertNoExportTempDirs(t, f.app.cfg.UserDataDir)
}

func TestExportDownloadMissingBeforeExport(t *testing.T) {
	f := newCacheFixture(t, 3, func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/ch/"))
		fmt.Fprintf(w, `<div id="content">下载正文第%d篇</div>`, n)
	})
	sm := newExportSaveMock(t, f.app)
	tt := f.tt
	openShelfCache(t, tt)
	waitUntil(t, tt, 5*time.Second, "cache row export button", func() bool {
		_, ok := tt.Find("导出《缓存测试书》")
		return ok
	})
	click(t, tt, "导出《缓存测试书》")
	settle(tt)
	click(t, tt, "开始导出")
	waitUntil(t, tt, 5*time.Second, "missing prompt for 3", func() bool {
		return tt.HasText("部分章节未缓存")
	})
	click(t, tt, "先下载再导出")
	waitUntil(t, tt, 20*time.Second, "downloaded and exported TXT", func() bool {
		return sm.count() == 1 && !f.app.export.progressOpen.Peek()
	})

	_, contents := sm.snapshot()
	txt := string(contents[0])
	for _, want := range []string{"下载正文第1篇", "下载正文第2篇", "下载正文第3篇"} {
		if !strings.Contains(txt, want) {
			t.Errorf("downloaded export missing %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "\n　　null") {
		t.Errorf("downloaded export still has null chapter:\n%s", txt)
	}
	// Database holds the downloaded chapter text, not just the export file.
	for _, ch := range f.chapters {
		body, ok, err := f.db.Content(ch)
		if err != nil || !ok || !strings.Contains(body, "下载正文") {
			t.Errorf("chapter %s not saved to SQLite: ok=%v err=%v body=%q", ch.URL, ok, err, body)
		}
	}
	assertNoExportTempDirs(t, f.app.cfg.UserDataDir)
}

func TestExportLocalBookAndWebDAV(t *testing.T) {
	t.Run("WebDAV upload succeeds", func(t *testing.T) {
		var mu sync.Mutex
		var puts []string
		var bodies [][]byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			if r.Method == http.MethodPut {
				puts = append(puts, r.URL.Path)
				bodies = append(bodies, body)
			}
			mu.Unlock()
			if r.Method == "MKCOL" {
				w.WriteHeader(http.StatusCreated)
				return
			}
			w.WriteHeader(http.StatusCreated)
		}))
		defer srv.Close()

		app, db := newTestApp(t, filepath.Join(t.TempDir(), "local-wd.db"), nil)
		app.cfg.Engine.Host.Secrets = &host.MemorySecrets{}
		_ = app.cfg.Engine.Host.Secrets.SetSecret(backup.WebDAVPasswordSecretKey, "pw")
		_ = db.SetSetting(model.SettingWebDAVURL, srv.URL+"/dav/")
		_ = db.SetSetting(model.SettingWebDAVAccount, "alice")
		_ = db.SetSetting(model.SettingWebDAVDir, "dir")

		txtPath := filepath.Join(t.TempDir(), "本地书.txt")
		_ = os.WriteFile(txtPath, []byte("第1章 起点\n\n本地第一章正文。\n\n第2章 终点\n\n本地第二章正文。\n"), 0o600)
		book, _, err := local.ImportToStore(db, txtPath)
		if err != nil {
			t.Fatalf("import local TXT: %v", err)
		}
		sm := newExportSaveMock(t, app)
		app.openDetail(book, true)
		tt := myui.NewTester(app.View, 360, 760)
		defer tt.Close()
		tt.Frame()
		waitUntil(t, tt, 8*time.Second, "local detail loaded", func() bool {
			return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() && len(app.detailChapters.Peek()) == 2
		})
		clickMenu(t, tt, "详情更多选项", "导出")
		settle(tt)
		waitUntil(t, tt, 5*time.Second, "local summary", func() bool { return tt.HasText("本地书籍") })
		scrollClick(t, tt, "同时上传到 WebDAV（books 文件夹）")
		click(t, tt, "开始导出")
		waitUntil(t, tt, 10*time.Second, "local saved and uploaded", func() bool {
			mu.Lock()
			n := len(puts)
			mu.Unlock()
			return sm.count() == 1 && n == 1 && !app.export.progressOpen.Peek()
		})
		mu.Lock()
		defer mu.Unlock()
		_, localData := sm.snapshot()
		if len(bodies) != 1 || !bytes.Equal(bodies[0], localData[0]) || !strings.Contains(puts[0], "/dav/dir/books/") {
			t.Errorf("WebDAV upload mismatch: paths=%v", puts)
		}
		if !strings.Contains(string(bodies[0]), "本地第一章正文。") || !strings.Contains(string(bodies[0]), "本地第二章正文。") {
			t.Errorf("local TXT export content wrong: %s", bodies[0])
		}
		assertNoExportTempDirs(t, app.cfg.UserDataDir)
	})

	t.Run("unconfigured WebDAV warns after local save", func(t *testing.T) {
		app, db := newTestApp(t, filepath.Join(t.TempDir(), "local-nowd.db"), nil)
		txtPath := filepath.Join(t.TempDir(), "本地书2.txt")
		_ = os.WriteFile(txtPath, []byte("第1章 开始\n\n只有一章的正文内容。\n"), 0o600)
		book, _, err := local.ImportToStore(db, txtPath)
		if err != nil {
			t.Fatalf("import local TXT: %v", err)
		}
		sm := newExportSaveMock(t, app)
		app.openDetail(book, true)
		tt := myui.NewTester(app.View, 420, 800)
		defer tt.Close()
		tt.Frame()
		waitUntil(t, tt, 8*time.Second, "local detail loaded", func() bool {
			return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() && len(app.detailChapters.Peek()) == 1
		})
		clickMenu(t, tt, "详情更多选项", "导出")
		settle(tt)
		scrollClick(t, tt, "同时上传到 WebDAV（books 文件夹）")
		click(t, tt, "开始导出")
		waitUntil(t, tt, 10*time.Second, "saved with WebDAV warning", func() bool {
			return sm.count() == 1 && tt.HasText("未配置 WebDAV")
		})
		assertNoExportTempDirs(t, app.cfg.UserDataDir)
	})
}

func TestExportNonShelfDownloadAndCancelSave(t *testing.T) {
	f := newCacheFixture(t, 3, func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/ch/"))
		fmt.Fprintf(w, `<div id="content">散书正文第%d节</div>`, n)
	})
	sm := newExportSaveMock(t, f.app)
	nonShelfURL := f.srv.URL + "/book?ns=1"
	b := &model.Book{
		URL: nonShelfURL, Origin: f.src.URL, OriginName: f.src.Name,
		Name: "缓存测试书", Author: "作者", Type: model.BookText, TocURL: f.srv.URL + "/toc",
	}
	app := f.app
	tt := myui.NewTester(app.View, 360, 760)
	defer tt.Close()
	tt.Frame()
	app.openDetail(b, false)
	waitUntil(t, tt, 8*time.Second, "non-shelf detail loaded", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() && len(app.detailChapters.Peek()) == 3
	})

	clickMenu(t, tt, "详情更多选项", "导出")
	settle(tt)
	click(t, tt, "开始导出")
	waitUntil(t, tt, 5*time.Second, "missing dialog", func() bool { return tt.HasText("部分章节未缓存") })
	click(t, tt, "先下载再导出")
	waitUntil(t, tt, 20*time.Second, "non-shelf exported", func() bool {
		return sm.count() == 1 && !app.export.progressOpen.Peek()
	})
	if shelfBook, _ := app.cfg.Store.Book(nonShelfURL); shelfBook != nil {
		t.Errorf("downloading non-shelf book for export must not add it to the bookshelf")
	}
	_, contents := sm.snapshot()
	for _, want := range []string{"散书正文第1节", "散书正文第2节", "散书正文第3节"} {
		if !strings.Contains(string(contents[0]), want) {
			t.Errorf("non-shelf export missing %q:\n%s", want, contents[0])
		}
	}
	assertNoExportTempDirs(t, app.cfg.UserDataDir)

	// Cancel in the system save dialog leaves no half files or temp leftovers.
	sm.cancel.Store(true)
	clickMenu(t, tt, "详情更多选项", "导出")
	settle(tt)
	click(t, tt, "开始导出")
	for i := 0; i < 50; i++ {
		if tt.HasText("部分章节未缓存") {
			click(t, tt, "直接导出")
			break
		}
		if app.export.progressOpen.Peek() {
			break
		}
		tt.Frame()
		time.Sleep(50 * time.Millisecond)
	}
	waitUntil(t, tt, 10*time.Second, "save canceled toast", func() bool {
		return tt.HasText("已取消导出") && !app.export.progressOpen.Peek()
	})
	if sm.count() != 1 {
		t.Errorf("canceled system save dialog produced a saved file")
	}
	assertNoExportTempDirs(t, app.cfg.UserDataDir)
}

func TestExportProgressCancelStopsInFlight(t *testing.T) {
	slowStarted := make(chan struct{})
	slowDone := make(chan struct{})
	f := newCacheFixture(t, 2, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/slow.png") {
			close(slowStarted)
			<-r.Context().Done()
			close(slowDone)
			return
		}
		fmt.Fprint(w, `<div id="content">带图章节<img src="/ch/slow.png"/></div>`)
	})
	sm := newExportSaveMock(t, f.app)
	app := f.app
	tt := f.tt
	tt.Resize(360, 760)
	tt.Frame()
	book, _ := app.cfg.Store.Book(f.chapters[0].BookURL)
	app.openDetail(book, true)
	waitUntil(t, tt, 8*time.Second, "detail loaded", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() && len(app.detailChapters.Peek()) == 2
	})
	settle(tt)
	dbChs, err := f.db.Chapters(book.URL)
	if err != nil || len(dbChs) != 2 {
		t.Fatalf("load chapters after detail: %v (%d)", err, len(dbChs))
	}
	for _, ch := range dbChs {
		if err := f.db.SaveContent(ch, `<p>带图正文</p><img src="/ch/slow.png"/>`); err != nil {
			t.Fatal(err)
		}
	}
	clickMenu(t, tt, "详情更多选项", "导出")
	settle(tt)
	click(t, tt, "EPUB")
	click(t, tt, "开始导出")
	deadline := time.Now().Add(8 * time.Second)
	started := false
	for time.Now().Before(deadline) {
		select {
		case <-slowStarted:
			started = true
		default:
		}
		if started {
			break
		}
		tt.Frame()
		time.Sleep(30 * time.Millisecond)
	}
	if !started {
		t.Fatalf("image download did not start; texts=%q", tt.Texts())
	}
	click(t, tt, "取消")
	waitUntil(t, tt, 5*time.Second, "cancel toast and closed progress", func() bool {
		return app.export.progressOpen.Peek() == false && tt.HasText("已取消导出")
	})
	select {
	case <-slowDone:
	case <-time.After(3 * time.Second):
		t.Errorf("image request context not cancelled")
	}
	if sm.count() != 0 {
		t.Errorf("cancelled EPUB export saved a file")
	}
	assertNoExportTempDirs(t, app.cfg.UserDataDir)
}
