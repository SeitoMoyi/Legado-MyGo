package export

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

	"legado-mygo/core/content"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

func testBook() *model.Book {
	b := &model.Book{
		URL:    "https://example.test/book/1",
		Name:   "测试&<书>",
		Author: "作者甲",
		Intro:  "<p>这是简介</p>",
	}
	b.SetUseReplaceRule(true)
	return b
}

func testChapters(n int) []*model.Chapter {
	out := make([]*model.Chapter, n)
	for i := 0; i < n; i++ {
		out[i] = &model.Chapter{
			BookURL: "https://example.test/book/1",
			URL:     fmt.Sprintf("https://example.test/book/1/%d", i+1),
			Title:   fmt.Sprintf("第%d章 标题", i+1),
			Index:   i,
		}
	}
	return out
}

func decodeAll(t *testing.T, data []byte, enc encoding.Encoding) string {
	t.Helper()
	out, err := io.ReadAll(transform.NewReader(bytes.NewReader(data), enc.NewDecoder()))
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	return string(out)
}

func TestWriteTXTCharsetsAndMissing(t *testing.T) {
	book := testBook()
	chs := testChapters(3)
	chs[1].IsVolume = true
	texts := map[string]string{chs[0].URL: "第一段坏词\n\n  第二段　&符号  ", chs[2].URL: "第三章正文"}
	deps := Deps{Content: func(ch *model.Chapter) (string, bool, error) {
		s, ok := texts[ch.URL]
		return s, ok, nil
	}}
	rule := &model.ReplaceRule{ID: 1, Name: "r", Pattern: "坏词", Replacement: "好词", ScopeContent: true, IsEnabled: true, TimeoutMillisecond: 3000}
	deps.Rules = content.RuleSet{Content: []*model.ReplaceRule{rule}}

	opts := Options{Format: FormatTXT, Charset: "UTF-8", UseReplace: true, ParagraphIndent: "　　"}
	var buf bytes.Buffer
	if err := WriteTXT(context.Background(), &buf, book, chs, opts, deps); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.HasPrefix(got, "\ufeff") {
		t.Fatalf("UTF-8 must not start with BOM: %q", got[:6])
	}
	for _, want := range []string{"测试&<书>\n作者：作者甲\n简介：\n　　这是简介", "第1章 标题\n　　第一段好词\n　　第二段　&符号", "第3章 标题"} {
		if !strings.Contains(got, want) {
			t.Errorf("TXT missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "坏词") {
		t.Errorf("replace rule not applied:\n%s", got)
	}
	if !strings.Contains(got, "第2章 标题\n\n") {
		t.Errorf("missing volume chapter should have title and no body:\n%s", got)
	}
	// Non-volume missing chapter gets Android's literal "null".
	chs[1].IsVolume = false
	buf.Reset()
	if err := WriteTXT(context.Background(), &buf, book, chs, opts, deps); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "第2章 标题\n　　null") {
		t.Errorf("missing normal chapter must be marked null:\n%s", buf.String())
	}

	// No titles and no replacement when disabled.
	opts.NoChapterName = true
	opts.UseReplace = false
	buf.Reset()
	if err := WriteTXT(context.Background(), &buf, book, chs, opts, deps); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "第1章") || !strings.Contains(buf.String(), "第一段坏词") {
		t.Errorf("NoChapterName/UseReplace=false not respected:\n%s", buf.String())
	}

	// GBK round trip.
	opts.Charset = "GBK"
	opts.UseReplace = true
	opts.NoChapterName = false
	buf.Reset()
	if err := WriteTXT(context.Background(), &buf, book, chs[:1], opts, deps); err != nil {
		t.Fatal(err)
	}
	gbk := decodeAll(t, buf.Bytes(), simplifiedchinese.GBK)
	if !strings.Contains(gbk, "第一段好词") {
		t.Errorf("GBK decoded text mismatch: %q", gbk)
	}

	// UTF-16 ("Unicode") has exactly one BOM at the very start.
	opts.Charset = "Unicode"
	buf.Reset()
	if err := WriteTXT(context.Background(), &buf, book, chs[:2], opts, deps); err != nil {
		t.Fatal(err)
	}
	if len(buf.Bytes()) < 2 || buf.Bytes()[0] != 0xFE || buf.Bytes()[1] != 0xFF {
		t.Fatalf("expected big-endian BOM, got % x", buf.Bytes()[:4])
	}
	u16 := decodeAll(t, buf.Bytes(), unicode.UTF16(unicode.BigEndian, unicode.UseBOM))
	if strings.Count(u16, "\ufeff") != 0 || strings.Count(u16, "测试&<书>") != 1 || !strings.Contains(u16, "第二段　&符号") {
		t.Errorf("UTF-16 roundtrip issue (BOM per line?): %q", u16)
	}

	// UTF-16LE without BOM.
	opts.Charset = "UTF-16LE"
	buf.Reset()
	if err := WriteTXT(context.Background(), &buf, book, chs[:1], opts, deps); err != nil {
		t.Fatal(err)
	}
	u16le := decodeAll(t, buf.Bytes(), unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM))
	if !strings.Contains(u16le, "第一段好词") {
		t.Errorf("UTF-16LE decode mismatch: %q", u16le)
	}

	// ASCII replaces non-ASCII with '?'.
	opts.Charset = "ASCII"
	buf.Reset()
	if err := WriteTXT(context.Background(), &buf, book, chs[:1], opts, deps); err != nil {
		t.Fatal(err)
	}
	for _, b := range buf.Bytes() {
		if b > 0x7f {
			t.Fatalf("non-ASCII byte %x in ASCII export", b)
		}
	}
	if !strings.Contains(buf.String(), "???") {
		t.Errorf("expected ? replacements in ASCII output")
	}
}

func TestLocalFallbackAndLocalBook(t *testing.T) {
	book := testBook()
	book.Type = model.BookLocal
	book.Origin = model.LocalOrigin
	chs := testChapters(2)
	opts := Options{Format: FormatTXT, Charset: "UTF-8"}
	var buf bytes.Buffer
	deps := Deps{
		Content: func(ch *model.Chapter) (string, bool, error) { return "", false, nil },
		Local:   func(ch *model.Chapter) (string, error) { return "本地正文" + ch.Title, nil },
	}
	if err := WriteTXT(context.Background(), &buf, book, chs, opts, deps); err != nil {
		t.Fatal(err)
	}
	if strings.Count(buf.String(), "本地正文") != 2 || strings.Contains(buf.String(), MissingText) {
		t.Errorf("local fallback text missing:\n%s", buf.String())
	}
}

func TestFileNameAndScopeAndPlanParts(t *testing.T) {
	book := testBook()
	book.Name = "剑来/第一卷:测试"
	got := FileName(book, "txt", 0, `name + " - " + author`)
	if strings.ContainsAny(got, `/\:`) || !strings.HasSuffix(got, ".txt") {
		t.Errorf("illegal characters not sanitized: %q", got)
	}
	got = FileName(book, "epub", 3, `name + "[" + epubIndex + "]"`)
	if !strings.Contains(got, "[3]") || !strings.HasSuffix(got, ".epub") {
		t.Errorf("split rule epubIndex missing: %q", got)
	}
	got = FileName(book, "txt", 0, `throw new Error("boom")`)
	if !strings.HasSuffix(got, ".txt") || !strings.Contains(got, "作者：") {
		t.Errorf("broken JS must fall back to default name: %q", got)
	}

	pos, err := ParseScope(" 3, 1-2, 2 ")
	if err != nil || len(pos) != 3 || pos[0] != 0 || pos[1] != 1 || pos[2] != 2 {
		t.Errorf("ParseScope got %v, %v", pos, err)
	}
	for _, bad := range []string{"0", "5-2", "a", "1,,2", "-1", "1-"} {
		if _, err := ParseScope(bad); err == nil {
			t.Errorf("ParseScope(%q) should fail", bad)
		}
	}
	all := testChapters(10)
	sel, err := SelectChapters(all, Options{CustomExport: true, Scope: "2,4-5,99"})
	if err != nil || len(sel) != 3 || sel[0].Index != 1 || sel[2].Index != 4 {
		t.Errorf("SelectChapters got %v, %v", sel, err)
	}
	if _, err := SelectChapters(all, Options{CustomExport: true, Scope: "99-100"}); !errors.Is(err, ErrEmptySelection) {
		t.Errorf("expected ErrEmptySelection, got %v", err)
	}
	opts := Options{Format: FormatEPUB, CustomExport: true, Scope: "1-7", EpubSize: 3, EpisodeFileNameRule: `name + "-" + epubIndex`}
	sel, err = SelectChapters(all, opts)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := PlanParts(book, sel, opts)
	if err != nil || len(parts) != 3 || len(parts[0].Chapters) != 3 || len(parts[2].Chapters) != 1 {
		t.Fatalf("PlanParts got %+v, %v", parts, err)
	}
	if !strings.HasSuffix(parts[1].FileName, "-2.epub") {
		t.Errorf("part 2 name wrong: %q", parts[1].FileName)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 200, G: 10, B: 20, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWriteEPUBStructureAndRoundTrip(t *testing.T) {
	book := testBook()
	chs := testChapters(4)
	chs[2].IsVolume = true // volume heading with no content
	pngData := pngBytes(t)
	texts := map[string]string{
		chs[0].URL: "第1章正文第一段\n第1章第二段 & <tag>",
		chs[1].URL: `图前文字<img src="https://img.test/a.png" alt="插图甲"/>图后文字`,
	}
	deps := Deps{
		Content: func(ch *model.Chapter) (string, bool, error) {
			s, ok := texts[ch.URL]
			return s, ok, nil
		},
		Cover: func(ctx context.Context) ([]byte, error) { return pngData, nil },
		Image: func(ctx context.Context, ch *model.Chapter, absURL string) ([]byte, error) {
			if absURL == "https://img.test/a.png" {
				return pngData, nil
			}
			return nil, fmt.Errorf("not found")
		},
	}
	path := filepath.Join(t.TempDir(), "out.epub")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteEPUB(context.Background(), f, book, chs, Options{Format: FormatEPUB}, deps); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// Raw local file header checks: first entry stored, no extra field, exact 20-byte mimetype.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw[:4]) != "PK\x03\x04" {
		t.Fatalf("first signature = %q", raw[:4])
	}
	if method := binary.LittleEndian.Uint16(raw[8:10]); method != 0 {
		t.Fatalf("mimetype method = %d, want 0 (stored)", method)
	}
	compSize := binary.LittleEndian.Uint32(raw[18:22])
	uncompSize := binary.LittleEndian.Uint32(raw[22:26])
	nameLen := int(binary.LittleEndian.Uint16(raw[26:28]))
	extraLen := int(binary.LittleEndian.Uint16(raw[28:30]))
	if compSize != 20 || uncompSize != 20 || nameLen != 8 || extraLen != 0 {
		t.Fatalf("mimetype header sizes/lengths wrong: comp=%d uncomp=%d nameLen=%d extraLen=%d", compSize, uncompSize, nameLen, extraLen)
	}
	if string(raw[30:30+nameLen]) != "mimetype" || string(raw[38:58]) != "application/epub+zip" {
		t.Fatalf("mimetype entry bytes wrong: %q / %q", raw[30:38], raw[38:58])
	}

	// Container, OPF manifest/spine, nav, NCX exist and parse as XML.
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]*zip.File{}
	for _, zf := range zr.File {
		entries[zf.Name] = zf
	}
	for _, want := range []string{"mimetype", "META-INF/container.xml", "OEBPS/content.opf", "OEBPS/nav.xhtml", "OEBPS/toc.ncx", "OEBPS/Text/cover.xhtml", "OEBPS/Images/cover.png"} {
		if entries[want] == nil {
			t.Errorf("missing zip entry %s", want)
		}
	}
	for name, zf := range entries {
		if zf.FileHeader.Method == zip.Deflate || zf.Name == "mimetype" {
			rc, err := zf.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(rc)
			rc.Close()
			if strings.HasSuffix(name, ".xhtml") || strings.HasSuffix(name, ".opf") || strings.HasSuffix(name, ".ncx") || strings.HasSuffix(name, ".xml") {
				dec := xml.NewDecoder(bytes.NewReader(data))
				for {
					if _, err := dec.Token(); err != nil {
						if err != io.EOF {
							t.Errorf("invalid XML in %s: %v", name, err)
						}
						break
					}
				}
			}
		}
	}
	zr.Close()

	// Our own EPUB reader opens it with the same chapters and text.
	lbook, lchs, err := local.ParseEPUB(path)
	if err != nil {
		t.Fatalf("local.ParseEPUB failed: %v", err)
	}
	if lbook.Name != book.Name || lbook.Author != "作者甲" {
		t.Errorf("metadata mismatch: name=%q author=%q", lbook.Name, lbook.Author)
	}
	if len(lchs) != 4 {
		t.Fatalf("chapter count = %d, want 4", len(lchs))
	}
	for i, ch := range lchs {
		if ch.Title != chs[i].Title {
			t.Errorf("chapter %d title = %q, want %q", i, ch.Title, chs[i].Title)
		}
		body, err := local.ReadEPUBChapter(lbook, ch)
		if err != nil {
			t.Fatalf("ReadEPUBChapter %d: %v", i, err)
		}
		switch i {
		case 0:
			if !strings.Contains(body, "第1章正文第一段") || !strings.Contains(body, "第1章第二段 & <tag>") {
				t.Errorf("ch0 text mismatch: %q", body)
			}
		case 1:
			if !strings.Contains(body, "图前文字") || !strings.Contains(body, "图后文字") || !strings.Contains(body, "epub://") {
				t.Errorf("ch1 image/text mismatch: %q", body)
			}
			for _, line := range strings.Split(body, "\n") {
				if zp, ok := local.ParseEPUBImageSrc(line); ok {
					img, err := local.ReadEPUBImage(lbook, zp)
					if err != nil || !bytes.Equal(img, pngData) {
						t.Errorf("embedded image mismatch: len=%d err=%v", len(img), err)
					}
				}
			}
		case 2:
			if strings.TrimSpace(strings.ReplaceAll(body, ch.Title, "")) != "" {
				t.Errorf("empty volume chapter should have no body text: %q", body)
			}
		case 3:
			if !strings.Contains(body, MissingText) {
				t.Errorf("missing chapter not marked null in EPUB: %q", body)
			}
			if strings.Contains(body, "第1章正文第一段") || strings.Contains(body, "图前文字") {
				t.Errorf("last chapter leaked other spine content: %q", body)
			}
		}
	}
}

type discardCounter struct {
	bytes    int64
	writes   int
	maxWrite int
}

func (d *discardCounter) Write(p []byte) (int, error) {
	d.bytes += int64(len(p))
	d.writes++
	if len(p) > d.maxWrite {
		d.maxWrite = len(p)
	}
	return len(p), nil
}

func TestExportCancelAndStreaming3000(t *testing.T) {
	book := testBook()
	chs := testChapters(3000)
	deps := Deps{
		Content: func(ch *model.Chapter) (string, bool, error) {
			return strings.Repeat("正文内容一段。", 40), true, nil
		},
	}
	runtime.GC()
	var m1, m2 runtime.MemStats
	runtime.ReadMemStats(&m1)

	dw := &discardCounter{}
	lastDone := 0
	deps.Progress = func(done, total int) {
		lastDone = done
		if total != 3000 {
			t.Errorf("unexpected total %d", total)
		}
	}
	if err := WriteTXT(context.Background(), dw, book, chs, Options{Charset: "UTF-8"}, deps); err != nil {
		t.Fatal(err)
	}
	if lastDone != 3000 || dw.bytes < 3000*200 {
		t.Errorf("3000-chapter TXT streaming failed: done=%d bytes=%d", lastDone, dw.bytes)
	}
	runtime.GC()
	runtime.ReadMemStats(&m2)
	// Body is generated on demand per chapter (~480 B); heap growth must stay small.
	if m2.HeapAlloc > m1.HeapAlloc+32<<20 {
		t.Errorf("heap grew by %d bytes during 3000-chapter export", m2.HeapAlloc-m1.HeapAlloc)
	}

	// EPUB 3000 chapters into a counter writer.
	dw2 := &discardCounter{}
	progress := 0
	deps.Progress = func(done, total int) { progress = done }
	if err := WriteEPUB(context.Background(), dw2, book, chs, Options{Format: FormatEPUB}, deps); err != nil {
		t.Fatal(err)
	}
	if progress != 3000 || dw2.bytes < 3000*100 {
		t.Errorf("3000-chapter EPUB streaming failed: progress=%d bytes=%d", progress, dw2.bytes)
	}

	// Cancellation stops promptly.
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	deps.Progress = func(done, total int) {
		n = done
		if done == 5 {
			cancel()
		}
	}
	err := WriteTXT(ctx, io.Discard, book, chs, Options{Charset: "UTF-8"}, deps)
	if !errors.Is(err, context.Canceled) || n != 5 {
		t.Errorf("cancelled TXT: err=%v done=%d", err, n)
	}
	err = WriteEPUB(ctx, io.Discard, book, chs, Options{Format: FormatEPUB}, deps)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled EPUB: err=%v", err)
	}
}

func TestEPUBRelativeChapterImageBase(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\n00000000000000000000")
	book := &model.Book{URL: "https://example.test/book/1", Name: "相对图", TocURL: "https://example.test/book/1/toc"}
	chs := []*model.Chapter{
		{BookURL: book.URL, URL: "/ch/1", Title: "第一章", Index: 0},
		{BookURL: book.URL, URL: "ch/2", Title: "第二章", Index: 1, BaseURL: "https://example.test/other/toc"},
	}
	gotURLs := make(chan string, 4)
	deps := Deps{
		Content: func(ch *model.Chapter) (string, bool, error) {
			return "正文\n<img src=\"img.png\"/>", true, nil
		},
		Image: func(ctx context.Context, ch *model.Chapter, absURL string) ([]byte, error) {
			gotURLs <- absURL
			return pngBytes, nil
		},
	}
	var buf bytes.Buffer
	if err := WriteEPUB(context.Background(), &buf, book, chs, Options{Format: FormatEPUB, Charset: "UTF-8"}, deps); err != nil {
		t.Fatal(err)
	}
	close(gotURLs)
	var urls []string
	for u := range gotURLs {
		urls = append(urls, u)
	}
	want := []string{"https://example.test/book/1/img.png", "https://example.test/other/img.png"}
	if !slices.Equal(urls, want) {
		t.Errorf("image URLs = %v, want %v", urls, want)
	}
}

func TestTXTUnsupportedCharactersBecomeQuestionMarks(t *testing.T) {
	book := &model.Book{URL: "https://a.test/b", Name: "书", Author: "甲"}
	ch := &model.Chapter{BookURL: book.URL, URL: "https://a.test/1", Title: "第一章"}
	deps := Deps{Content: func(*model.Chapter) (string, bool, error) { return "中文😀尾巴", true, nil }}
	for charset, want := range map[string]string{"GBK": "中文?尾巴", "GB2312": "中文?尾巴", "GB18030": "中文😀尾巴", "UTF-16LE": "中文😀尾巴", "ISO-8859-1": "????"} {
		var out bytes.Buffer
		if err := WriteTXT(context.Background(), &out, book, []*model.Chapter{ch}, Options{Charset: charset}, deps); err != nil {
			t.Fatalf("%s: %v", charset, err)
		}
		enc, _, err := encoderFor(charset)
		if err != nil {
			t.Fatal(err)
		}
		got, err := enc.NewDecoder().String(out.String())
		if err != nil || !strings.Contains(got, want) {
			t.Errorf("%s: %q, %v", charset, got, err)
		}
	}
}

func TestLocalReadErrorStopsTheExport(t *testing.T) {
	book := &model.Book{URL: "/gone.epub", Origin: model.LocalOrigin, Name: "书"}
	deps := Deps{Local: func(*model.Chapter) (string, error) { return "", errors.New("文件不见了") }}
	err := WriteTXT(context.Background(), &bytes.Buffer{}, book, []*model.Chapter{{URL: "1", Title: "一"}}, Options{}, deps)
	if err == nil || !strings.Contains(err.Error(), "文件不见了") {
		t.Fatalf("err = %v", err)
	}
}

func TestEPUBPictureWithRequestOptions(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nrest")
	book := &model.Book{URL: "https://a.test/b", Name: "书"}
	ch := &model.Chapter{URL: "https://a.test/1", Title: "一"}
	good := `https://a.test/1.png,{"headers":{"Referer":"https://a.test/?a=1&b=2"}}`
	bad := `https://a.test/2.png,{"method":"GET"}`
	deps := Deps{
		Content: func(*model.Chapter) (string, bool, error) {
			return "前<img src=\"" + good + "\">后\n<img src=\"" + bad + "\">", true, nil
		},
		Image: func(_ context.Context, _ *model.Chapter, address string) ([]byte, error) {
			if address == good {
				return png, nil
			}
			return nil, errors.New("404")
		},
	}
	var out bytes.Buffer
	if err := WriteEPUB(context.Background(), &out, book, []*model.Chapter{ch}, Options{Format: FormatEPUB}, deps); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	pictures, page := 0, ""
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "OEBPS/Images/") {
			pictures++
		}
		if f.Name == "OEBPS/Text/chapter_0.xhtml" {
			r, _ := f.Open()
			data, _ := io.ReadAll(r)
			page = string(data)
		}
	}
	if pictures != 1 || strings.Contains(page, "Referer") || strings.Contains(page, "method") ||
		!strings.Contains(page, `src="../Images/`) || !strings.Contains(page, `src="https://a.test/2.png"`) {
		t.Fatalf("pictures %d, page %s", pictures, page)
	}
}
