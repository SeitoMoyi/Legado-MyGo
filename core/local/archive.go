package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"legado-mygo/core/archive"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// ArchiveBook is one importable book file inside a ZIP or RAR archive.
type ArchiveBook struct {
	Name string
	Size uint64
}

// ListArchiveBooks lists the book files in a ZIP or RAR.
func ListArchiveBooks(archivePath string) ([]ArchiveBook, error) {
	backend, err := archive.ForFormat(filepath.Ext(archivePath))
	if err != nil {
		return nil, err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	entries, err := backend.List(f, st.Size(), archive.DefaultLimits())
	if err != nil {
		return nil, err
	}
	out := make([]ArchiveBook, 0, len(entries))
	for _, e := range entries {
		if isArchiveBook(e.Name) {
			out = append(out, ArchiveBook{Name: e.Name, Size: e.UncompressedSize})
		}
	}
	return out, nil
}

func isArchiveBook(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".epub", ".mobi", ".azw3", ".azw":
		return true
	default:
		return false
	}
}

// ImportArchiveBook extracts one book entry and imports it into db
// through ImportToStorePersistent so the file outlives the archive and temporary
// folder, and re-imports keep reading progress.
func ImportArchiveBook(ctx context.Context, db *store.Store, archivePath, entryName, userDataDir string) (*model.Book, error) {
	if db == nil {
		return nil, errors.New("数据库不可用")
	}
	clean, isDir, err := archive.CleanEntryName(entryName)
	if err != nil {
		return nil, err
	}
	if isDir || clean == "" || !isArchiveBook(clean) {
		return nil, fmt.Errorf("压缩包内不是可导入的 TXT、EPUB 或 MOBI 文件：%s", entryName)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	backend, err := archive.ForFormat(filepath.Ext(archivePath))
	if err != nil {
		return nil, err
	}
	tmpBase := ""
	if strings.TrimSpace(userDataDir) != "" {
		tmpBase = filepath.Join(userDataDir, "tmp")
		if err := os.MkdirAll(tmpBase, 0o700); err != nil {
			return nil, err
		}
	}
	tmpDir, err := os.MkdirTemp(tmpBase, "archive-book-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
		if tmpBase != "" {
			_ = os.Remove(tmpBase)
		}
	}()
	// Straight to disk: an illustrated EPUB can be hundreds of megabytes.
	limits := archive.DefaultLimits()
	limits.MaxEntryBytes = limits.MaxTotalBytes
	files, err := backend.Extract(ctx, f, st.Size(), tmpDir, func(name string) bool { return name == clean }, limits)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("压缩包内未找到文件：%s", clean)
	}
	tmpPath := files[0]
	book, _, err := ImportToStorePersistent(db, tmpPath, userDataDir)
	if err != nil {
		return nil, err
	}
	return book, nil
}
