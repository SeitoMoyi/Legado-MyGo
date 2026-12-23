package ui

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/internal/testserver"
	"legado-mygo/locales"
)

func openProgressSyncTestReader(t *testing.T) (*App, *myui.Tester, *testserver.FakeWebDAV, func() int) {
	t.Helper()
	dav := testserver.StartWebDAV("alice", "s3cr3t")
	t.Cleanup(dav.Close)
	dav.SetDir("/dav")
	dav.SetDir("/dav/legado/bookProgress")
	app, tt := openTwoChapterReader(t)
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
	t.Cleanup(func() { app.progressSync.cancelSession() })
	book := app.reader.book.Peek()
	return app, tt, dav, func() int {
		raw, ok := dav.File("/dav/legado/bookProgress/" + book.Name + "_" + book.Author + ".json")
		var p struct{ DurChapterIndex int }
		if !ok || json.Unmarshal(raw, &p) != nil {
			return -1
		}
		return p.DurChapterIndex
	}
}

func setRemoteProgress(t *testing.T, dav *testserver.FakeWebDAV, app *App, chapter, pos int) {
	t.Helper()
	book := app.reader.book.Peek()
	data, err := json.Marshal(backup.BookProgress{
		Name: book.Name, Author: book.Author,
		DurChapterIndex: chapter, DurChapterPos: pos,
		DurChapterTime: time.Now().UnixMilli(), DurChapterTitle: "云端章节",
	})
	if err != nil {
		t.Fatal(err)
	}
	dav.SetFile("/dav/legado/bookProgress/"+book.Name+"_"+book.Author+".json", data, time.Now())
}

func TestSyncOnOpenPlusUploadsLocalAheadAndRecordsSyncTime(t *testing.T) {
	app, tt, dav, cloud := openProgressSyncTestReader(t)
	if err := app.cfg.Store.SetSetting("syncBookProgressPlus", "true"); err != nil {
		t.Fatal(err)
	}
	app.reader.loadChapter(1, 4, false)
	app.progressSync.syncOnOpen()

	waitUntil(t, tt, 3*time.Second, "plus upload on open", func() bool {
		return cloud() == 1
	})
	waitUntil(t, tt, 2*time.Second, "last uploaded position recorded", func() bool {
		tt.Frame()
		return app.progressSync.hasLastUp && app.progressSync.lastUpIdx == 1 && app.progressSync.lastUpPos == 4
	})
	if b, _ := app.cfg.Store.Book(app.reader.book.Peek().URL); b == nil || b.SyncTime <= 0 {
		t.Fatalf("sync time not saved after upload: %+v", b)
	}
	if progressPuts(dav) != 1 {
		t.Fatalf("expected one upload on open, got %d", progressPuts(dav))
	}
}

func TestSyncOnOpenJumpsToNewerRemote(t *testing.T) {
	app, tt, dav, _ := openProgressSyncTestReader(t)
	setRemoteProgress(t, dav, app, 1, 2)

	app.progressSync.syncOnOpen()
	waitUntil(t, tt, 3*time.Second, "jump to newer remote chapter", func() bool {
		return app.reader.chapterIdx.Peek() == 1 && app.reader.charPos.Peek() == 2
	})
	if b, _ := app.cfg.Store.Book(app.reader.book.Peek().URL); b == nil || b.SyncTime <= 0 {
		t.Fatalf("sync time not saved after jump: %+v", b)
	}
}

func TestCheckSyncBidirectionalUploadAndStaleRun(t *testing.T) {
	app, tt, dav, cloud := openProgressSyncTestReader(t)
	app.reader.loadChapter(1, 7, false)
	setRemoteProgress(t, dav, app, 0, 0)

	run := app.progressSync.sessionRun
	app.progressSync.checkSyncBidirectional(run)
	waitUntil(t, tt, 3*time.Second, "bidirectional upload", func() bool { return cloud() == 1 })
	waitUntil(t, tt, 2*time.Second, "bidirectional recordUploaded", func() bool {
		tt.Frame()
		return app.progressSync.hasLastUp && app.progressSync.lastUpIdx == 1 && app.progressSync.lastUpPos == 7
	})

	// Remote moves ahead: plus is hardcoded on here, so a confirm dialog is requested.
	app.reader.loadChapter(0, 0, false)
	setRemoteProgress(t, dav, app, 1, 5)
	app.progressSync.checkSyncBidirectional(app.progressSync.sessionRun)
	waitUntil(t, tt, 3*time.Second, "confirm jump dialog", func() bool {
		return app.progressSync.confirmOpen.Peek() && app.progressSync.confirmAction == "jump"
	})
	app.progressSync.confirmOpen.Set(false)

	// A stale session run downloads and compares, but never applies its result.
	dav.ResetRequests()
	app.progressSync.checkSyncBidirectional(app.progressSync.sessionRun + 1)
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if app.progressSync.confirmOpen.Peek() {
		t.Fatal("stale run opened confirm dialog")
	}
}

func TestPushOnClosePlusKeepsNewerRemoteAndRetriesFailedPull(t *testing.T) {
	app, tt, dav, _ := openProgressSyncTestReader(t)
	if err := app.cfg.Store.SetSetting("syncBookProgressPlus", "true"); err != nil {
		t.Fatal(err)
	}
	setRemoteProgress(t, dav, app, 1, 0)

	app.progressSync.pushOnClose(2 * time.Second)
	app.uploads.Wait()
	tt.Frame()
	if n := progressPuts(dav); n != 0 {
		t.Fatalf("plus push overwrote newer remote progress (%d PUTs)", n)
	}

	// A failed download resets the dedup marker so the next close can push again.
	dav.SetForceStatus(500)
	app.progressSync.pushOnClose(2 * time.Second)
	app.uploads.Wait()
	dav.SetForceStatus(0)
	app.reader.loadChapter(1, 3, false)
	app.progressSync.pushOnClose(2 * time.Second)
	app.uploads.Wait()
	tt.Frame()
	if n := progressPuts(dav); n != 1 {
		t.Fatalf("expected retry push after failed pull to succeed once, got %d PUTs", n)
	}
}

func TestManualProgressSyncNotices(t *testing.T) {
	app, tt, dav, _ := openProgressSyncTestReader(t)

	if err := app.cfg.Store.SetSetting("syncBookProgress", "false"); err != nil {
		t.Fatal(err)
	}
	app.progressSync.pullManual()
	waitUntil(t, tt, 2*time.Second, "disabled pull toast", func() bool {
		return tt.HasText(locales.SyncNotEnabled())
	})
	app.progressSync.pushManual()
	waitUntil(t, tt, 2*time.Second, "disabled push toast", func() bool {
		return tt.HasText(locales.SyncNotEnabled())
	})

	if err := app.cfg.Store.SetSetting("syncBookProgress", "true"); err != nil {
		t.Fatal(err)
	}
	app.progressSync.pullManual()
	waitUntil(t, tt, 3*time.Second, "no cloud progress toast", func() bool {
		return tt.HasText(locales.SyncNoCloudProgress())
	})

	app.progressSync.pushManual()
	waitUntil(t, tt, 3*time.Second, "manual push success toast", func() bool {
		return tt.HasText(locales.SyncUploadSuccess())
	})
	if len(dav.ListFiles()) == 0 {
		t.Fatal("manual push uploaded no file")
	}
}
