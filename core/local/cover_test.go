package local

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCoverEPUB(t *testing.T, path, packageXML, coverPath string, cover []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add("mimetype", []byte("application/epub+zip"))
	add("META-INF/container.xml", []byte(`<container version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	add("OEBPS/content.opf", []byte(packageXML))
	add("OEBPS/chapter.xhtml", []byte(`<html><body><p>正文</p></body></html>`))
	add(coverPath, cover)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEPUBCoverSelectionAndLimit(t *testing.T) {
	dir := t.TempDir()
	cover := []byte("cover-image-bytes")
	for _, tc := range []struct {
		name       string
		packageXML string
	}{
		{"epub3", `<package version="3.0"><metadata/><manifest><item id="front" href="images/front.png" media-type="image/png" properties="cover-image"/><item id="ch" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`},
		{"guide page, back cover listed", `<package version="2.0"><metadata/><manifest><item id="b" href="images/back_cover.png" media-type="image/png"/><item id="f" href="images/cover.png" media-type="image/png"/><item id="ch" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine><guide><reference type="cover" href="chapter.xhtml"/></guide></package>`},
		{"epub2", `<package version="2.0"><metadata><meta name="cover" content="front"/></metadata><manifest><item id="front" href="images/front.png" media-type="image/png"/><item id="ch" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".epub")
			at := "OEBPS/images/front.png"
			if strings.HasPrefix(tc.name, "guide") {
				at = "OEBPS/images/cover.png"
			}
			writeCoverEPUB(t, path, tc.packageXML, at, cover)
			got, err := Cover(path, 0)
			if err != nil || !bytes.Equal(got, cover) {
				t.Fatalf("Cover = %q, %v", got, err)
			}
			if _, err := Cover(path, 3); err == nil || !strings.Contains(err.Error(), "超过") {
				t.Fatalf("small limit error = %v", err)
			}
		})
	}
}

func TestTXTHasNoEmbeddedCover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(path, []byte("第一章\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Cover(path, 0)
	if err != nil || got != nil {
		t.Fatalf("TXT Cover = %v, %v", got, err)
	}
}
