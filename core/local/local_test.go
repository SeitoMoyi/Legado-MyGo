package local

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/core/content"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func TestTXTUTF8AndGBK(t *testing.T) {
	dir := t.TempDir()
	sample := "序言：这是一段开篇简介。\n\n第一章 江南夜雨\n雨落在青石板上，声音清脆。\n渡口见——别带旁人。\n\n第二章 孤舟独影\n灯火映在水面上，缓缓摇曳。\n"

	// 1. UTF-8 with BOM
	utf8Path := filepath.Join(dir, "江南夜雨.txt")
	utf8Bytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(sample)...)
	if err := os.WriteFile(utf8Path, utf8Bytes, 0o644); err != nil {
		t.Fatal(err)
	}
	book, chs, err := Import(utf8Path)
	if err != nil {
		t.Fatalf("Import UTF-8 failed: %v", err)
	}
	if book.Name != "江南夜雨" || book.Charset != "UTF-8" || !IsLocal(book) {
		t.Fatalf("unexpected book metadata: %+v", book)
	}
	if len(chs) != 3 {
		t.Fatalf("got %d chapters, want 3 (前言 + 2章): %+v", len(chs), chs)
	}
	if chs[0].Title != "前言" || chs[1].Title != "第一章 江南夜雨" || chs[2].Title != "第二章 孤舟独影" {
		t.Fatalf("unexpected chapter titles: %q, %q, %q", chs[0].Title, chs[1].Title, chs[2].Title)
	}
	body, err := Content(book, chs[1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "雨落在青石板上") || !strings.Contains(body, "渡口见——别带旁人") {
		t.Fatalf("unexpected chapter 1 body: %q", body)
	}
	if !strings.HasPrefix(body, "第一章 江南夜雨\n") {
		t.Fatalf("raw chapter body should keep the title line: %q", body)
	}
	processed, err := content.Process(context.Background(), body, book, chs[1], content.RuleSet{}, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !processed.SameTitleRemoved || strings.HasPrefix(processed.Text, "第一章") || !strings.Contains(processed.Text, "雨落在青石板上") {
		t.Fatalf("default processing should strip duplicate title: %+v", processed)
	}
	kept, err := content.Process(context.Background(), body, book, chs[1], content.RuleSet{}, content.Options{KeepSameTitle: true})
	if err != nil {
		t.Fatal(err)
	}
	if kept.SameTitleRemoved || kept.Text != body {
		t.Fatalf("KeepSameTitle should keep raw text: %+v", kept)
	}

	// 2. GBK encoded TXT
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	gbkPath := filepath.Join(dir, "gbk_sample.txt")
	if err := os.WriteFile(gbkPath, gbkBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	gbkBook, gbkChs, err := Import(gbkPath)
	if err != nil {
		t.Fatalf("Import GBK failed: %v", err)
	}
	if gbkBook.Charset != "GB18030" {
		t.Fatalf("GBK charset detected as %q, want GB18030", gbkBook.Charset)
	}
	if len(gbkChs) != 3 || gbkChs[1].Title != "第一章 江南夜雨" {
		t.Fatalf("unexpected GBK chapters: %+v", gbkChs)
	}
	gbkBody, err := Content(gbkBook, gbkChs[2])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gbkBody, "灯火映在水面上") {
		t.Fatalf("unexpected GBK chapter 2 body: %q", gbkBody)
	}
}

func TestTXTNoTocFallbackChunking(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for range 400 {
		b.WriteString("这一段没有任何章节标题标记，用于测试默认按字数切分功能。\n")
	}
	p := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	book, chs, err := Import(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(chs) < 2 {
		t.Fatalf("expected multiple fallback chunks, got %d", len(chs))
	}
	body, err := Content(book, chs[0])
	if err != nil || !strings.Contains(body, "没有任何章节标题") {
		t.Fatalf("unexpected chunk content: %q, err=%v", body, err)
	}
}

func writeTestEPUB(t *testing.T, dst string, useEPUB3 bool) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	add("mimetype", "application/epub+zip")
	add("META-INF/container.xml", `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`)

	if useEPUB3 {
		add("OEBPS/content.opf", `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>山海测试集</dc:title>
    <dc:creator>测试作者</dc:creator>
    <dc:description>一本用于离线验证的 EPUB3 样书。</dc:description>
  </metadata>
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/>
    <item id="c2" href="ch2.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine><itemref idref="c1"/><itemref idref="c2"/></spine>
</package>`)
		add("OEBPS/nav.xhtml", `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<body><nav epub:type="toc"><ol>
  <li><a href="ch1.xhtml#s1">第一回 初见</a></li>
  <li><a href="ch1.xhtml#s2">第二回 续篇</a></li>
  <li><a href="ch2.xhtml">第三回 归途</a></li>
</ol></nav></body></html>`)
	} else {
		add("OEBPS/content.opf", `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>山海旧版</dc:title>
    <dc:creator>古籍整理</dc:creator>
  </metadata>
  <manifest>
    <item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
    <item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/>
    <item id="c2" href="ch2.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine toc="ncx"><itemref idref="c1"/><itemref idref="c2"/></spine>
</package>`)
		add("OEBPS/toc.ncx", `<?xml version="1.0" encoding="UTF-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
  <navMap>
    <navPoint id="p1"><navLabel><text>第一回 初见</text></navLabel><content src="ch1.xhtml#s1"/></navPoint>
    <navPoint id="p2"><navLabel><text>第二回 续篇</text></navLabel><content src="ch1.xhtml#s2"/></navPoint>
    <navPoint id="p3"><navLabel><text>第三回 归途</text></navLabel><content src="ch2.xhtml"/></navPoint>
  </navMap>
</ncx>`)
	}

	add("OEBPS/ch1.xhtml", `<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><head><title>第一回</title><style>p{color:red}</style></head>
<body>
  <h1 id="s1">第一回 初见</h1>
  <p>山风拂过竹林。</p>
  <img src="cover.jpg" alt="竹林月夜"/>
  <h2 id="s2">第二回 续篇</h2>
  <p>云开见月，路径渐明。</p>
</body></html>`)
	add("OEBPS/ch2.xhtml", `<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><body>
  <h1>第三回 归途</h1>
  <p>渡口灯火未熄。</p>
  <img src="boat.png"/>
</body></html>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEPUB2And3WithImagePlaceholdersAndStore(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name     string
		epub3    bool
		wantName string
	}{
		{"epub3", true, "山海测试集"},
		{"epub2", false, "山海旧版"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name+".epub")
			writeTestEPUB(t, p, tc.epub3)
			book, chs, err := Import(p)
			if err != nil {
				t.Fatalf("Import failed: %v", err)
			}
			if book.Name != tc.wantName {
				t.Fatalf("book.Name = %q, want %q", book.Name, tc.wantName)
			}
			if len(chs) != 3 {
				t.Fatalf("len(chs) = %d, want 3", len(chs))
			}
			c0, err := Content(book, chs[0])
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(c0, "山风拂过竹林") || !strings.Contains(c0, "[插图：竹林月夜]") {
				t.Fatalf("ch0 unexpected content: %q", c0)
			}
			if !strings.HasPrefix(c0, "第一回 初见\n") {
				t.Fatalf("raw EPUB chapter should keep the title line: %q", c0)
			}
			processed, err := content.Process(context.Background(), c0, book, chs[0], content.RuleSet{}, content.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !processed.SameTitleRemoved || strings.HasPrefix(processed.Text, "第一回") || !strings.Contains(processed.Text, "山风拂过竹林") {
				t.Fatalf("default processing should strip duplicate title: %+v", processed)
			}
			kept, err := content.Process(context.Background(), c0, book, chs[0], content.RuleSet{}, content.Options{KeepSameTitle: true})
			if err != nil {
				t.Fatal(err)
			}
			if kept.SameTitleRemoved || kept.Text != c0 {
				t.Fatalf("KeepSameTitle should keep raw EPUB text: %+v", kept)
			}
			if strings.Contains(c0, "云开见月") {
				t.Fatalf("ch0 leaked into #s2 fragment: %q", c0)
			}
			c1, err := Content(book, chs[1])
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(c1, "云开见月") || strings.Contains(c1, "山风拂过竹林") {
				t.Fatalf("ch1 unexpected content: %q", c1)
			}
			c2, err := Content(book, chs[2])
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(c2, "渡口灯火未熄") || !strings.Contains(c2, "[插图]") {
				t.Fatalf("ch2 unexpected content: %q", c2)
			}
		})
	}

	// Verify ImportToStore preserves progress on re-import.
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := filepath.Join(dir, "epub3.epub")
	b, _, err := ImportToStore(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if b.Origin != model.LocalOrigin {
		t.Fatalf("origin = %q", b.Origin)
	}
	if err := db.SaveProgress(b.URL, 2, 42, "第三回 归途"); err != nil {
		t.Fatal(err)
	}
	b2, _, err := ImportToStore(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if b2.DurChapterIndex != 2 || b2.DurChapterPos != 42 {
		t.Fatalf("progress lost on re-import: index=%d pos=%d", b2.DurChapterIndex, b2.DurChapterPos)
	}

	// Picker paths are copied into durable user data before being stored,
	// preserving clean display name and OriginName without hash prefixes.
	picked := filepath.Join(dir, "sample_utf8.txt")
	if err := os.WriteFile(picked, []byte("第一章\n持久化测试正文"), 0o644); err != nil {
		t.Fatal(err)
	}
	durable := filepath.Join(dir, "userdata")
	b3, _, err := ImportToStorePersistent(db, picked, durable)
	if err != nil {
		t.Fatal(err)
	}
	if b3.URL == picked || !strings.Contains(b3.URL, filepath.Join("userdata", "books")) {
		t.Fatalf("book path was not persisted: %q", b3.URL)
	}
	if b3.Name != "sample_utf8" {
		t.Fatalf("persisted TXT book.Name = %q, want %q", b3.Name, "sample_utf8")
	}
	if b3.OriginName != "sample_utf8.txt" {
		t.Fatalf("persisted TXT book.OriginName = %q, want %q", b3.OriginName, "sample_utf8.txt")
	}
	if _, err := os.Stat(b3.URL); err != nil {
		t.Fatalf("durable copy missing: %v", err)
	}
	// Re-importing the same source path is idempotent and keeps reading progress.
	if err := db.SaveProgress(b3.URL, 0, 12, "第一章"); err != nil {
		t.Fatal(err)
	}
	b3Again, _, err := ImportToStorePersistent(db, picked, durable)
	if err != nil {
		t.Fatal(err)
	}
	if b3Again.URL != b3.URL || b3Again.Name != "sample_utf8" || b3Again.DurChapterPos != 12 {
		t.Fatalf("re-import mismatch: url=%q name=%q pos=%d", b3Again.URL, b3Again.Name, b3Again.DurChapterPos)
	}
	// Re-importing the durable copy directly also keeps the clean name.
	b3Direct, _, err := ImportToStorePersistent(db, b3.URL, durable)
	if err != nil {
		t.Fatal(err)
	}
	if b3Direct.URL != b3.URL || b3Direct.Name != "sample_utf8" || b3Direct.OriginName != "sample_utf8.txt" {
		t.Fatalf("direct durable re-import mismatch: %+v", b3Direct)
	}
}
