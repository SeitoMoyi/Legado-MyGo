package backup_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"legado-mygo/core/backup"
	"legado-mygo/internal/testserver"
)

func newTestDAVClient(t *testing.T, url, user, pass, subDir string, timeout time.Duration) *backup.WebDAVClient {
	t.Helper()
	c, err := backup.NewWebDAVClient(backup.WebDAVConfig{
		URL:        url,
		Account:    user,
		Password:   pass,
		SubDir:     subDir,
		DeviceName: "LinuxBox",
		Timeout:    timeout,
		Dial:       testserver.LocalOnlyDialer,
	})
	if err != nil {
		t.Fatalf("NewWebDAVClient failed: %v", err)
	}
	return c
}

func TestNormalizeWebDAVURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"davs://dav.example.com/dav", "https://dav.example.com/dav/", false},
		{"dav://127.0.0.1:8080/dav/", "http://127.0.0.1:8080/dav/", false},
		{"ftp://example.com/dav", "", true},
		{"not-a-url", "", true},
	}
	for _, tc := range cases {
		got, err := backup.NormalizeWebDAVURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeWebDAVURL(%q) expected error", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("NormalizeWebDAVURL(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestBackupFileName(t *testing.T) {
	dt := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if got := backup.BackupFileName(dt, "My:PC/1*?", false); got != "backup2026-12-20-My_PC_1__.zip" {
		t.Fatalf("got %q", got)
	}
	if got := backup.BackupFileName(dt, "", false); got != "backup2026-12-20.zip" {
		t.Fatalf("got %q", got)
	}
	if got := backup.BackupFileName(dt, "LinuxBox", true); got != "backup.zip" {
		t.Fatalf("got %q", got)
	}
}

func TestWebDAVOperationsAndNamespaces(t *testing.T) {
	srv := testserver.StartWebDAV("alice", "s3cr3t")
	defer srv.Close()

	client := newTestDAVClient(t, srv.URL+"/dav/", "alice", "s3cr3t", "legado", 5*time.Second)
	srv.SetDir("/dav")

	ctx := context.Background()
	if err := client.EnsureDirs(ctx); err != nil {
		t.Fatalf("EnsureDirs failed: %v", err)
	}
	if !srv.HasDir("/dav/legado") || !srv.HasDir("/dav/legado/bookProgress") {
		t.Fatalf("expected /dav/legado and /dav/legado/bookProgress to be created")
	}

	payload := []byte("zip-bytes-1")
	if err := client.UploadBackup(ctx, "backup2026-12-19.zip", payload); err != nil {
		t.Fatalf("UploadBackup failed: %v", err)
	}
	if err := client.UploadBackup(ctx, "backup2026-12-20.zip", []byte("zip-bytes-2")); err != nil {
		t.Fatalf("UploadBackup 2 failed: %v", err)
	}
	// Non-backup file should be ignored in ListBackups.
	srv.SetFile("/dav/legado/notes.txt", []byte("ignore me"), time.Now())

	for _, ns := range []string{"D:", "d:", "DAV:", ""} {
		srv.SetXMLNamespace(ns)
		list, err := client.ListBackups(ctx)
		if err != nil {
			t.Fatalf("ListBackups(ns=%q) failed: %v", ns, err)
		}
		if len(list) != 2 || list[0].Name != "backup2026-12-20.zip" || list[1].Name != "backup2026-12-19.zip" {
			t.Fatalf("ListBackups(ns=%q) unexpected list: %+v", ns, list)
		}
	}

	got, err := client.DownloadBackup(ctx, "backup2026-12-19.zip")
	if err != nil {
		t.Fatalf("DownloadBackup failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch: %q", got)
	}
}

func TestWebDAVAuthFailureAndErrorMessages(t *testing.T) {
	srv := testserver.StartWebDAV("alice", "correct-password")
	defer srv.Close()
	srv.SetDir("/dav/legado")

	// 401 Wrong password — error must be Chinese and must NOT leak the password.
	badPass := "wrong-password-do-not-leak"
	c := newTestDAVClient(t, srv.URL+"/dav/", "alice", badPass, "legado", 5*time.Second)
	err := c.EnsureDirs(context.Background())
	if err == nil {
		t.Fatal("expected 401 error")
	}
	if !strings.Contains(err.Error(), "401") && !strings.Contains(err.Error(), "认证") {
		t.Errorf("expected Chinese 401 message, got %q", err.Error())
	}
	if strings.Contains(err.Error(), badPass) || strings.Contains(err.Error(), "Basic ") {
		t.Errorf("error message leaked credentials: %q", err.Error())
	}

	// 403, 404, 409, 503
	good := newTestDAVClient(t, srv.URL+"/dav/", "alice", "correct-password", "legado", 5*time.Second)
	for _, tc := range []struct {
		code int
		want string
	}{
		{403, "403"},
		{404, "404"},
		{409, "409"},
		{503, "503"},
	} {
		srv.SetForceStatus(tc.code)
		err := good.EnsureDirs(context.Background())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("status %d: expected error containing %q, got %v", tc.code, tc.want, err)
		}
	}
	srv.SetForceStatus(0)

	// Timeout
	srv.SetDelay(400 * time.Millisecond)
	fast := newTestDAVClient(t, srv.URL+"/dav/", "alice", "correct-password", "legado", 80*time.Millisecond)
	if err := fast.EnsureDirs(context.Background()); err == nil {
		t.Fatal("expected timeout error")
	}
	srv.SetDelay(0)

	// Missing parent dir (409) when /dav does not exist
	srv2 := testserver.StartWebDAV("alice", "correct-password")
	defer srv2.Close()
	cMissing := newTestDAVClient(t, srv2.URL+"/missing-parent/", "alice", "correct-password", "legado", 5*time.Second)
	if err := cMissing.EnsureDirs(context.Background()); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("expected 409 for missing parent dir, got %v", err)
	}

	// Disconnected / closed server
	srv2.Close()
	if err := cMissing.EnsureDirs(context.Background()); err == nil {
		t.Fatal("expected network error for closed server")
	}

	// Bad TLS certificate
	tlsSrv := testserver.StartWebDAVTLS("alice", "correct-password")
	defer tlsSrv.Close()
	tlsClient := newTestDAVClient(t, tlsSrv.URL+"/dav/", "alice", "correct-password", "legado", 5*time.Second)
	if err := tlsClient.EnsureDirs(context.Background()); err == nil || !strings.Contains(err.Error(), "证书") {
		t.Errorf("expected Chinese TLS cert error, got %v", err)
	}
}

func TestWebDAVCrossHostRedirectStripsAuth(t *testing.T) {
	var seenAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv := testserver.StartWebDAV("alice", "secret")
	defer srv.Close()
	srv.SetRedirectTo(target.URL + "/other")

	c := newTestDAVClient(t, srv.URL+"/dav/", "alice", "secret", "legado", 5*time.Second)
	_, _ = c.DownloadBackup(context.Background(), "backup2026-12-20.zip")
	if seenAuth != "" {
		t.Fatalf("cross-host redirect leaked Authorization header: %q", seenAuth)
	}
}

func TestUploadProgressMakesMissingFolder(t *testing.T) {
	srv := testserver.StartWebDAV("alice", "secret")
	defer srv.Close()
	srv.SetDir("/dav")
	c := newTestDAVClient(t, srv.URL+"/dav/", "alice", "secret", "legado", 5*time.Second)
	if err := c.UploadProgress(context.Background(), backup.BookProgress{Name: "书", Author: "甲", DurChapterIndex: 3}); err != nil {
		t.Fatal(err)
	}
	got, err := c.DownloadProgress(context.Background(), "书", "甲")
	if err != nil || got == nil || got.DurChapterIndex != 3 {
		t.Fatalf("progress = %+v, %v", got, err)
	}
}

func TestEnsureDirsNestedSegmentsHaveCleanPaths(t *testing.T) {
	srv := testserver.StartWebDAV("alice", "secret")
	defer srv.Close()
	srv.SetDir("/dav")

	subDir := "team/a b/100%目录"
	c := newTestDAVClient(t, srv.URL+"/dav/", "alice", "secret", subDir, 5*time.Second)
	if err := c.EnsureDirs(context.Background()); err != nil {
		t.Fatalf("EnsureDirs failed: %v", err)
	}

	want := []string{
		"/dav/team/",
		"/dav/team/a b/",
		"/dav/team/a b/100%目录/",
		"/dav/team/a b/100%目录/bookProgress/",
	}
	var got []string
	for _, req := range srv.Requests() {
		if req.Method == "MKCOL" {
			got = append(got, req.Path)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("MKCOL paths = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("MKCOL[%d] = %q, want %q (all: %q)", i, got[i], want[i], got)
		}
	}
	for _, dir := range want {
		if !srv.HasDir(dir) {
			t.Fatalf("expected directory %q to exist", dir)
		}
	}
}

func TestListBackupsPercentFileNameSingleUnescape(t *testing.T) {
	// Hrefs are percent-encoded once, as WebDAV servers send them.
	// backup%2520final.zip is the file named "backup%20final.zip" (literal percent).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/dav/legado/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat>
  </D:response>
  <D:response>
    <D:href>/dav/legado/backup%2520final.zip</D:href>
    <D:propstat><D:prop><D:resourcetype/><D:getcontentlength>10</D:getcontentlength></D:prop></D:propstat>
  </D:response>
  <D:response>
    <D:href>/dav/legado/backup100%25.zip</D:href>
    <D:propstat><D:prop><D:resourcetype/><D:getcontentlength>12</D:getcontentlength></D:prop></D:propstat>
  </D:response>
</D:multistatus>`))
	}))
	defer srv.Close()

	c := newTestDAVClient(t, srv.URL+"/dav/legado/", "alice", "secret", "legado", 5*time.Second)
	list, err := c.ListBackups(context.Background())
	if err != nil {
		t.Fatalf("ListBackups failed: %v", err)
	}
	byPath := map[string]backup.RemoteFile{}
	for _, f := range list {
		byPath[f.Path] = f
	}
	for _, tc := range [][2]string{
		{"/dav/legado/backup%20final.zip", "backup%20final.zip"},
		{"/dav/legado/backup100%.zip", "backup100%.zip"},
	} {
		f, ok := byPath[tc[0]]
		if !ok || f.Name != tc[1] {
			t.Fatalf("RemoteFile = %+v, found=%v, want Path=%q Name=%q (all: %+v)", f, ok, tc[0], tc[1], list)
		}
	}
}

func TestWebDAVRedirectLoopHasItsOwnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	c := newTestDAVClient(t, srv.URL+"/dav/", "u", "p", "legado", 5*time.Second)
	if _, err := c.ListBackups(context.Background()); !errors.Is(err, backup.ErrTooManyRedirects) {
		t.Fatalf("redirect loop error = %v, want ErrTooManyRedirects", err)
	}
}
