package local

import (
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"legado-mygo/core/local/mobi"
	"legado-mygo/core/model"
)

var mobiTagRe = regexp.MustCompile(`<[^>]*>`)

// MOBI image markers are "mobi://<resource index>" where the index is relative
// to the book's resourceStart record.

type mobiCacheEntry struct {
	book  *mobi.Book
	size  int64
	mtime int64
}

var (
	mobiBooksMu sync.Mutex
	mobiBooks   = map[string]mobiCacheEntry{}
	mobiOrder   []string
)

func openMOBICached(path string) (*mobi.Book, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	mobiBooksMu.Lock()
	if e, ok := mobiBooks[path]; ok && e.size == info.Size() && e.mtime == info.ModTime().UnixNano() {
		touchMOBICacheLocked(path)
		b := e.book
		mobiBooksMu.Unlock()
		return b, nil
	}
	mobiBooksMu.Unlock()

	b, err := mobi.Open(path)
	if err != nil {
		return nil, err
	}
	mobiBooksMu.Lock()
	mobiBooks[path] = mobiCacheEntry{book: b, size: info.Size(), mtime: info.ModTime().UnixNano()}
	touchMOBICacheLocked(path)
	// Keep at most 2 open books (each holds bounded caches; file handles are per-read).
	for len(mobiOrder) > 2 {
		victim := mobiOrder[0]
		mobiOrder = mobiOrder[1:]
		delete(mobiBooks, victim)
	}
	mobiBooksMu.Unlock()
	return b, nil
}

func touchMOBICacheLocked(path string) {
	for i, p := range mobiOrder {
		if p == path {
			mobiOrder = append(mobiOrder[:i], mobiOrder[i+1:]...)
			break
		}
	}
	mobiOrder = append(mobiOrder, path)
}

// ParseMOBI parses a local MOBI, AZW or AZW3 file into a Book and Chapters.
func ParseMOBI(filePath string) (*model.Book, []*model.Chapter, error) {
	b, err := openMOBICached(filePath)
	if err != nil {
		return nil, nil, wrapMOBIError("open", err)
	}
	meta := b.Metadata()
	name := strings.TrimSpace(meta.Title)
	if name == "" {
		name = cleanBookName(filePath)
	}
	author := DefaultEPUBAuthor
	if len(meta.Authors) > 0 && strings.TrimSpace(meta.Authors[0]) != "" {
		author = strings.Join(meta.Authors, ",")
	}
	intro := strings.TrimSpace(html.UnescapeString(mobiTagRe.ReplaceAllString(meta.Description, " ")))
	charset := b.CharsetName()
	book := &model.Book{
		URL:        filePath,
		Origin:     model.LocalOrigin,
		OriginName: filepath.Base(filePath),
		Name:       name,
		Author:     author,
		Kind:       strings.Join(meta.Subjects, ","),
		Intro:      intro,
		Charset:    charset,
		Type:       model.BookText | model.BookLocal,
		CanUpdate:  false,
	}
	if meta.Publisher != "" {
		// Keep publisher discoverable without adding a custom column.
		book.Kind = strings.Trim(strings.Join(append(meta.Subjects, meta.Publisher), ","), ",")
	}

	src := b.Chapters()
	chapters := make([]*model.Chapter, 0, len(src))
	used := map[string]int{}
	for i, mc := range src {
		chURL := mc.URL
		if chURL == "" {
			chURL = fmt.Sprintf("%d:%s", i, mc.Href)
		}
		if n := used[chURL]; n > 0 {
			chURL = fmt.Sprintf("%s#%d", chURL, n)
		}
		used[chURL]++
		title := strings.TrimSpace(mc.Title)
		if title == "" {
			title = fmt.Sprintf("第%d章", i+1)
		}
		ch := &model.Chapter{
			BookURL:     filePath,
			URL:         chURL,
			ResourceURL: mc.Href,
			Title:       title,
			Index:       i,
		}
		nextHref := mc.NextHref
		if i+1 < len(src) && nextHref == "" {
			nextHref = src[i+1].Href
		}
		nh := nextHref
		ch.PutVariable("nextUrl", &nh)
		chapters = append(chapters, ch)
	}
	if len(chapters) == 0 {
		return nil, nil, ErrMOBINoChapters
	}
	return book, chapters, nil
}

// ReadMOBIChapter extracts a MOBI chapter as plain text with image markers.
func ReadMOBIChapter(book *model.Book, ch *model.Chapter) (string, error) {
	if book == nil || ch == nil || strings.TrimSpace(book.URL) == "" {
		return "", errors.New("无效的本地章节")
	}
	b, err := openMOBICached(book.URL)
	if err != nil {
		return "", wrapMOBIError("chapter", err)
	}
	href := ch.ResourceURL
	nextHref := ch.Variable("nextUrl")
	skip := strings.HasPrefix(ch.URL, "skip:")
	for _, mc := range b.Chapters() {
		if mc.URL == ch.URL {
			href, nextHref, skip = mc.Href, mc.NextHref, mc.Skip
			break
		}
	}
	if skip {
		return "", nil
	}
	if href == "" {
		return "", nil
	}
	htmlBytes, err := b.ChapterHTML(href, nextHref, false)
	if err != nil {
		return "", wrapMOBIError("chapter", err)
	}
	txt, err := extractHTMLText(htmlBytes, "", "", "mobi", true, func(rawSrc string) (string, bool) {
		if strings.TrimSpace(rawSrc) == "" {
			return "", false
		}
		rel, ok := mobi.ResolveImageSrc(rawSrc)
		if !ok || rel < 0 {
			return "", false
		}
		return strconv.Itoa(rel), true
	})
	if err != nil {
		return "", wrapMOBIError("chapter", err)
	}
	return normalizeChapterParagraphs(strings.Split(txt, "\n")), nil
}

// ParseMOBIImageSrc extracts the relative resource index from a mobi:// marker.
func ParseMOBIImageSrc(src string) (int, bool) {
	s := strings.TrimSpace(src)
	if len(s) < len("mobi://") || !strings.EqualFold(s[:len("mobi://")], "mobi://") {
		return 0, false
	}
	rest := s[len("mobi://"):]
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" || (strings.HasPrefix(rest, "0") && len(rest) > 1) {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 || n > 1<<20 {
		return 0, false
	}
	return n, true
}

// ReadMOBIImage reads an embedded image by its resource index relative to resourceStart.
func ReadMOBIImage(book *model.Book, relIndex int) ([]byte, error) {
	if book == nil || strings.TrimSpace(book.URL) == "" {
		return nil, errors.New("无效的本地书籍")
	}
	if relIndex < 0 {
		return nil, errors.New("无效的 MOBI 图片索引")
	}
	b, err := openMOBICached(book.URL)
	if err != nil {
		return nil, wrapMOBIError("image", err)
	}
	data, err := b.Resource(relIndex)
	if err != nil {
		return nil, wrapMOBIError("image", err)
	}
	if len(data) == 0 {
		return nil, &MOBIError{Op: "image", Err: errors.New("MOBI 图片资源为空")}
	}
	return data, nil
}
