package remote

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

func openTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func configureDefaultWebDAV(t *testing.T, db *store.Store, sec host.Secrets, rawURL, user, pass string) {
	t.Helper()
	if err := db.SetSetting(model.SettingWebDAVURL, rawURL); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(model.SettingWebDAVAccount, user); err != nil {
		t.Fatal(err)
	}
	if err := sec.SetSecret(backup.WebDAVPasswordSecretKey, pass); err != nil {
		t.Fatal(err)
	}
}

func txtSample(marker string) []byte {
	return []byte("第1章 开始\r\n正文第一段 " + marker + "。\r\n正文第二行。\r\n\r\n第2章 继续\r\n第二章内容 " + marker + "。\r\n")
}

func TestOriginURLRoundTrip(t *testing.T) {
	u := "http://127.0.0.1:1234/legado/books/a%20b.txt"
	if got := OriginURL(u, DefaultServerID); got != "webDav::"+u {
		t.Fatalf("default origin = %q", got)
	}
	gotU, gotID, ok := ParseOrigin(OriginURL(u, DefaultServerID))
	if !ok || gotU != u || gotID != DefaultServerID {
		t.Fatalf("ParseOrigin default = %q, %d, %v", gotU, gotID, ok)
	}

	for _, raw := range []string{
		u,
		"https://host/dav/书 100% #2.txt",
		"https://host/dav/a,b{1}.txt",
		"https://host/dav/a, {\"not\": \"json\"}/b.txt",
	} {
		for _, id := range []int64{1234567890123, DefaultServerID} {
			origin := OriginURL(raw, id)
			gotU, gotID, ok := ParseOrigin(origin)
			if !ok || gotU != raw || gotID != id {
				t.Fatalf("roundtrip raw=%q id=%d: got %q %d %v", raw, id, gotU, gotID, ok)
			}
		}
	}
	if _, _, ok := ParseOrigin("loc_book"); ok {
		t.Fatal("loc_book parsed as webDav origin")
	}
	if got := CleanRemoteURL("webDav::https://h/a.txt, {\"serverID\": 5}"); got != "https://h/a.txt" {
		t.Fatalf("CleanRemoteURL = %q", got)
	}
}

func TestSortFilterAndMarkOnShelf(t *testing.T) {
	list := []*Book{
		{Filename: "b10.txt", Path: "http://x/b10.txt", LastModify: 100},
		{Filename: "b2.txt", Path: "http://h/dav/books/b2.txt", LastModify: 300},
		{Filename: "目录B", IsDir: true, LastModify: 10},
		{Filename: "目录A", IsDir: true, LastModify: 50},
		{Filename: "笔记.md", LastModify: 500},
	}
	nameAsc := SortBooks(list, SortName, true)
	for _, b := range nameAsc[:2] {
		if !b.IsDir {
			t.Fatalf("dirs must come first: %+v", b)
		}
	}
	var files []string
	for _, b := range nameAsc {
		if !b.IsDir {
			files = append(files, b.Filename)
		}
	}
	if strings.Join(files, ",") != "b2.txt,b10.txt,笔记.md" {
		t.Fatalf("name asc = %v", files)
	}
	timeDesc := SortBooks(list, SortTime, false)
	if !timeDesc[0].IsDir {
		t.Fatal("time sort must put dirs first")
	}

	q := FilterBooks(list, "b1")
	if len(q) != 1 || q[0].Filename != "b10.txt" {
		t.Fatalf("FilterBooks = %+v", q)
	}
	if len(FilterBooks(list, " ")) != len(list) {
		t.Fatal("blank query must keep all")
	}

	shelf := []*model.Book{
		{OriginName: "b10.txt", Origin: model.LocalOrigin},
		{OriginName: "other.txt", Origin: OriginURL("http://h/dav/books/b2.txt", DefaultServerID), Type: model.BookLocal},
	}
	MarkOnShelf(list, shelf)
	for _, b := range list {
		switch b.Filename {
		case "b10.txt", "b2.txt":
			if !b.OnShelf {
				t.Fatalf("%s should be on shelf", b.Filename)
			}
		default:
			if b.OnShelf {
				t.Fatalf("%s should not be on shelf", b.Filename)
			}
		}
	}
}

func TestServerCRUDKeepsPasswordsOutOfSQLiteAndBackups(t *testing.T) {
	db, dbPath := openTestStore(t)
	sec := &host.MemorySecrets{}
	const password = "top-secret-pw-9f8e7d6c"
	pw := password

	passthrough := []byte(`[{"name":"AndroidSrv","url":"https://android.example/dav"}]`)
	if err := db.ApplyBackup(func(tx *store.BackupTx) error {
		return tx.SetPassthrough("servers.json", passthrough)
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := SaveServer(db, nil, Server{URL: "http://127.0.0.1:19090/dav"}, &pw); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("nil secrets err = %v, want ErrSecretsUnavailable", err)
	}

	srv, err := SaveServer(db, sec, Server{Name: " 我的云盘 ", URL: "127.0.0.1:19090/dav", Username: "alice"}, &pw)
	// NormalizeWebDAVURL requires a scheme; retry with http scheme.
	if err == nil {
		t.Fatalf("expected URL without scheme to be rejected, got %+v", srv)
	}
	srv, err = SaveServer(db, sec, Server{Name: " 我的云盘 ", URL: "http://127.0.0.1:19090/dav", Username: "alice"}, &pw)
	if err != nil {
		t.Fatalf("SaveServer: %v", err)
	}
	if srv.ID <= 0 || srv.ID == DefaultServerID {
		t.Fatalf("assigned server ID = %d", srv.ID)
	}
	if srv.URL != "http://127.0.0.1:19090/dav/" {
		t.Fatalf("normalized URL = %q", srv.URL)
	}
	if got := ServerPassword(sec, srv.ID); got != password {
		t.Fatalf("secret in MemorySecrets = %q", got)
	}

	// Metadata edit with nil password keeps the existing secret.
	srv2, err := SaveServer(db, sec, Server{ID: srv.ID, Name: "改名", URL: srv.URL, Username: "bob"}, nil)
	if err != nil {
		t.Fatalf("edit SaveServer: %v", err)
	}
	if srv2.ID != srv.ID || srv2.Username != "bob" {
		t.Fatalf("edited server = %+v", srv2)
	}
	if got := ServerPassword(sec, srv.ID); got != password {
		t.Fatalf("nil password must keep secret, got %q", got)
	}

	// Selected server setting and passthrough integrity.
	if err := SetSelectedServerID(db, srv.ID); err != nil {
		t.Fatal(err)
	}
	if SelectedServerID(db) != srv.ID {
		t.Fatalf("SelectedServerID = %d", SelectedServerID(db))
	}
	gotPass, ok, err := db.Passthrough("servers.json")
	if err != nil || !ok || !bytes.Equal(gotPass, passthrough) {
		t.Fatalf("servers.json passthrough changed: %q %v %v", gotPass, ok, err)
	}

	// Password must not appear in settings JSON, backup zip, or the SQLite file.
	settings, err := db.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range settings {
		if strings.Contains(v, password) {
			t.Fatalf("password leaked in setting %s", k)
		}
	}
	zipBytes, err := backup.Build(db, backup.BuildOptions{DeviceID: "test"})
	if err != nil {
		t.Fatalf("backup.Build: %v", err)
	}
	if bytes.Contains(zipBytes, []byte(password)) {
		t.Fatal("password bytes found inside backup zip")
	}
	parsed, err := backup.Parse(zipBytes)
	if err != nil {
		t.Fatalf("backup.Parse: %v", err)
	}
	if !bytes.Equal(parsed.Passthrough["servers.json"], passthrough) {
		t.Fatal("backup zip lost servers.json passthrough")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if data, err := os.ReadFile(dbPath + suffix); err == nil {
			if bytes.Contains(data, []byte(password)) {
				t.Fatalf("password found in SQLite file %s", dbPath+suffix)
			}
		}
	}

	// DeleteServer clears secret and resets selected ID.
	// Reopen store on same path to call methods after close check.
	reopened, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := DeleteServer(reopened, sec, srv.ID); err != nil {
		t.Fatalf("DeleteServer: %v", err)
	}
	if _, ok := sec.Secret(ServerSecretKey(srv.ID)); ok {
		t.Fatal("server password still in Secrets after delete")
	}
	if SelectedServerID(reopened) != DefaultServerID {
		t.Fatalf("SelectedServerID after delete = %d, want -1", SelectedServerID(reopened))
	}
	if list, err := Servers(reopened); err != nil || len(list) != 0 {
		t.Fatalf("Servers after delete = %+v, %v", list, err)
	}
}

func TestListMissingFolderFormatsAndSpecialNames(t *testing.T) {
	srv := testserver.StartWebDAV("u", "p")
	defer srv.Close()

	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}
	configureDefaultWebDAV(t, db, sec, srv.URL, "u", "p")

	c, err := ClientForServer(db, sec, DefaultServerID, nil, 5*time.Second)
	if err != nil {
		t.Fatalf("ClientForServer: %v", err)
	}
	if c.RootURL != srv.URL+"/legado/books/" {
		t.Fatalf("default RootURL = %q", c.RootURL)
	}
	// books/ is absent on the server: List must create it or return empty, no error.
	ctx := context.Background()
	items, err := c.List(ctx, "")
	if err != nil {
		t.Fatalf("List on missing books folder: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected empty list, got %+v", items)
	}
	if !srv.HasDir("/legado/books") {
		t.Fatal("books directory was not created on WebDAV server")
	}

	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	srv.SetFile("/legado/books/b10.txt", txtSample("b10"), base.Add(time.Hour))
	srv.SetFile("/legado/books/b2.txt", txtSample("b2"), base)
	srv.SetFile("/legado/books/中文 100% #2.txt", txtSample("cn"), base.Add(2*time.Hour))
	srv.SetFile("/legado/books/子 目录 #1/内层 #2.txt", txtSample("inner"), base)
	srv.SetFile("/legado/books/movie.mp4", []byte("not a book"), base)
	srv.SetFile("/legado/books/cover.png", []byte("png"), base)

	c.RootURL = srv.URL + "/legado/books/"
	items, err = c.List(ctx, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// Expect 1 dir + 3 root txt files (mp4/png filtered by core/local).
	if len(items) != 4 {
		t.Fatalf("List len = %d, want 4: %+v", len(items), namesOf(items))
	}
	byName := map[string]*Book{}
	for _, b := range items {
		byName[b.Filename] = b
	}
	special := byName["中文 100% #2.txt"]
	if special == nil {
		t.Fatal("special-character filename missing from list")
	}
	if !strings.Contains(special.Path, "%23") || !strings.Contains(special.Path, "%25") || !strings.Contains(special.Path, "%20") {
		t.Fatalf("Path is not percent-escaped: %q", special.Path)
	}
	if strings.Contains(special.Path, "#") {
		t.Fatalf("Path contains raw '#' fragment marker: %q", special.Path)
	}
	dir := byName["子 目录 #1"]
	if dir == nil || !dir.IsDir {
		t.Fatalf("folder entry missing or not IsDir: %+v", dir)
	}
	sub, err := c.List(ctx, dir.Path)
	if err != nil {
		t.Fatalf("List subfolder: %v", err)
	}
	if len(sub) != 1 || sub[0].Filename != "内层 #2.txt" {
		t.Fatalf("subfolder list = %+v", namesOf(sub))
	}
	// Download the special file and verify exact bytes.
	dlPath, err := c.Download(ctx, special, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("Download special: %v", err)
	}
	data, err := os.ReadFile(dlPath)
	if err != nil || !bytes.Equal(data, txtSample("cn")) {
		t.Fatalf("downloaded bytes mismatch: %v", err)
	}
}

func namesOf(items []*Book) []string {
	out := make([]string, 0, len(items))
	for _, b := range items {
		out = append(out, b.Filename)
	}
	return out
}

func TestWrongPasswordAndUnconfiguredDefault(t *testing.T) {
	srv := testserver.StartWebDAV("u", "right-pass")
	defer srv.Close()
	srv.SetFile("/legado/books/a.txt", txtSample("a"), time.Now())

	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}
	configureDefaultWebDAV(t, db, sec, srv.URL, "u", "wrong-pass-secret")

	_, err := ClientForServer(db, sec, DefaultServerID, nil, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// ClientForServer builds from Secrets; wrong password saved in Secrets:
	c, err := ClientForServer(db, sec, DefaultServerID, nil, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.List(context.Background(), "")
	if err == nil {
		t.Fatal("wrong password should fail")
	}
	if strings.Contains(err.Error(), "wrong-pass-secret") {
		t.Fatalf("password leaked in error: %v", err)
	}
	var se *backup.WebDAVStatusError
	if !errors.As(err, &se) || se.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 WebDAVStatusError, got %T %v", err, err)
	}

	// Default WebDAV with empty password is ErrNotConfigured like Android.
	if err := sec.SetSecret(backup.WebDAVPasswordSecretKey, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ClientForServer(db, sec, DefaultServerID, nil, time.Second); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("empty password err = %v, want ErrNotConfigured", err)
	}
}

func TestDownloadSizeLimitCancelAndNoHalfFiles(t *testing.T) {
	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}

	// 1. Pre-check Content-Length size cap and streaming cap on custom server.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big.txt":
			// Chunked / unknown length stream larger than limit.
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			chunk := bytes.Repeat([]byte("x"), 16*1024)
			for i := 0; i < 16; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
			}
		case "/trickle.txt":
			w.Header().Set("Content-Length", "65536")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			for i := 0; i < 64; i++ {
				if _, err := w.Write(bytes.Repeat([]byte("a"), 1024)); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(20 * time.Millisecond)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer slowSrv.Close()

	srvCfg := Server{Name: "big", URL: slowSrv.URL, Username: "u"}
	pw := "p"
	saved, err := SaveServer(db, sec, srvCfg, &pw)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ClientForServer(db, sec, saved.ID, nil, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.MaxBytes = 32 * 1024
	destDir := t.TempDir()
	err = c.dav.DownloadFile(context.Background(), slowSrv.URL+"/big.txt", filepath.Join(destDir, "big.txt"), c.maxBytes(), nil)
	if !errors.Is(err, backup.ErrFileTooLarge) {
		t.Fatalf("big download err = %v, want ErrFileTooLarge", err)
	}

	// Pre-existing destination file must stay intact on cancel.
	preDest := filepath.Join(destDir, "trickle.txt")
	if err := os.WriteFile(preDest, []byte("OLD-CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	var progressCalls int32
	err = c.dav.DownloadFile(ctx, slowSrv.URL+"/trickle.txt", preDest, 1<<20, func(done, total int64) {
		atomic.AddInt32(&progressCalls, 1)
	})
	if err == nil {
		t.Fatal("trickle download should fail on timeout")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, backup.ErrWebDAVTimeout) {
		t.Fatalf("timeout err = %v", err)
	}
	if atomic.LoadInt32(&progressCalls) == 0 {
		t.Fatal("progress callback was never called")
	}
	after, _ := os.ReadFile(preDest)
	if string(after) != "OLD-CONTENT" {
		t.Fatalf("partial download clobbered existing file: %q", string(after))
	}
	entries, _ := os.ReadDir(destDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".webdav-dl-") || e.Name() == "big.txt" {
			t.Fatalf("leftover partial file in destDir: %s", e.Name())
		}
	}
}

func TestDownloadAndImportUploadAndUpdateFromRemote(t *testing.T) {
	srv := testserver.StartWebDAV("davuser", "davpass")
	defer srv.Close()
	t0 := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
	srv.SetFile("/legado/books/中文 #1%20.txt", txtSample("v1"), t0)
	_ = srv.ListFiles()

	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}
	configureDefaultWebDAV(t, db, sec, srv.URL, "davuser", "davpass")
	ctx := context.Background()
	userData := t.TempDir()

	c, err := ClientForServer(db, sec, DefaultServerID, nil, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	items, err := c.List(ctx, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("List = %+v, %v", namesOf(items), err)
	}
	rb := items[0]

	// No book directory configured -> clear error, never /tmp.
	if _, err := c.DownloadAndImport(ctx, db, rb, "", nil); !errors.Is(err, ErrNoBookDir) {
		t.Fatalf("empty userDataDir err = %v, want ErrNoBookDir", err)
	}

	book, err := c.DownloadAndImport(ctx, db, rb, userData, nil)
	if err != nil {
		t.Fatalf("DownloadAndImport: %v", err)
	}
	if book.Origin != "webDav::"+rb.Path {
		t.Fatalf("Origin = %q, want webDav::%s", book.Origin, rb.Path)
	}
	if !strings.HasPrefix(book.Origin, WebDavTag) || book.OriginName != rb.Filename || !local.IsLocal(book) {
		t.Fatalf("book not treated as local webDav book: origin=%q type=%d", book.Origin, book.Type)
	}
	if book.LastCheckTime != rb.LastModify {
		t.Fatalf("LastCheckTime = %d, want %d", book.LastCheckTime, rb.LastModify)
	}
	diskBytes, err := os.ReadFile(book.URL)
	if err != nil || !bytes.Equal(diskBytes, txtSample("v1")) {
		t.Fatalf("imported local file mismatch: %v", err)
	}

	// Simulate reading progress and update from remote newer version.
	if err := db.SaveProgress(book.URL, 1, 7, "第2章 继续"); err != nil {
		t.Fatal(err)
	}
	st, err := c.CheckUpdate(ctx, book)
	if err != nil || !st.Found || st.Newer {
		t.Fatalf("initial CheckUpdate = %+v, %v", st, err)
	}

	newerTime := t0.Add(2 * time.Hour)
	srv.SetFile("/legado/books/中文 #1%20.txt", txtSample("v2-newer"), newerTime)
	st, err = c.CheckUpdate(ctx, book)
	if err != nil || !st.Found || !st.Newer {
		t.Fatalf("newer CheckUpdate = %+v, %v", st, err)
	}
	changed, err := c.UpdateFromRemote(ctx, db, book.Clone(), nil)
	if err != nil || !changed {
		t.Fatalf("UpdateFromRemote = %v, %v", changed, err)
	}
	updatedDB, err := db.Book(book.URL)
	if err != nil || updatedDB == nil {
		t.Fatalf("book after update missing: %v", err)
	}
	if updatedDB.DurChapterIndex != 1 || updatedDB.DurChapterPos != 7 {
		t.Fatalf("reading progress lost after update: idx=%d pos=%d", updatedDB.DurChapterIndex, updatedDB.DurChapterPos)
	}
	if updatedDB.LastCheckTime != st.Remote.LastModify {
		t.Fatalf("LastCheckTime after update = %d, want %d", updatedDB.LastCheckTime, st.Remote.LastModify)
	}
	nb, _ := os.ReadFile(updatedDB.URL)
	if !strings.Contains(string(nb), "v2-newer") {
		t.Fatal("local file content was not updated")
	}
	// Running update again without newer remote is a no-op.
	changed, err = c.UpdateFromRemote(ctx, db, updatedDB.Clone(), nil)
	if err != nil || changed {
		t.Fatalf("second UpdateFromRemote should be no-op, got %v %v", changed, err)
	}

	// Remote missing -> Found false, no error, local file untouched.
	srv.SetForceStatus(http.StatusNotFound)
	st, err = c.CheckUpdate(ctx, updatedDB)
	srv.SetForceStatus(0)
	if err != nil || st.Found {
		t.Fatalf("missing remote CheckUpdate = %+v, %v", st, err)
	}
	// StatFile 404 returns (nil, nil) when server is up but file is gone.
	got, err := c.Get(ctx, rb.Path)
	if err != nil {
		t.Fatalf("Get missing file err: %v", err)
	}
	if got != nil {
		// File exists on server again only if not deleted; test real deletion:
		// (we never deleted it, just forced status above; do direct delete via URL path)
	}
	// Delete remote via HTTP DELETE through backup client? Use raw HTTP with basic auth.
	req, _ := http.NewRequest(http.MethodDelete, rb.Path, nil)
	req.SetBasicAuth("davuser", "davpass")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode >= 300 {
		t.Fatalf("delete remote: %v %v", resp, err)
	}
	resp.Body.Close()
	got, err = c.Get(ctx, rb.Path)
	if err != nil || got != nil {
		t.Fatalf("Get deleted file = %+v, %v; want nil,nil", got, err)
	}
	st, err = c.CheckUpdate(ctx, updatedDB)
	if err != nil || st.Found {
		t.Fatalf("CheckUpdate after delete = %+v, %v", st, err)
	}
	changed, err = c.UpdateFromRemote(ctx, db, updatedDB.Clone(), nil)
	if changed || err != nil {
		t.Fatalf("UpdateFromRemote on missing remote = %v, %v", changed, err)
	}

	// Upload a plain local book via default client: books/ exists, origin set without serverID.
	localPath := filepath.Join(t.TempDir(), "我的 本地.txt")
	if err := os.WriteFile(localPath, txtSample("upload"), 0o644); err != nil {
		t.Fatal(err)
	}
	lb, _, err := local.ImportToStore(db, localPath)
	if err != nil {
		t.Fatal(err)
	}
	upURL, err := c.UploadBook(ctx, db, lb.Clone(), nil)
	if err != nil {
		t.Fatalf("UploadBook default: %v", err)
	}
	if upURL != srv.URL+"/legado/books/"+"我的%20本地.txt" && !strings.HasPrefix(upURL, srv.URL+"/legado/books/") {
		t.Fatalf("unexpected putURL %q", upURL)
	}
	upData, ok := srv.File("/legado/books/我的 本地.txt")
	if !ok || !bytes.Equal(upData, txtSample("upload")) {
		t.Fatal("uploaded file content on server mismatch")
	}
	reloaded, err := db.Book(lb.URL)
	if err != nil || reloaded == nil || RemoteOriginOf(reloaded) == "" {
		t.Fatalf("uploaded book origin not persisted: %+v %v", reloaded, err)
	}
	if _, _, ok := ParseOrigin(reloaded.Origin); !ok {
		t.Fatalf("uploaded origin not webDav: %q", reloaded.Origin)
	}
	if u, id, _ := ParseOrigin(reloaded.Origin); id != DefaultServerID || u != upURL {
		t.Fatalf("default upload origin should omit serverID: %q", reloaded.Origin)
	}

	// Non-local book refused by UploadBook.
	webBook := &model.Book{URL: "https://novel.example/book/1", Origin: "https://novel.example", Type: model.BookText}
	if _, err := c.UploadBook(ctx, db, webBook, nil); !errors.Is(err, ErrNotLocalBook) {
		t.Fatalf("upload non-local err = %v, want ErrNotLocalBook", err)
	}

	// Traversal filename refused on DownloadAndImport and Download.
	if _, err := c.DownloadAndImport(ctx, db, &Book{Filename: "../evil.txt", Path: srv.URL + "/legado/books/x.txt"}, userData, nil); !errors.Is(err, ErrBadFileName) {
		t.Fatalf("traversal DownloadAndImport err = %v", err)
	}
	if _, err := c.Download(ctx, &Book{Filename: "a/b.txt", Path: "http://x/a"}, userData, nil); !errors.Is(err, ErrBadFileName) {
		t.Fatalf("slash Download err = %v", err)
	}
}

func TestCustomServerRootOriginAndClientForRemoteURL(t *testing.T) {
	srv1 := testserver.StartWebDAV("u1", "p1")
	defer srv1.Close()
	srv2 := testserver.StartWebDAV("u2", "p2")
	defer srv2.Close()

	base := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}
	// Default WebDAV is srv1; custom server root is srv2.URL + "/dav-root" (not /legado/books).
	configureDefaultWebDAV(t, db, sec, srv1.URL, "u1", "p1")

	custom, err := SaveServer(db, sec, Server{Name: "二号盘", URL: srv2.URL + "/dav-root", Username: "u2"}, ptrStr("p2"))
	if err != nil {
		t.Fatal(err)
	}
	srv2.SetFile("/dav-root/子文件夹 甲/书2.txt", txtSample("s2custom"), base)

	c, err := ClientForServer(db, sec, custom.ID, nil, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if c.RootURL != srv2.URL+"/dav-root/" {
		t.Fatalf("custom RootURL = %q", c.RootURL)
	}
	ctx := context.Background()
	roots, err := c.List(ctx, "")
	if err != nil || len(roots) != 1 || !roots[0].IsDir {
		t.Fatalf("custom root list = %+v, %v", namesOf(roots), err)
	}
	sub, err := c.List(ctx, roots[0].Path)
	if err != nil || len(sub) != 1 {
		t.Fatalf("custom sub list = %+v, %v", namesOf(sub), err)
	}
	rb := sub[0]
	b, err := c.DownloadAndImport(ctx, db, rb, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("custom DownloadAndImport: %v (rb=%+v, sub=%+v)", err, rb, namesOf(sub))
	}
	wantOrigin := "webDav::" + rb.Path + `,{"serverID":` + strconv.FormatInt(custom.ID, 10) + "}"
	if b.Origin != wantOrigin {
		t.Fatalf("custom Origin = %q, want %q", b.Origin, wantOrigin)
	}

	// ClientForRemoteURL picks the custom server credentials using serverID in origin.
	c2, err := ClientForRemoteURL(db, sec, b.Origin, nil, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c2.CheckUpdate(ctx, b)
	if err != nil || !st.Found {
		t.Fatalf("CheckUpdate via origin client = %+v, %v", st, err)
	}

	// Missing custom server ID gives ErrServerNotFound.
	if _, err := ClientForServer(db, sec, 99999999, nil, time.Second); !errors.Is(err, ErrServerNotFound) {
		t.Fatalf("unknown server err = %v, want ErrServerNotFound", err)
	}
}

func ptrStr(s string) *string { return &s }

func TestBadServerURLRejected(t *testing.T) {
	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}
	for _, u := range []string{"", "   ", "ftp://x/y", "not a url"} {
		if _, err := SaveServer(db, sec, Server{URL: u}, nil); err == nil {
			t.Fatalf("SaveServer accepted invalid URL %q", u)
		}
	}
	if _, err := NewClient(backup.WebDAVConfig{URL: "http://127.0.0.1:1/"}, "://bad-url", 1); err == nil {
		t.Fatal("NewClient accepted bad rootURL")
	}
}

// Origins come from restored backups, so their address may be anyone's server.
func TestPasswordStaysWithItsServer(t *testing.T) {
	var auth atomic.Value
	auth.Store("")
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(auth.Load().(string) + r.Header.Get("Authorization"))
		http.NotFound(w, r)
	}))
	defer other.Close()
	db, _ := openTestStore(t)
	sec := &host.MemorySecrets{}
	configureDefaultWebDAV(t, db, sec, "https://dav.example.com/", "u", "p")
	for _, origin := range []string{WebDavTag + other.URL + "/a.txt", WebDavTag + other.URL + `/a.txt,{"serverID":77}`} {
		c, err := ClientForRemoteURL(db, sec, origin, nil, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.CheckUpdate(context.Background(), &model.Book{Origin: origin}); err != nil {
			t.Fatal(err)
		}
	}
	if got := auth.Load(); got != "" {
		t.Fatalf("another server was sent %q", got)
	}
}

// A transfer may take longer than the limit as long as data keeps coming, and
// a file that is no book never replaces the one on the shelf.
func TestDownloadStallsAndBrokenFiles(t *testing.T) {
	stall := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad.epub" {
			_, _ = w.Write([]byte("<html>please log in</html>"))
			return
		}
		body := txtSample("slow")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		for i := 0; i < len(body); i += 16 {
			if r.URL.Path == "/stall.txt" && i > 0 {
				select {
				case <-stall:
				case <-r.Context().Done():
				}
				return
			}
			_, _ = w.Write(body[i:min(i+16, len(body))])
			w.(http.Flusher).Flush()
			time.Sleep(150 * time.Millisecond)
		}
	}))
	defer srv.Close()
	defer close(stall)
	db, _ := openTestStore(t)
	c, err := NewClient(backup.WebDAVConfig{URL: srv.URL, Timeout: 600 * time.Millisecond}, srv.URL, 5)
	if err != nil {
		t.Fatal(err)
	}
	ctx, dir := context.Background(), t.TempDir()
	start := time.Now()
	if _, err := c.DownloadAndImport(ctx, db, &Book{Filename: "slow.txt", Path: srv.URL + "/slow.txt"}, dir, nil); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 610*time.Millisecond {
		t.Fatalf("the slow download took only %v", took)
	}
	if _, err := c.DownloadAndImport(ctx, db, &Book{Filename: "stall.txt", Path: srv.URL + "/stall.txt"}, dir, nil); !errors.Is(err, backup.ErrWebDAVTimeout) {
		t.Fatalf("stalled download: %v", err)
	}
	if _, err := c.DownloadAndImport(ctx, db, &Book{Filename: "bad.epub", Path: srv.URL + "/bad.epub"}, dir, nil); err == nil {
		t.Fatal("a web page was imported as an EPUB")
	}
	good := filepath.Join(t.TempDir(), "good.epub")
	if err := os.WriteFile(good, []byte("the good copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.replaceBookFile(ctx, srv.URL+"/bad.epub", good, nil); err == nil {
		t.Fatal("a web page replaced a book")
	}
	if got, _ := os.ReadFile(good); string(got) != "the good copy" {
		t.Fatalf("book is now %q", got)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "books", "*"))
	if len(left) != 1 {
		t.Fatalf("failed downloads left folders behind: %v", left)
	}
}
