package local

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func encodeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTestJPEG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeImageEPUB(t *testing.T, dst string, pngData, jpgData []byte) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	addBytes := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add := func(name, content string) { addBytes(name, []byte(content)) }
	add("mimetype", "application/epub+zip")
	add("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	add("OEBPS/content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>插图测试</dc:title><dc:creator>作者</dc:creator></metadata><manifest><item id="c1" href="text/ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`)
	add("OEBPS/text/ch1.xhtml", `<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><body>
  <h1>图文</h1>
  <p>正文段落。</p>
  <img src="../images/pic.png" alt="图片一"/>
  <img src="../images/%E6%8F%92%E5%9B%BE.png" alt="中文"/>
  <img src="../images/photo.jpg" alt="照片"/>
  <svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="../images/pic.png?x=1#frag" alt="SVG图"/></svg>
  <img src="../images/missing.png" alt="缺失"/>
  <img src="https://example.com/a.png" alt="外链"/>
  <img src="../images/broken.png"/>
  <img src="../images/pic.png#frag" alt="片段"/>
</body></html>`)
	addBytes("OEBPS/images/pic.png", pngData)
	addBytes("OEBPS/images/插图.png", encodeTestPNG(t, 40, 80, color.RGBA{R: 0, G: 0, B: 255, A: 255}))
	addBytes("OEBPS/images/photo.jpg", jpgData)
	addBytes("OEBPS/images/broken.png", []byte("not an image"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEPUBImageExtractionReadAndSize(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "images.epub")
	pngData := encodeTestPNG(t, 80, 40, color.RGBA{R: 255, A: 255})
	jpgData := encodeTestJPEG(t, 30, 20, color.RGBA{G: 255, A: 255})
	writeImageEPUB(t, p, pngData, jpgData)

	book, chs, err := Import(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(chs) != 1 {
		t.Fatalf("chapters = %d, want 1", len(chs))
	}
	body, err := Content(book, chs[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<img src="epub://OEBPS/images/pic.png" alt="图片一">`,
		`<img src="epub://OEBPS/images/插图.png" alt="中文">`,
		`<img src="epub://OEBPS/images/photo.jpg" alt="照片">`,
		`<img src="epub://OEBPS/images/pic.png" alt="SVG图">`,
		`[插图：缺失]`,
		`[插图：外链]`,
		`<img src="epub://OEBPS/images/broken.png">`,
		`<img src="epub://OEBPS/images/pic.png" alt="片段">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("chapter body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "missing.png") || strings.Contains(body, "https://") {
		t.Errorf("chapter body should fall back for missing/external images:\n%s", body)
	}

	for _, tc := range []struct {
		src  string
		want string
		ok   bool
	}{
		{"epub://OEBPS/images/pic.png", "OEBPS/images/pic.png", true},
		{"epub://OEBPS/images/a%20b.png?x=1#f", "OEBPS/images/a b.png", true},
		{"EPUB://OEBPS/pic.png", "OEBPS/pic.png", true},
		{"https://example.com/a.png", "", false},
		{"epub://OEBPS/images/../secret.png", "", false},
		{"epub:///OEBPS/a.png", "", false},
		{"epub://", "", false},
		{"", "", false},
	} {
		got, ok := ParseEPUBImageSrc(tc.src)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseEPUBImageSrc(%q) = %q, %v; want %q, %v", tc.src, got, ok, tc.want, tc.ok)
		}
	}

	data, err := ReadEPUBImage(book, "OEBPS/images/pic.png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, pngData) {
		t.Errorf("ReadEPUBImage returned %d bytes, want %d", len(data), len(pngData))
	}
	if _, err := ReadEPUBImage(book, "../secret.png"); err == nil {
		t.Error("ReadEPUBImage should reject traversal")
	}
	if _, err := ReadEPUBImage(book, "OEBPS/images/missing.png"); err == nil {
		t.Error("ReadEPUBImage should fail for missing image")
	}

	w, h, err := EPUBImageSize(book, "OEBPS/images/pic.png")
	if err != nil || w != 80 || h != 40 {
		t.Fatalf("EPUBImageSize(png) = %d×%d, %v; want 80×40", w, h, err)
	}
	w, h, err = EPUBImageSize(book, "OEBPS/images/pic.png")
	if err != nil || w != 80 || h != 40 {
		t.Fatalf("cached EPUBImageSize(png) = %d×%d, %v; want 80×40", w, h, err)
	}
	w, h, err = EPUBImageSize(book, "OEBPS/images/photo.jpg")
	if err != nil || w != 30 || h != 20 {
		t.Fatalf("EPUBImageSize(jpeg) = %d×%d, %v; want 30×20", w, h, err)
	}
	if _, _, err := EPUBImageSize(book, "OEBPS/images/broken.png"); err == nil {
		t.Error("EPUBImageSize should fail for broken image")
	}
	if _, _, err := EPUBImageSize(&model.Book{}, "OEBPS/images/pic.png"); err == nil {
		t.Error("EPUBImageSize should fail for invalid book")
	}
}
