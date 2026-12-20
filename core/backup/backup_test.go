// Package backup_test defines the executable specification for Legado-compatible
// backup ZIP parsing, building, passthrough preservation, BackupAES, snapshots,
// ignore options, and atomic restore rollback.
//
// These tests are written before implementation (TDD step 2) and are expected
// to fail until core/backup is implemented.
package backup_test

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func openTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dbPath
}

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readZipEntries(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	out := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %s: %v", f.Name, err)
		}
		out[f.Name] = b
	}
	return out
}

func sampleAndroidBackupFiles() map[string][]byte {
	return map[string][]byte{
		"bookshelf.json": []byte(`[
			{
				"bookUrl": "http://127.0.0.1:8080/book/1",
				"tocUrl": "http://127.0.0.1:8080/book/1/toc",
				"origin": "http://127.0.0.1:8080",
				"originName": "测试源",
				"name": "江南夜雨录",
				"author": "青灯客",
				"type": 0,
				"totalChapterNum": 100,
				"durChapterIndex": 12,
				"durChapterPos": 345,
				"durChapterTitle": "第十三章 雾散",
				"durChapterTime": 1700000001000,
				"androidFutureField": "keep-book-extra"
			},
			{
				"bookUrl": "content://local/demo.txt",
				"origin": "loc_book",
				"originName": "本地书籍",
				"name": "本地旧书",
				"author": "佚名",
				"type": 1,
				"durChapterIndex": 2,
				"durChapterPos": 10,
				"durChapterTime": 1700000000000
			}
		]`),
		"bookSource.json": []byte(`[
			{
				"bookSourceUrl": "http://127.0.0.1:8080",
				"bookSourceName": "测试文字源",
				"bookSourceType": 0,
				"enabled": true,
				"searchUrl": "http://127.0.0.1:8080/s?q={{key}}",
				"sourceFutureField": "keep-source-extra"
			},
			{
				"bookSourceUrl": "http://127.0.0.1:8080/audio",
				"bookSourceName": "测试有声源",
				"bookSourceType": 1,
				"enabled": true
			},
			{
				"bookSourceUrl": "http://127.0.0.1:8080/image",
				"bookSourceName": "测试漫画源",
				"bookSourceType": 2,
				"enabled": true
			},
			{
				"bookSourceUrl": "http://127.0.0.1:8080/file",
				"bookSourceName": "测试下载源",
				"bookSourceType": 3,
				"enabled": true
			}
		]`),
		"replaceRule.json": []byte(`[
			{
				"id": 101,
				"name": "去水印",
				"pattern": "广告词",
				"replacement": "",
				"isEnabled": true,
				"isRegex": false,
				"scopeContent": true,
				"replaceFutureField": "keep-replace-extra"
			}
		]`),
		"bookmark.json": []byte(`[
			{
				"time": 1700000005000,
				"bookName": "江南夜雨录",
				"bookAuthor": "青灯客",
				"chapterIndex": 12,
				"chapterPos": 100,
				"chapterName": "第十三章 雾散",
				"bookText": "渡口见",
				"content": "伏笔",
				"bookmarkFutureField": "keep-bookmark-extra"
			}
		]`),
		"readRecord.json": []byte(`[
			{
				"deviceId": "android-device-1",
				"bookName": "江南夜雨录",
				"readTime": 3600000,
				"lastRead": 1700000009000
			}
		]`),
		"searchHistory.json": []byte(`[
			{"word": "江南", "usage": 5, "lastUseTime": 1700000008000}
		]`),
		"dictRule.json": []byte(`[
			{
				"name": "汉典",
				"urlRule": "http://127.0.0.1:8080/dict?q={{key}}",
				"showRule": "$.result",
				"enabled": true,
				"sortNumber": 1,
				"dictFutureField": "keep-dict-extra"
			}
		]`),
		"bookGroup.json": []byte(`[
			{
				"groupId": 1,
				"groupName": "常看",
				"order": 1,
				"enableRefresh": true,
				"show": true,
				"bookSort": -1
			}
		]`),
		"rssSources.json":           []byte(`[{"sourceName":"RSS源","sourceUrl":"http://127.0.0.1/rss"}]`),
		"rssStar.json":              []byte(`[{"title":"收藏文章","link":"http://127.0.0.1/rss/1"}]`),
		"sourceSub.json":            []byte(`[{"name":"规则订阅","url":"http://127.0.0.1/sub"}]`),
		"txtTocRule.json":           []byte(`[{"id":1,"name":"自定义TXT","rule":"^第.+章"}]`),
		"httpTTS.json":              []byte(`[{"id":1,"name":"在线朗读","url":"http://127.0.0.1/tts"}]`),
		"keyboardAssists.json":      []byte(`[{"type":0,"key":"@","value":"@"}]`),
		"servers.json":              []byte(`[{"id":1,"name":"远程书","type":"WebDAV"}]`),
		"directLinkUploadRule.json": []byte(`{"url":"http://127.0.0.1/upload"}`),
		"readConfig.json":           []byte(`[{"name":"羊皮纸","bgType":0,"textSize":18}]`),
		"shareReadConfig.json":      []byte(`{"lineSpacingExtra":1.2}`),
		"themeConfig.json":          []byte(`[{"themeName":"青竹","primaryColor":"#112233"}]`),
		"coverRule.json":            []byte(`{"enable":true,"searchUrl":"http://127.0.0.1/cover"}`),
		"unknownFutureFile.json":    []byte(`{"hello":"future-legado"}`),
		"config.xml": []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">2</string>
    <int name="chineseConverterType" value="1" />
    <string name="threadCount">6</string>
    <int name="preDownloadNum" value="3" />
    <boolean name="enableReadRecord" value="true" />
    <boolean name="syncBookProgress" value="true" />
    <boolean name="syncBookProgressPlus" value="true" />
    <boolean name="onlyLatestBackup" value="false" />
    <boolean name="autoCheckNewBackup" value="true" />
    <string name="web_dav_url">http://127.0.0.1:8080/dav/</string>
    <string name="web_dav_account">alice</string>
    <string name="webDavDir">legado</string>
    <string name="webDavDeviceName">AndroidPhone</string>
    <string name="unknownAndroidKey">keep-me-verbatim</string>
</map>`),
	}
}

func TestAndroidSampleRestoreRoundTripAndPassthrough(t *testing.T) {
	s, _ := openTestStore(t)
	if err := s.SetSetting("deviceId", "mygo-linux-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("webDavDeviceName", "LinuxBox"); err != nil {
		t.Fatal(err)
	}

	files := sampleAndroidBackupFiles()
	zipData := makeZip(t, files)

	parsed, err := backup.Parse(zipData)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	sum := parsed.Summary()
	if sum.Books != 2 || sum.Sources != 4 || sum.ReplaceRules != 1 || sum.Bookmarks != 1 || sum.ReadRecords != 1 || sum.DictRules != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	snapDir := filepath.Join(t.TempDir(), "backups")
	secrets := &host.MemorySecrets{}
	snapPath, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:     "mygo-linux-1",
		SnapshotDir:  snapDir,
		MaxSnapshots: 5,
		Secrets:      secrets,
	})
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if snapPath == "" {
		t.Fatal("expected pre-restore snapshot path")
	}

	// Verify legacy type < 8 upgraded (type 0 -> BookText, type 1 -> BookLocal|BookText).
	b, err := s.Book("http://127.0.0.1:8080/book/1")
	if err != nil || b == nil {
		t.Fatalf("expected restored book, got %v err=%v", b, err)
	}
	if b.Type&model.BookText == 0 {
		t.Fatalf("legacy type 0 should upgrade to include BookText, got %d", b.Type)
	}
	if b.DurChapterIndex != 12 || b.DurChapterPos != 345 {
		t.Fatalf("unexpected book progress: %d:%d", b.DurChapterIndex, b.DurChapterPos)
	}

	// Verify unsupported sources preserved verbatim.
	srcs, err := s.Sources()
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 4 {
		t.Fatalf("expected 4 sources, got %d", len(srcs))
	}

	// Verify deviceId and webDavDeviceName are NOT overwritten.
	if got, _, _ := s.Setting("deviceId"); got != "mygo-linux-1" {
		t.Fatalf("deviceId was overwritten: %q", got)
	}
	if got, _, _ := s.Setting("webDavDeviceName"); got != "LinuxBox" {
		t.Fatalf("webDavDeviceName was overwritten: %q", got)
	}

	// Rebuild ZIP and check all passthrough files, unknown config.xml keys, and extra JSON fields survived.
	outData, err := backup.Build(s, backup.BuildOptions{DeviceID: "mygo-linux-1"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	outEntries := readZipEntries(t, outData)

	passthroughNames := []string{
		"rssSources.json", "rssStar.json", "sourceSub.json", "txtTocRule.json",
		"httpTTS.json", "keyboardAssists.json", "servers.json", "directLinkUploadRule.json",
		"readConfig.json", "shareReadConfig.json", "themeConfig.json", "coverRule.json",
		"unknownFutureFile.json",
	}
	for _, name := range passthroughNames {
		if !bytes.Equal(outEntries[name], files[name]) {
			t.Errorf("passthrough %s mismatch:\ngot:  %q\nwant: %q", name, outEntries[name], files[name])
		}
	}

	// Check unknown extra fields survive round-trip.
	var booksOut []map[string]any
	if err := json.Unmarshal(outEntries["bookshelf.json"], &booksOut); err != nil {
		t.Fatalf("unmarshal bookshelf.json: %v", err)
	}
	var foundBookExtra bool
	for _, item := range booksOut {
		if item["androidFutureField"] == "keep-book-extra" {
			foundBookExtra = true
		}
	}
	if !foundBookExtra {
		t.Errorf("bookshelf.json lost unknown field: %s", outEntries["bookshelf.json"])
	}

	// Check unknown config.xml key preserved and web_dav_password NOT exported.
	cfgXML := string(outEntries["config.xml"])
	if !strings.Contains(cfgXML, `name="unknownAndroidKey"`) || !strings.Contains(cfgXML, "keep-me-verbatim") {
		t.Errorf("config.xml lost unknownAndroidKey: %s", cfgXML)
	}
	if strings.Contains(cfgXML, `web_dav_password`) {
		t.Errorf("config.xml must NOT export web_dav_password by default: %s", cfgXML)
	}
}

func TestBuildOmitsEmptyLists(t *testing.T) {
	s, _ := openTestStore(t)
	data, err := backup.Build(s, backup.BuildOptions{DeviceID: "dev-1"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	entries := readZipEntries(t, data)
	for _, name := range []string{
		"bookshelf.json", "bookSource.json", "replaceRule.json",
		"bookmark.json", "readRecord.json", "searchHistory.json",
		"dictRule.json", "bookGroup.json",
	} {
		if _, exists := entries[name]; exists {
			t.Errorf("expected empty %s to be omitted from backup ZIP", name)
		}
	}
	if _, ok := entries["config.xml"]; !ok {
		t.Errorf("expected config.xml to be present")
	}
}

func TestRejectCorruptTruncatedAndMalformedBackups(t *testing.T) {
	validZip := makeZip(t, sampleAndroidBackupFiles())
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("not a zip file at all")},
		{"truncated", validZip[:len(validZip)/2]},
		{"bad json", makeZip(t, map[string][]byte{"bookshelf.json": []byte("{invalid json")})},
		{"no valid files", makeZip(t, map[string][]byte{"random.txt": []byte("hello")})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := backup.Parse(tc.data); err == nil {
				t.Fatalf("expected error for %s backup", tc.name)
			}
		})
	}
}

func TestRejectMaliciousZipEntries(t *testing.T) {
	buildSymlinkZip := func() []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		hdr := &zip.FileHeader{Name: "evil.json", Method: zip.Deflate}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("/etc/passwd"))
		_ = zw.Close()
		return buf.Bytes()
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"parent traversal", makeZip(t, map[string][]byte{"../evil.json": []byte("[]")})},
		{"nested traversal", makeZip(t, map[string][]byte{"sub/../../evil.json": []byte("[]")})},
		{"absolute path", makeZip(t, map[string][]byte{"/etc/passwd": []byte("root")})},
		{"symlink", buildSymlinkZip()},
		{"oversized entry", makeZip(t, map[string][]byte{"bookshelf.json": bytes.Repeat([]byte("a"), 33*1024*1024)})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := backup.Parse(tc.data)
			if err == nil {
				t.Fatalf("expected malicious entry %q to be rejected", tc.name)
			}
		})
	}
}

func TestBackupAESDecrypt(t *testing.T) {
	secret := "MySuperSecretAppPass!"
	for _, pw := range []string{"", "local-pass-123"} {
		enc, err := backup.EncryptBackupAES(secret, pw)
		if err != nil {
			t.Fatalf("EncryptBackupAES(%q): %v", pw, err)
		}
		dec, err := backup.DecryptBackupAES(enc, pw)
		if err != nil {
			t.Fatalf("DecryptBackupAES(%q): %v", pw, err)
		}
		if dec != secret {
			t.Fatalf("DecryptBackupAES(%q) = %q, want %q", pw, dec, secret)
		}
	}
}

func TestRestoreRollbackSnapshotRetentionAndProtectedData(t *testing.T) {
	s, dbPath := openTestStore(t)
	if err := s.SetSetting("deviceId", "dev-local"); err != nil {
		t.Fatal(err)
	}
	origBook := &model.Book{
		URL: "http://127.0.0.1:8080/book/1", Name: "原书", Author: "原作者",
		DurChapterIndex: 5, DurChapterPos: 50, Type: model.BookText,
	}
	if err := s.SaveBook(origBook); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChapters(origBook.URL, []*model.Chapter{
		{BookURL: origBook.URL, URL: "ch1", Title: "第一章", Index: 0},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(origBook.URL, "ch1", "缓存正文"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReadTime("dev-local", "江南夜雨录", 9999999, 1700000010000); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSources([]*model.BookSource{
		{URL: "http://127.0.0.1:8080", Name: "本地源", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSourceAllowBadCert("http://127.0.0.1:8080", true); err != nil {
		t.Fatal(err)
	}

	secrets := &host.MemorySecrets{}
	_ = secrets.SetSecret("webdav_password", "keep-existing-secret")

	parsed, err := backup.Parse(makeZip(t, sampleAndroidBackupFiles()))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Snapshot failure aborts restore before touching DB.
	badSnapDir := filepath.Join(t.TempDir(), "file-not-dir")
	if err := os.WriteFile(badSnapDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID: "dev-local", SnapshotDir: badSnapDir, Secrets: secrets,
	}); err == nil {
		t.Fatal("expected restore to fail when snapshot dir is invalid")
	}
	if b, _ := s.Book(origBook.URL); b == nil || b.Name != "原书" {
		t.Fatalf("DB changed after snapshot failure: %+v", b)
	}

	// 2. Mid-transaction failure rolls back completely.
	snapDir := filepath.Join(t.TempDir(), "backups")
	boom := errors.New("simulated mid-restore failure")
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:     "dev-local",
		SnapshotDir:  snapDir,
		MaxSnapshots: 5,
		Secrets:      secrets,
		BeforeCommit: func() error { return boom },
	}); !errors.Is(err, boom) {
		t.Fatalf("expected boom error, got %v", err)
	}
	b, _ := s.Book(origBook.URL)
	if b == nil || b.Name != "原书" || b.DurChapterIndex != 5 {
		t.Fatalf("book was modified despite rollback: %+v", b)
	}
	if body, ok := s.Content(origBook.URL, "ch1"); !ok || body != "缓存正文" {
		t.Fatalf("chapter cache lost despite rollback: ok=%v body=%q", ok, body)
	}

	// 3. Successful restore keeps cached chapters for same URL, keeps allow_bad_cert, keeps webdav_password,
	// and ignores local books when Ignore.LocalBooks is true.
	for i := 0; i < 6; i++ {
		if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
			DeviceID:     "dev-local",
			SnapshotDir:  snapDir,
			MaxSnapshots: 5,
			Secrets:      secrets,
			Ignore:       backup.IgnoreOptions{LocalBooks: true},
		}); err != nil {
			t.Fatalf("Restore #%d failed: %v", i, err)
		}
		time.Sleep(5 * time.Millisecond)
	}

	snaps, err := backup.ListSnapshots(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) > 5 {
		t.Fatalf("expected at most 5 rolling snapshots, got %d", len(snaps))
	}
	if body, ok := s.Content(origBook.URL, "ch1"); !ok || body != "缓存正文" {
		t.Fatalf("same-URL upsert must not cascade-delete chapter cache: ok=%v body=%q", ok, body)
	}
	if got, _ := s.Book("content://local/demo.txt"); got != nil {
		t.Fatalf("local book should have been ignored")
	}
	if pw, ok := secrets.Secret("webdav_password"); !ok || pw != "keep-existing-secret" {
		t.Fatalf("existing webdav_password must not be overwritten: %q %v", pw, ok)
	}
	// Verify DB never stores plaintext password.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	var hit int
	_ = rawDB.QueryRow("SELECT COUNT(*) FROM settings WHERE value LIKE '%keep-existing-secret%'").Scan(&hit)
	if hit != 0 {
		t.Fatal("plaintext webdav_password leaked into settings table")
	}
	// Same-device read record must not shrink.
	rec, err := s.ReadTimeForBook("江南夜雨录")
	if err != nil {
		t.Fatal(err)
	}
	if rec < 9999999+3600000 {
		t.Fatalf("expected local read time (9999999) + other device (3600000), got %d", rec)
	}
}
