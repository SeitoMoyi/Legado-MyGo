package local

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/core/store"
	"legado-mygo/internal/rartest"
)

func makeZipWithEntries(t *testing.T, path string, items []struct {
	rawName []byte
	nonUTF8 bool
	body    []byte
}) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, it := range items {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: string(it.rawName), NonUTF8: it.nonUTF8, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(it.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestListAndImportZipBookEntries(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "books.zip")
	gbkName, _ := simplifiedchinese.GBK.NewEncoder().String("第一卷/古书.txt")
	gbkText := "第一章 开篇\n" + strings.Repeat("春风又绿江南岸，明月何时照我还。", 20) + "\n第二章 继续\n后文内容。\n"
	gbkBody, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(gbkText))

	var epubBuf bytes.Buffer
	ew := zip.NewWriter(&epubBuf)
	for _, f := range []struct{ name, body string }{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		{"content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>包内EPUB</dc:title><dc:creator>作者乙</dc:creator></metadata><manifest><item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`},
		{"c1.xhtml", `<html><body><h1>第一章</h1><p>包内 EPUB 正文。</p></body></html>`},
	} {
		w, _ := ew.Create(f.name)
		_, _ = w.Write([]byte(f.body))
	}
	_ = ew.Close()

	makeZipWithEntries(t, zipPath, []struct {
		rawName []byte
		nonUTF8 bool
		body    []byte
	}{
		{rawName: []byte(gbkName), nonUTF8: true, body: gbkBody},
		{rawName: []byte("sub/样书.epub"), body: epubBuf.Bytes()},
		{rawName: []byte("readme.md"), body: []byte("not a book")},
		{rawName: []byte("封面.jpg"), nonUTF8: true, body: []byte{0xff, 0xd8}},
	})

	entries, err := ListArchiveBooks(zipPath)
	if err != nil {
		t.Fatalf("ListArchiveBooks: %v", err)
	}
	if len(entries) != 2 || entries[0].Name != "第一卷/古书.txt" || entries[1].Name != "sub/样书.epub" {
		t.Fatalf("entries = %+v", entries)
	}

	db, err := store.Open(filepath.Join(dir, "books.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	userData := t.TempDir()
	ctx := context.Background()

	book, err := ImportArchiveBook(ctx, db, zipPath, "第一卷/古书.txt", userData)
	if err != nil {
		t.Fatalf("import GBK txt entry: %v", err)
	}
	if book.Name != "古书" || len(book.URL) == 0 {
		t.Fatalf("unexpected book: %+v", book)
	}
	booksDir := filepath.Join(userData, "books")
	if rel, err := filepath.Rel(booksDir, book.URL); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("book not persisted under userDataDir/books: %s", book.URL)
	}
	chs, err := db.Chapters(book.URL)
	if err != nil || len(chs) != 2 {
		t.Fatalf("chapters = %d, err=%v", len(chs), err)
	}

	// Delete archive: durable copy remains and re-import keeps URL.
	_ = os.Remove(zipPath)
	if st, err := os.Stat(book.URL); err != nil || st.IsDir() {
		t.Fatalf("durable book missing after zip removal: %v", err)
	}
	makeZipWithEntries(t, zipPath, []struct {
		rawName []byte
		nonUTF8 bool
		body    []byte
	}{{rawName: []byte("第一卷/古书.txt"), nonUTF8: false, body: gbkBody}})
	again, err := ImportArchiveBook(ctx, db, zipPath, "第一卷/古书.txt", userData)
	if err != nil || again.URL != book.URL {
		t.Fatalf("re-import URL changed: %v (%s vs %s)", err, again.URL, book.URL)
	}

	if _, err := ImportArchiveBook(ctx, db, zipPath, "missing.txt", userData); err == nil {
		t.Fatal("expected error for missing entry")
	}
	if _, err := ImportArchiveBook(ctx, db, zipPath, "../evil.txt", userData); err == nil {
		t.Fatal("expected error for traversal entry")
	}

	// The same book in a RAR keeps its place on the shelf.
	rarName, _ := simplifiedchinese.GBK.NewEncoder().String("第一卷\\古书.txt")
	rarPath := filepath.Join(dir, "books.RAR")
	_ = os.WriteFile(rarPath, rartest.Build(rartest.File{Name: rarName, Body: gbkBody}, rartest.File{Name: "readme.md", Body: []byte("x")}), 0o600)
	inRar, err := ListArchiveBooks(rarPath)
	if err != nil || len(inRar) != 1 || inRar[0].Name != "第一卷/古书.txt" {
		t.Fatalf("rar ListArchiveBooks = %v, %v", inRar, err)
	}
	fromRar, err := ImportArchiveBook(ctx, db, rarPath, inRar[0].Name, userData)
	if err != nil || fromRar.URL != book.URL {
		t.Fatalf("import from rar = %v, %v", fromRar, err)
	}

	// 7z has no library and is refused with a clear message.
	if _, err := ListArchiveBooks(filepath.Join(dir, "books.7z")); err == nil || !strings.Contains(err.Error(), "7Z") {
		t.Fatalf("7z ListArchiveBooks err = %v", err)
	}
}

func TestListArchiveBooksRejectsTraversal(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "evil.zip")
	makeZipWithEntries(t, zipPath, []struct {
		rawName []byte
		nonUTF8 bool
		body    []byte
	}{{rawName: []byte("../escape.txt"), body: []byte("x")}})
	if _, err := ListArchiveBooks(zipPath); err == nil {
		t.Fatal("expected traversal entry to be rejected")
	}
}

// Illustrated EPUBs are larger than what fits in memory comfortably.
func TestImportLargeEPUBFromZip(t *testing.T) {
	dir := t.TempDir()
	var epub bytes.Buffer
	ew := zip.NewWriter(&epub)
	add := func(name string, body []byte) {
		w, err := ew.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(body)
	}
	add("mimetype", []byte("application/epub+zip"))
	add("META-INF/container.xml", []byte(`<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`))
	add("c.opf", []byte(`<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>大书</dc:title></metadata><manifest><item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`))
	add("c1.xhtml", []byte(`<html><body><h1>第一章</h1><p>正文。</p></body></html>`))
	add("big.jpg", make([]byte, 70<<20))
	if err := ew.Close(); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(dir, "big.zip")
	makeZipWithEntries(t, zipPath, []struct {
		rawName []byte
		nonUTF8 bool
		body    []byte
	}{{rawName: []byte("大书.epub"), body: epub.Bytes()}})
	db, err := store.Open(filepath.Join(dir, "big.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	book, err := ImportArchiveBook(context.Background(), db, zipPath, "大书.epub", filepath.Join(dir, "data"))
	if err != nil || book.Name != "大书" {
		t.Fatalf("book %+v, %v", book, err)
	}
}
