// Package local imports and reads local TXT and EPUB books without UI dependencies.
package local

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// Format identifies a supported local book file format.
type Format string

const (
	FormatTXT  Format = "txt"
	FormatEPUB Format = "epub"
	FormatMOBI Format = "mobi"
)

// IsLocal reports whether b is a local book stored on disk.
func IsLocal(b *model.Book) bool {
	if b == nil {
		return false
	}
	return b.Origin == model.LocalOrigin || (b.Type&model.BookLocal) != 0
}

// IsLocalTXT reports whether b is a local TXT book (not EPUB).
func IsLocalTXT(b *model.Book) bool {
	if b == nil || !IsLocal(b) {
		return false
	}
	if b.URL != "" {
		if fmtKind, err := DetectFormat(b.URL); err == nil {
			return fmtKind == FormatTXT
		}
	}
	for _, name := range []string{b.URL, b.OriginName} {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".epub", ".mobi", ".azw", ".azw3":
			return false
		}
	}
	return true
}

// DetectFormat determines whether path is a TXT, EPUB or MOBI file.
func DetectFormat(path string) (Format, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".epub":
		return FormatEPUB, nil
	case ".mobi", ".azw", ".azw3":
		return FormatMOBI, nil
	case ".txt", ".text":
		return FormatTXT, nil
	}
	// Sniff ZIP magic for EPUB without standard extension.
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var hdr [4]byte
	n, _ := f.Read(hdr[:])
	if n == 4 && bytes.Equal(hdr[:], []byte{'P', 'K', 0x03, 0x04}) {
		return FormatEPUB, nil
	}
	return FormatTXT, nil
}

// Import parses a local TXT or EPUB file into a Book and its Chapters.
func Import(path string) (*model.Book, []*model.Chapter, error) {
	return importPath(path, nil)
}

func importPath(path string, parseTXT func(string) (*model.Book, []*model.Chapter, error)) (*model.Book, []*model.Chapter, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("解析本地路径失败：%w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, nil, &OpenFileError{Err: err}
	}
	if info.IsDir() {
		return nil, nil, ErrImportDir
	}
	if info.Size() == 0 {
		return nil, nil, ErrEmptyFile
	}
	fmtKind, err := DetectFormat(abs)
	if err != nil {
		return nil, nil, err
	}
	var (
		book *model.Book
		chs  []*model.Chapter
	)
	switch fmtKind {
	case FormatEPUB:
		book, chs, err = ParseEPUB(abs)
	case FormatMOBI:
		book, chs, err = ParseMOBI(abs)
	case FormatTXT:
		if parseTXT != nil {
			book, chs, err = parseTXT(abs)
		} else {
			book, chs, err = ParseTXT(abs)
		}
	default:
		return nil, nil, &UnsupportedFormatError{Ext: filepath.Ext(abs)}
	}
	if err != nil {
		return nil, nil, err
	}
	book.TotalChapterNum = len(chs)
	if len(chs) > 0 {
		book.LatestChapterTitle = chs[len(chs)-1].Title
		if book.DurChapterTitle == "" {
			book.DurChapterTitle = chs[0].Title
		}
	}
	now := time.Now().UnixMilli()
	book.LatestChapterTime = now
	book.LastCheckTime = now
	book.DurChapterTime = now
	return book, chs, nil
}

// Chapters re-parses the chapter list of an existing local book.
func Chapters(book *model.Book) ([]*model.Chapter, error) {
	if book == nil || book.URL == "" {
		return nil, errors.New("无效的本地书籍")
	}
	fmtKind, err := DetectFormat(book.URL)
	if err != nil {
		return nil, err
	}
	switch fmtKind {
	case FormatEPUB:
		_, chs, err := ParseEPUB(book.URL)
		return chs, err
	case FormatMOBI:
		_, chs, err := ParseMOBI(book.URL)
		return chs, err
	default:
		data, err := os.ReadFile(book.URL)
		if err != nil {
			return nil, &ReadFileError{Err: err}
		}
		if len(data) == 0 {
			return nil, ErrEmptyTXT
		}
		doc, err := newTXTDocument(data, book.Charset)
		if err != nil {
			return nil, err
		}
		if book.Charset == "" {
			book.Charset = doc.charsetName
		}
		chs, _, err := txtChapters(doc, book, book.TocURL, book.SplitLongChapter())
		return chs, err
	}
}

// Content reads the text of one chapter of a local book.
func Content(book *model.Book, ch *model.Chapter) (string, error) {
	if book == nil || ch == nil {
		return "", errors.New("无效的本地章节")
	}
	fmtKind, err := DetectFormat(book.URL)
	if err != nil {
		return "", err
	}
	switch fmtKind {
	case FormatEPUB:
		return ReadEPUBChapter(book, ch)
	case FormatMOBI:
		return ReadMOBIChapter(book, ch)
	default:
		return ReadTXTChapter(book, ch)
	}
}

// ImportToStore parses a local file and saves it (with chapters) into db.
// If the same file path is already in the store, its chapters are refreshed
// from the file while keeping the existing book's settings and reading progress.
func ImportToStore(db *store.Store, path string) (*model.Book, []*model.Chapter, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("解析本地路径失败：%w", err)
	}
	var existing *model.Book
	if db != nil {
		existing, err = db.Book(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("查询已有本地书籍失败：%w", err)
		}
	}
	var rules []*model.TxtTocRule
	if db != nil {
		if err := EnsureDefaultTxtTocRules(db); err != nil {
			return nil, nil, fmt.Errorf("初始化TXT目录规则失败：%w", err)
		}
		rules, err = db.EnabledTxtTocRules()
		if err != nil {
			return nil, nil, fmt.Errorf("读取TXT目录规则失败：%w", err)
		}
	}
	var (
		parseTXT    func(string) (*model.Book, []*model.Chapter, error)
		parsedToc   string
		parsedIsTXT bool
	)
	switch {
	case existing != nil:
		parseTXT = func(p string) (*model.Book, []*model.Chapter, error) {
			b, chs, err := parseTXTForBook(p, existing, rules)
			if err == nil {
				parsedToc, parsedIsTXT = b.TocURL, true
			}
			return b, chs, err
		}
	case db != nil:
		parseTXT = func(p string) (*model.Book, []*model.Chapter, error) {
			return parseTXTWithRules(p, rules)
		}
	}
	book, chs, err := importPath(abs, parseTXT)
	if err != nil {
		return nil, nil, err
	}
	if existing != nil {
		existing.TotalChapterNum = book.TotalChapterNum
		existing.LatestChapterTitle = book.LatestChapterTitle
		existing.LatestChapterTime = book.LatestChapterTime
		existing.LastCheckTime = book.LastCheckTime
		if book.WordCount != "" {
			existing.WordCount = book.WordCount
		}
		if book.Charset != "" {
			existing.Charset = book.Charset
		}
		if parsedIsTXT {
			existing.TocURL = parsedToc
		}
		if existing.DurChapterIndex >= len(chs) && len(chs) > 0 {
			existing.DurChapterIndex = len(chs) - 1
			existing.DurChapterPos = 0
			existing.DurChapterTitle = chs[existing.DurChapterIndex].Title
		}
		book = existing
	}
	if err := db.SaveBook(book); err != nil {
		return nil, nil, err
	}
	if err := db.ReplaceChapters(book.URL, chs); err != nil {
		return nil, nil, err
	}
	return book, chs, nil
}

// ImportToStorePersistent copies a picker-provided file into a durable user-data
// directory before importing it. Android's document picker may return a path in
// the application cache, which can be removed by the system at any time.
// A local book of the same title and author is updated in place and keeps its
// reading progress and settings.
// When userDataDir is empty this behaves like ImportToStore.
func ImportToStorePersistent(db *store.Store, path, userDataDir string) (*model.Book, []*model.Chapter, error) {
	if strings.TrimSpace(userDataDir) == "" {
		return ImportToStore(db, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("解析本地路径失败：%w", err)
	}
	root, err := filepath.Abs(userDataDir)
	if err != nil {
		return nil, nil, fmt.Errorf("解析用户数据目录失败：%w", err)
	}
	booksDir := filepath.Join(root, "books")
	if err := os.MkdirAll(booksDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("创建本地书籍目录失败：%w", err)
	}
	// Keep files already in the durable directory stable across re-imports.
	if rel, relErr := filepath.Rel(booksDir, abs); relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ImportToStore(db, abs)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, nil, &OpenFileError{Err: err}
	}
	if info.IsDir() {
		return nil, nil, ErrImportDir
	}
	h := sha256.Sum256([]byte(abs))
	durable := filepath.Join(booksDir, hex.EncodeToString(h[:6]), filepath.Base(abs))
	// Parse first: a broken file must not replace a good copy or leave one behind.
	parsed, _, err := Import(abs)
	if err != nil {
		return nil, nil, err
	}
	existing, err := db.Book(durable)
	if err != nil {
		return nil, nil, fmt.Errorf("查询已有本地书籍失败：%w", err)
	}
	if existing == nil {
		// Android's picker gives the same file a new path every time, and a
		// restored backup has paths of another install, so go by the book.
		existing, err = db.BookByName(parsed.Name, parsed.Author)
		if err != nil {
			return nil, nil, fmt.Errorf("查询已有本地书籍失败：%w", err)
		}
	}
	if existing != nil && !IsLocal(existing) {
		return nil, nil, store.ErrDuplicateBook
	}
	owned := existing != nil && filepath.Dir(filepath.Dir(existing.URL)) == booksDir
	if owned && strings.EqualFold(filepath.Ext(existing.URL), filepath.Ext(abs)) {
		durable = existing.URL
	}
	itemDir := filepath.Dir(durable)
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("创建本地书籍目录失败：%w", err)
	}
	if err := copyFile(abs, durable); err != nil {
		_ = os.Remove(itemDir) // does nothing unless it is empty
		return nil, nil, err
	}
	if existing != nil && existing.URL != durable {
		if err := db.MoveLocalBook(existing.URL, durable, existing.Name, filepath.Base(durable)); err != nil {
			return nil, nil, err
		}
		if owned {
			_ = os.Remove(existing.URL)
			_ = os.Remove(filepath.Dir(existing.URL))
		}
	}
	return ImportToStore(db, durable)
}

func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("读取本地书籍失败：%w", err)
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".copy-*")
	if err != nil {
		return fmt.Errorf("保存本地书籍失败：%w", err)
	}
	tmp := out.Name()
	defer func() {
		_ = out.Close()
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return fmt.Errorf("复制本地书籍失败：%w", err)
	}
	if err = out.Close(); err != nil {
		return fmt.Errorf("关闭本地书籍失败：%w", err)
	}
	if err = os.Rename(tmp, dst); err != nil {
		return fmt.Errorf("保存本地书籍失败：%w", err)
	}
	return nil
}

// cleanBookName strips the file extension and trims whitespace.
func cleanBookName(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSpace(strings.TrimSuffix(base, ext))
	if name == "" {
		return base
	}
	return name
}
