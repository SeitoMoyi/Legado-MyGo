package local

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"legado-mygo/core/local/mobi"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/core/text"
	"legado-mygo/internal/mobitest"
)

func writeMOBIFixture(t *testing.T, ext string, opt mobitest.Options) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fixture"+ext)
	if err := os.WriteFile(p, mobitest.BuildBytes(opt), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMOBILocalDetectImportAndRead(t *testing.T) {
	cover := mobitest.PNG(24, 32, color.RGBA{R: 120, A: 255})
	img := mobitest.PNG(18, 12, color.RGBA{G: 180, A: 255})
	body := `<html><head><title>忽略标题</title></head><body>` +
		`<p>第一<span style="display:none">隐藏文字</span>段<ruby>漢<rt>かん</rt></ruby></p>` +
		`<p>插图一：<img recindex="1" alt="图一"/> 插图二：<img src="kindle:embed:0001"/></p>` +
		`<mbp:pagebreak/><p>第二章正文</p></body></html>`
	opt := mobitest.Options{
		Title: "MOBI 元数据标题", ExthTitle: "MOBI 正式书名", Author: "作者A",
		Description: "<p>一段<b>简介</b></p>", Subjects: []string{"奇幻", "冒险"},
		HTML: body, Compression: 2, TrailingFlags: 3, ChunkSize: 64,
		CoverPNG: cover, Images: [][]byte{img},
		TOC: []mobitest.TOCEntry{
			{Title: "第一回", Anchor: `<p>第一`},
			{Title: "第二回", Anchor: "<p>第二章正文"},
		},
	}
	for _, ext := range []string{".mobi", ".azw", ".azw3", ".AZW3"} {
		t.Run(ext, func(t *testing.T) {
			p := writeMOBIFixture(t, ext, opt)
			f, err := DetectFormat(p)
			if err != nil || f != FormatMOBI {
				t.Fatalf("DetectFormat = %v, %v", f, err)
			}
			b, chs, err := Import(p)
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			if b.Name != "MOBI 正式书名" || b.Author != "作者A" || b.Intro != "一段 简介" ||
				b.Origin != model.LocalOrigin || b.Charset != "UTF-8" || IsLocalTXT(b) {
				t.Fatalf("book metadata mismatch: %+v", b)
			}
			if len(chs) != 2 || b.TotalChapterNum != 2 {
				t.Fatalf("expected 2 chapters, got %d", len(chs))
			}
			txt, err := Content(b, chs[0])
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(txt, "隐藏文字") || strings.Contains(txt, "忽略标题") ||
				!strings.Contains(txt, text.MarkRuby("漢", "かん")) ||
				!strings.Contains(txt, `<img src="mobi://0" alt="图一">`) ||
				!strings.Contains(txt, `<img src="mobi://0">`) {
				t.Fatalf("chapter 0 content mismatch: %q", txt)
			}
			txt2, err := Content(b, chs[1])
			if err != nil || !strings.Contains(txt2, "第二章正文") {
				t.Fatalf("chapter 1 content = %q err=%v", txt2, err)
			}
			cov, err := Cover(p, 0)
			if err != nil || !bytes.Equal(cov, cover) {
				t.Fatalf("Cover mismatch len=%d err=%v", len(cov), err)
			}
			raw, err := ReadMOBIImage(b, 0)
			if err != nil || !bytes.Equal(raw, img) {
				t.Fatalf("ReadMOBIImage mismatch err=%v", err)
			}
			// Chapters() reload path.
			reloaded, err := Chapters(b)
			if err != nil || len(reloaded) != 2 {
				t.Fatalf("Chapters reload n=%d err=%v", len(reloaded), err)
			}
		})
	}
}

func TestMOBILocalErrorsAndReimport(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	goodSrc := filepath.Join(dir, "pick.mobi")
	good := mobitest.BuildBytes(mobitest.Options{
		Title: "可持久化", Author: "甲",
		HTML: `<html><body><p>一</p><mbp:pagebreak/><p>二</p></body></html>`,
		TOC:  []mobitest.TOCEntry{{Title: "甲章", Anchor: "<p>一"}, {Title: "乙章", Anchor: "<p>二"}},
	})
	if err := os.WriteFile(goodSrc, good, 0o644); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(dir, "data")
	b1, _, err := ImportToStorePersistent(db, goodSrc, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveProgress(b1.URL, 1, 17, "乙章"); err != nil {
		t.Fatal(err)
	}
	// Re-pick with new content at a different source path: progress survives.
	if err := os.WriteFile(goodSrc, mobitest.BuildBytes(mobitest.Options{
		Title: "可持久化", Author: "甲",
		HTML: `<html><body><p>一v2</p><mbp:pagebreak/><p>二v2</p></body></html>`,
		TOC:  []mobitest.TOCEntry{{Title: "甲章", Anchor: "<p>一v2"}, {Title: "乙章", Anchor: "<p>二v2"}},
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	b2, chs2, err := ImportToStorePersistent(db, goodSrc, dataDir)
	if err != nil || b2.URL != b1.URL || b2.DurChapterIndex != 1 || b2.DurChapterPos != 17 || len(chs2) != 2 {
		t.Fatalf("re-import lost progress: b2=%+v err=%v", b2, err)
	}

	// DRM file: refused before copy, existing book untouched, clear error.
	drmSrc := filepath.Join(dir, "drm.azw3")
	if err := os.WriteFile(drmSrc, mobitest.BuildBytes(mobitest.Options{
		Title: "DRM书", Encryption: 1, HTML: "<p>secret</p>",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = ImportToStorePersistent(db, drmSrc, dataDir)
	if !errors.Is(err, ErrMOBIDRM) {
		t.Fatalf("expected ErrMOBIDRM, got %v", err)
	}
	if got, err := db.BookByName("DRM书", DefaultEPUBAuthor); err != nil || got != nil {
		t.Fatalf("DRM book should not be saved: %v %+v", err, got)
	}
	// Charset and compression sentinels.
	for _, tc := range []struct {
		opt  mobitest.Options
		want error
	}{
		{mobitest.Options{Encoding: 932, HTML: "<p>x</p>"}, ErrMOBICharset},
		{mobitest.Options{Compression: 99, HTML: "<p>x</p>"}, ErrMOBICompression},
	} {
		_, _, err := Import(writeMOBIFixture(t, ".mobi", tc.opt))
		if !errors.Is(err, tc.want) {
			t.Fatalf("Import error = %v, want %v", err, tc.want)
		}
	}
	// Overwriting cached book file with corrupt bytes invalidates cache and returns error, not panic.
	if err := os.WriteFile(b2.URL, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseMOBI(b2.URL); err == nil {
		t.Fatal("expected error opening corrupt overwrite")
	}
}

func TestMOBIImageSrcAndKindleVariants(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want int
		ok   bool
	}{
		{"mobi://0", 0, true},
		{"MOBI://12", 12, true},
		{"mobi://3?x=1", 3, true},
		{"mobi://", 0, false},
		{"mobi://-1", 0, false},
		{"mobi://01", 0, false},
		{"epub://0", 0, false},
		{"mobi:///0", 0, false},
	} {
		got, ok := ParseMOBIImageSrc(tc.src)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseMOBIImageSrc(%q) = %d, %v; want %d, %v", tc.src, got, ok, tc.want, tc.ok)
		}
	}
	if idx, ok := mobi.ResolveImageSrc("kindle:embed:001G?mime=image/png"); !ok || idx < 0 {
		t.Fatalf("base32 embed resolve: %d %v", idx, ok)
	}
}

func TestImportMOBIFromZip(t *testing.T) {
	dir := t.TempDir()
	data := mobitest.BuildBytes(mobitest.Options{
		Title: "包内书", Author: "甲",
		HTML: `<html><body><p>一</p><mbp:pagebreak/><p>二</p></body></html>`,
		TOC:  []mobitest.TOCEntry{{Title: "甲章", Anchor: "<p>一"}, {Title: "乙章", Anchor: "<p>二"}},
	})
	zipPath := filepath.Join(dir, "books.zip")
	makeZipWithEntries(t, zipPath, []struct {
		rawName []byte
		nonUTF8 bool
		body    []byte
	}{{rawName: []byte("包内书.azw3"), body: data}, {rawName: []byte("说明.pdf"), body: []byte("x")}})
	entries, err := ListArchiveBooks(zipPath)
	if err != nil || len(entries) != 1 || entries[0].Name != "包内书.azw3" {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	db, err := store.Open(filepath.Join(dir, "zip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	book, err := ImportArchiveBook(context.Background(), db, zipPath, entries[0].Name, filepath.Join(dir, "data"))
	if err != nil || book.Name != "包内书" {
		t.Fatalf("book %+v, %v", book, err)
	}
}

// AZW3 cover pages point at a flow whose SVG wraps the real picture.
func TestMOBISVGFlowCoverPage(t *testing.T) {
	svg := func(body string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` + body + `</svg>`
	}
	p := writeMOBIFixture(t, ".azw3", mobitest.Options{
		Title: "封面页", KF8: true, Compression: 2, ChunkSize: 64,
		Images: [][]byte{
			mobitest.PNG(5, 5, color.White),
			mobitest.PNG(7, 9, color.Black),
		},
		Flows: []string{
			"p { margin: 0 }",
			svg(`<image width="7" height="9" xlink:href="kindle:embed:0002?mime=image/png"/>`),
			svg(`<path d="M0 0L1 1"/>`),
			svg(`<image xlink:href="kindle:embed:0001"/><image xlink:href="kindle:embed:0002"/>`),
			"a { background: url(kindle:embed:0001) }",
		},
		KF8Sections: []mobitest.KF8SectionSpec{{Parts: []string{"<html><body><p>前</p>",
			`<img src="kindle:flow:0002?mime=image/svg+xml"/>` +
				`<img alt="矢量" src="kindle:flow:0003?mime=image/svg+xml"/>` +
				`<img alt="两张" src="kindle:flow:0004?mime=image/svg+xml"/>` +
				`<img alt="样式" src="kindle:flow:0005"/>` +
				`<img alt="越界" src="kindle:flow:000V"/>` +
				`<img alt="正文" src="kindle:flow:0000"/>`,
			"</body></html>"}}},
	})
	b, chs, err := Import(p)
	if err != nil || len(chs) != 1 {
		t.Fatalf("Import: %d chapters, %v", len(chs), err)
	}
	txt, err := Content(b, chs[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(txt, "<img") != 1 || !strings.Contains(txt, `<img src="mobi://1">`) {
		t.Fatalf("cover picture not found: %q", txt)
	}
	for _, alt := range []string{"矢量", "两张", "样式", "越界", "正文"} {
		if !strings.Contains(txt, "[插图："+alt+"]") {
			t.Errorf("%s should stay a placeholder: %q", alt, txt)
		}
	}
}
