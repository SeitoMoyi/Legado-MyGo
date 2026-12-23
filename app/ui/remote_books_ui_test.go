package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/remote"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
	"legado-mygo/locales"
)

func uiTestTXT(marker string) []byte {
	return []byte("第1章 开始\r\n正文第一段 " + marker + "。\r\n正文第二行。\r\n\r\n第2章 继续\r\n第二章内容 " + marker + "。\r\n")
}

func setupDefaultWebDAV(t *testing.T, app *App, db *store.Store, srv *testserver.FakeWebDAV) {
	t.Helper()
	if err := db.SetSetting(model.SettingWebDAVURL, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(model.SettingWebDAVAccount, srv.User); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(model.SettingWebDAVDir, "legado"); err != nil {
		t.Fatal(err)
	}
	if app.cfg.Engine.Host.Secrets == nil {
		t.Fatal("Engine.Host.Secrets is nil in test app")
	}
	if err := app.cfg.Engine.Host.Secrets.SetSecret(backup.WebDAVPasswordSecretKey, srv.Pass); err != nil {
		t.Fatal(err)
	}
}

func openRemoteViaShelfMenu(t *testing.T, tt *myui.Tester, app *App) {
	t.Helper()
	clickMenu(t, tt, locales.ShelfMoreOptions(), locales.RemoteMenuOpen())
	waitUntil(t, tt, 5*time.Second, "remote screen shown", func() bool {
		return app.screen.Peek() == ScreenRemoteBooks
	})
	settle(tt)
}

func TestRemoteBooksUIFolderSortFilterDownloadAndShelf(t *testing.T) {
	srv := testserver.StartWebDAV("u", "dav-pass-secret")
	defer srv.Close()

	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	srv.SetFile("/legado/books/a10.txt", uiTestTXT("a10"), base.Add(2*time.Hour))
	srv.SetFile("/legado/books/a2.txt", uiTestTXT("a2"), base.Add(time.Hour))
	specialName := "中文 #1%20 空格.txt"
	specialBody := uiTestTXT("special-body")
	srv.SetFile("/legado/books/"+specialName, specialBody, base.Add(3*time.Hour))
	srv.SetFile("/legado/books/notes.pdf", []byte("%PDF-not-a-book"), base)
	srv.SetFile("/legado/books/子文件夹 一/子书.txt", uiTestTXT("child"), base)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "remote-ui.db"), nil)
	app.cfg.UserDataDir = filepath.Join(t.TempDir(), "data")
	setupDefaultWebDAV(t, app, db, srv)

	tt := myui.NewTester(app.View, 360, 1000)
	t.Cleanup(tt.Close)

	openRemoteViaShelfMenu(t, tt, app)
	waitUntil(t, tt, 6*time.Second, "root books listed", func() bool {
		return !app.remote.loading.Peek() && len(app.remote.items.Peek()) == 4
	})
	if app.remote.loadErr.Peek() != "" {
		t.Fatalf("unexpected load error: %s", app.remote.loadErr.Peek())
	}
	if !tt.HasText(specialName) || tt.HasText("notes.pdf") {
		t.Fatalf("expected special txt and no pdf on screen: %q", tt.Texts())
	}
	// Default sort: folders first, then modified time descending.
	vis := app.remote.visibleItems()
	if len(vis) != 4 || !vis[0].IsDir || vis[1].Filename != specialName {
		t.Fatalf("default sort order = %+v", filenamesOf(vis))
	}

	// Sort by name (Android toggles ascending on key switch).
	clickMenu(t, tt, locales.RemoteMoreOptions(), locales.RemoteSortByName())
	vis = app.remote.visibleItems()
	if len(vis) != 4 || !vis[0].IsDir || vis[1].Filename != "a2.txt" || vis[2].Filename != "a10.txt" {
		t.Fatalf("name ascending order wrong: %+v", filenamesOf(vis))
	}
	if !tt.HasText(locales.RemoteSortAscBadge()) {
		t.Fatalf("sort badge does not show ascending: %q", tt.Texts())
	}
	clickMenu(t, tt, locales.RemoteMoreOptions(), locales.RemoteSortByName())
	if app.remote.sortAsc.Peek() {
		t.Fatal("second sortByName click should switch to descending")
	}

	// Filter by typed input.
	fill(t, tt, locales.RemoteFilterInputLabel(), "中文")
	waitUntil(t, tt, 2*time.Second, "filter narrows list", func() bool {
		v := app.remote.visibleItems()
		return len(v) == 1 && v[0].Filename == specialName
	})
	if tt.HasText("a10.txt") {
		t.Fatalf("filtered-out row still visible: %q", tt.Texts())
	}
	app.remote.query.Set("")
	settle(tt)

	// Open subfolder, check path, go up.
	click(t, tt, locales.RemoteOpenFolderA11y("子文件夹 一"))
	waitUntil(t, tt, 6*time.Second, "subfolder listed", func() bool {
		return !app.remote.loading.Peek() && len(app.remote.dirs.Peek()) == 1 && tt.HasExactText("books/子文件夹 一/")
	})
	if !tt.HasText("子书.txt") {
		t.Fatalf("child book missing in subfolder: %q", tt.Texts())
	}
	click(t, tt, locales.RemoteUpFolder())
	waitUntil(t, tt, 6*time.Second, "back at books root", func() bool {
		return !app.remote.loading.Peek() && len(app.remote.dirs.Peek()) == 0 && len(app.remote.items.Peek()) == 4
	})

	// Select two files and download them.
	click(t, tt, locales.RemoteToggleSelectA11y("a2.txt"))
	click(t, tt, locales.RemoteToggleSelectA11y(specialName))
	waitUntil(t, tt, 2*time.Second, "two selected", func() bool { return len(app.remote.selected.Peek()) == 2 })
	click(t, tt, locales.RemoteAddSelected(2))

	waitUntil(t, tt, 10*time.Second, "downloads imported and marked on shelf", func() bool {
		if app.remote.busy.Peek() || len(app.books.Peek()) != 2 || app.remote.loading.Peek() {
			return false
		}
		onShelf := 0
		for _, it := range app.remote.items.Peek() {
			if it != nil && it.OnShelf {
				onShelf++
			}
		}
		return onShelf == 2 && tt.HasText(locales.RemoteOnShelfBadge())
	})
	books, err := db.Books()
	if err != nil || len(books) != 2 {
		t.Fatalf("DB books = %d, err=%v", len(books), err)
	}
	foundSpecial := false
	for _, b := range books {
		if !local.IsLocal(b) {
			t.Fatalf("downloaded book is not local: %+v", b)
		}
		raw, id, ok := remote.ParseOrigin(b.Origin)
		if !ok || id != remote.DefaultServerID || !strings.HasPrefix(raw, srv.URL+"/legado/books/") {
			t.Fatalf("unexpected origin %q (raw=%q id=%d ok=%v)", b.Origin, raw, id, ok)
		}
		content, rerr := os.ReadFile(b.URL)
		if rerr != nil {
			t.Fatalf("local file missing %q: %v", b.URL, rerr)
		}
		if b.OriginName == specialName {
			foundSpecial = true
			if !bytes.Equal(content, specialBody) {
				t.Fatalf("special file bytes mismatch: %d vs %d", len(content), len(specialBody))
			}
		}
	}
	if !foundSpecial {
		t.Fatal("special named book not found in DB")
	}

	// Wide window layout and on-shelf open action.
	tt.Resize(900, 1000)
	settle(tt)
	click(t, tt, locales.RemoteOpenBookA11y("a2.txt"))
	waitUntil(t, tt, 5*time.Second, "on-shelf book opens detail", func() bool {
		return app.screen.Peek() == ScreenDetail
	})
	assertCleanTester(t, tt)
}

func TestRemoteBooksUIMissingFolderWrongPasswordAndUnconfigured(t *testing.T) {
	srv := testserver.StartWebDAV("u", "right-pass")
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "remote-err.db"), nil)
	app.cfg.UserDataDir = filepath.Join(t.TempDir(), "data")
	setupDefaultWebDAV(t, app, db, srv)

	tt := myui.NewTester(app.View, 360, 900)
	t.Cleanup(tt.Close)

	openRemoteViaShelfMenu(t, tt, app)
	waitUntil(t, tt, 6*time.Second, "missing books folder created and empty", func() bool {
		return !app.remote.loading.Peek() && app.remote.loadErr.Peek() == "" && len(app.remote.items.Peek()) == 0
	})
	if !srv.HasDir("/legado/books") || !tt.HasText(locales.RemoteEmptyFolder()) {
		t.Fatalf("expected books dir and empty state, HasDir=%v texts=%q", srv.HasDir("/legado/books"), tt.Texts())
	}

	// Wrong password surfaces localized 401 and never the password text.
	if err := app.cfg.Engine.Host.Secrets.SetSecret(backup.WebDAVPasswordSecretKey, "wrong-password-xyz"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, locales.RemoteRefresh())
	waitUntil(t, tt, 6*time.Second, "401 error shown", func() bool {
		return !app.remote.loading.Peek() && app.remote.loadErr.Peek() != ""
	})
	errText := app.remote.loadErr.Peek()
	if !strings.Contains(errText, "401") || strings.Contains(errText, "wrong-password-xyz") || strings.Contains(errText, "right-pass") {
		t.Fatalf("wrong password error = %q", errText)
	}

	// Unconfigured default WebDAV gives the settings hint, not an opaque error.
	_ = app.cfg.Engine.Host.Secrets.DeleteSecret(backup.WebDAVPasswordSecretKey)
	click(t, tt, locales.RemoteRefresh())
	waitUntil(t, tt, 4*time.Second, "unconfigured hint shown", func() bool {
		return app.remote.loadErr.Peek() == locales.ErrBackupWebDAVNotConfigured()
	})
	assertCleanTester(t, tt)
}

func TestRemoteServersUIAddSelectEditDeleteKeepsPasswordInSecrets(t *testing.T) {
	srv := testserver.StartWebDAV("cu", "custom-pass-111")
	defer srv.Close()
	srv.SetFile("/remote-dir/自定义书.txt", uiTestTXT("custom"), time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "servers-ui.db"), nil)
	app.cfg.UserDataDir = filepath.Join(t.TempDir(), "data")

	tt := myui.NewTester(app.View, 400, 1100)
	t.Cleanup(tt.Close)

	openRemoteViaShelfMenu(t, tt, app)
	click(t, tt, locales.RemoteServerConfig())
	waitUntil(t, tt, 3*time.Second, "servers dialog open", func() bool { return app.remote.serversOpen.Peek() })
	click(t, tt, locales.RemoteAddServer())
	waitUntil(t, tt, 3*time.Second, "add server dialog open", func() bool { return app.remote.editOpen.Peek() })

	fill(t, tt, locales.RemoteFieldServerName(), "我的服务器")
	fill(t, tt, locales.RemoteFieldServerURL(), srv.URL+"/remote-dir")
	fill(t, tt, locales.RemoteFieldServerUser(), "cu")
	fill(t, tt, locales.RemoteFieldServerPassword(), "custom-pass-111")
	click(t, tt, locales.RemoteSave())

	var savedID int64
	waitUntil(t, tt, 4*time.Second, "server saved to SQLite metadata", func() bool {
		list, err := remote.Servers(db)
		if err == nil && len(list) == 1 {
			savedID = list[0].ID
			return true
		}
		return false
	})
	sec := app.cfg.Engine.Host.Secrets
	if pw, ok := sec.Secret(remote.ServerSecretKey(savedID)); !ok || pw != "custom-pass-111" {
		t.Fatalf("password not stored in Secrets: ok=%v match=%v", ok, pw == "custom-pass-111")
	}
	rawSetting, _, _ := db.Setting("remote_servers_v1")
	if strings.Contains(rawSetting, "custom-pass-111") {
		t.Fatalf("password leaked into SQLite settings: %s", rawSetting)
	}

	// Select the custom server and list its root directly (no books/ appended).
	waitUntil(t, tt, 3*time.Second, "servers dialog reopened", func() bool { return app.remote.serversOpen.Peek() })
	click(t, tt, "我的服务器")
	waitUntil(t, tt, 6*time.Second, "custom root listed", func() bool {
		return app.remote.serverID.Peek() == savedID && !app.remote.loading.Peek() && len(app.remote.items.Peek()) == 1
	})
	if app.remote.loadErr.Peek() != "" {
		t.Fatalf("custom server load error: %s", app.remote.loadErr.Peek())
	}

	// Download from custom server records serverID in origin.
	click(t, tt, locales.RemoteToggleSelectA11y("自定义书.txt"))
	click(t, tt, locales.RemoteAddSelected(1))
	waitUntil(t, tt, 10*time.Second, "custom server book on shelf", func() bool {
		return !app.remote.busy.Peek() && len(app.books.Peek()) == 1
	})
	books, _ := db.Books()
	gotURL, gotID, ok := remote.ParseOrigin(books[0].Origin)
	if !ok || gotID != savedID || !strings.HasSuffix(gotURL, "%E8%87%AA%E5%AE%9A%E4%B9%89%E4%B9%A6.txt") {
		t.Fatalf("custom origin = %q (id=%d, ok=%v, url=%q)", books[0].Origin, gotID, ok, gotURL)
	}

	// Edit password, then save with blank password to keep it.
	click(t, tt, locales.RemoteServerConfig())
	waitUntil(t, tt, 3*time.Second, "servers dialog open again", func() bool { return app.remote.serversOpen.Peek() })
	click(t, tt, locales.RemoteEditServerA11y("我的服务器"))
	waitUntil(t, tt, 3*time.Second, "edit dialog open", func() bool { return app.remote.editOpen.Peek() })
	fill(t, tt, locales.RemoteFieldServerPassword(), "custom-pass-222")
	click(t, tt, locales.RemoteSave())
	waitUntil(t, tt, 4*time.Second, "password updated in Secrets", func() bool {
		pw, _ := sec.Secret(remote.ServerSecretKey(savedID))
		return pw == "custom-pass-222" && !app.remote.editOpen.Peek()
	})

	click(t, tt, locales.RemoteEditServerA11y("我的服务器"))
	waitUntil(t, tt, 3*time.Second, "edit dialog open for blank pw", func() bool { return app.remote.editOpen.Peek() })
	click(t, tt, locales.RemoteSave())
	waitUntil(t, tt, 4*time.Second, "blank password keeps saved secret", func() bool { return !app.remote.editOpen.Peek() })
	if pw, _ := sec.Secret(remote.ServerSecretKey(savedID)); pw != "custom-pass-222" {
		t.Fatalf("blank password changed secret to %q", pw)
	}

	// Delete server removes metadata, password, and resets selection.
	click(t, tt, locales.RemoteServerConfig())
	waitUntil(t, tt, 3*time.Second, "servers dialog open for delete", func() bool { return app.remote.serversOpen.Peek() })
	click(t, tt, locales.RemoteDeleteServerA11y("我的服务器"))
	waitUntil(t, tt, 3*time.Second, "delete confirm open", func() bool { return app.remote.delOpen.Peek() })
	click(t, tt, locales.ActionDelete())
	waitUntil(t, tt, 4*time.Second, "server deleted", func() bool {
		list, err := remote.Servers(db)
		return err == nil && len(list) == 0 && app.remote.serverID.Peek() == remote.DefaultServerID
	})
	if _, ok := sec.Secret(remote.ServerSecretKey(savedID)); ok {
		t.Fatal("deleted server password still in Secrets")
	}
	assertCleanTester(t, tt)
}

func TestRemoteDetailUIUploadAndUpdateFromRemote(t *testing.T) {
	srv := testserver.StartWebDAV("u", "p-secret")
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-remote.db"), nil)
	app.cfg.UserDataDir = filepath.Join(t.TempDir(), "data")
	setupDefaultWebDAV(t, app, db, srv)

	// Import a local TXT onto the shelf.
	localPath := filepath.Join(t.TempDir(), "本地上传书.txt")
	if err := os.WriteFile(localPath, uiTestTXT("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	book, _, err := local.ImportToStore(db, localPath)
	if err != nil {
		t.Fatalf("local import: %v", err)
	}
	book.OriginName = "本地上传书.txt"
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()

	tt := myui.NewTester(app.View, 420, 1000)
	t.Cleanup(tt.Close)
	app.openDetail(book, true)
	waitUntil(t, tt, 5*time.Second, "detail opened with chapters", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() && len(app.detailChapters.Peek()) >= 2
	})

	// Upload from detail menu.
	clickMenu(t, tt, locales.DetailMoreOptions(), locales.RemoteDetailUpload())
	waitUntil(t, tt, 3*time.Second, "upload confirm dialog", func() bool { return app.remote.upConfirmOpen.Peek() })
	click(t, tt, locales.RemoteDetailUploadConfirm())
	remoteFilePath := "/legado/books/本地上传书.txt"
	waitUntil(t, tt, 8*time.Second, "uploaded to default WebDAV books folder", func() bool {
		_, ok := srv.File(remoteFilePath)
		saved, _ := db.Book(book.URL)
		return ok && saved != nil && strings.HasPrefix(saved.Origin, remote.WebDavTag) && !app.remote.upBusy.Peek()
	})
	uploaded, _ := srv.File(remoteFilePath)
	if !bytes.Equal(uploaded, uiTestTXT("v1")) {
		t.Fatal("uploaded content differs from local file")
	}

	// Save reading progress and push a newer remote file with a third chapter.
	if err := db.SaveProgress(book.URL, 1, 7, "第2章 继续"); err != nil {
		t.Fatal(err)
	}
	newerTime := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	v2 := []byte("第1章 开始\r\n正文第一段 v2-updated。\r\n\r\n第2章 继续\r\n第二章内容 v2。\r\n\r\n第3章 新增\r\n第三章内容 v2。\r\n")
	srv.SetFile(remoteFilePath, v2, newerTime)

	clickMenu(t, tt, locales.DetailMoreOptions(), locales.RemoteDetailCheckUpdate())
	waitUntil(t, tt, 6*time.Second, "newer remote confirm dialog", func() bool {
		return app.remote.updConfirmOpen.Peek() && !app.remote.updBusy.Peek()
	})
	click(t, tt, locales.RemoteDetailUpdateConfirm())
	waitUntil(t, tt, 8*time.Second, "local file updated from remote", func() bool {
		content, rerr := os.ReadFile(book.URL)
		saved, _ := db.Book(book.URL)
		return rerr == nil && bytes.Equal(content, v2) && saved != nil && saved.LastCheckTime == newerTime.UnixMilli() && !app.remote.updBusy.Peek()
	})
	saved, _ := db.Book(book.URL)
	if saved.DurChapterIndex != 1 || saved.DurChapterPos != 7 {
		t.Fatalf("reading progress lost on remote update: idx=%d pos=%d", saved.DurChapterIndex, saved.DurChapterPos)
	}
	if _, _, ok := remote.ParseOrigin(saved.Origin); !ok {
		t.Fatalf("webDav origin lost after update: %q", saved.Origin)
	}
	waitUntil(t, tt, 5*time.Second, "detail chapters refreshed with new chapter", func() bool {
		for _, ch := range app.detailChapters.Peek() {
			if ch != nil && strings.Contains(ch.Title, "第3章 新增") {
				return true
			}
		}
		return false
	})

	// Remote deleted: check is non-destructive.
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/legado/books/"+url.PathEscape("本地上传书.txt"), nil)
	delReq.SetBasicAuth("u", "p-secret")
	delResp, derr := http.DefaultClient.Do(delReq)
	if derr != nil {
		t.Fatalf("DELETE remote file: %v", derr)
	}
	delResp.Body.Close()
	app.remote.checkDetailUpdate(book.URL)
	waitUntil(t, tt, 6*time.Second, "missing remote check finishes", func() bool {
		return !app.remote.updBusy.Peek() && tt.HasText(locales.RemoteDetailUpdateMissing())
	})
	if content, rerr := os.ReadFile(book.URL); rerr != nil || !bytes.Equal(content, v2) {
		t.Fatalf("local file touched when remote missing: err=%v", rerr)
	}
	if app.remote.updConfirmOpen.Peek() {
		t.Fatal("update confirm shown for missing remote file")
	}
	assertCleanTester(t, tt)
}

func filenamesOf(list []*remote.Book) []string {
	out := make([]string, 0, len(list))
	for _, b := range list {
		out = append(out, b.Filename)
	}
	return out
}

func TestRemoteBooksUICancelDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<d:multistatus xmlns:d="DAV:"><d:response><d:href>/legado/books/slow.txt</d:href><d:propstat><d:prop><d:getcontentlength>9000</d:getcontentlength><d:resourcetype/></d:prop></d:propstat></d:response></d:multistatus>`))
			return
		}
		w.Header().Set("Content-Length", "9000")
		_, _ = w.Write(make([]byte, 100))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "remote-cancel.db"), nil)
	app.cfg.UserDataDir = filepath.Join(t.TempDir(), "data")
	setupDefaultWebDAV(t, app, db, &testserver.FakeWebDAV{Server: srv, User: "u", Pass: "p"})
	tt := myui.NewTester(app.View, 412, 900)
	t.Cleanup(tt.Close)
	openRemoteViaShelfMenu(t, tt, app)
	waitUntil(t, tt, 5*time.Second, "books listed", func() bool { return len(app.remote.items.Peek()) == 1 })
	click(t, tt, locales.RemoteToggleSelectA11y("slow.txt"))
	click(t, tt, locales.RemoteAddSelected(1))
	waitUntil(t, tt, 5*time.Second, "download started", func() bool { return tt.HasText(locales.RemoteCancelDownload()) })
	click(t, tt, locales.RemoteCancelDownload())
	waitUntil(t, tt, 5*time.Second, "page usable again", func() bool {
		return !app.remote.busy.Peek() && !app.remote.showProgress.Peek() && !app.remote.loading.Peek()
	})
	if books, _ := db.Books(); len(books) != 0 {
		t.Fatalf("cancelled download added %d books", len(books))
	}
}
