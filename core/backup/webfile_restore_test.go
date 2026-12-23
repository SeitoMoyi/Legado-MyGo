package backup

import (
	"archive/zip"
	"bytes"
	"path/filepath"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func makeWebFileZip(t *testing.T, files map[string][]byte) []byte {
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

func TestUpgradeBookTypeAndroidParity(t *testing.T) {
	for _, tc := range []struct{ in, want int }{
		{0, model.BookText},
		{1, model.BookAudio},
		{2, model.BookImage},
		{3, model.BookWebFile},
		{8, model.BookText},
		{136, model.BookText | model.BookWebFile},
	} {
		if got := upgradeBookType(tc.in, "https://src.test"); got != tc.want {
			t.Errorf("upgradeBookType(%d, src) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if got := upgradeBookType(3, "webDav::https://nas/book"); got != model.BookWebFile {
		t.Errorf("legacy webDav book got %d", got)
	}
	if got := upgradeBookType(0, model.LocalOrigin); got != model.BookText|model.BookLocal {
		t.Errorf("local book got %d", got)
	}
}

func TestRestoreAndroidWebFileSourceAndBooks(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	files := map[string][]byte{
		"bookSource.json": []byte(`[{
			"bookSourceUrl": "https://files.example",
			"bookSourceName": "网盘下载源",
			"bookSourceType": 3,
			"enabled": true,
			"searchUrl": "https://files.example/search?q={{key}}",
			"ruleBookInfo": {"name": ".title", "downloadUrls": "$.files[*]"},
			"sourceFutureField": "keep-me"
		}]`),
		"bookshelf.json": []byte(`[
			{"bookUrl": "https://files.example/b/new", "origin": "https://files.example", "name": "新格式网文书", "author": "甲", "type": 136, "durChapterIndex": 2},
			{"bookUrl": "https://files.example/b/old", "origin": "https://files.example", "name": "旧格式网文书", "author": "乙", "type": 3, "durChapterIndex": 5}
		]`),
	}
	data := makeWebFileZip(t, files)
	parsed, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(s, parsed, RestoreOptions{DeviceID: "test"}); err != nil {
		t.Fatal(err)
	}
	searchable, err := s.SearchableSources()
	if err != nil || len(searchable) != 1 || searchable[0].URL != "https://files.example" {
		t.Fatalf("type 3 source not searchable after restore: %+v, %v", searchable, err)
	}
	src, err := s.Source("https://files.example")
	if err != nil || src == nil || src.Unsupported() != "" || src.InfoRule().DownloadURLs != "$.files[*]" {
		t.Fatalf("restored source = %+v, %v", src, err)
	}
	nb, err := s.Book("https://files.example/b/new")
	if err != nil || nb == nil || nb.Type&model.BookWebFile == 0 {
		t.Fatalf("new format webFile book = %+v, %v", nb, err)
	}
	ob, err := s.Book("https://files.example/b/old")
	if err != nil || ob == nil || ob.Type&model.BookWebFile == 0 || ob.DurChapterIndex != 5 {
		t.Fatalf("legacy type 3 webFile book = %+v, %v", ob, err)
	}
	out, err := Build(s, BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	reparsed, err := Parse(out)
	if err != nil || len(reparsed.Sources) != 1 || len(reparsed.Books) != 2 {
		t.Fatalf("re-export failed: %+v, %v", reparsed, err)
	}
	if reparsed.Sources[0].Type != model.SourceFile || reparsed.Sources[0].InfoRule().DownloadURLs != "$.files[*]" {
		t.Fatalf("re-exported source = %+v", reparsed.Sources[0])
	}
}
