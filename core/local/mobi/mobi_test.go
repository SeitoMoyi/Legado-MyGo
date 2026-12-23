package mobi_test

import (
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"legado-mygo/core/local/mobi"
	"legado-mygo/internal/mobitest"
)

func writeBook(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "book.mobi")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKF6VariantsAndMetadata(t *testing.T) {
	cover := mobitest.PNG(40, 60, color.RGBA{R: 200, A: 255})
	img0 := mobitest.PNG(20, 20, color.RGBA{G: 200, A: 255})
	img1 := mobitest.PNG(30, 30, color.RGBA{B: 200, A: 255})

	for _, tc := range []struct {
		name  string
		comp  uint16
		trail uint32
		enc   uint32
	}{
		{"plain-utf8", 1, 0, 65001},
		{"lz77-utf8", 2, 0, 65001},
		{"lz77-trail2", 2, 0x2, 65001},
		{"lz77-trail3", 2, 0x3, 65001},
		{"huff-utf8", 17480, 0, 65001},
		{"huff-trail3", 17480, 0x3, 65001},
		{"huff-cp1252", 17480, 0x2, 1252},
	} {
		t.Run(tc.name, func(t *testing.T) {
			htmlUse := "<html><head><title>开篇</title></head><body><p>Alpha chapter text</p><mbp:pagebreak/>" +
				"<p>第二卷内容 with image <img recindex=\"1\"/> and <img src=\"kindle:embed:0002?mime=image/png\"/></p>" +
				"<mbp:pagebreak/><p>Final pagebreak tail</p></body></html>"
			titleFront, titleVol, volAnchor, bodyWant := "开篇", "第一卷", "<p>第二卷内容", "第二卷内容"
			if tc.enc == 1252 {
				htmlUse = strings.ReplaceAll(htmlUse, "开篇", "Opening")
				htmlUse = strings.ReplaceAll(htmlUse, "第二卷内容", "Volume body")
				titleFront, titleVol, volAnchor, bodyWant = "Opening", "Volume One", "<p>Volume body", "Volume body"
			}
			r := mobitest.Build(mobitest.Options{
				Title: "书标题", ExthTitle: "EXTH书名", Author: "作者甲", ExtraAuthors: []string{"作者乙"},
				Description: "<p>简介</p>", Publisher: "出版社", Language: "zh", Subjects: []string{"奇幻", "冒险"},
				HTML: htmlUse, Encoding: tc.enc, Compression: tc.comp, TrailingFlags: tc.trail,
				ChunkSize: 300, CoverPNG: cover, Images: [][]byte{img0, img1},
				TOC: []mobitest.TOCEntry{
					{Title: titleVol, Anchor: volAnchor, Children: []mobitest.TOCEntry{
						{Title: titleVol + " 1", Anchor: volAnchor},
						{Title: "Last", Anchor: "<p>Final pagebreak"},
					}},
				},
			})
			b, err := mobi.Open(writeBook(t, r.Data))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			meta := b.Metadata()
			if meta.Title != "EXTH书名" || len(meta.Authors) != 2 || meta.Authors[1] != "作者乙" ||
				meta.Publisher != "出版社" || meta.Language != "zh" || len(meta.Subjects) != 2 {
				t.Fatalf("unexpected metadata: %+v", meta)
			}
			cov, err := b.Cover(10 << 20)
			if err != nil || !bytes.Equal(cov, cover) {
				t.Fatalf("cover mismatch: len=%d err=%v", len(cov), err)
			}
			chs := b.Chapters()
			if len(chs) != 4 {
				t.Fatalf("expected 4 chapters, got %d: %+v", len(chs), chs)
			}
			if chs[0].Title != titleFront || chs[1].Title != titleVol || !chs[1].IsVolume || !chs[1].Skip {
				t.Fatalf("unexpected front/volume chapters: %+v %+v", chs[0], chs[1])
			}
			if !strings.HasPrefix(chs[1].URL, "skip:") {
				t.Fatalf("volume URL should start with skip:: %s", chs[1].URL)
			}
			volHTML, err := b.ChapterHTML(chs[1].Href, chs[1].NextHref, chs[1].Skip)
			if err != nil || len(volHTML) != 0 {
				t.Fatalf("skipped chapter returned %q err=%v", volHTML, err)
			}
			c0, err := b.ChapterHTML(chs[0].Href, chs[0].NextHref, false)
			if err != nil || !strings.Contains(string(c0), "Alpha chapter text") {
				t.Fatalf("front chapter text: %q err=%v", c0, err)
			}
			c2, err := b.ChapterHTML(chs[2].Href, chs[2].NextHref, false)
			if err != nil || !strings.Contains(string(c2), bodyWant) {
				t.Fatalf("child chapter text: %q err=%v", c2, err)
			}
			c3, err := b.ChapterHTML(chs[3].Href, chs[3].NextHref, false)
			if err != nil || !strings.Contains(string(c3), "Final pagebreak tail") {
				t.Fatalf("last chapter text: %q err=%v", c3, err)
			}
			if idx, ok := mobi.ResolveImageSrc("kindle:embed:0002?mime=image/png"); !ok || idx != 1 {
				t.Fatalf("kindle embed idx=%d ok=%v", idx, ok)
			}
			if _, ok := mobi.ResolveImageSrc("kindle:flow:0001"); ok {
				t.Fatal("kindle:flow should not resolve")
			}
			res1, err := b.Resource(0)
			if err != nil || !bytes.Equal(res1, img0) {
				t.Fatalf("resource 0 mismatch err=%v", err)
			}
		})
	}
}

func TestKFCoverFallbackThumbnail(t *testing.T) {
	thumb := mobitest.PNG(16, 24, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	r := mobitest.Build(mobitest.Options{
		HTML:         "<html><body><p>text</p></body></html>",
		ThumbnailPNG: thumb,
	})
	b, err := mobi.Open(writeBook(t, r.Data))
	if err != nil {
		t.Fatal(err)
	}
	cov, err := b.Cover(1 << 20)
	if err != nil || !bytes.Equal(cov, thumb) {
		t.Fatalf("thumbnail fallback failed: len=%d err=%v", len(cov), err)
	}
}

func TestKF8SectionsFragmentsAndPositions(t *testing.T) {
	// Two sections with 3-part and 5-part fragment layouts.
	sections := []mobitest.KF8SectionSpec{
		{Parts: []string{"<html><body><h1>S0H</h1>", "<p>frag0-text</p>", "<p>after-frag0</p>"}},
		{Parts: []string{"<html><body><p>s1-head</p>", "<p>s1-fragA</p>", "<p>mid</p>", "<p>s1-fragB</p>", "<p>s1-tail</p></body></html>"}},
	}
	r := mobitest.Build(mobitest.Options{
		Title: "KF8书", KF8: true, KF8Sections: sections, Compression: 2, ChunkSize: 97,
		CoverPNG: mobitest.PNG(10, 10, color.Black), Images: [][]byte{mobitest.PNG(5, 5, color.White)},
		TOC: []mobitest.TOCEntry{
			{Title: "S0", FID: 100, Off: 0},
			{Title: "S1A", FID: 110, Off: 0},
			{Title: "S1B", FID: 111, Off: 0}, // same section as S1A, second fragment fid
		},
	})
	if !r.KF8 || len(r.FIDs) != 2 || r.FIDs[1][1] != 111 {
		t.Fatalf("unexpected layout: %+v", r.FIDs)
	}
	b, err := mobi.Open(writeBook(t, r.Data))
	if err != nil {
		t.Fatal(err)
	}
	if !b.IsKF8() || b.CharsetName() != "UTF-8" {
		t.Fatalf("expected KF8 utf8 book")
	}
	if len(b.FDSTFlows()) != 1 {
		t.Fatalf("expected 1 FDST flow, got %v", b.FDSTFlows())
	}
	chs := b.Chapters()
	// Section 0 is in TOC (fid 100) so no front chapter; expect 3 chapters.
	if len(chs) != 3 || chs[0].Title != "S0" || chs[1].Title != "S1A" || chs[2].Title != "S1B" {
		t.Fatalf("unexpected KF8 chapters: %+v", chs)
	}
	t0, err := b.ChapterHTML(chs[0].Href, chs[0].NextHref, false)
	if err != nil || !strings.Contains(string(t0), "S0H") || !strings.Contains(string(t0), "frag0-text") || !strings.Contains(string(t0), "after-frag0") {
		t.Fatalf("section 0 assembly: %q err=%v", t0, err)
	}
	t1, err := b.ChapterHTML(chs[1].Href, chs[1].NextHref, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(t1), "s1-fragA") || strings.Contains(string(t1), "s1-fragB") {
		t.Fatalf("S1A should contain fragA but not fragB: %q", t1)
	}
	t2, err := b.ChapterHTML(chs[2].Href, chs[2].NextHref, false)
	if err != nil || !strings.Contains(string(t2), "s1-fragB") || !strings.Contains(string(t2), "s1-tail") {
		t.Fatalf("S1B assembly: %q err=%v", t2, err)
	}
}

func TestKF8HuffCP1252MultiINDXCNCX(t *testing.T) {
	sections := []mobitest.KF8SectionSpec{
		{Parts: []string{"<p>Café naïve résumé — part ", "alpha body ab ab ab</p>", "<p>middle</p>", "<p>second frag</p>", "</p>"}, FIDs: []int{100, 101}},
		{Parts: []string{"<p>second section ü text ", "beta body ab ab</p>"}},
		{Parts: []string{"<p>third section ", "gamma body</p>"}},
	}
	r := mobitest.Build(mobitest.Options{
		Title: "Café", KF8: true, KF8Sections: sections, Encoding: 1252,
		Compression: 17480, TrailingFlags: 0x3, ChunkSize: 64,
		HuffPhrases:   []string{"alpha body", "beta body", "gamma body", "ab ab ab"},
		MultiDataINDX: true, MultiCNCX: true,
		TOC: []mobitest.TOCEntry{
			{Title: "Título Uno", FID: 100, Off: 0, Children: []mobitest.TOCEntry{{Title: "Sub A", FID: 101, Off: 3}}},
			{Title: "Título Dos", FID: 110, Off: 0},
		},
	})
	b, err := mobi.Open(writeBook(t, r.Data))
	if err != nil {
		t.Fatalf("open huff cp1252: %v", err)
	}
	if b.CharsetName() != "windows-1252" {
		t.Fatalf("charset = %s", b.CharsetName())
	}
	chs := b.Chapters()
	// 2 roots + 1 child = 3 chapters (no front since section 0 is in secIDMap).
	if len(chs) != 3 || chs[0].Title != "Título Uno" || chs[1].Title != "Sub A" || chs[2].Title != "Título Dos" {
		t.Fatalf("chapters = %+v", chs)
	}
	// Chapter 1 starts at off 3 of fragment fid 101 -> "ha body..." (byte offset 3).
	txt, err := b.ChapterHTML(chs[1].Href, chs[1].NextHref, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(txt), "<p>middle</p>second frag</p>") {
		t.Fatalf("expected fragment 1 trimmed by 3 bytes, got %q", txt)
	}
}

func TestDualPrefersKF8AndFallsBack(t *testing.T) {
	opt := mobitest.Options{
		Title: "Dual Book",
		HTML:  "<html><body><p>KF6-ONLY-MARKER</p></body></html>",
		KF8Sections: []mobitest.KF8SectionSpec{
			{Parts: []string{"<p>KF8-ONLY-MARKER start</p>", "<p>kf8 tail</p>"}},
		},
		TOC:         []mobitest.TOCEntry{{Title: "K8C", FID: 100, Off: 0}},
		Compression: 2, ChunkSize: 128, Dual: true,
	}
	r := mobitest.Build(opt)
	if !r.IsDual || !r.KF8 {
		t.Fatal("expected dual result")
	}
	b, err := mobi.Open(writeBook(t, r.Data))
	if err != nil {
		t.Fatal(err)
	}
	if !b.IsKF8() {
		t.Fatal("expected KF8 selected for dual file")
	}
	txt, err := b.ChapterHTML(b.Chapters()[0].Href, b.Chapters()[0].NextHref, false)
	if err != nil || !strings.Contains(string(txt), "KF8-ONLY-MARKER") {
		t.Fatalf("KF8 text missing: %q err=%v", txt, err)
	}

	opt.BadBoundary = true
	rBad := mobitest.Build(opt)
	bf, err := mobi.Open(writeBook(t, rBad.Data))
	if err != nil {
		t.Fatal(err)
	}
	if bf.IsKF8() {
		t.Fatal("bad boundary should fall back to KF6")
	}
	// TOC was KF8-style TOC in NCX of KF6? KF6 part used opt.TOC too (Anchor empty -> filepos 0).
	found := false
	for _, ch := range bf.Chapters() {
		s, err := bf.ChapterHTML(ch.Href, ch.NextHref, false)
		if err == nil && strings.Contains(string(s), "KF6-ONLY-MARKER") {
			found = true
		}
	}
	if !found {
		t.Fatal("fallback KF6 text not found")
	}
}

func TestNoNCXSectionFallback(t *testing.T) {
	// KF6 with pagebreaks and no NCX.
	html := "<html><body><p>sec zero</p><mbp:pagebreak/><p>sec one</p><mbp:pagebreak/><p>sec two</p></body></html>"
	r := mobitest.Build(mobitest.Options{HTML: html, NoNCX: true, Compression: 2, ChunkSize: 33})
	b, err := mobi.Open(writeBook(t, r.Data))
	if err != nil {
		t.Fatal(err)
	}
	chs := b.Chapters()
	if len(chs) != 3 {
		t.Fatalf("expected 3 fallback chapters, got %d: %+v", len(chs), chs)
	}
	last, err := b.ChapterHTML(chs[2].Href, chs[2].NextHref, false)
	if err != nil || !strings.Contains(string(last), "sec two") {
		t.Fatalf("last fallback chapter: %q %v", last, err)
	}

	// KF6 without any pagebreak and no NCX -> single chapter (not empty book).
	r2 := mobitest.Build(mobitest.Options{HTML: "<html><body><p>no breaks at all</p></body></html>", NoNCX: true})
	b2, err := mobi.Open(writeBook(t, r2.Data))
	if err != nil || len(b2.Chapters()) != 1 {
		t.Fatalf("expected 1 chapter for no-pagebreak KF6, err=%v", err)
	}

	// KF8 no NCX -> one chapter per section.
	r3 := mobitest.Build(mobitest.Options{
		KF8: true, NoNCX: true, Compression: 1,
		KF8Sections: []mobitest.KF8SectionSpec{
			{Parts: []string{"<p>s0 a</p>", "<p>s0 b</p>"}},
			{Parts: []string{"<p>s1 a</p>", "<p>s1 b</p>"}},
		},
	})
	b3, err := mobi.Open(writeBook(t, r3.Data))
	if err != nil || len(b3.Chapters()) != 2 {
		t.Fatalf("expected 2 KF8 fallback chapters, err=%v n=%d", err, len(b3.Chapters()))
	}
}

func TestDRMCharsetCompressionErrors(t *testing.T) {
	for _, enc := range []uint16{1, 2, 0xffff} {
		r := mobitest.Build(mobitest.Options{HTML: "<p>x</p>", Encryption: enc})
		_, err := mobi.Open(writeBook(t, r.Data))
		if !errors.Is(err, mobi.ErrDRM) {
			t.Fatalf("encryption %d: expected ErrDRM, got %v", enc, err)
		}
	}
	// DRM on KF8 boundary record inside a dual file.
	rDual := mobitest.Build(mobitest.Options{
		HTML: "<p>kf6</p>", Dual: true, Encryption: 2,
		KF8Sections: []mobitest.KF8SectionSpec{{Parts: []string{"<p>k8</p>", "<p>x</p>"}}},
	})
	if _, err := mobi.Open(writeBook(t, rDual.Data)); !errors.Is(err, mobi.ErrDRM) {
		t.Fatalf("dual DRM: expected ErrDRM, got %v", err)
	}
	rCharset := mobitest.Build(mobitest.Options{HTML: "<p>x</p>", Encoding: 932})
	if _, err := mobi.Open(writeBook(t, rCharset.Data)); !errors.Is(err, mobi.ErrCharset) {
		t.Fatalf("expected ErrCharset, got %v", err)
	}
	rComp := mobitest.Build(mobitest.Options{HTML: "<p>x</p>", Compression: 99})
	if _, err := mobi.Open(writeBook(t, rComp.Data)); !errors.Is(err, mobi.ErrCompression) {
		t.Fatalf("expected ErrCompression, got %v", err)
	}
}

func TestCorruptAndTruncatedNeverPanic(t *testing.T) {
	base := mobitest.Build(mobitest.Options{
		KF8: true, Compression: 17480, ChunkSize: 64,
		KF8Sections: []mobitest.KF8SectionSpec{{Parts: []string{"<p>hello </p>", "<p>world ab ab ab</p>"}}},
	}).Data
	// Full truncations at every byte boundary should either open or return error without panic.
	for n := 0; n < len(base); n += max(1, len(base)/400) {
		p := writeBook(t, base[:n])
		if b, err := mobi.Open(p); err == nil {
			for _, ch := range b.Chapters() {
				_, _ = b.ChapterHTML(ch.Href, ch.NextHref, false)
			}
			_, _ = b.Cover(1 << 20)
		}
	}
	// Byte mutations across offsets.
	for i := 0; i < 3000; i++ {
		mut := append([]byte(nil), base...)
		off := (i * 7919) % len(mut)
		mut[off] ^= byte(0x5a + i%7)
		p := writeBook(t, mut)
		if b, err := mobi.Open(p); err == nil {
			for _, ch := range b.Chapters() {
				_, _ = b.ChapterHTML(ch.Href, ch.NextHref, false)
			}
		}
	}
}

func TestConcurrentChapterReads(t *testing.T) {
	var html strings.Builder
	html.WriteString("<html><body>")
	for i := 0; i < 20; i++ {
		if i > 0 {
			html.WriteString("<mbp:pagebreak/>")
		}
		fmt.Fprintf(&html, "<p>chapter %d content abcdefghijklmnop</p>", i)
	}
	html.WriteString("</body></html>")
	r := mobitest.Build(mobitest.Options{
		HTML: html.String(), Compression: 2, ChunkSize: 100, CoverPNG: mobitest.PNG(8, 8, color.RGBA{R: 255, A: 255}),
	})
	b, err := mobi.Open(writeBook(t, r.Data))
	if err != nil {
		t.Fatal(err)
	}
	chs := b.Chapters()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range chs {
				s, err := b.ChapterHTML(chs[i].Href, chs[i].NextHref, chs[i].Skip)
				if err != nil || len(s) == 0 {
					t.Errorf("concurrent chapter %d: len=%d err=%v", i, len(s), err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
