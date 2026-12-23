package local

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

const (
	maxEPUBImageBytes  = 20 << 20
	maxEPUBImagePixels = 64 << 20
)

// Note: We parse EPUB directly with Go's standard archive/zip + encoding/xml +
// golang.org/x/net/html instead of github.com/readium/go-toolkit because
// go-toolkit v0.18.0 pulls in cloud SDKs (GCP/AWS/gRPC/OpenTelemetry/pdfcpu).
// This keeps core/local zero-extra-dependency, fast, and Android-friendly.

type epubArchive struct {
	zr       *zip.ReadCloser
	files    map[string]*zip.File
	opfDir   string
	title    string
	author   string
	intro    string
	subjects []string
	manifest map[string]opfItem // id -> item
	spine    []string           // ordered full zip paths
	toc      []epubNavItem
	cover    string // full zip path of the cover image, if any
}

type opfItem struct {
	ID         string
	Href       string // full normalized zip path
	MediaType  string
	Properties string
}

type epubNavItem struct {
	Title    string
	Path     string // full normalized zip path (without fragment)
	Fragment string // optional fragment id
}

func openEPUB(filePath string) (*epubArchive, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, &EPUBError{Op: "open", Err: err}
	}
	a := &epubArchive{
		zr:       zr,
		files:    make(map[string]*zip.File, len(zr.File)),
		manifest: make(map[string]opfItem),
	}
	for _, f := range zr.File {
		name := cleanZipPath(f.Name)
		a.files[name] = f
	}
	if err := a.parsePackage(); err != nil {
		zr.Close()
		return nil, err
	}
	return a, nil
}

func (a *epubArchive) close() { _ = a.zr.Close() }

func (a *epubArchive) lookupFile(zipPath string) *zip.File {
	key := cleanZipPath(zipPath)
	if f, ok := a.files[key]; ok {
		return f
	}
	// Try URL-unescaped path as some EPUB generators percent-encode hrefs.
	if unesc, err := url.PathUnescape(key); err == nil {
		if f, ok := a.files[cleanZipPath(unesc)]; ok {
			return f
		}
	}
	return nil
}

func (a *epubArchive) readEntry(zipPath string) ([]byte, error) {
	f := a.lookupFile(zipPath)
	if f == nil {
		return nil, &EPUBEntryError{Path: zipPath}
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func cleanZipPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean("/" + p)
	return strings.TrimPrefix(p, "/")
}

func resolveZipPath(baseDir, rel string) (zipPath, fragment string) {
	rel = strings.TrimSpace(rel)
	if i := strings.IndexByte(rel, '#'); i >= 0 {
		fragment = rel[i+1:]
		rel = rel[:i]
	}
	if unesc, err := url.PathUnescape(rel); err == nil {
		rel = unesc
	}
	if baseDir == "" {
		return cleanZipPath(rel), fragment
	}
	return cleanZipPath(baseDir + "/" + rel), fragment
}

func (a *epubArchive) findOPFPath() (string, error) {
	if raw, err := a.readEntry("META-INF/container.xml"); err == nil {
		var c struct {
			Rootfiles []struct {
				FullPath string `xml:"full-path,attr"`
			} `xml:"rootfiles>rootfile"`
		}
		if err := xml.Unmarshal(raw, &c); err == nil {
			for _, rf := range c.Rootfiles {
				if rf.FullPath != "" {
					return cleanZipPath(rf.FullPath), nil
				}
			}
		}
	}
	// Fallback: search for any .opf file.
	for name := range a.files {
		if strings.HasSuffix(strings.ToLower(name), ".opf") {
			return name, nil
		}
	}
	return "", ErrEPUBNoOPF
}

func (a *epubArchive) parsePackage() error {
	opfPath, err := a.findOPFPath()
	if err != nil {
		return err
	}
	raw, err := a.readEntry(opfPath)
	if err != nil {
		return &EPUBError{Op: "read_opf", Err: err}
	}
	a.opfDir = path.Dir(opfPath)
	if a.opfDir == "." {
		a.opfDir = ""
	}

	var pkg struct {
		Metadata struct {
			Titles       []string `xml:"title"`
			Creators     []string `xml:"creator"`
			Descriptions []string `xml:"description"`
			Subjects     []string `xml:"subject"`
			Metas        []struct {
				Name    string `xml:"name,attr"`
				Content string `xml:"content,attr"`
			} `xml:"meta"`
		} `xml:"metadata"`
		Manifest struct {
			Items []struct {
				ID         string `xml:"id,attr"`
				Href       string `xml:"href,attr"`
				MediaType  string `xml:"media-type,attr"`
				Properties string `xml:"properties,attr"`
			} `xml:"item"`
		} `xml:"manifest"`
		Spine struct {
			Toc      string `xml:"toc,attr"`
			ItemRefs []struct {
				IDRef string `xml:"idref,attr"`
			} `xml:"itemref"`
		} `xml:"spine"`
		Guide struct {
			References []struct {
				Type string `xml:"type,attr"`
				Href string `xml:"href,attr"`
			} `xml:"reference"`
		} `xml:"guide"`
	}
	if err := xml.Unmarshal(raw, &pkg); err != nil {
		return &EPUBError{Op: "parse_opf", Err: err}
	}

	if len(pkg.Metadata.Titles) > 0 {
		a.title = strings.TrimSpace(pkg.Metadata.Titles[0])
	}
	if len(pkg.Metadata.Creators) > 0 {
		a.author = strings.TrimSpace(strings.Join(pkg.Metadata.Creators, " / "))
	}
	if len(pkg.Metadata.Descriptions) > 0 {
		a.intro = strings.TrimSpace(pkg.Metadata.Descriptions[0])
	}
	for _, s := range pkg.Metadata.Subjects {
		if t := strings.TrimSpace(s); t != "" {
			a.subjects = append(a.subjects, t)
		}
	}

	var navPath, ncxPath string
	for _, it := range pkg.Manifest.Items {
		full, _ := resolveZipPath(a.opfDir, it.Href)
		item := opfItem{
			ID:         it.ID,
			Href:       full,
			MediaType:  it.MediaType,
			Properties: it.Properties,
		}
		a.manifest[it.ID] = item
		for _, prop := range strings.Fields(it.Properties) {
			if prop == "nav" {
				navPath = full
			}
		}
		if it.ID == pkg.Spine.Toc || strings.Contains(it.MediaType, "dtbncx") {
			ncxPath = full
		}
	}

	// EPUB 3 marks the cover with properties="cover-image". EPUB 2 commonly
	// names it in metadata, and some older books only point to it from guide.
	coverID, guideCover := "", ""
	for _, meta := range pkg.Metadata.Metas {
		if strings.EqualFold(meta.Name, "cover") {
			coverID = strings.TrimSpace(meta.Content)
		}
	}
	for _, ref := range pkg.Guide.References {
		if strings.EqualFold(ref.Type, "cover") {
			// It is often a page rather than the picture.
			if at, _ := resolveZipPath(a.opfDir, ref.Href); imageName(at) {
				guideCover = at
			}
		}
	}
	for _, it := range a.manifest {
		for _, prop := range strings.Fields(it.Properties) {
			if strings.EqualFold(prop, "cover-image") {
				a.cover = it.Href
				break
			}
		}
		if a.cover != "" {
			break
		}
	}
	if a.cover == "" && coverID != "" {
		if it, ok := a.manifest[coverID]; ok {
			a.cover = it.Href
		}
	}
	if a.cover == "" && guideCover != "" && a.files[guideCover] != nil {
		a.cover = guideCover
	}
	if a.cover == "" {
		// The shortest name wins: cover.jpg before back_cover.jpg.
		for _, it := range a.manifest {
			if !strings.HasPrefix(strings.ToLower(it.MediaType), "image/") ||
				!strings.Contains(strings.ToLower(it.ID+" "+it.Href), "cover") {
				continue
			}
			if a.cover == "" || len(it.Href) < len(a.cover) || len(it.Href) == len(a.cover) && it.Href < a.cover {
				a.cover = it.Href
			}
		}
	}

	for _, ref := range pkg.Spine.ItemRefs {
		if it, ok := a.manifest[ref.IDRef]; ok {
			a.spine = append(a.spine, it.Href)
		}
	}

	// Prefer EPUB 3 nav document, fall back to EPUB 2 NCX, then spine.
	if navPath != "" {
		a.toc = a.parseNav(navPath)
	}
	if len(a.toc) == 0 && ncxPath != "" {
		a.toc = a.parseNCX(ncxPath)
	}
	if len(a.toc) == 0 {
		for i, sp := range a.spine {
			title := a.extractDocTitle(sp)
			if title == "" {
				title = fmt.Sprintf("第%d章", i+1)
			}
			a.toc = append(a.toc, epubNavItem{Title: title, Path: sp})
		}
	}
	return nil
}

func (a *epubArchive) parseNav(navPath string) []epubNavItem {
	raw, err := a.readEntry(navPath)
	if err != nil {
		return nil
	}
	doc, err := parseXHTML(raw)
	if err != nil {
		return nil
	}
	navDir := path.Dir(navPath)
	if navDir == "." {
		navDir = ""
	}
	// Find <nav epub:type="toc"> or first <nav>.
	var tocNav, firstNav *html.Node
	var findNav func(*html.Node)
	findNav = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "nav" {
			if firstNav == nil {
				firstNav = n
			}
			for _, attr := range n.Attr {
				if (attr.Key == "epub:type" || attr.Key == "type" || attr.Key == "role") &&
					strings.Contains(strings.ToLower(attr.Val), "toc") {
					tocNav = n
					return
				}
			}
		}
		for c := n.FirstChild; c != nil && tocNav == nil; c = c.NextSibling {
			findNav(c)
		}
	}
	findNav(doc)
	if tocNav == nil {
		tocNav = firstNav
	}
	if tocNav == nil {
		return nil
	}

	var items []epubNavItem
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			href := getAttr(n, "href")
			title := strings.TrimSpace(nodeText(n))
			if href != "" && title != "" {
				p, frag := resolveZipPath(navDir, href)
				items = append(items, epubNavItem{Title: title, Path: p, Fragment: frag})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(tocNav)
	return items
}

type ncxNavPoint struct {
	Label   string `xml:"navLabel>text"`
	Content struct {
		Src string `xml:"src,attr"`
	} `xml:"content"`
	Children []ncxNavPoint `xml:"navPoint"`
}

func (a *epubArchive) parseNCX(ncxPath string) []epubNavItem {
	raw, err := a.readEntry(ncxPath)
	if err != nil {
		return nil
	}
	var ncx struct {
		NavMap []ncxNavPoint `xml:"navMap>navPoint"`
	}
	if err := xml.Unmarshal(raw, &ncx); err != nil {
		return nil
	}
	ncxDir := path.Dir(ncxPath)
	if ncxDir == "." {
		ncxDir = ""
	}
	var items []epubNavItem
	var walk func([]ncxNavPoint)
	walk = func(pts []ncxNavPoint) {
		for _, pt := range pts {
			if pt.Content.Src != "" {
				p, frag := resolveZipPath(ncxDir, pt.Content.Src)
				title := strings.TrimSpace(pt.Label)
				if title == "" {
					title = fmt.Sprintf("第%d章", len(items)+1)
				}
				items = append(items, epubNavItem{Title: title, Path: p, Fragment: frag})
			}
			if len(pt.Children) > 0 {
				walk(pt.Children)
			}
		}
	}
	walk(ncx.NavMap)
	return items
}

func (a *epubArchive) extractDocTitle(zipPath string) string {
	raw, err := a.readEntry(zipPath)
	if err != nil {
		return ""
	}
	doc, err := parseXHTML(raw)
	if err != nil {
		return ""
	}
	var title string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if title != "" {
			return
		}
		if n.Type == html.ElementNode && (n.Data == "h1" || n.Data == "h2" || n.Data == "title") {
			if t := strings.TrimSpace(nodeText(n)); t != "" {
				title = t
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return title
}

// ParseEPUB parses a local EPUB file into a Book and its Chapters.
func ParseEPUB(filePath string) (*model.Book, []*model.Chapter, error) {
	a, err := openEPUB(filePath)
	if err != nil {
		return nil, nil, err
	}
	defer a.close()

	name := a.title
	if name == "" {
		name = cleanBookName(filePath)
	}
	author := a.author
	if author == "" {
		author = DefaultEPUBAuthor
	}
	book := &model.Book{
		URL:        filePath,
		Origin:     model.LocalOrigin,
		OriginName: filepath.Base(filePath),
		Name:       name,
		Author:     author,
		Kind:       strings.Join(a.subjects, ","),
		Intro:      a.intro,
		Charset:    "UTF-8",
		Type:       model.BookText | model.BookLocal,
		CanUpdate:  false,
	}

	var chapters []*model.Chapter
	usedURLs := map[string]int{}
	for i, nav := range a.toc {
		chURL := nav.Path
		if nav.Fragment != "" {
			chURL += "#" + nav.Fragment
		}
		// Ensure unique chapter URL key in SQLite primary key (book_url, url).
		if count := usedURLs[chURL]; count > 0 {
			chURL = fmt.Sprintf("%s#%d", chURL, count)
		}
		usedURLs[chURL]++

		ch := &model.Chapter{
			BookURL:         filePath,
			URL:             chURL,
			ResourceURL:     nav.Path,
			Title:           nav.Title,
			Index:           i,
			StartFragmentID: nav.Fragment,
		}
		// Record next chapter's resource & fragment so multi-section XHTML files slice cleanly.
		if i+1 < len(a.toc) {
			next := a.toc[i+1]
			nextURL := next.Path
			if next.Fragment != "" {
				nextURL += "#" + next.Fragment
			}
			ch.PutVariable("nextUrl", &nextURL)
			if next.Path == nav.Path && next.Fragment != "" {
				ch.EndFragmentID = next.Fragment
			} else if next.Fragment != "" {
				ch.EndFragmentID = next.Fragment
			}
		}
		chapters = append(chapters, ch)
	}

	if len(chapters) == 0 {
		return nil, nil, ErrEPUBNoChapters
	}
	return book, chapters, nil
}

// ReadEPUBChapter reads and extracts plain text (with image placeholders) for an EPUB chapter.
func ReadEPUBChapter(book *model.Book, ch *model.Chapter) (string, error) {
	a, err := openEPUB(book.URL)
	if err != nil {
		return "", err
	}
	defer a.close()

	curPath := ch.ResourceURL
	if curPath == "" {
		curPath, _, _ = strings.Cut(ch.URL, "#")
	}
	nextURL := ch.Variable("nextUrl")
	nextPath, _, _ := strings.Cut(nextURL, "#")
	startFrag := ch.StartFragmentID
	endFrag := ch.EndFragmentID

	// Gather spine resources belonging to this chapter.
	var parts []string
	spineIdx := -1
	for i, sp := range a.spine {
		if sp == curPath {
			spineIdx = i
			break
		}
	}

	extractResource := func(zipPath, sFrag, eFrag string) error {
		raw, err := a.readEntry(zipPath)
		if err != nil {
			return err
		}
		itemDir := path.Dir(zipPath)
		if itemDir == "." {
			itemDir = ""
		}
		txt, err := extractXHTMLText(raw, sFrag, eFrag, func(rawSrc string) (string, bool) {
			return a.resolveImagePath(itemDir, rawSrc)
		})
		if err != nil {
			return err
		}
		if txt != "" {
			parts = append(parts, txt)
		}
		return nil
	}

	if spineIdx < 0 {
		// Resource not in spine; read directly.
		if err := extractResource(curPath, startFrag, endFrag); err != nil {
			return "", err
		}
	} else {
		for i := spineIdx; i < len(a.spine); i++ {
			sp := a.spine[i]
			if i == spineIdx {
				ef := ""
				if nextPath == sp {
					ef = endFrag
				}
				if err := extractResource(sp, startFrag, ef); err != nil {
					return "", err
				}
				if nextPath == sp {
					break
				}
				continue
			}
			if nextPath != "" && sp == nextPath {
				if endFrag != "" {
					_ = extractResource(sp, "", endFrag)
				}
				break
			}
			_ = extractResource(sp, "", "")
			// If there is no nextUrl (last chapter), read remaining spine items.
		}
	}

	joined := strings.Join(parts, "\n")
	lines := strings.Split(joined, "\n")
	res := normalizeChapterParagraphs(lines)
	if utf8.RuneCountInString(res) == 0 && len(parts) > 0 {
		return normalizeChapterParagraphs(strings.Split(joined, "\n")), nil
	}
	return res, nil
}

// extractXHTMLText converts an EPUB XHTML document (optionally bounded by startFrag..endFrag)
// into newline-separated paragraphs. Local archive images become <img src="epub://...">
// marker lines; missing or external images fall back to "[插图]" placeholders.
func extractXHTMLText(raw []byte, startFrag, endFrag string, resolveImage func(rawSrc string) (string, bool)) (string, error) {
	return extractHTMLText(raw, startFrag, endFrag, "epub", false, resolveImage)
}

func extractHTMLText(raw []byte, startFrag, endFrag, scheme string, mobiMode bool, resolveImage func(rawSrc string) (string, bool)) (string, error) {
	doc, err := parseXHTML(raw)
	if err != nil {
		return "", err
	}
	body := findElement(doc, "body")
	if body == nil {
		body = doc
	}

	// Verify whether startFrag actually exists in this document; if not, start from beginning.
	started := startFrag == "" || findElementByID(body, startFrag) == nil
	stopped := false

	var paragraphs []string
	var cur strings.Builder

	flush := func() {
		s := collapseSpaces(cur.String())
		cur.Reset()
		if s != "" {
			paragraphs = append(paragraphs, s)
		}
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if stopped {
			return
		}
		if n.Type == html.ElementNode {
			if mobiMode && strings.Contains(strings.ToLower(strings.ReplaceAll(getAttr(n, "style"), " ", "")), "display:none") {
				return
			}
			id := getAttr(n, "id")
			if !started && id != "" && id == startFrag {
				started = true
			} else if started && endFrag != "" && id != "" && id == endFrag {
				stopped = true
				return
			}
			switch n.Data {
			case "script", "style", "head", "title", "noscript":
				return
			case "ruby":
				if started && simpleRuby(n, endFrag) {
					writeRuby(&cur, n)
					return
				}
			case "rt", "rp", "rtc":
				return
			case "br":
				if started {
					flush()
				}
				return
			case "img", "image":
				if started {
					flush()
					rawSrc := getAttr(n, "src")
					if n.Data == "image" {
						rawSrc = getAttr(n, "href")
						if rawSrc == "" {
							rawSrc = getAttr(n, "xlink:href")
						}
						if rawSrc == "" {
							rawSrc = getAttr(n, "src")
						}
					}
					if mobiMode && rawSrc == "" {
						if rec := strings.TrimSpace(getAttr(n, "recindex")); rec != "" {
							rawSrc = "recindex:" + rec
						}
					}
					alt := collapseSpaces(getAttr(n, "alt"))
					if resolveImage != nil {
						if zipPath, ok := resolveImage(rawSrc); ok {
							paragraphs = append(paragraphs, imageMarkerLineScheme(scheme, zipPath, alt))
							return
						}
					}
					if alt != "" {
						paragraphs = append(paragraphs, fmt.Sprintf("[插图：%s]", alt))
					} else {
						paragraphs = append(paragraphs, "[插图]")
					}
				}
				return
			}
			isBlock := isBlockTag(n.Data)
			if isBlock && started {
				flush()
			}
			for c := n.FirstChild; c != nil && !stopped; c = c.NextSibling {
				walk(c)
			}
			if isBlock && started {
				flush()
			}
			return
		}
		if n.Type == html.TextNode && started {
			cur.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil && !stopped; c = c.NextSibling {
			walk(c)
		}
	}
	walk(body)
	flush()
	return strings.Join(paragraphs, "\n"), nil
}

// simpleRuby reports whether a ruby element holds only characters and their
// readings: no picture, line break or place where the chapter ends.
func simpleRuby(n *html.Node, endFrag string) bool {
	return findElement(n, "img") == nil && findElement(n, "image") == nil && findElement(n, "br") == nil &&
		(endFrag == "" || findElementByID(n, endFrag) == nil)
}

// writeRuby writes the characters of a ruby element with their readings marked
// (text.MarkRuby). Characters come before their readings, one by one or a
// group of each: <ruby>柳<rt>やなぎ</rt>野<rt>の</rt></ruby>, or
// <ruby><rb>柳</rb><rb>野</rb><rt>やなぎ</rt><rt>の</rt></ruby>.
func writeRuby(w *strings.Builder, n *html.Node) {
	var bases, readings []string
	loose := false // the last base is not an <rb>, more text joins it
	write := func() {
		if len(bases) != len(readings) {
			bases, readings = []string{strings.Join(bases, "")}, []string{strings.Join(readings, "")}
		}
		for i, base := range bases {
			w.WriteString(text.MarkRuby(base, readings[i]))
		}
		bases, readings, loose = nil, nil, false
	}
	var read func(*html.Node)
	read = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			tag := ""
			if c.Type == html.ElementNode {
				tag = c.Data
			}
			switch tag {
			case "rp":
				continue
			case "rt":
				readings = append(readings, collapseSpaces(nodeText(c)))
				continue
			case "rbc":
				read(c)
				continue
			case "rtc":
				// A second line of readings, or the only one.
				if len(readings) == 0 {
					read(c)
				}
				continue
			}
			base := collapseSpaces(nodeText(c))
			if base == "" {
				continue
			}
			if len(readings) > 0 {
				write()
			}
			if tag != "rb" && loose {
				bases[len(bases)-1] += base
			} else {
				bases = append(bases, base)
			}
			loose = tag != "rb"
		}
	}
	read(n)
	write()
}

func isBlockTag(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "blockquote", "pre",
		"h1", "h2", "h3", "h4", "h5", "h6", "li", "tr", "hr", "figcaption":
		return true
	}
	return false
}

func collapseSpaces(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

// parseXHTML parses a page of an EPUB. The pages are XML, where <x/> closes any
// element. An HTML parser takes it for an open tag: after a <script/> in the
// head, the whole page would be read as script text.
func parseXHTML(raw []byte) (*html.Node, error) {
	var b bytes.Buffer
	b.Grow(len(raw) + len(raw)/16)
	z := html.NewTokenizer(bytes.NewReader(raw))
	for {
		kind := z.Next()
		text := z.Raw()
		if kind == html.ErrorToken {
			b.Write(text)
			if err := z.Err(); err != io.EOF {
				return nil, err
			}
			return html.Parse(&b)
		}
		if kind != html.SelfClosingTagToken {
			b.Write(text)
			continue
		}
		open := bytes.TrimSuffix(text, []byte("/>"))
		name, _ := z.TagName()
		if htmlVoid[string(name)] {
			b.Write(text)
			continue
		}
		b.Write(open)
		b.WriteString("></")
		b.Write(name)
		b.WriteByte('>')
		z.NextIsNotRawText()
	}
}

// htmlVoid are the elements HTML itself reads as having no content. "image" is
// SVG's picture, or an old name of img.
var htmlVoid = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "image": true, "img": true,
	"input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
}

func findElement(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && n.Data == tag {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func findElementByID(n *html.Node, id string) *html.Node {
	if n.Type == html.ElementNode && getAttr(n, "id") == id {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElementByID(c, id); found != nil {
			return found
		}
	}
	return nil
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

// nodeText returns the text in n, without the readings of its characters.
func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "rt" || c.Data == "rp") {
				continue
			}
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// imageName tells by its extension whether a file in the archive is a picture.
func imageName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}

// resolveImagePath maps an <img>/<image> source from an XHTML item to a local
// archive image path. External URLs, missing files and non-images are rejected.
func (a *epubArchive) resolveImagePath(itemDir, rawSrc string) (string, bool) {
	zipPath, ok := resolveEPUBImagePath(itemDir, rawSrc)
	if !ok {
		return "", false
	}
	f := a.lookupFile(zipPath)
	if f == nil || !imageName(f.Name) {
		return "", false
	}
	return cleanZipPath(f.Name), true
}

func resolveEPUBImagePath(baseDir, rawSrc string) (string, bool) {
	s := strings.TrimSpace(rawSrc)
	if s == "" {
		return "", false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "data:") || strings.HasPrefix(s, "//") {
		return "", false
	}
	if i := strings.IndexAny(s, "#?"); i >= 0 {
		s = s[:i]
	}
	if unesc, err := url.PathUnescape(s); err == nil {
		s = unesc
	}
	zipPath, _ := resolveZipPath(baseDir, s)
	if zipPath == "" || zipPath == "." || !imageName(zipPath) {
		return "", false
	}
	if !validImageZipPath(zipPath) {
		return "", false
	}
	return zipPath, true
}

func validImageZipPath(zipPath string) bool {
	p := strings.ReplaceAll(strings.TrimSpace(zipPath), "\\", "/")
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	if strings.Contains(p, "://") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return cleanZipPath(p) != ""
}

func escapeImageAttr(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	s = strings.ReplaceAll(s, "'", "&#39;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func imageMarkerLine(zipPath, alt string) string {
	return imageMarkerLineScheme("epub", zipPath, alt)
}

func imageMarkerLineScheme(scheme, zipPath, alt string) string {
	var b strings.Builder
	b.WriteString(`<img src="`)
	b.WriteString(scheme)
	b.WriteString(`://`)
	b.WriteString(escapeImageAttr(zipPath))
	b.WriteString(`"`)
	if alt != "" {
		b.WriteString(` alt="`)
		b.WriteString(escapeImageAttr(alt))
		b.WriteString(`"`)
	}
	b.WriteString(`>`)
	return b.String()
}

// ParseEPUBImageSrc extracts the archive path from an epub:// image marker.
// External URLs, traversal paths and empty paths are rejected.
func ParseEPUBImageSrc(src string) (string, bool) {
	s := strings.TrimSpace(src)
	if len(s) < len("epub://") || !strings.EqualFold(s[:len("epub://")], "epub://") {
		return "", false
	}
	rest := s[len("epub://"):]
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	if unesc, err := url.PathUnescape(rest); err == nil {
		rest = unesc
	} else {
		return "", false
	}
	if !validImageZipPath(rest) {
		return "", false
	}
	return cleanZipPath(rest), true
}

// ReadEPUBImage reads an embedded image from a local EPUB archive.
func ReadEPUBImage(book *model.Book, zipPath string) ([]byte, error) {
	if book == nil || strings.TrimSpace(book.URL) == "" {
		return nil, errors.New("无效的本地书籍")
	}
	if !validImageZipPath(zipPath) {
		return nil, errors.New("无效的图片路径")
	}
	a, err := openEPUB(book.URL)
	if err != nil {
		return nil, err
	}
	defer a.close()
	f := a.lookupFile(zipPath)
	if f == nil {
		return nil, fmt.Errorf("EPUB 中找不到图片 %s", zipPath)
	}
	if f.UncompressedSize64 > maxEPUBImageBytes {
		return nil, fmt.Errorf("EPUB 图片超过 %d MB", maxEPUBImageBytes>>20)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("读取 EPUB 图片失败：%w", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxEPUBImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 EPUB 图片失败：%w", err)
	}
	if len(data) > maxEPUBImageBytes {
		return nil, fmt.Errorf("EPUB 图片超过 %d MB", maxEPUBImageBytes>>20)
	}
	return data, nil
}

type epubImageDimKey struct {
	Path    string
	Size    int64
	ModTime int64
	ZipPath string
}

type epubImageDim struct {
	w, h int
}

var (
	epubImageDimMu    sync.Mutex
	epubImageDimCache = map[epubImageDimKey]epubImageDim{}
)

// EPUBImageSize reads only the pixel dimensions of an embedded EPUB image.
func EPUBImageSize(book *model.Book, zipPath string) (int, int, error) {
	if book == nil || strings.TrimSpace(book.URL) == "" {
		return 0, 0, errors.New("无效的本地书籍")
	}
	if !validImageZipPath(zipPath) {
		return 0, 0, errors.New("无效的图片路径")
	}
	key := cleanZipPath(zipPath)
	var cacheKey epubImageDimKey
	if info, err := os.Stat(book.URL); err == nil {
		cacheKey = epubImageDimKey{Path: book.URL, Size: info.Size(), ModTime: info.ModTime().UnixNano(), ZipPath: key}
		epubImageDimMu.Lock()
		if dim, ok := epubImageDimCache[cacheKey]; ok {
			epubImageDimMu.Unlock()
			return dim.w, dim.h, nil
		}
		epubImageDimMu.Unlock()
	}
	a, err := openEPUB(book.URL)
	if err != nil {
		return 0, 0, err
	}
	defer a.close()
	f := a.lookupFile(key)
	if f == nil {
		return 0, 0, fmt.Errorf("EPUB 中找不到图片 %s", zipPath)
	}
	if f.UncompressedSize64 > maxEPUBImageBytes {
		return 0, 0, fmt.Errorf("EPUB 图片超过 %d MB", maxEPUBImageBytes>>20)
	}
	rc, err := f.Open()
	if err != nil {
		return 0, 0, fmt.Errorf("读取 EPUB 图片失败：%w", err)
	}
	defer rc.Close()
	cfg, _, err := image.DecodeConfig(io.LimitReader(rc, maxEPUBImageBytes+1))
	if err != nil {
		return 0, 0, fmt.Errorf("解析 EPUB 图片失败：%w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, errors.New("EPUB 图片尺寸无效")
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxEPUBImagePixels {
		return 0, 0, errors.New("EPUB 图片尺寸过大")
	}
	if cacheKey.Path != "" {
		epubImageDimMu.Lock()
		if len(epubImageDimCache) > 512 {
			epubImageDimCache = map[epubImageDimKey]epubImageDim{}
		}
		epubImageDimCache[cacheKey] = epubImageDim{w: cfg.Width, h: cfg.Height}
		epubImageDimMu.Unlock()
	}
	return cfg.Width, cfg.Height, nil
}
