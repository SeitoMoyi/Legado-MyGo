package local

import (
	"archive/zip"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Kobo puts <script .../> in the head of every page. EPUB pages are XML, so
// that closes the element; the page's text and pictures must still be there.
func TestEPUBSelfClosingElements(t *testing.T) {
	const head = `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml">
<head><title/><script type="text/javascript" src="../js/kobo.js"/><style type="text/css">.k { color: red; }</style></head>`
	p := filepath.Join(t.TempDir(), "kobo.epub")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range map[string]string{
		"META-INF/container.xml": `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="item/a.opf"/></rootfiles></container>`,
		"item/a.opf": `<package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>自闭合</dc:title></metadata><manifest>
<item id="nav" href="nav.xhtml" properties="nav" media-type="application/xhtml+xml"/>
<item id="p0" href="x/p0.xhtml" media-type="application/xhtml+xml"/><item id="p1" href="x/p1.xhtml" media-type="application/xhtml+xml"/><item id="p2" href="x/p2.xhtml" media-type="application/xhtml+xml"/>
</manifest><spine><itemref idref="p0"/><itemref idref="p1"/><itemref idref="p2"/></spine></package>`,
		"item/nav.xhtml":  head + `<body><nav type="toc"><ol><li><a href="x/p0.xhtml">封面</a></li><li><a href="x/p1.xhtml#c1">第一话</a></li><li><a href="x/p1.xhtml#c2">第二话</a></li></ol></nav></body></html>`,
		"item/x/p0.xhtml": head + `<body><div class="main"><p><span class="koboSpan"><img src="../image/a.png" alt=""/></span></p></div></body></html>`,
		"item/x/p1.xhtml": head + `<body><a id="c1"/><p>第一段<br/>换行后。</p><textarea/><p/><p>第二段。</p>
<svg xmlns:xlink="http://www.w3.org/1999/xlink"><rect width="1"/><image xlink:href="../image/a.png"/></svg><p>图后。</p><a id="c2"/><p>第二话的开头。</p></body></html>`,
		"item/x/p2.xhtml":  head + `<body><iframe src="x"/><p>第二话的结尾。</p></body></html>`,
		"item/image/a.png": string(encodeTestPNG(t, 4, 4, color.RGBA{A: 255})),
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	book, chs, err := Import(p)
	if err != nil {
		t.Fatal(err)
	}
	const img = `<img src="epub://item/image/a.png">`
	want := []struct{ title, text string }{
		{"封面", img},
		{"第一话", "第一段|换行后。|第二段。|" + img + "|图后。"},
		{"第二话", "第二话的开头。|第二话的结尾。"},
	}
	if len(chs) != len(want) {
		t.Fatalf("chapters = %d, want %d", len(chs), len(want))
	}
	for i, w := range want {
		body, err := Content(book, chs[i])
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(body, "\n")
		for j := range lines {
			lines[j] = strings.TrimSpace(lines[j])
		}
		if got := strings.Join(lines, "|"); chs[i].Title != w.title || got != w.text {
			t.Errorf("chapter %d %q = %q, want %q %q", i, chs[i].Title, got, w.title, w.text)
		}
	}
}
