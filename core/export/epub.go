package export

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

const (
	opfDir  = "OEBPS"
	navPath = "OEBPS/nav.xhtml"
	ncxPath = "OEBPS/toc.ncx"
	opfPath = "OEBPS/content.opf"
)

var (
	imgTagRe = regexp.MustCompile(`(?i)<img[^>]*src=['"][^'"]*['"][^>]*>`)
	imgSrcRe = regexp.MustCompile(`(?i)\bsrc\s*=\s*['"]([^'"]*)['"]`)
	imgAltRe = regexp.MustCompile(`(?i)\balt\s*=\s*['"]([^'"]*)['"]`)
)

type epubChapter struct {
	id    string
	href  string // relative to OEBPS/
	title string
}

type epubImage struct {
	id   string
	name string // file name inside Images/
	mime string
}

func zipHeader(name string, method uint16) *zip.FileHeader {
	return &zip.FileHeader{
		Name:         name,
		Method:       method,
		ModifiedDate: 33, // 1980-01-01, no extra field
	}
}

func writeZipText(zw *zip.Writer, name, body string) error {
	w, err := zw.CreateHeader(zipHeader(name, zip.Deflate))
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, body)
	return err
}

func escapeXML(s string) string {
	var sb strings.Builder
	_ = xml.EscapeText(&sb, []byte(s))
	return sb.String()
}

// WriteEPUB streams one EPUB part to w: mimetype first and stored, container,
// XHTML chapters, embedded images, nav, NCX and OPF manifest/spine.
func WriteEPUB(ctx context.Context, w io.Writer, b *model.Book, chapters []*model.Chapter, opts Options, deps Deps) error {
	if len(chapters) == 0 {
		return ErrEmptySelection
	}
	zw := zip.NewWriter(w)

	mime := []byte("application/epub+zip")
	mtHeader := zipHeader("mimetype", zip.Store)
	mtHeader.CRC32 = crc32.ChecksumIEEE(mime)
	mtHeader.CompressedSize64 = uint64(len(mime))
	mtHeader.UncompressedSize64 = uint64(len(mime))
	mw, err := zw.CreateRaw(mtHeader)
	if err != nil {
		return err
	}
	if _, err := mw.Write(mime); err != nil {
		return err
	}

	container := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">` +
		`<rootfiles><rootfile full-path="` + opfPath + `" media-type="application/oebps-package+xml"/></rootfiles></container>`
	if err := writeZipText(zw, "META-INF/container.xml", container); err != nil {
		return err
	}
	css := `body{margin:0;padding:0}h2.head{text-align:center}p{margin:0.5em 0;line-height:1.5}`
	if err := writeZipText(zw, opfDir+"/Styles/main.css", css); err != nil {
		return err
	}

	var coverName string
	if deps.Cover != nil {
		coverBytes, _ := deps.Cover(ctx)
		if ext, _, ok := sniffImage(coverBytes); ok {
			coverName = "cover." + ext
			cw, err := zw.CreateHeader(zipHeader(opfDir+"/Images/"+coverName, zip.Store))
			if err != nil {
				return err
			}
			if _, err := cw.Write(coverBytes); err != nil {
				return err
			}
		}
	}
	if coverName != "" {
		coverXHTML := pageXHTML(b.Name, `<h1 class="head">`+escapeXML(b.Name)+`</h1><p><img src="../Images/`+coverName+`" alt="cover"/></p>`)
		if err := writeZipText(zw, opfDir+"/Text/cover.xhtml", coverXHTML); err != nil {
			return err
		}
	}
	introBody := `<h1 class="head">` + escapeXML(bookName(b)) + `</h1><p>` + escapeXML(bookAuthor(b)) + `</p>`
	for _, ln := range strings.Split(text.FormatHTML(displayIntro(b)), "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			introBody += "<p>" + escapeXML(t) + "</p>"
		}
	}
	if err := writeZipText(zw, opfDir+"/Text/intro.xhtml", pageXHTML(bookName(b), introBody)); err != nil {
		return err
	}

	seenImages := map[string]bool{}
	var images []epubImage
	chapEntries := make([]epubChapter, 0, len(chapters))
	indent := paragraphIndent(opts)

	for i, ch := range chapters {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := chapterRaw(b, ch, deps)
		if err != nil {
			return err
		}
		title, lines, err := processChapter(ctx, b, ch, raw, opts, deps)
		if err != nil {
			return err
		}
		headTitle := strings.ReplaceAll(title, "\U0001F512", "")
		// Render this chapter's XHTML fully before opening its zip entry: image
		// entries must be added to the zip outside any open file entry. Only one
		// chapter's XHTML is held at a time.
		var page strings.Builder
		page.WriteString(pageXHTMLHead(headTitle))
		if headTitle != "" {
			page.WriteString(`<h2 class="head">` + escapeXML(headTitle) + `</h2>` + "\n")
		}
		for _, ln := range lines {
			paragraphs, err := renderLine(ctx, b, ch, ln, indent, deps, seenImages, zw, &images)
			if err != nil {
				return err
			}
			for _, p := range paragraphs {
				page.WriteString(p + "\n")
			}
		}
		page.WriteString("</body></html>\n")

		href := fmt.Sprintf("Text/chapter_%d.xhtml", i)
		zwEntry, err := zw.CreateHeader(zipHeader(opfDir+"/"+href, zip.Deflate))
		if err != nil {
			return err
		}
		if _, err := io.WriteString(zwEntry, page.String()); err != nil {
			return err
		}
		chapEntries = append(chapEntries, epubChapter{id: fmt.Sprintf("chap%d", i+1), href: href, title: headTitle})
		if deps.Progress != nil {
			deps.Progress(i+1, len(chapters))
		}
	}

	if err := writeNav(zw, b, chapEntries); err != nil {
		return err
	}
	if err := writeNCX(zw, b, chapEntries); err != nil {
		return err
	}
	if err := writeOPF(zw, b, chapEntries, coverName, images); err != nil {
		return err
	}
	return zw.Close()
}

func renderLine(ctx context.Context, b *model.Book, ch *model.Chapter, ln, indent string, deps Deps, seen map[string]bool, zw *zip.Writer, images *[]epubImage) ([]string, error) {
	matches := imgTagRe.FindAllStringIndex(ln, -1)
	if len(matches) == 0 {
		return []string{"<p>" + escapeXML(indent+ln) + "</p>"}, nil
	}
	var out []string
	var textBuf strings.Builder
	flushText := func() {
		s := strings.TrimSpace(textBuf.String())
		textBuf.Reset()
		if s != "" {
			out = append(out, "<p>"+escapeXML(indent+s)+"</p>")
		}
	}
	pos := 0
	for _, m := range matches {
		textBuf.WriteString(ln[pos:m[0]])
		tag := ln[m[0]:m[1]]
		pos = m[1]
		src := ""
		if sm := imgSrcRe.FindStringSubmatch(tag); len(sm) > 1 {
			src = html.UnescapeString(sm[1])
		}
		alt := ""
		if am := imgAltRe.FindStringSubmatch(tag); len(am) > 1 {
			alt = html.UnescapeString(am[1])
		}
		srcAttr, err := imageSrcFor(ctx, b, ch, src, deps, seen, zw, images)
		if err != nil {
			return nil, err
		}
		if srcAttr == "" {
			continue
		}
		flushText()
		imgTag := `<img src="` + escapeXML(srcAttr) + `"`
		if alt != "" {
			imgTag += ` alt="` + escapeXML(alt) + `"`
		}
		imgTag += "/>"
		out = append(out, "<p>"+imgTag+"</p>")
	}
	textBuf.WriteString(ln[pos:])
	flushText()
	return out, nil
}

func imageSrcFor(ctx context.Context, b *model.Book, ch *model.Chapter, src string, deps Deps, seen map[string]bool, zw *zip.Writer, images *[]epubImage) (string, error) {
	if strings.TrimSpace(src) == "" {
		return "", nil
	}
	key := src
	var data []byte
	if zp, ok := local.ParseEPUBImageSrc(src); ok {
		if local.IsLocal(b) {
			if d, err := local.ReadEPUBImage(b, zp); err == nil {
				data = d
			}
		}
		key = "epub:" + zp
	} else if b64, ok := text.DataURI(src); ok {
		if d, err := base64.StdEncoding.DecodeString(b64); err == nil {
			data = d
		}
		key = "data:" + src
	} else {
		base := ch.URL
		if !text.IsAbsURL(base) {
			base = ch.BaseURL
			if base == "" && b != nil {
				base = b.TocURL
			}
			if base == "" && b != nil {
				base = b.URL
			}
		}
		key = text.AbsURL(base, src)
		if deps.Image != nil && key != "" {
			if d, err := deps.Image(ctx, ch, key); err == nil {
				data = d
			}
		}
	}
	if len(data) > 0 {
		if ext, mt, ok := sniffImage(data); ok {
			sum := md5.Sum([]byte(key))
			short := hex.EncodeToString(sum[:])[8:24]
			name := short + "." + ext
			imgHref := "../Images/" + name
			if !seen[name] {
				seen[name] = true
				w, err := zw.CreateHeader(zipHeader("OEBPS/Images/"+name, zip.Store))
				if err != nil {
					return "", err
				}
				if _, err := w.Write(data); err != nil {
					return "", err
				}
				*images = append(*images, epubImage{id: "img_" + short, name: name, mime: mt})
			}
			return imgHref, nil
		}
	}
	if strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://") {
		return key, nil
	}
	return "", nil
}

func pageXHTMLHead(title string) string {
	return `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>` + escapeXML(title) +
		`</title><link rel="stylesheet" type="text/css" href="../Styles/main.css"/></head><body>` + "\n"
}

func pageXHTML(title, body string) string {
	return pageXHTMLHead(title) + body + "\n</body></html>\n"
}

func bookName(b *model.Book) string {
	if b == nil {
		return ""
	}
	return b.Name
}

func bookAuthor(b *model.Book) string {
	if b == nil {
		return ""
	}
	return text.BookAuthor(b.Author)
}

func writeNav(zw *zip.Writer, b *model.Book, chaps []epubChapter) error {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	sb.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>` +
		escapeXML(bookName(b)) + `</title></head><body><nav epub:type="toc" id="toc"><h1>目录</h1><ol>`)
	for _, c := range chaps {
		sb.WriteString(`<li><a href="` + escapeXML(c.href) + `">` + escapeXML(c.title) + `</a></li>`)
	}
	sb.WriteString(`</ol></nav></body></html>`)
	return writeZipText(zw, navPath, sb.String())
}

func writeNCX(zw *zip.Writer, b *model.Book, chaps []epubChapter) error {
	uid := bookUID(b)
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	sb.WriteString(`<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1" xml:lang="zh">` +
		`<head><meta name="dtb:uid" content="` + escapeXML(uid) + `"/></head><docTitle><text>` + escapeXML(bookName(b)) + `</text></docTitle><navMap>`)
	for i, c := range chaps {
		sb.WriteString(`<navPoint id="` + c.id + `" playOrder="` + strconv.Itoa(i+1) + `"><navLabel><text>` +
			escapeXML(c.title) + `</text></navLabel><content src="` + escapeXML(c.href) + `"/></navPoint>`)
	}
	sb.WriteString(`</navMap></ncx>`)
	return writeZipText(zw, ncxPath, sb.String())
}

func writeOPF(zw *zip.Writer, b *model.Book, chaps []epubChapter, coverName string, images []epubImage) error {
	var sb strings.Builder
	now := time.Now().UTC()
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	sb.WriteString(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="bookid">` +
		`<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` +
		`<dc:identifier id="bookid">` + escapeXML(bookUID(b)) + `</dc:identifier>` +
		`<dc:title>` + escapeXML(bookName(b)) + `</dc:title>` +
		`<dc:creator>` + escapeXML(bookAuthor(b)) + `</dc:creator>` +
		`<dc:language>zh</dc:language>` +
		`<dc:publisher>Legado</dc:publisher>` +
		`<dc:date>` + now.Format("2006-01-02") + `</dc:date>` +
		`<dc:description>` + escapeXML(text.FormatHTML(displayIntro(b))) + `</dc:description>` +
		`<meta property="dcterms:modified">` + now.Format("2006-01-02T15:04:05Z") + `</meta>`)
	if coverName != "" {
		sb.WriteString(`<meta name="cover" content="cover-image"/>`)
	}
	sb.WriteString(`</metadata><manifest>` +
		`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` +
		`<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>` +
		`<item id="css" href="Styles/main.css" media-type="text/css"/>` +
		`<item id="intro" href="Text/intro.xhtml" media-type="application/xhtml+xml"/>`)
	if coverName != "" {
		sb.WriteString(`<item id="cover-image" href="Images/` + escapeXML(coverName) + `" media-type="` + mimeForExt(coverName) + `" properties="cover-image"/>` +
			`<item id="cover" href="Text/cover.xhtml" media-type="application/xhtml+xml"/>`)
	}
	for _, im := range images {
		props := ""
		if strings.EqualFold(filepathExt(im.name), ".svg") {
			props = ` properties="svg"`
		}
		sb.WriteString(`<item id="` + im.id + `" href="Images/` + escapeXML(im.name) + `" media-type="` + im.mime + `"` + props + `/>`)
	}
	for _, c := range chaps {
		sb.WriteString(`<item id="` + c.id + `" href="` + escapeXML(c.href) + `" media-type="application/xhtml+xml"/>`)
	}
	sb.WriteString(`</manifest><spine toc="ncx">`)
	if coverName != "" {
		sb.WriteString(`<itemref idref="cover"/>`)
	}
	sb.WriteString(`<itemref idref="intro"/>`)
	for _, c := range chaps {
		sb.WriteString(`<itemref idref="` + c.id + `"/>`)
	}
	sb.WriteString(`</spine><guide>`)
	if coverName != "" {
		sb.WriteString(`<reference type="cover" title="封面" href="Text/cover.xhtml"/>`)
	}
	sb.WriteString(`</guide></package>`)
	return writeZipText(zw, opfPath, sb.String())
}

func bookUID(b *model.Book) string {
	s := bookName(b)
	if b != nil && b.URL != "" {
		s = b.URL
	}
	sum := md5.Sum([]byte(s))
	return "urn:md5:" + hex.EncodeToString(sum[:])
}

func sniffImage(data []byte) (ext, mime string, ok bool) {
	if len(data) < 4 {
		return "", "", false
	}
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png", "image/png", true
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "jpg", "image/jpeg", true
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "gif", "image/gif", true
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "webp", "image/webp", true
	case bytes.HasPrefix(data, []byte("BM")):
		return "bmp", "image/bmp", true
	}
	head := bytes.ToLower(bytes.TrimSpace(data[:min(len(data), 512)]))
	if bytes.Contains(head, []byte("<svg")) {
		return "svg", "image/svg+xml", true
	}
	return "", "", false
}

func mimeForExt(name string) string {
	switch strings.ToLower(filepathExt(name)) {
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".svg":
		return "image/svg+xml"
	default:
		return "image/jpeg"
	}
}

func filepathExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i:]
	}
	return ""
}
