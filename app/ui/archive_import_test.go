package ui

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/internal/rartest"
	"legado-mygo/locales"
)

func writeZipEntriesForUITest(t *testing.T, dst string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func zipTestBookText(chapterSeed string) string {
	return "第一章 " + chapterSeed + "开始\n" +
		strings.Repeat("夜色落在临江的渡口，远山的灯火次第亮起，旅人沿着长街缓缓前行。\n", 12) +
		"\n第二章 " + chapterSeed + "继续\n后文内容。\n"
}

func TestLocalZipImportChooseEntryFlow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "合集.zip")
	writeZipEntriesForUITest(t, path, map[string]string{
		"第一本.txt": zipTestBookText("甲"),
		"第二本.txt": zipTestBookText("乙"),
		"说明.md":   "not a book",
	})
	testChooseArchiveEntry(t, path)
}

func TestLocalRarImportChooseEntryFlow(t *testing.T) {
	var files []rartest.File
	for _, f := range [][2]string{{"第一本.txt", zipTestBookText("甲")}, {"第二本.txt", zipTestBookText("乙")}, {"说明.md", "not a book"}} {
		name, err := simplifiedchinese.GBK.NewEncoder().String(f[0])
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, rartest.File{Name: name, Body: []byte(f[1])})
	}
	path := filepath.Join(t.TempDir(), "合集.rar")
	if err := os.WriteFile(path, rartest.Build(files...), 0o600); err != nil {
		t.Fatal(err)
	}
	testChooseArchiveEntry(t, path)
}

func testChooseArchiveEntry(t *testing.T, zipPath string) {
	t.Helper()
	dir := t.TempDir()

	called := make(chan []string, 2)
	app, db := newTestApp(t, filepath.Join(dir, "zip.db"), func(_ string, exts []string) ([]string, error) {
		called <- append([]string(nil), exts...)
		return []string{zipPath}, nil
	})
	app.cfg.UserDataDir = t.TempDir()
	tt := myui.NewTester(app.View, 390, 780)
	t.Cleanup(tt.Close)

	if err := tt.Click("导入本地"); err != nil {
		t.Fatalf("click 导入本地: %v", err)
	}
	var pickerExts []string
	select {
	case pickerExts = <-called:
	case <-time.After(3 * time.Second):
		t.Fatal("picker not called")
	}
	joinedExts := strings.Join(pickerExts, ",")
	if !strings.Contains(joinedExts, "zip") || !strings.Contains(joinedExts, "rar") {
		t.Fatalf("picker extensions = %v, want zip and rar included", pickerExts)
	}

	waitUntil(t, tt, 5*time.Second, "zip entry chooser listing both books", func() bool {
		return tt.HasText(locales.ArchiveZipChooseTitle()) &&
			tt.HasText("第一本.txt") &&
			tt.HasText("第二本.txt") &&
			!tt.HasText("说明.md")
	})
	books, err := db.Books()
	if err != nil || len(books) != 0 {
		t.Fatalf("books imported before user chose entry: %v, %+v", err, books)
	}

	// Wide layout still shows and clicks entry buttons.
	tt.Resize(960, 680)
	if err := tt.Click(locales.ArchiveZipEntryA11y("第二本.txt")); err != nil {
		t.Fatalf("click zip entry 第二本.txt: %v", err)
	}
	waitUntil(t, tt, 5*time.Second, "chosen zip book on shelf and in DB", func() bool {
		bs, err := db.Books()
		return err == nil && len(bs) == 1 && strings.Contains(bs[0].Name, "第二本") && !app.shelfBusy.Peek()
	})

	bs, _ := db.Books()
	chs, err := db.Chapters(bs[0].URL)
	if err != nil || len(chs) < 2 {
		t.Fatalf("imported chapters = %d, err=%v", len(chs), err)
	}
	booksDir := filepath.Join(app.cfg.UserDataDir, "books")
	if rel, err := filepath.Rel(booksDir, bs[0].URL); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("book not persisted under userDataDir: %s", bs[0].URL)
	}
	if !strings.Contains(app.shelfStatus.Peek(), "已导入") {
		t.Fatalf("shelfStatus = %q", app.shelfStatus.Peek())
	}
	assertCleanTester(t, tt)
}

func TestLocalZipImportCancelSingleEmptyAndBatch(t *testing.T) {
	dir := t.TempDir()
	multiZip := filepath.Join(dir, "多本.zip")
	writeZipEntriesForUITest(t, multiZip, map[string]string{
		"甲书.txt": zipTestBookText("甲"),
		"乙书.txt": zipTestBookText("乙"),
	})
	singleZip := filepath.Join(dir, "单本.zip")
	writeZipEntriesForUITest(t, singleZip, map[string]string{"独本.txt": zipTestBookText("独")})
	emptyZip := filepath.Join(dir, "无书.zip")
	writeZipEntriesForUITest(t, emptyZip, map[string]string{"说明.md": "only docs"})

	var pickMu sync.Mutex
	nextPick := []string{multiZip}
	setPick := func(p string) {
		pickMu.Lock()
		nextPick = []string{p}
		pickMu.Unlock()
	}
	app, db := newTestApp(t, filepath.Join(dir, "zip2.db"), func(_ string, _ []string) ([]string, error) {
		pickMu.Lock()
		defer pickMu.Unlock()
		return nextPick, nil
	})
	app.cfg.UserDataDir = t.TempDir()
	tt := myui.NewTester(app.View, 360, 780)
	t.Cleanup(tt.Close)

	// Cancel multi-entry dialog -> nothing imported.
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "chooser entries before cancel", func() bool {
		return tt.HasText("甲书.txt") && tt.HasText("乙书.txt")
	})
	if err := tt.Click(locales.KitCancel()); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "chooser closed after cancel", func() bool {
		return app.shelf.zipImport != nil && !app.shelf.zipImport.open.Peek() && !tt.HasText(locales.ArchiveZipChooseTitle())
	})
	if bs, _ := db.Books(); len(bs) != 0 {
		t.Fatalf("cancel still imported books: %+v", bs)
	}

	// Single-entry ZIP imports without needing a choice.
	setPick(singleZip)
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "single-entry zip imported", func() bool {
		bs, err := db.Books()
		return err == nil && len(bs) == 1 && strings.Contains(bs[0].Name, "独本") && !app.shelfBusy.Peek()
	})

	// ZIP without books reports a clear status.
	setPick(emptyZip)
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "empty zip status message", func() bool {
		return strings.Contains(app.shelfStatus.Peek(), locales.ArchiveZipNoBooks())
	})

	// Batch import handles ZIP by importing every supported book inside it.
	app.ImportLocalFiles([]string{multiZip})
	waitUntil(t, tt, 5*time.Second, "batch zip import added both books", func() bool {
		bs, err := db.Books()
		if err != nil || len(bs) != 3 {
			return false
		}
		names := bs[0].Name + "|" + bs[1].Name + "|" + bs[2].Name
		return strings.Contains(names, "甲书") && strings.Contains(names, "乙书") && !app.shelfBusy.Peek()
	})
	assertCleanTester(t, tt)
}
