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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/jre"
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
				"chapterInVolumeIndex": 3,
				"durVolumeIndex": 1,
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
				"customButton": true,
				"eventListener": true,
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
				"bookSort": -1,
				"onlyUpdateRead": true
			}
		]`),
		"rssSources.json": []byte(`[{"sourceName":"RSS源","sourceUrl":"http://127.0.0.1/rss"}]`),
		"rssStar.json":    []byte(`[{"title":"收藏文章","link":"http://127.0.0.1/rss/1"}]`),
		"sourceSub.json":  []byte(`[{"id":12345,"name":"规则订阅","url":"http://127.0.0.1/sub","type":0,"customOrder":1,"autoUpdate":true,"update":1700000000000,"futureKey":"keep-sub"},{"id":12346,"name":"RSS订阅","url":"http://127.0.0.1/rss","type":1,"customOrder":2,"autoUpdate":false,"update":0}])`),
		"txtTocRule.json": []byte(`[{
			"id": 1,
			"name": "自定义TXT",
			"rule": "^第.+章",
			"example": "第一章 示例",
			"serialNumber": 3,
			"enable": true,
			"replacement": "$0"
		}]`),
		"httpTTS.json":              []byte(`[{"id":1,"name":"在线朗读","url":"http://127.0.0.1/tts"}]`),
		"keyboardAssists.json":      []byte(`[{"type":0,"key":"@","value":"@"}]`),
		"servers.json":              []byte(`b64-ciphertext-opaque-payload==`),
		"directLinkUploadRule.json": []byte(`{"url":"http://127.0.0.1/upload"}`),
		"readConfig.json":           []byte(`[{"name":"羊皮纸","bgType":0,"textSize":18}]`),
		"shareReadConfig.json":      []byte(`{"lineSpacingExtra":1.2}`),
		"themeConfig.json":          []byte(`[{"themeName":"青竹","primaryColor":"#112233"}]`),
		"coverRule.json":            []byte(`{"enable":true,"searchUrl":"http://127.0.0.1/cover"}`),
		"videoConfig.xml":           []byte(`<?xml version='1.0' encoding='utf-8' ?><map><boolean name="demoVideoOpt" value="true" /></map>`),
		"unknownFutureFile.json":    []byte(`{"hello":"future-legado"}`),
		"config.xml": []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">2</string>
    <int name="chineseConverterType" value="1" />
    <string name="threadCount">6</string>
    <int name="preDownloadNum" value="3" />
    <int name="clickActionTopLeft" value="2" />
    <int name="clickActionTopCenter" value="2" />
    <int name="clickActionTopRight" value="1" />
    <int name="clickActionMiddleLeft" value="2" />
    <int name="clickActionMiddleCenter" value="0" />
    <int name="clickActionMiddleRight" value="1" />
    <int name="clickActionBottomLeft" value="2" />
    <int name="clickActionBottomCenter" value="1" />
    <int name="clickActionBottomRight" value="1" />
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
	if sum.Books != 2 || sum.Sources != 4 || sum.ReplaceRules != 1 || sum.Bookmarks != 1 || sum.ReadRecords != 1 || sum.DictRules != 1 || sum.TxtTocRules != 1 {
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

	// Verify all other entities and config.xml settings restored (A1).
	if rr, err := s.ReplaceRules(); err != nil || len(rr) != 1 {
		t.Fatalf("expected 1 replace rule, got %d err=%v", len(rr), err)
	}
	if bms, err := s.Bookmarks(); err != nil || len(bms) != 1 {
		t.Fatalf("expected 1 bookmark, got %d err=%v", len(bms), err)
	}
	if kws, err := s.Keywords(); err != nil || len(kws) != 1 {
		t.Fatalf("expected 1 search keyword, got %d err=%v", len(kws), err)
	}
	if drs, err := s.DictRules(); err != nil || len(drs) != 1 {
		t.Fatalf("expected 1 dict rule, got %d err=%v", len(drs), err)
	}
	if trs, err := s.TxtTocRules(); err != nil || len(trs) != 1 || trs[0].Rule != "^第.+章" || !trs[0].Enable || trs[0].SerialNumber != 3 {
		t.Fatalf("expected 1 restored txt toc rule, got %+v err=%v", trs, err)
	}
	for k, want := range map[string]string{
		"enableReadRecord":     "true",
		"syncBookProgress":     "true",
		"syncBookProgressPlus": "true",
		"onlyLatestBackup":     "false",
		"autoCheckNewBackup":   "true",
		"web_dav_url":          "http://127.0.0.1:8080/dav/",
		"web_dav_account":      "alice",
		"webDavDir":            "legado",
	} {
		if got, _, _ := s.Setting(k); got != want {
			t.Errorf("setting %s = %q, want %q", k, got, want)
		}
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
		"rssSources.json", "rssStar.json",
		"httpTTS.json", "keyboardAssists.json", "servers.json", "directLinkUploadRule.json",
		"readConfig.json", "shareReadConfig.json", "themeConfig.json", "coverRule.json",
		"videoConfig.xml", "unknownFutureFile.json",
	}
	for _, name := range passthroughNames {
		if !bytes.Equal(outEntries[name], files[name]) {
			t.Errorf("passthrough %s mismatch:\ngot:  %q\nwant: %q", name, outEntries[name], files[name])
		}
	}

	// Check unknown extra fields survive round-trip across all entity types.
	assertExtraField := func(fileName, key string, want any) {
		t.Helper()
		var items []map[string]any
		if err := json.Unmarshal(outEntries[fileName], &items); err != nil {
			t.Fatalf("unmarshal %s: %v", fileName, err)
		}
		for _, item := range items {
			if item[key] == want {
				return
			}
		}
		t.Errorf("%s lost extra field %q=%v: %s", fileName, key, want, outEntries[fileName])
	}
	assertExtraField("sourceSub.json", "futureKey", "keep-sub")
	{
		var subs []map[string]any
		if err := json.Unmarshal(outEntries["sourceSub.json"], &subs); err != nil {
			t.Fatalf("unmarshal sourceSub.json: %v", err)
		}
		if len(subs) != 2 || subs[1]["type"] != float64(1) || subs[1]["name"] != "RSS订阅" {
			t.Fatalf("sourceSub.json entries = %v", subs)
		}
	}
	assertExtraField("bookshelf.json", "androidFutureField", "keep-book-extra")
	assertExtraField("bookshelf.json", "chapterInVolumeIndex", float64(3))
	assertExtraField("bookshelf.json", "durVolumeIndex", float64(1))
	assertExtraField("bookSource.json", "sourceFutureField", "keep-source-extra")
	assertExtraField("bookSource.json", "customButton", true)
	assertExtraField("bookSource.json", "eventListener", true)
	assertExtraField("replaceRule.json", "replaceFutureField", "keep-replace-extra")
	assertExtraField("bookmark.json", "bookmarkFutureField", "keep-bookmark-extra")
	assertExtraField("dictRule.json", "dictFutureField", "keep-dict-extra")
	assertExtraField("txtTocRule.json", "replacement", "$0")
	assertExtraField("bookGroup.json", "onlyUpdateRead", true)

	// Verify audio/manga/download source types round-trip (A4).
	var srcsOut []map[string]any
	if err := json.Unmarshal(outEntries["bookSource.json"], &srcsOut); err != nil {
		t.Fatalf("unmarshal bookSource.json: %v", err)
	}
	seenTypes := map[int]bool{}
	for _, item := range srcsOut {
		if v, ok := item["bookSourceType"].(float64); ok {
			seenTypes[int(v)] = true
		}
	}
	for _, wantType := range []int{0, 1, 2, 3} {
		if !seenTypes[wantType] {
			t.Errorf("bookSource.json missing bookSourceType=%d on rebuild", wantType)
		}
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
		"dictRule.json", "txtTocRule.json", "bookGroup.json",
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
	ch1 := &model.Chapter{BookURL: origBook.URL, URL: "ch1", Title: "第一章", Index: 0}
	if err := s.ReplaceChapters(origBook.URL, []*model.Chapter{ch1}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(ch1, "缓存正文"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReadTime("dev-local", "江南夜雨录", 9999999, 1700000010000); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSources(&model.BookSource{URL: "http://127.0.0.1:8080", Name: "本地源", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllowBadCert("http://127.0.0.1:8080", true); err != nil {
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
	if body, ok, err := s.Content(ch1); err != nil || !ok || body != "缓存正文" {
		t.Fatalf("chapter cache lost despite rollback: ok=%v body=%q err=%v", ok, body, err)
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
	if body, ok, err := s.Content(ch1); err != nil || !ok || body != "缓存正文" {
		t.Fatalf("same-URL upsert must not cascade-delete chapter cache: ok=%v body=%q err=%v", ok, body, err)
	}
	if got, _ := s.Book("content://local/demo.txt"); got != nil {
		t.Fatalf("local book should have been ignored")
	}
	// Verify snapshot is independently parseable (B2).
	if len(snaps) == 0 {
		t.Fatal("expected at least 1 snapshot")
	}
	snapBytes, err := os.ReadFile(snaps[0].Path)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if _, err := backup.Parse(snapBytes); err != nil {
		t.Fatalf("snapshot is not a valid backup ZIP: %v", err)
	}
	// Verify allow_bad_cert was preserved on restore (B5).
	srcAfter, err := s.Source("http://127.0.0.1:8080")
	if err != nil || srcAfter == nil || !srcAfter.AllowBadCert {
		t.Fatalf("allow_bad_cert must be preserved on restore: %+v err=%v", srcAfter, err)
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

func TestConfigXMLTypesAndOutOfRangePreservation(t *testing.T) {
	s, _ := openTestStore(t)
	// Supply int-typed Android keys as <string> on input, and out-of-range
	// threadCount (32 > 16) and preDownloadNum (50 > 20).
	xmlIn := []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">2</string>
    <string name="chineseConverterType">1</string>
    <string name="threadCount">32</string>
    <string name="preDownloadNum">50</string>
    <string name="clickActionTopLeft">2</string>
    <string name="clickActionTopCenter">2</string>
    <string name="clickActionTopRight">1</string>
    <string name="clickActionMiddleLeft">2</string>
    <string name="clickActionMiddleCenter">0</string>
    <string name="clickActionMiddleRight">1</string>
    <string name="clickActionBottomLeft">2</string>
    <string name="clickActionBottomCenter">1</string>
    <string name="clickActionBottomRight">1</string>
</map>`)
	parsed, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlIn}))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:    "dev-1",
		SnapshotDir: filepath.Join(t.TempDir(), "backups"),
	}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	outData, err := backup.Build(s, backup.BuildOptions{DeviceID: "dev-1"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	outXML := string(readZipEntries(t, outData)["config.xml"])

	// themeMode MUST be written as <string>.
	if !strings.Contains(outXML, `<string name="themeMode">2</string>`) {
		t.Errorf("themeMode must be written as <string>, got:\n%s", outXML)
	}
	// Android getPrefInt keys MUST be written as <int>, and unmodified out-of-range
	// threadCount / preDownloadNum MUST preserve original values (32, 50).
	mustContain := []string{
		`<int name="chineseConverterType" value="1"`,
		`<int name="threadCount" value="32"`,
		`<int name="preDownloadNum" value="50"`,
		`<int name="clickActionTopLeft" value="2"`,
		`<int name="clickActionTopCenter" value="2"`,
		`<int name="clickActionTopRight" value="1"`,
		`<int name="clickActionMiddleLeft" value="2"`,
		`<int name="clickActionMiddleCenter" value="0"`,
		`<int name="clickActionMiddleRight" value="1"`,
		`<int name="clickActionBottomLeft" value="2"`,
		`<int name="clickActionBottomCenter" value="1"`,
		`<int name="clickActionBottomRight" value="1"`,
	}
	for _, want := range mustContain {
		if !strings.Contains(outXML, want) {
			t.Errorf("config.xml missing %s\nfull xml:\n%s", want, outXML)
		}
	}
}

func TestConfigXMLMissingKeysKeepDefaults(t *testing.T) {
	s, _ := openTestStore(t)
	// Pre-populate settings that are omitted from the incoming config.xml.
	if err := s.SetSetting("enableReadRecord", "false"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("syncBookProgress", "false"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("webDavDir", "my-custom-dir"); err != nil {
		t.Fatal(err)
	}

	// Incoming config.xml omits enableReadRecord, syncBookProgress, and webDavDir.
	xmlIn := []byte(`<?xml version='1.0' encoding='utf-8' ?><map><string name="web_dav_account">bob</string></map>`)
	parsed, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlIn}))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:    "dev-1",
		SnapshotDir: filepath.Join(t.TempDir(), "backups"),
	}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	if got, _, _ := s.Setting("web_dav_account"); got != "bob" {
		t.Fatalf("expected present key web_dav_account=bob, got %q", got)
	}
	for k, want := range map[string]string{
		"enableReadRecord": "false",
		"syncBookProgress": "false",
		"webDavDir":        "my-custom-dir",
	} {
		if got, _, _ := s.Setting(k); got != want {
			t.Errorf("omitted key %s was reset to %q, want %q", k, got, want)
		}
	}
}

func TestSearchScopeBackupRoundTrip(t *testing.T) {
	cases := []struct {
		name        string
		scope       string
		searchGroup string
	}{
		{"all", "", ""},
		{"single group", "玄幻", "玄幻"},
		{"multi group", "玄幻,都市", ""},
		{"single source", "某源::https://example.com", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src, _ := openTestStore(t)
			if err := src.SetSetting(model.SearchScopeSetting, c.scope); err != nil {
				t.Fatal(err)
			}
			data, err := backup.Build(src, backup.BuildOptions{DeviceID: "dev-1"})
			if err != nil {
				t.Fatalf("Build failed: %v", err)
			}
			xmlOut := string(readZipEntries(t, data)["config.xml"])
			if want := `<string name="searchScope">` + c.scope + `</string>`; !strings.Contains(xmlOut, want) {
				t.Errorf("config.xml missing %s:\n%s", want, xmlOut)
			}
			if want := `<string name="searchGroup">` + c.searchGroup + `</string>`; !strings.Contains(xmlOut, want) {
				t.Errorf("config.xml missing %s:\n%s", want, xmlOut)
			}

			parsed, err := backup.Parse(data)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			dst, _ := openTestStore(t)
			if _, err := backup.Restore(dst, parsed, backup.RestoreOptions{DeviceID: "dev-1"}); err != nil {
				t.Fatalf("Restore failed: %v", err)
			}
			if got, _, _ := dst.Setting(model.SearchScopeSetting); got != c.scope {
				t.Fatalf("restored searchScope = %q, want %q", got, c.scope)
			}
		})
	}
}

func TestConfigXMLSearchScopeRestoreAndMissingPreserved(t *testing.T) {
	s, _ := openTestStore(t)
	if err := s.SetSetting(model.SearchScopeSetting, "旧分组"); err != nil {
		t.Fatal(err)
	}
	xmlIn := []byte(`<?xml version='1.0' encoding='utf-8' ?><map><string name="searchScope">新分组,另一组</string><string name="searchGroup"></string></map>`)
	parsed, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlIn}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "dev-1"}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, _, _ := s.Setting(model.SearchScopeSetting); got != "新分组,另一组" {
		t.Fatalf("restored searchScope = %q", got)
	}

	// A config.xml without searchScope keeps the existing choice.
	xmlMissing := []byte(`<?xml version='1.0' encoding='utf-8' ?><map><string name="web_dav_account">bob</string></map>`)
	parsed, err = backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlMissing}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "dev-1"}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, _, _ := s.Setting(model.SearchScopeSetting); got != "新分组,另一组" {
		t.Fatalf("omitted searchScope reset to %q", got)
	}

	// An explicit empty value means all sources and clears the old choice.
	xmlEmpty := []byte(`<?xml version='1.0' encoding='utf-8' ?><map><string name="searchScope"></string></map>`)
	parsed, err = backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlEmpty}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "dev-1"}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, _, _ := s.Setting(model.SearchScopeSetting); got != "" {
		t.Fatalf("explicit empty searchScope restored to %q", got)
	}
}

func TestRestoreSameNameAuthorDifferentURL(t *testing.T) {
	s, _ := openTestStore(t)
	if err := s.SaveBook(&model.Book{
		URL: "http://127.0.0.1:8080/old-book-url", Name: "同名之书", Author: "同作者",
		Type: model.BookText, DurChapterIndex: 1,
	}); err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(makeZip(t, map[string][]byte{
		"bookshelf.json": []byte(`[{"bookUrl":"http://127.0.0.1:8080/new-book-url","name":"同名之书","author":"同作者","type":0,"durChapterIndex":7}]`),
	}))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:    "dev-1",
		SnapshotDir: filepath.Join(t.TempDir(), "backups"),
	}); err != nil {
		t.Fatalf("Restore must handle same (name,author) different URL without constraint error: %v", err)
	}
	got, err := s.Book("http://127.0.0.1:8080/new-book-url")
	if err != nil || got == nil || got.DurChapterIndex != 7 {
		t.Fatalf("expected new URL book with index 7, got %+v err=%v", got, err)
	}
}

func TestRestoreIgnoreOptions(t *testing.T) {
	s, _ := openTestStore(t)
	files := sampleAndroidBackupFiles()
	parsed, err := backup.Parse(makeZip(t, files))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
		DeviceID:    "dev-1",
		SnapshotDir: filepath.Join(t.TempDir(), "backups"),
		Ignore: backup.IgnoreOptions{
			ReadingConfig: true,
			ThemeMode:     true,
			ThemeConfig:   true,
			CoverConfig:   true,
			ThreadCount:   true,
			LocalBooks:    true,
		},
	}); err != nil {
		t.Fatalf("Restore with ignore options failed: %v", err)
	}

	// Build back and confirm ignored passthrough files were not written.
	outData, err := backup.Build(s, backup.BuildOptions{DeviceID: "dev-1"})
	if err != nil {
		t.Fatal(err)
	}
	entries := readZipEntries(t, outData)
	for _, skipped := range []string{"readConfig.json", "shareReadConfig.json", "themeConfig.json", "coverRule.json"} {
		if _, exists := entries[skipped]; exists {
			t.Errorf("ignored %s should not have been restored", skipped)
		}
	}
	if got, _ := s.Book("content://local/demo.txt"); got != nil {
		t.Errorf("ignored local book should not have been restored")
	}
	outXML := string(entries["config.xml"])
	if strings.Contains(outXML, `name="themeMode"`) {
		t.Errorf("ignored themeMode should not have been restored: %s", outXML)
	}
	if strings.Contains(outXML, `name="threadCount"`) {
		t.Errorf("ignored threadCount should not have been restored: %s", outXML)
	}
}

// A backup written by this app carries the reader settings a second time, in
// mygo_reader_prefs. The ignore options must hold for that copy too.
func TestIgnoreOptionsHoldForOwnReaderPrefs(t *testing.T) {
	from, _ := openTestStore(t)
	if err := from.SetSetting("reader_prefs_v1", `{"darkUi":true,"themeId":"night","threadCount":12,"fontSize":30}`); err != nil {
		t.Fatal(err)
	}
	data, err := backup.Build(from, backup.BuildOptions{DeviceID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	to, _ := openTestStore(t)
	if err := to.SetSetting("reader_prefs_v1", `{"darkUi":false,"themeId":"paper","threadCount":4,"fontSize":18}`); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(to, parsed, backup.RestoreOptions{
		DeviceID: "b", Ignore: backup.IgnoreOptions{ThemeMode: true, ThreadCount: true},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := to.Setting("reader_prefs_v1")
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["darkUi"] != false || got["themeId"] != "paper" || got["threadCount"] != 4.0 {
		t.Errorf("ignored settings were overwritten: %s", raw)
	}
	if got["fontSize"] != 30.0 {
		t.Errorf("font size was not restored: %s", raw)
	}
}

func TestExactRestoreUndoesAWrongRestore(t *testing.T) {
	s, _ := openTestStore(t)
	dir := filepath.Join(t.TempDir(), "backups")
	kept := &model.Book{URL: "http://x/kept", Name: "原有的书", Author: "甲", Type: model.BookText, DurChapterIndex: 7}
	if err := s.SaveBook(kept); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceChapters(kept.URL, []*model.Chapter{{BookURL: kept.URL, URL: "c1", Title: "第一章"}}); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"book_source_sort_v1": `{"by":"name","asc":true}`, "readRecordSort": "2", "webDavDir": "",
		"reader_prefs_v1": `{"darkUi":false,"threadCount":4}`,
	} {
		if err := s.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}

	files := sampleAndroidBackupFiles()
	files["bookshelf.json"] = []byte(`[{"bookUrl":"http://x/kept","name":"原有的书","author":"甲","type":8,"durChapterIndex":1},
		{"bookUrl":"http://x/wrong","name":"误恢复的书","author":"乙","type":8}]`)
	wrong, err := backup.Parse(makeZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := backup.Restore(s, wrong, backup.RestoreOptions{DeviceID: "d", SnapshotDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"book_source_sort_v1": `{"by":"url","asc":false}`, "readRecordSort": "0"} {
		if err := s.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}

	raw, err := os.ReadFile(snap)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	// A failure on the way must leave the present data alone.
	boom := errors.New("boom")
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "d", Exact: true, BeforeCommit: func() error { return boom }}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if b, _ := s.Book("http://x/wrong"); b == nil {
		t.Fatal("a failed exact restore removed a book")
	}
	// Ignore options are for other devices' backups, not for undoing.
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "d", SnapshotDir: dir, Exact: true,
		Ignore: backup.IgnoreOptions{ReadingConfig: true, ThemeMode: true, ThreadCount: true, LocalBooks: true}}); err != nil {
		t.Fatal(err)
	}

	books, _ := s.Books()
	if len(books) != 1 || books[0].URL != kept.URL || books[0].DurChapterIndex != 7 {
		t.Errorf("books after undo = %+v", books)
	}
	if chs, _ := s.Chapters(kept.URL); len(chs) != 1 {
		t.Errorf("the kept book lost its cached chapters")
	}
	again, err := backup.Build(s, backup.BuildOptions{DeviceID: "d"})
	if err != nil {
		t.Fatal(err)
	}
	before, after := readZipEntries(t, raw), readZipEntries(t, again)
	for name, data := range before {
		if name != "bookshelf.json" && !bytes.Equal(data, after[name]) {
			t.Errorf("%s differs after undo:\n%s\n%s", name, data, after[name])
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			t.Errorf("%s was left behind", name)
		}
	}
	for k, want := range map[string]string{"book_source_sort_v1": `{"by":"name","asc":true}`, "readRecordSort": "2", "webDavDir": ""} {
		if got, ok, _ := s.Setting(k); !ok || got != want {
			t.Errorf("%s = %q, %v; want %q", k, got, ok, want)
		}
	}
}

func TestAndroidThemeModeRoundTrip(t *testing.T) {
	cases := []struct {
		xmlValue   string
		wantMode   string
		wantDarkUI bool
		wantExport string
	}{
		{"0", "system", false, "0"},
		{"1", "light", false, "1"},
		{"2", "dark", true, "2"},
	}
	for _, tc := range cases {
		t.Run(tc.xmlValue, func(t *testing.T) {
			s, _ := openTestStore(t)
			xmlIn := []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">` + tc.xmlValue + `</string>
</map>`)
			parsed, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": xmlIn}))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
				DeviceID:    "dev-1",
				SnapshotDir: filepath.Join(t.TempDir(), "backups"),
			}); err != nil {
				t.Fatalf("Restore failed: %v", err)
			}
			raw, ok, err := s.Setting("reader_prefs_v1")
			if err != nil || !ok {
				t.Fatalf("reader prefs missing: %q %v %v", raw, ok, err)
			}
			var prefs map[string]any
			if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
				t.Fatalf("reader prefs JSON invalid: %v (%s)", err, raw)
			}
			if prefs["themeMode"] != tc.wantMode {
				t.Errorf("themeMode = %#v, want %q", prefs["themeMode"], tc.wantMode)
			}
			if prefs["darkUi"] != tc.wantDarkUI {
				t.Errorf("darkUi = %#v, want %v", prefs["darkUi"], tc.wantDarkUI)
			}
			outData, err := backup.Build(s, backup.BuildOptions{DeviceID: "dev-1"})
			if err != nil {
				t.Fatalf("Build failed: %v", err)
			}
			outXML := string(readZipEntries(t, outData)["config.xml"])
			want := `<string name="themeMode">` + tc.wantExport + `</string>`
			if !strings.Contains(outXML, want) {
				t.Errorf("config.xml missing %s:\n%s", want, outXML)
			}
		})
	}
}

func TestAndroidEInkThemeModePreservedUntilChanged(t *testing.T) {
	s, _ := openTestStore(t)
	snapDir := filepath.Join(t.TempDir(), "backups")
	restoreXML := func(xml string) {
		t.Helper()
		parsed, err := backup.Parse(makeZip(t, map[string][]byte{"config.xml": []byte(xml)}))
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if _, err := backup.Restore(s, parsed, backup.RestoreOptions{
			DeviceID:    "dev-1",
			SnapshotDir: snapDir,
		}); err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
	}
	buildXML := func() string {
		t.Helper()
		outData, err := backup.Build(s, backup.BuildOptions{DeviceID: "dev-1"})
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		return string(readZipEntries(t, outData)["config.xml"])
	}

	restoreXML(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">3</string>
</map>`)
	raw, _, _ := s.Setting("reader_prefs_v1")
	var prefs map[string]any
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		t.Fatalf("reader prefs JSON invalid: %v (%s)", err, raw)
	}
	if prefs["themeMode"] != "light" || prefs["darkUi"] != false {
		t.Fatalf("E-Ink restore prefs = %s, want light appearance", raw)
	}
	if xml := buildXML(); !strings.Contains(xml, `<string name="themeMode">3</string>`) {
		t.Fatalf("untouched E-Ink themeMode was not preserved:\n%s", xml)
	}
	if xml := buildXML(); !strings.Contains(xml, `<string name="themeMode">3</string>`) {
		t.Fatalf("second untouched build changed E-Ink themeMode:\n%s", xml)
	}

	// Changing the mode away from light must overwrite the preserved E-Ink value.
	if err := s.SetSetting("reader_prefs_v1", `{"themeMode":"dark","darkUi":true}`); err != nil {
		t.Fatal(err)
	}
	if xml := buildXML(); !strings.Contains(xml, `<string name="themeMode">2</string>`) {
		t.Fatalf("changed theme mode did not override E-Ink value:\n%s", xml)
	}

	// Restoring a normal mode clears the E-Ink marker.
	restoreXML(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">0</string>
</map>`)
	if xml := buildXML(); !strings.Contains(xml, `<string name="themeMode">0</string>`) {
		t.Fatalf("restored follow-system mode was not exported:\n%s", xml)
	}
}

func TestIgnoreThemeModePreservesLocalModeOnOwnBackup(t *testing.T) {
	from, _ := openTestStore(t)
	if err := from.SetSetting("reader_prefs_v1",
		`{"themeMode":"dark","themeId":"night","lightTheme":"green","darkUi":true,"fontSize":30}`); err != nil {
		t.Fatal(err)
	}
	data, err := backup.Build(from, backup.BuildOptions{DeviceID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	to, _ := openTestStore(t)
	if err := to.SetSetting("reader_prefs_v1",
		`{"themeMode":"system","themeId":"green","lightTheme":"green","darkUi":false,"fontSize":18}`); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(to, parsed, backup.RestoreOptions{
		DeviceID: "b", Ignore: backup.IgnoreOptions{ThemeMode: true},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := to.Setting("reader_prefs_v1")
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["themeMode"] != "system" || got["themeId"] != "green" || got["lightTheme"] != "green" || got["darkUi"] != false {
		t.Errorf("ignored theme settings were overwritten: %s", raw)
	}
	if got["fontSize"] != 30.0 {
		t.Errorf("font size was not restored: %s", raw)
	}

	outData, err := backup.Build(to, backup.BuildOptions{DeviceID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	outXML := string(readZipEntries(t, outData)["config.xml"])
	if !strings.Contains(outXML, `<string name="themeMode">0</string>`) {
		t.Errorf("local follow-system mode should remain in export:\n%s", outXML)
	}
	if strings.Contains(outXML, `<string name="themeMode">2</string>`) {
		t.Errorf("ignored incoming dark theme leaked into export:\n%s", outXML)
	}
}

func TestBookshelfLayoutSortRestoreClampAndExport(t *testing.T) {
	files := sampleAndroidBackupFiles()
	files["config.xml"] = []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <int name="bookshelfLayout" value="2" />
    <int name="bookshelfSort" value="5" />
</map>`)
	parsed, err := backup.Parse(makeZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := openTestStore(t)
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "d"}); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := s.Setting("reader_prefs_v1")
	var prefs map[string]any
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		t.Fatalf("reader prefs invalid: %v (%s)", err, raw)
	}
	if prefs["bookshelfLayout"] != 2.0 || prefs["bookshelfSort"] != 5.0 {
		t.Fatalf("restored layout/sort = %v/%v, want 2/5 (%s)", prefs["bookshelfLayout"], prefs["bookshelfSort"], raw)
	}

	data, err := backup.Build(s, backup.BuildOptions{DeviceID: "d"})
	if err != nil {
		t.Fatal(err)
	}
	xml := string(readZipEntries(t, data)["config.xml"])
	if !strings.Contains(xml, `<int name="bookshelfLayout" value="2" />`) ||
		!strings.Contains(xml, `<int name="bookshelfSort" value="5" />`) {
		t.Fatalf("layout/sort not exported as ints:\n%s", xml)
	}

	// Out-of-range values are clamped to 0..4 and 0..5.
	files["config.xml"] = []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <int name="bookshelfLayout" value="99" />
    <int name="bookshelfSort" value="-3" />
</map>`)
	parsed, err = backup.Parse(makeZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := openTestStore(t)
	if _, err := backup.Restore(s2, parsed, backup.RestoreOptions{DeviceID: "d"}); err != nil {
		t.Fatal(err)
	}
	raw, _, _ = s2.Setting("reader_prefs_v1")
	prefs = nil
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		t.Fatal(err)
	}
	if prefs["bookshelfLayout"] != 4.0 || prefs["bookshelfSort"] != 0.0 {
		t.Fatalf("clamped layout/sort = %v/%v, want 4/0 (%s)", prefs["bookshelfLayout"], prefs["bookshelfSort"], raw)
	}
}

func TestIgnoreBookshelfLayoutPreservesLocalPrefsAndConfig(t *testing.T) {
	from, _ := openTestStore(t)
	if err := from.SetSetting("reader_prefs_v1",
		`{"bookshelfLayout":4,"bookshelfSort":5,"fontSize":30}`); err != nil {
		t.Fatal(err)
	}
	data, err := backup.Build(from, backup.BuildOptions{DeviceID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	to, _ := openTestStore(t)
	if err := to.SetSetting("reader_prefs_v1", `{"bookshelfLayout":1,"bookshelfSort":3,"fontSize":18}`); err != nil {
		t.Fatal(err)
	}
	// Also give the incoming Android config.xml layout keys.
	xmlIn := `<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <int name="bookshelfLayout" value="4" />
    <int name="bookshelfSort" value="5" />
</map>`
	parsedConfig, err := backup.Parse(makeZip(t, sampleAndroidBackupFiles()))
	if err != nil {
		t.Fatal(err)
	}
	_ = parsedConfig
	// Rebuild with modified config.xml entry via sample files to test config skip too.
	files := sampleAndroidBackupFiles()
	files["config.xml"] = []byte(xmlIn)
	parsedAndroid, err := backup.Parse(makeZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(to, parsedAndroid, backup.RestoreOptions{
		DeviceID: "b", Ignore: backup.IgnoreOptions{BookshelfLayout: true},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := to.Setting("reader_prefs_v1")
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["bookshelfLayout"] != 1.0 || got["bookshelfSort"] != 3.0 {
		t.Fatalf("ignored Android config overwrote layout/sort: %s", raw)
	}
	if got["fontSize"] != 18.0 {
		t.Fatalf("unrelated prefs overwritten by config-only restore: %s", raw)
	}

	// Own app backup with mygo_reader_prefs also respects the ignore option.
	if _, err := backup.Restore(to, parsed, backup.RestoreOptions{
		DeviceID: "b", Ignore: backup.IgnoreOptions{BookshelfLayout: true},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _, _ = to.Setting("reader_prefs_v1")
	got = nil
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["bookshelfLayout"] != 1.0 || got["bookshelfSort"] != 3.0 {
		t.Fatalf("ignored own backup overwrote layout/sort: %s", raw)
	}
	if got["fontSize"] != 30.0 {
		t.Fatalf("fontSize not restored from own backup: %s", raw)
	}

	outData, err := backup.Build(to, backup.BuildOptions{DeviceID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	outXML := string(readZipEntries(t, outData)["config.xml"])
	if !strings.Contains(outXML, `<int name="bookshelfLayout" value="1" />`) ||
		!strings.Contains(outXML, `<int name="bookshelfSort" value="3" />`) {
		t.Fatalf("local layout/sort not exported after ignore:\n%s", outXML)
	}
	if strings.Contains(outXML, `<int name="bookshelfLayout" value="4" />`) ||
		strings.Contains(outXML, `<int name="bookshelfSort" value="5" />`) {
		t.Fatalf("ignored incoming layout/sort leaked into export:\n%s", outXML)
	}
}

func TestTxtTocRuleBackupRoundTripStalePassthroughAndExactClear(t *testing.T) {
	from, _ := openTestStore(t)
	custom := &model.TxtTocRule{
		ID: 7001, Name: "自定义TXT", Rule: `^【.+】$`, Example: "【第一章】",
		SerialNumber: 2, Enable: true,
	}
	custom.Extra = jre.NewObject()
	custom.Extra.Set("future", "keep-txt-rule")
	defaultRule := &model.TxtTocRule{ID: -1, Name: "默认目录", Rule: `^第.+章$`, SerialNumber: 0, Enable: false}
	if err := from.SaveTxtTocRules(custom, defaultRule); err != nil {
		t.Fatal(err)
	}
	data, err := backup.Build(from, backup.BuildOptions{DeviceID: "build-device"})
	if err != nil {
		t.Fatal(err)
	}
	entries := readZipEntries(t, data)
	rawRules, ok := entries["txtTocRule.json"]
	if !ok {
		t.Fatal("Build omitted txtTocRule.json for non-empty rules")
	}
	var exported []map[string]any
	if err := json.Unmarshal(rawRules, &exported); err != nil {
		t.Fatalf("txtTocRule.json invalid: %v (%s)", err, rawRules)
	}
	if len(exported) != 2 || exported[0]["name"] != "默认目录" || exported[1]["future"] != "keep-txt-rule" {
		t.Fatalf("exported rules = %v", exported)
	}

	to, _ := openTestStore(t)
	if err := to.SaveTxtTocRule(&model.TxtTocRule{ID: 7002, Name: "旧规则", Rule: "^旧", Enable: true}); err != nil {
		t.Fatal(err)
	}
	if err := to.ApplyBackup(func(tx *store.BackupTx) error {
		return tx.SetPassthrough("txtTocRule.json", []byte(`{"stale":true}`))
	}); err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Summary().TxtTocRules != 2 {
		t.Fatalf("summary txt rules = %d", parsed.Summary().TxtTocRules)
	}
	if _, ok := parsed.Passthrough["txtTocRule.json"]; ok {
		t.Fatal("txtTocRule.json should not be parsed as passthrough")
	}
	if _, err := backup.Restore(to, parsed, backup.RestoreOptions{
		DeviceID: "restore-device", SnapshotDir: filepath.Join(t.TempDir(), "snaps"), MaxSnapshots: 2,
	}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored, err := to.TxtTocRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 3 {
		t.Fatalf("restored rules = %+v, want 3 (existing + upserted)", restored)
	}
	var gotCustom *model.TxtTocRule
	for _, r := range restored {
		if r.ID == 7001 {
			gotCustom = r
		}
	}
	if gotCustom == nil || gotCustom.Rule != `^【.+】$` || gotCustom.Example != "【第一章】" || gotCustom.SerialNumber != 2 || !gotCustom.Enable {
		t.Fatalf("restored custom = %+v", gotCustom)
	}
	if v, ok := gotCustom.Extra.Get("future"); !ok || v != "keep-txt-rule" {
		t.Fatalf("restored extra = %v, %v", v, ok)
	}
	if err := to.ApplyBackup(func(tx *store.BackupTx) error {
		_, ok, err := tx.Passthrough("txtTocRule.json")
		if ok {
			t.Fatal("stale txtTocRule.json passthrough row survived restore")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// A backup without txtTocRule.json preserves rules on a merge restore but
	// clears them on an exact restore.
	empty, _ := openTestStore(t)
	emptyData, err := backup.Build(empty, backup.BuildOptions{DeviceID: "empty"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := readZipEntries(t, emptyData)["txtTocRule.json"]; ok {
		t.Fatal("empty backup should omit txtTocRule.json")
	}
	emptyParsed, err := backup.Parse(emptyData)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(to, emptyParsed, backup.RestoreOptions{
		DeviceID: "restore-device", SnapshotDir: filepath.Join(t.TempDir(), "snaps2"), MaxSnapshots: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if n, _ := to.TxtTocRuleCount(); n == 0 {
		t.Fatal("merge restore without txtTocRule.json should keep existing rules")
	}
	if _, err := backup.Restore(to, emptyParsed, backup.RestoreOptions{
		DeviceID: "restore-device", SnapshotDir: filepath.Join(t.TempDir(), "snaps3"), MaxSnapshots: 2, Exact: true,
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := to.TxtTocRuleCount(); err != nil || n != 0 {
		t.Fatalf("exact restore should clear txt_toc_rules: count=%d err=%v", n, err)
	}
}

func TestLargeGroupAndBookIDsSurviveParseRestoreBuild(t *testing.T) {
	ids := []int64{1 << 40, 1 << 53, 1 << 56, 1 << 60, 1 << 62}
	var groupsJSON strings.Builder
	groupsJSON.WriteByte('[')
	for i, id := range ids {
		if i > 0 {
			groupsJSON.WriteByte(',')
		}
		fmt.Fprintf(&groupsJSON, `{"groupId":%d,"groupName":"组%d","order":%d,"enableRefresh":true,"show":true,"bookSort":-1,"customBig":%d,"customText":"keep"}`,
			id, i, i, (1<<60)+int64(i))
	}
	groupsJSON.WriteByte(']')

	bookMask := ids[0] | ids[1] | ids[2] | ids[3] | ids[4]
	bookJSON := fmt.Sprintf(`[{"bookUrl":"https://example.com/b1","name":"书一","author":"作者","origin":"https://example.com","group":%d,"customBookId":%d}]`,
		bookMask, (1<<62)+99)
	var ruleID int64 = (1 << 62) + 12345
	ruleJSON := fmt.Sprintf(`[{"id":%d,"name":"规则","group":"g","pattern":"a","replacement":"b"}]`, ruleID)
	srcJSON := `[{"bookSourceName":"源","bookSourceUrl":"https://source.example.com","bookSourceGroup":"默认","customSourceId":1152921504606847099}]`

	zipData := makeZip(t, map[string][]byte{
		"bookGroup.json":   []byte(groupsJSON.String()),
		"bookshelf.json":   []byte(bookJSON),
		"replaceRule.json": []byte(ruleJSON),
		"bookSource.json":  []byte(srcJSON),
	})

	check := func(b *backup.Backup, stage string) {
		t.Helper()
		if len(b.BookGroups) != len(ids) {
			t.Fatalf("%s: got %d groups, want %d", stage, len(b.BookGroups), len(ids))
		}
		seen := map[int64]bool{}
		expectedCustom := map[int64]int64{}
		for i, id := range ids {
			expectedCustom[id] = (1 << 60) + int64(i)
		}
		for _, bg := range b.BookGroups {
			seen[bg.GroupID] = true
			rawBytes, err := json.Marshal(bg.Raw)
			if err != nil {
				t.Fatalf("%s: marshal Raw: %v", stage, err)
			}
			if !strings.Contains(string(rawBytes), fmt.Sprintf(`"groupId":%d`, bg.GroupID)) {
				t.Errorf("%s: Raw groupId rounded: %s", stage, rawBytes)
			}
			if !strings.Contains(bg.Extra, fmt.Sprintf(`"customBig":%d`, expectedCustom[bg.GroupID])) {
				t.Errorf("%s: group Extra lost exact customBig: %s", stage, bg.Extra)
			}
			if !strings.Contains(bg.Extra, `"customText":"keep"`) {
				t.Errorf("%s: unknown field dropped from Extra: %s", stage, bg.Extra)
			}
		}
		for _, id := range ids {
			if !seen[id] {
				t.Errorf("%s: groupId %d missing or changed", stage, id)
			}
		}
		if len(b.Books) != 1 || b.Books[0].Group != bookMask {
			t.Fatalf("%s: book group mask = %+v, want %d", stage, b.Books, bookMask)
		}
		if len(b.ReplaceRules) != 1 || b.ReplaceRules[0].ID != ruleID {
			t.Fatalf("%s: replace rule ID = %+v, want %d", stage, b.ReplaceRules, ruleID)
		}
		if len(b.Sources) != 1 || !strings.Contains(jre.JSON(b.Sources[0].Extra), `"customSourceId":1152921504606847099`) {
			t.Fatalf("%s: source unknown large int rounded: %+v", stage, b.Sources)
		}
	}

	parsed, err := backup.Parse(zipData)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	check(parsed, "Parse")

	s, _ := openTestStore(t)
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "test-device"}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	built, err := backup.Build(s, backup.BuildOptions{DeviceID: "test-device"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	entries := readZipEntries(t, built)
	bgEntry := string(entries["bookGroup.json"])
	for _, id := range ids {
		if !strings.Contains(bgEntry, fmt.Sprintf(`"groupId":%d`, id)) {
			t.Errorf("built bookGroup.json missing exact groupId %d: %s", id, bgEntry)
		}
	}
	roundTripped, err := backup.Parse(built)
	if err != nil {
		t.Fatalf("re-Parse failed: %v", err)
	}
	check(roundTripped, "Restore+Build")
}
