package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/internal/testserver"
)

// openSyncedReader opens a two-chapter book with WebDAV set up and no daily
// backup due.
func openSyncedReader(t *testing.T) (*App, *testserver.FakeWebDAV, func() int) {
	t.Helper()
	dav := testserver.StartWebDAV("alice", "s3cr3t")
	t.Cleanup(dav.Close)
	dav.SetDir("/dav")
	dav.SetDir("/dav/legado/bookProgress")
	app, _ := openTwoChapterReader(t)
	for k, v := range map[string]string{
		"web_dav_url": dav.URL + "/dav/", "web_dav_account": "alice", "webDavDir": "legado",
		"lastBackup": strconv.FormatInt(time.Now().UnixMilli(), 10),
	} {
		if err := app.cfg.Store.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.cfg.Engine.Host.Secrets.SetSecret("webdav_password", "s3cr3t"); err != nil {
		t.Fatal(err)
	}
	book := app.reader.book.Peek()
	return app, dav, func() int { // the chapter in the cloud, or -1
		raw, ok := dav.File("/dav/legado/bookProgress/" + book.Name + "_" + book.Author + ".json")
		var p struct{ DurChapterIndex int }
		if !ok || json.Unmarshal(raw, &p) != nil {
			return -1
		}
		return p.DurChapterIndex
	}
}

func progressPuts(dav *testserver.FakeWebDAV) (n int) {
	for _, r := range dav.Requests() {
		if r.Method == "PUT" && strings.Contains(r.Path, "bookProgress") {
			n++
		}
	}
	return n
}

func TestQuittingWaitsForProgressUpload(t *testing.T) {
	app, dav, cloud := openSyncedReader(t)
	app.reader.loadChapter(1, 0, false)
	dav.SetDelay(300 * time.Millisecond)

	// Closing the window and then quitting saves twice but sends once.
	app.SaveOnClose()
	app.SaveOnClose()
	app.FinishUploads()
	if got := cloud(); got != 1 {
		t.Fatalf("cloud chapter = %d after quitting, want 1", got)
	}
	if n := progressPuts(dav); n != 1 {
		t.Fatalf("progress sent %d times, want once", n)
	}
}

func TestQuittingDoesNotHangOnADeadServer(t *testing.T) {
	app, dav, _ := openSyncedReader(t)
	dav.SetDelay(4 * time.Second)
	start := time.Now()
	app.SaveOnClose()
	app.FinishUploads()
	if d := time.Since(start); d > exitWait+700*time.Millisecond {
		t.Fatalf("quitting took %v", d)
	}
}

func TestLeavingTheAppUploadsProgress(t *testing.T) {
	app, dav, cloud := openSyncedReader(t)
	app.reader.loadChapter(1, 0, false)
	app.SetAppActive(false)
	app.uploads.Wait()
	if got := cloud(); got != 1 {
		t.Fatalf("cloud chapter = %d after leaving the app, want 1", got)
	}
	if b, _ := app.cfg.Store.Book(app.reader.book.Peek().URL); b == nil || b.DurChapterIndex != 1 {
		t.Fatalf("progress not saved locally: %+v", b)
	}
	app.SetAppActive(true)
	app.SetAppActive(false)
	app.uploads.Wait()
	if n := progressPuts(dav); n != 1 {
		t.Fatalf("unchanged progress sent %d times, want once", n)
	}
	// A failed upload is tried again the next time.
	app.reader.loadChapter(0, 0, false)
	dav.SetForceStatus(500)
	app.SetAppActive(false)
	app.uploads.Wait()
	dav.SetForceStatus(0)
	app.SetAppActive(false)
	app.uploads.Wait()
	if got := cloud(); got != 0 {
		t.Fatalf("cloud chapter = %d after retry, want 0", got)
	}
}

func TestLeavingReaderRunsDailyBackup(t *testing.T) {
	app, dav, _ := openSyncedReader(t)
	if err := app.cfg.Store.SetSetting("lastBackup", "0"); err != nil {
		t.Fatal(err)
	}
	app.reader.closeReader()
	app.uploads.Wait()
	for _, f := range dav.ListFiles() {
		if strings.Contains(f, "/backup") && strings.HasSuffix(f, ".zip") {
			return
		}
	}
	t.Fatalf("no daily backup: %v", dav.ListFiles())
}

func TestQuittingAfterReadingKeepsRestoredProgress(t *testing.T) {
	app, dav, _ := openSyncedReader(t)
	url := app.reader.book.Peek().URL
	app.reader.closeReader()
	app.uploads.Wait()
	dav.ResetRequests()
	// A restore puts the book further on while it is not open.
	if err := app.cfg.Store.SaveProgress(url, 1, 5, "第二章 远行"); err != nil {
		t.Fatal(err)
	}
	app.SaveOnClose()
	app.FinishUploads()
	if b, _ := app.cfg.Store.Book(url); b.DurChapterIndex != 1 || b.DurChapterPos != 5 {
		t.Fatalf("quitting put back old progress: %d/%d", b.DurChapterIndex, b.DurChapterPos)
	}
	if n := progressPuts(dav); n != 0 {
		t.Fatalf("old progress was uploaded %d times", n)
	}
}

func TestSnapshotRestorePutsEverythingBack(t *testing.T) {
	zipPath := makeBackupZipFile(t, t.TempDir(), "wrong.zip", map[string][]byte{
		"bookshelf.json": []byte(`[{"bookUrl":"http://127.0.0.1:9002/w","name":"误恢复的书","author":"乙","type":8}]`),
		"config.xml":     []byte(`<map><string name="mygo_source_sort">{&quot;by&quot;:&quot;url&quot;,&quot;asc&quot;:false}</string></map>`),
	})
	app, db, _, dataDir := newBackupTestApp(t, func(string, []string) ([]string, error) { return []string{zipPath}, nil })
	if err := db.SaveBook(&model.Book{URL: "http://127.0.0.1:9001/k", Name: "原有的书", Author: "甲", Type: model.BookText}); err != nil {
		t.Fatal(err)
	}
	app.sourceManage.sortBy.Set("name")
	app.saveSourceSort()
	tt := myui.NewTester(app.View, 1000, 900)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:设置")
	click(t, tt, "打开备份与恢复")
	click(t, tt, "从本地文件恢复")
	waitUntil(t, tt, 3*time.Second, "confirm", func() bool { return tt.HasText("确认恢复备份") })
	if !tt.HasText("备份里没有的内容会保留") {
		t.Fatalf("ordinary restore does not say it merges: %q", tt.Texts())
	}
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 3*time.Second, "restored", func() bool {
		b, _ := db.Book("http://127.0.0.1:9002/w")
		return b != nil && app.sourceManage.sortBy.Peek() == "url" && !app.backup.busy.Peek()
	})

	snaps, err := os.ReadDir(filepath.Join(dataDir, "backups"))
	if err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots = %v, %v", snaps, err)
	}
	click(t, tt, "恢复本机快照")
	click(t, tt, snaps[0].Name())
	waitUntil(t, tt, 3*time.Second, "snapshot confirm", func() bool { return tt.HasText("之后新增的内容会被移除") })
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 3*time.Second, "undone", func() bool {
		b, _ := db.Book("http://127.0.0.1:9002/w")
		return b == nil && app.sourceManage.sortBy.Peek() == "name" && !app.backup.busy.Peek()
	})
	if b, _ := db.Book("http://127.0.0.1:9001/k"); b == nil {
		t.Fatal("the original book is gone")
	}
	assertCleanTester(t, tt)
}

func TestFailedDailyBackupIsShownUntilOneSucceeds(t *testing.T) {
	app, dav, _ := openSyncedReader(t)
	tt := myui.NewTester(app.View, 1040, 1600) // tall: every settings row in view
	t.Cleanup(tt.Close)
	app.backup.loadFromStore() // the account was set behind the page's back
	settle(tt)
	if err := app.cfg.Store.SetSetting("lastBackup", "0"); err != nil {
		t.Fatal(err)
	}
	warned := func() bool {
		for _, s := range tt.Texts() {
			if strings.Contains(s, "自动备份失败") {
				return true
			}
		}
		return false
	}

	dav.SetForceStatus(500)
	app.reader.closeReader()
	app.uploads.Wait()
	waitUntil(t, tt, 3*time.Second, "warning after leaving the book", warned)
	app.context().CloseToast("")
	click(t, tt, "导航:设置")
	waitUntil(t, tt, 3*time.Second, "warning in settings", warned)
	click(t, tt, "打开备份与恢复")
	waitUntil(t, tt, 3*time.Second, "warning on the backup page", warned)

	dav.SetForceStatus(0)
	click(t, tt, "备份到 WebDAV")
	waitUntil(t, tt, 5*time.Second, "warning gone after a good backup", func() bool {
		return !app.backup.busy.Peek() && !warned()
	})
	if v, _, _ := app.cfg.Store.Setting(backupAutoErrorKey); v != "" {
		t.Fatalf("the error is still stored: %q", v)
	}
	assertCleanTester(t, tt)
}

func TestDailyBackupFailingWhileQuittingShowsAtNextLaunch(t *testing.T) {
	app, dav, _ := openSyncedReader(t)
	if err := app.cfg.Store.SetSetting("lastBackup", "0"); err != nil {
		t.Fatal(err)
	}
	dav.SetForceStatus(500)
	app.SaveOnClose()
	app.FinishUploads()

	next := New(app.cfg)
	tt := myui.NewTester(next.View, 1040, 740)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 3*time.Second, "warning at the next launch", func() bool {
		for _, s := range tt.Texts() {
			if strings.Contains(s, "自动备份失败") {
				return true
			}
		}
		return false
	})
}
