package backup_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"legado-mygo/core/backup"
)

func TestExportSettingsConfigXMLRoundTrip(t *testing.T) {
	s, _ := openTestStore(t)
	if err := s.SetSetting("exportCharset", "UTF-16"); err != nil {
		t.Fatal(err)
	}
	xmlIn := []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="exportCharset">GBK</string>
    <boolean name="exportUseReplace" value="false" />
    <boolean name="webDavCacheBackup" value="true" />
    <boolean name="exportNoChapterName" value="true" />
    <int name="exportType" value="1" />
    <string name="bookExportFileName">name + "_custom"</string>
    <string name="episodeExportFileName">"part" + epubIndex</string>
    <boolean name="enableCustomExport" value="true" />
</map>`)
	parsed, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlIn}))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:    "dev-1",
		SnapshotDir: filepath.Join(t.TempDir(), "backups"),
	}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	wantSettings := map[string]string{
		"exportCharset":         "GBK",
		"exportUseReplace":      "false",
		"webDavCacheBackup":     "true",
		"exportNoChapterName":   "true",
		"exportType":            "1",
		"bookExportFileName":    `name + "_custom"`,
		"episodeExportFileName": `"part" + epubIndex`,
		"enableCustomExport":    "true",
	}
	for k, want := range wantSettings {
		got, ok, err := s.Setting(k)
		if err != nil || !ok || got != want {
			t.Errorf("Setting(%q) = %q, %v, %v; want %q", k, got, ok, err, want)
		}
	}

	outData, err := backup.Build(s, backup.BuildOptions{DeviceID: "dev-1"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	outXML := string(readZipEntries(t, outData)["config.xml"])
	for _, want := range []string{
		`<string name="exportCharset">GBK</string>`,
		`<boolean name="exportUseReplace" value="false"`,
		`<boolean name="webDavCacheBackup" value="true"`,
		`<boolean name="exportNoChapterName" value="true"`,
		`<int name="exportType" value="1"`,
		`<string name="bookExportFileName">name + &#34;_custom&#34;</string>`,
		`<boolean name="enableCustomExport" value="true"`,
	} {
		if !strings.Contains(outXML, want) {
			t.Errorf("exported config.xml missing %q:\n%s", want, outXML)
		}
	}

	// Incoming config without export keys must leave existing settings untouched.
	parsed2, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": []byte(`<?xml version='1.0'?><map></map>`)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, parsed2, backup.RestoreOptions{
		DeviceID:    "dev-1",
		SnapshotDir: filepath.Join(t.TempDir(), "backups2"),
	}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Setting("exportCharset"); got != "GBK" {
		t.Errorf("missing exportCharset in incoming config overwrote local value: %q", got)
	}
}

func TestUploadBookExport(t *testing.T) {
	type reqRecord struct {
		method      string
		path        string
		contentType string
		length      int64
		user, pass  string
		okAuth      bool
		body        string
	}
	var mu sync.Mutex
	var reqs []reqRecord
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		u, p, ok := r.BasicAuth()
		mu.Lock()
		reqs = append(reqs, reqRecord{
			method: r.Method, path: r.URL.Path, contentType: r.Header.Get("Content-Type"),
			length: r.ContentLength, user: u, pass: p, okAuth: ok, body: string(body),
		})
		mu.Unlock()
		if r.Method == "MKCOL" {
			w.WriteHeader(http.StatusCreated)
			return
		}
		if r.URL.Query().Get("fail") == "1" || r.Header.Get("X-Fail") != "" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client, err := backup.NewWebDAVClient(backup.WebDAVConfig{
		URL: srv.URL + "/dav/", SubDir: "mydir", Account: "bob", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("书", 100)
	if err := client.UploadBookExport(context.Background(), "书名.epub", strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("UploadBookExport: %v", err)
	}
	mu.Lock()
	got := append([]reqRecord(nil), reqs...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("expected 2 MKCOL + 1 PUT, got %d: %+v", len(got), got)
	}
	if got[0].method != "MKCOL" || got[1].method != "MKCOL" {
		t.Fatalf("first requests must be MKCOL: %+v", got)
	}
	put := got[2]
	if put.method != "PUT" || put.path != "/dav/mydir/books/书名.epub" {
		t.Errorf("PUT path = %q (%s)", put.path, put.method)
	}
	if put.contentType != "application/epub+zip" || put.length != int64(len(content)) || put.body != content {
		t.Errorf("PUT content mismatch: ct=%q len=%d/%d", put.contentType, put.length, int64(len(content)))
	}
	if !put.okAuth || put.user != "bob" || put.pass != "secret" {
		t.Errorf("Basic auth missing on PUT: %+v", put)
	}

	// Invalid filenames are rejected before any network request.
	mu.Lock()
	before := len(reqs)
	mu.Unlock()
	for _, bad := range []string{"", "../x.txt", "a/b.txt", `a\b.txt`} {
		if err := client.UploadBookExport(context.Background(), bad, strings.NewReader("x"), 1); err == nil {
			t.Errorf("expected error for filename %q", bad)
		}
	}
	mu.Lock()
	after := len(reqs)
	mu.Unlock()
	if after != before {
		t.Errorf("invalid filename made %d HTTP requests", after-before)
	}
}
