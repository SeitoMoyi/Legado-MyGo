package ui

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
	_ "modernc.org/sqlite"

	"legado-mygo/core/backup"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
	"legado-mygo/locales"
)

func newBackupTestApp(t *testing.T, pick func(string, []string) ([]string, error)) (*App, *store.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "backup-ui.db")
	dataDir := filepath.Join(dir, "userdata")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	app := New(Config{
		Store:       db,
		Engine:      eng,
		DBPath:      dbPath,
		UserDataDir: dataDir,
		PickFiles:   pick,
	})
	return app, db, dbPath, dataDir
}

func makeBackupZipFile(t *testing.T, dir, name string, files map[string][]byte) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for k, v := range files {
		w, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBackupSettingsScreenAndAuthFailure(t *testing.T) {
	dav := testserver.StartWebDAV("alice", "s3cr3t-pass")
	defer dav.Close()
	dav.SetDir("/dav")

	app, _, dbPath, _ := newBackupTestApp(t, nil)
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	waitUntil(t, tt, 2*time.Second, "backup screen", func() bool {
		return tt.HasText("备份与恢复") && tt.HasText("保存并测试连接")
	})

	// Responsive check at 360px phone width.
	tt.Resize(360, 780)
	settle(tt)
	if !tt.HasText("备份到 WebDAV") || !tt.HasText("从 WebDAV 恢复") {
		t.Fatalf("missing backup buttons on 360px layout: %q", tt.Texts())
	}

	// Fill valid credentials and test connection.
	replaceLabeled(t, tt, "WebDAV 服务器地址", dav.URL+"/dav/")
	replaceLabeled(t, tt, "WebDAV 账号", "alice")
	replaceLabeled(t, tt, "WebDAV 密码", "s3cr3t-pass")
	replaceLabeled(t, tt, "WebDAV 子目录", "legado")
	replaceLabeled(t, tt, "设备名称", "TestLinux")
	click(t, tt, "保存并测试连接")
	waitUntil(t, tt, 3*time.Second, "WebDAV dirs created", func() bool {
		return dav.HasDir("/dav/legado") && dav.HasDir("/dav/legado/bookProgress")
	})

	// Plaintext password must never enter SQLite.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	var leaks int
	_ = rawDB.QueryRow("SELECT COUNT(*) FROM settings WHERE value LIKE '%s3cr3t-pass%'").Scan(&leaks)
	if leaks != 0 {
		t.Fatal("plaintext WebDAV password leaked into settings table")
	}

	// 401 failure shows Chinese error and must NOT wipe saved password.
	replaceLabeled(t, tt, "WebDAV 密码", "wrong-pass")
	click(t, tt, "保存并测试连接")
	waitUntil(t, tt, 3*time.Second, "401 error shown", func() bool {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, "401") || strings.Contains(txt, "认证失败") {
				return true
			}
		}
		return false
	})
	if pw, ok := app.cfg.Engine.Host.Secrets.Secret("webdav_password"); !ok || pw == "" {
		t.Fatal("401 failure must not wipe previously saved webdav_password")
	}
	assertCleanTester(t, tt)
}

func TestBackupToWebDAVAndRestoreWithConfirmCancelAndSnapshot(t *testing.T) {
	dav := testserver.StartWebDAV("alice", "s3cr3t")
	defer dav.Close()
	dav.SetDir("/dav/legado")

	app, db, _, dataDir := newBackupTestApp(t, nil)
	if err := db.SaveBook(&model.Book{
		URL: "http://127.0.0.1:9001/book/1", Name: "原书架书籍", Author: "甲",
		Type: model.BookText, DurChapterIndex: 3,
	}); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	waitUntil(t, tt, 2*time.Second, "backup screen", func() bool { return tt.HasText("保存并测试连接") })

	replaceLabeled(t, tt, "WebDAV 服务器地址", dav.URL+"/dav/")
	replaceLabeled(t, tt, "WebDAV 账号", "alice")
	replaceLabeled(t, tt, "WebDAV 密码", "s3cr3t")
	click(t, tt, "保存并测试连接")
	waitUntil(t, tt, 3*time.Second, "connected", func() bool {
		return dav.HasDir("/dav/legado/bookProgress") && tt.HasText("连接成功，已就绪")
	})

	// Upload backup.
	click(t, tt, "备份到 WebDAV")
	waitUntil(t, tt, 3*time.Second, "backup uploaded", func() bool {
		if app.backup.busy.Peek() {
			return false // the buttons are still disabled
		}
		for _, f := range dav.ListFiles() {
			if strings.Contains(f, "/backup") && strings.HasSuffix(f, ".zip") {
				return true
			}
		}
		return false
	})

	// Mutate local DB after backup.
	if err := db.SaveBook(&model.Book{
		URL: "http://127.0.0.1:9001/book/2", Name: "后来新增的书", Author: "乙",
		Type: model.BookText,
	}); err != nil {
		t.Fatal(err)
	}

	// Open restore list, choose backup, then Cancel on preview confirmation.
	tt.Advance(6 * time.Second) // the message is gone and covers no button
	click(t, tt, "从 WebDAV 恢复")
	waitUntil(t, tt, 3*time.Second, "backup list dialog", func() bool {
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, "backup") && strings.HasSuffix(txt, ".zip") {
				return true
			}
		}
		return false
	})
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "backup") && strings.HasSuffix(txt, ".zip") {
			click(t, tt, txt)
			break
		}
	}
	waitUntil(t, tt, 3*time.Second, "restore confirm dialog", func() bool {
		return tt.HasText("确认恢复") && tt.HasText("取消")
	})
	click(t, tt, "取消")
	settle(tt)
	if b, _ := db.Book("http://127.0.0.1:9001/book/2"); b == nil {
		t.Fatal("cancel must not mutate database")
	}

	// Restore again and Confirm -> snapshot must be created under dataDir/backups.
	click(t, tt, "从 WebDAV 恢复")
	waitUntil(t, tt, 3*time.Second, "backup list dialog 2", func() bool {
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, "backup") && strings.HasSuffix(txt, ".zip") {
				return true
			}
		}
		return false
	})
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "backup") && strings.HasSuffix(txt, ".zip") {
			click(t, tt, txt)
			break
		}
	}
	waitUntil(t, tt, 3*time.Second, "restore confirm dialog 2", func() bool { return tt.HasText("确认恢复") })
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 3*time.Second, "pre-restore snapshot created", func() bool {
		entries, err := os.ReadDir(filepath.Join(dataDir, "backups"))
		return err == nil && len(entries) > 0
	})
	assertCleanTester(t, tt)
}

func TestLocalBackupFileRestoreWithConfirm(t *testing.T) {
	zipPath := makeBackupZipFile(t, t.TempDir(), "android-sample.zip", map[string][]byte{
		"bookshelf.json": []byte(`[{"bookUrl":"http://127.0.0.1:9002/b1","name":"本地恢复测试书","author":"测试作者","type":0}]`),
		"config.xml":     []byte(`<map><boolean name="syncBookProgress" value="true" /></map>`),
	})
	app, db, _, _ := newBackupTestApp(t, func(_ string, _ []string) ([]string, error) {
		return []string{zipPath}, nil
	})
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	click(t, tt, "从本地文件恢复")
	waitUntil(t, tt, 3*time.Second, "local restore confirm", func() bool {
		return tt.HasText("确认恢复")
	})
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 3*time.Second, "book restored", func() bool {
		b, _ := db.Book("http://127.0.0.1:9002/b1")
		return b != nil && b.Name == "本地恢复测试书"
	})
	assertCleanTester(t, tt)
}

func openTwoChapterReader(t *testing.T) (*App, *myui.Tester) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "双章书.txt")
	content := "第一章 开篇\n第一段正文，夜雨初歇。\n\n第二章 远行\n第二段正文，晨光微熹。\n"
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "d.db"), func(string, []string) ([]string, error) {
		return []string{file}, nil
	})
	tt := myui.NewTester(app.View, 1040, 740)
	t.Cleanup(tt.Close)
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "book imported", func() bool { return tt.HasText("双章书") })
	if err := tt.Click("打开书籍:双章书"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "reader laid out", func() bool {
		return app.reader.currentLayout() != nil && len(app.reader.chapters.Peek()) >= 2
	})
	return app, tt
}

func TestReaderProgressSyncMenuAndOffline(t *testing.T) {
	dav := testserver.StartWebDAV("alice", "s3cr3t")
	defer dav.Close()
	dav.SetDir("/dav/legado/bookProgress")

	app, tt := openTwoChapterReader(t)
	book := app.reader.book.Peek()
	if book == nil {
		t.Fatal("expected open book in reader")
	}

	// Configure WebDAV via UI settings.
	_ = app.cfg.Store.SetSetting("web_dav_url", dav.URL+"/dav/")
	_ = app.cfg.Store.SetSetting("web_dav_account", "alice")
	_ = app.cfg.Store.SetSetting("webDavDir", "legado")
	_ = app.cfg.Engine.Host.Secrets.SetSecret("webdav_password", "s3cr3t")

	openProgressMenu := func() {
		t.Helper()
		if !app.reader.showMenu.Peek() {
			tt.ClickAt(tapPointForZone(clickZoneCenter, 1040, 740))
			waitUntil(t, tt, 2*time.Second, "reader menu", func() bool { return app.reader.showMenu.Peek() })
		}
		click(t, tt, "阅读更多选项")
		waitUntil(t, tt, 2*time.Second, "reader overflow", func() bool {
			return tt.HasText("上传当前进度") && tt.HasText("拉取云端进度")
		})
	}

	// Open reader menu and push current progress.
	openProgressMenu()
	click(t, tt, "上传当前进度")
	waitUntil(t, tt, 3*time.Second, "progress uploaded", func() bool {
		return len(dav.ListFiles()) > 0
	})

	// Server error (500) must not crash or block reader.
	dav.SetForceStatus(500)
	openProgressMenu()
	click(t, tt, "拉取云端进度")
	settle(tt)
	dav.SetForceStatus(0)

	// Out-of-bounds remote progress must be rejected cleanly.
	oobJSON, _ := json.Marshal(map[string]any{
		"name":            book.Name,
		"author":          book.Author,
		"durChapterIndex": 99,
		"durChapterPos":   0,
		"durChapterTime":  time.Now().UnixMilli(),
		"durChapterTitle": "不存在的章节",
	})
	dav.SetFile("/dav/legado/bookProgress/"+book.Name+"_"+book.Author+".json", oobJSON, time.Now())
	openProgressMenu()
	click(t, tt, "拉取云端进度")
	waitUntil(t, tt, 3*time.Second, "out of bounds notice", func() bool {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, "超出当前目录") {
				return true
			}
		}
		return false
	})

	// Put a remote progress ahead of local and pull.
	remoteJSON, _ := json.Marshal(map[string]any{
		"name":            book.Name,
		"author":          book.Author,
		"durChapterIndex": 1,
		"durChapterPos":   0,
		"durChapterTime":  time.Now().UnixMilli(),
		"durChapterTitle": "第二章 远行",
	})
	dav.SetFile("/dav/legado/bookProgress/"+book.Name+"_"+book.Author+".json", remoteJSON, time.Now())
	openProgressMenu()
	click(t, tt, "拉取云端进度")
	waitUntil(t, tt, 3*time.Second, "jumped to chapter 1", func() bool {
		return app.reader.chapterIdx.Peek() == 1
	})
	assertCleanTester(t, tt)
}

func TestBackupIgnoreLayoutUIAndRestoreReloadsGroups(t *testing.T) {
	zipPath := makeBackupZipFile(t, t.TempDir(), "android-groups.zip", map[string][]byte{
		"bookshelf.json": []byte(`[{"bookUrl":"http://127.0.0.1:9003/b1","name":"分组恢复书","author":"作者","type":8,"group":1}]`),
		"bookGroup.json": []byte(`[{"groupId":1,"groupName":"常看","order":1,"enableRefresh":true,"show":true,"bookSort":-1,"onlyUpdateRead":true}]`),
		"config.xml": []byte(`<map>
			<int name="bookshelfLayout" value="1" />
			<int name="bookshelfSort" value="2" />
		</map>`),
	})
	app, db, _, _ := newBackupTestApp(t, func(_ string, _ []string) ([]string, error) {
		return []string{zipPath}, nil
	})
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	tt.Scroll(myui.Point{X: 500, Y: 400}, 0, 700)
	settle(tt)
	click(t, tt, "恢复忽略项")
	waitUntil(t, tt, 2*time.Second, "ignore dialog", func() bool {
		return tt.HasText("忽略书架布局")
	})
	if tt.Checked("忽略书架布局") {
		t.Fatal("ignore bookshelf layout should default off")
	}
	click(t, tt, "忽略书架布局")
	if !tt.Checked("忽略书架布局") {
		t.Fatal("ignore bookshelf layout did not toggle on")
	}
	click(t, tt, "确定")
	waitUntil(t, tt, 2*time.Second, "ignore saved", func() bool {
		raw, ok, _ := db.Setting(backupIgnoreSettingKey)
		return ok && strings.Contains(raw, `"bookshelfLayout":true`)
	})
	if !app.backup.ignoreOptions().BookshelfLayout {
		t.Fatal("ignoreOptions did not reflect bookshelf layout checkbox")
	}

	click(t, tt, "从本地文件恢复")
	waitUntil(t, tt, 3*time.Second, "restore confirm", func() bool { return tt.HasText("确认恢复") })
	if !tt.HasText("书架布局") {
		t.Fatalf("confirm dialog ignore summary missing 书架布局: %q", tt.Texts())
	}
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 3*time.Second, "restored", func() bool {
		if b, _ := db.Book("http://127.0.0.1:9003/b1"); b == nil {
			return false
		}
		groups, _ := db.BookGroups()
		return findBookGroup(groups, 1) != nil
	})
	waitUntil(t, tt, 3*time.Second, "reload groups", func() bool {
		return findBookGroup(app.bookGroups.Peek(), 1) != nil
	})
	if p := app.prefs.Peek(); p.BookshelfLayout != 0 || p.BookshelfSort != 0 {
		t.Fatalf("ignored backup changed layout/sort: layout=%d sort=%d", p.BookshelfLayout, p.BookshelfSort)
	}
	// The restored custom group shows as a shelf tab after navigating back.
	click(t, tt, "返回设置")
	click(t, tt, "导航:书架")
	tt.Frame()
	if !tt.HasText("常看") {
		t.Fatalf("restored group tab missing: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestRestoreWritingCannotBeCancelled(t *testing.T) {
	zipPath := makeBackupZipFile(t, t.TempDir(), "cancel-restore.zip", map[string][]byte{
		"bookshelf.json": []byte(`[{"bookUrl":"http://127.0.0.1:9007/r1","name":"恢复完成的书","author":"丙","type":0}]`),
	})
	app, db, _, _ := newBackupTestApp(t, func(string, []string) ([]string, error) {
		return []string{zipPath}, nil
	})
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	waitUntil(t, tt, 2*time.Second, "backup screen", func() bool { return tt.HasText("保存并测试连接") })

	st := app.backup
	cancelLabel := locales.BackupCancelOpLabel()

	// A cancellable op (check/download) shows Cancel and cancelOp cancels it.
	_, cRun := st.startOp("检查中")
	tt.Frame()
	if _, ok := tt.Find(cancelLabel); !ok {
		t.Fatal("Cancel button missing for cancellable op")
	}
	st.cancelOp()
	tt.Frame()
	if st.busy.Peek() || st.status.Peek() != locales.BackupCanceled() {
		t.Fatalf("cancellable op did not cancel: busy=%v status=%q", st.busy.Peek(), st.status.Peek())
	}
	if _, ok := tt.Find(cancelLabel); ok {
		t.Fatal("Cancel button still shown after cancel")
	}
	_ = cRun

	// During the restore write phase, Cancel is hidden and cancelOp is a no-op.
	ctx, run := st.startOp(locales.BackupRestoring())
	st.restoring.Set(true)
	tt.Frame()
	if _, ok := tt.Find(cancelLabel); ok {
		t.Fatal("Cancel button must not be shown while restore writes the database")
	}
	st.cancelOp()
	if !st.busy.Peek() || st.runID != run || ctx.Err() != nil {
		t.Fatalf("cancelOp affected restore: busy=%v runID=%d/%d ctxErr=%v", st.busy.Peek(), st.runID, run, ctx.Err())
	}
	st.restoring.Set(false)
	st.finishOp(run)

	// Full UI flow: trigger Cancel after confirm and leave the screen while writing.
	click(t, tt, "从本地文件恢复")
	waitUntil(t, tt, 3*time.Second, "restore confirm", func() bool { return tt.HasText("确认恢复备份") })
	click(t, tt, "确认恢复")
	click(t, tt, "返回设置")
	waitUntil(t, tt, 20*time.Second, "restore finished", func() bool {
		return !st.busy.Peek() && !st.restoring.Peek()
	})
	if got := st.status.Peek(); got != locales.BackupRestored() {
		t.Fatalf("status after restore = %q, want %q", got, locales.BackupRestored())
	}
	found := false
	for _, b := range app.books.Peek() {
		if b.URL == "http://127.0.0.1:9007/r1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("shelf signal not reloaded after restore: %v", app.books.Peek())
	}
	if b, _ := db.Book("http://127.0.0.1:9007/r1"); b == nil {
		t.Fatal("restored book missing from database")
	}
	assertCleanTester(t, tt)
}

func TestRestoreReloadsShelfWhenAnotherOpSupersedesRun(t *testing.T) {
	books := make([]*model.Book, 300)
	for i := range books {
		books[i] = &model.Book{
			URL:  fmt.Sprintf("http://127.0.0.1:9010/b%d", i),
			Name: fmt.Sprintf("批量书%d", i), Author: "甲", Type: model.BookText,
		}
	}
	data, err := json.Marshal(books)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := makeBackupZipFile(t, t.TempDir(), "big.zip", map[string][]byte{"bookshelf.json": data})
	app, _, _, _ := newBackupTestApp(t, func(string, []string) ([]string, error) {
		return []string{zipPath}, nil
	})
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	click(t, tt, "从本地文件恢复")
	waitUntil(t, tt, 3*time.Second, "restore confirm", func() bool { return tt.HasText("确认恢复备份") })
	click(t, tt, "确认恢复")

	st := app.backup
	otherRun := uint64(0)
	waitUntil(t, tt, 20*time.Second, "restore finished after supersede", func() bool {
		if st.restoring.Peek() && otherRun == 0 {
			// Another op starts while Restore is mid-write: it must not cancel the
			// restore, and the restore's later success must still reload the shelf.
			_, otherRun = st.startOp("另一个任务")
		}
		return otherRun != 0 && !st.restoring.Peek()
	})
	if st.busy.Peek() != true {
		t.Fatal("restore completion must not clear the superseding op's busy state")
	}
	st.finishOp(otherRun)
	if st.status.Peek() != locales.BackupRestored() {
		t.Fatalf("status = %q, want restored message", st.status.Peek())
	}
	if len(app.books.Peek()) != 300 {
		t.Fatalf("shelf signal books = %d, want 300 reloaded", len(app.books.Peek()))
	}
}

func TestCancelRemoteBackupDownloadStillWorks(t *testing.T) {
	dav := testserver.StartWebDAV("alice", "s3cr3t")
	defer dav.Close()
	dav.SetDir("/dav/legado")

	app, db, _, _ := newBackupTestApp(t, nil)
	_ = db.SetSetting("web_dav_url", dav.URL+"/dav/")
	_ = db.SetSetting("web_dav_account", "alice")
	_ = db.SetSetting("webDavDir", "legado")
	_ = app.cfg.Engine.Host.Secrets.SetSecret("webdav_password", "s3cr3t")
	data, err := backup.Build(db, backup.BuildOptions{DeviceID: "dev1"})
	if err != nil {
		t.Fatal(err)
	}
	dav.SetFile("/dav/legado/backup-1.zip", data, time.Now())

	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	click(t, tt, "从 WebDAV 恢复")
	waitUntil(t, tt, 3*time.Second, "remote list", func() bool { return tt.HasText("backup-1.zip") })

	dav.SetDelay(2 * time.Second)
	defer dav.SetDelay(0)
	click(t, tt, "backup-1.zip")
	waitUntil(t, tt, 2*time.Second, "downloading busy", func() bool {
		tt.Frame()
		_, ok := tt.Find(locales.BackupCancelOpLabel())
		return app.backup.busy.Peek() && ok
	})
	click(t, tt, locales.BackupCancelOpLabel())
	if app.backup.busy.Peek() || app.backup.status.Peek() != locales.BackupCanceled() {
		t.Fatalf("download cancel failed: busy=%v status=%q", app.backup.busy.Peek(), app.backup.status.Peek())
	}
	time.Sleep(150 * time.Millisecond)
	settle(tt)
	if app.backup.confirmOpen.Peek() || app.backup.confirmData != nil {
		t.Fatal("canceled download still opened restore confirmation")
	}
	assertCleanTester(t, tt)
}

func TestRestoreFromLocalFilePicksOffUIGoroutineOnce(t *testing.T) {
	zipPath := makeBackupZipFile(t, t.TempDir(), "pick.zip", map[string][]byte{
		"bookshelf.json": []byte(`[{"bookUrl":"http://127.0.0.1:9011/p1","name":"选文件恢复书","author":"丁","type":0}]`),
	})
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	app, db, _, _ := newBackupTestApp(t, func(string, []string) ([]string, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return []string{zipPath}, nil
	})
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	click(t, tt, "从本地文件恢复") // returns promptly if PickFiles is not on the UI goroutine

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("PickFiles was not called in background")
	}
	// Second click while the picker is still open must not start another picker.
	settle(tt)
	app.backup.restoreFromLocalFile()
	time.Sleep(100 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("PickFiles called %d times while picker open, want 1", got)
	}
	close(release)
	waitUntil(t, tt, 3*time.Second, "confirm dialog", func() bool { return tt.HasText("确认恢复备份") })
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 3*time.Second, "book restored", func() bool {
		b, _ := db.Book("http://127.0.0.1:9011/p1")
		return b != nil
	})
	assertCleanTester(t, tt)
}

func TestFormatBackupMetaUsesGBSize(t *testing.T) {
	meta := formatBackupMeta(backup.RemoteFile{Size: 3 << 30})
	if !strings.Contains(meta, "3.00 GB") {
		t.Fatalf("formatBackupMeta size = %q, want GB", meta)
	}
}
