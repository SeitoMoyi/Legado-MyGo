// Package local imports and reads local TXT and EPUB books without UI dependencies.
package local

import (
	"bytes"
	"errors"
	"fmt"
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
)

// IsLocal reports whether b is a local book stored on disk.
func IsLocal(b *model.Book) bool {
	if b == nil {
		return false
	}
	return b.Origin == model.LocalOrigin || (b.Type&model.BookLocal) != 0
}

// DetectFormat determines whether path is a TXT or EPUB file.
func DetectFormat(path string) (Format, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".epub":
		return FormatEPUB, nil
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
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("解析本地路径失败：%w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("打开本地文件失败：%w", err)
	}
	if info.IsDir() {
		return nil, nil, errors.New("不能导入目录，请选择 TXT 或 EPUB 文件")
	}
	if info.Size() == 0 {
		return nil, nil, errors.New("文件内容为空")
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
	case FormatTXT:
		book, chs, err = ParseTXT(abs)
	default:
		return nil, nil, fmt.Errorf("暂不支持该本地格式：%s", filepath.Ext(abs))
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
	default:
		_, chs, err := ParseTXT(book.URL)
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
	default:
		return ReadTXTChapter(book, ch)
	}
}

// ImportToStore parses a local file and saves it (with chapters) into db.
// If the same file path is already in the store, its chapters are refreshed
// while keeping the existing reading progress.
func ImportToStore(db *store.Store, path string) (*model.Book, []*model.Chapter, error) {
	book, chs, err := Import(path)
	if err != nil {
		return nil, nil, err
	}
	if existing, err := db.Book(book.URL); err == nil && existing != nil {
		book.DurChapterIndex = existing.DurChapterIndex
		book.DurChapterPos = existing.DurChapterPos
		book.DurChapterTitle = existing.DurChapterTitle
		if book.DurChapterIndex >= len(chs) && len(chs) > 0 {
			book.DurChapterIndex = len(chs) - 1
			book.DurChapterPos = 0
		}
	}
	if err := db.SaveBook(book); err != nil {
		return nil, nil, err
	}
	if err := db.ReplaceChapters(book.URL, chs); err != nil {
		return nil, nil, err
	}
	return book, chs, nil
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
