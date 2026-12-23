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

// ZipBookEntry is one importable TXT or EPUB inside a ZIP archive.
type ZipBookEntry struct {
	Name string
	Size uint64
}

// ListZipBookEntries lists safe, non-directory TXT and EPUB entries in a ZIP.
func ListZipBookEntries(zipPath string) ([]ZipBookEntry, error) {
	if !strings.EqualFold(filepath.Ext(zipPath), ".zip") {
		return nil, fmt.Errorf("本地压缩包导入仅支持 ZIP 格式：%s", filepath.Base(zipPath))
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	backend, err := archive.ForFormat("zip")
	if err != nil {
		return nil, err
	}
	entries, err := backend.List(f, st.Size(), archive.DefaultLimits())
	if err != nil {
		return nil, err
	}
	out := make([]ZipBookEntry, 0, len(entries))
	for _, e := range entries {
		if isZipBookEntry(e.Name) {
			out = append(out, ZipBookEntry{Name: e.Name, Size: e.UncompressedSize})
		}
	}
	return out, nil
}

func isZipBookEntry(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".epub", ".mobi", ".azw3", ".azw":
		return true
	default:
		return false
	}
}

// ImportZipEntryToStore extracts one book entry and imports it into db
// through ImportToStorePersistent so the file outlives the archive and temporary
// folder, and re-imports keep reading progress.
func ImportZipEntryToStore(ctx context.Context, db *store.Store, zipPath, entryName, userDataDir string) (*model.Book, error) {
	if db == nil {
		return nil, errors.New("数据库不可用")
	}
	clean, isDir, err := archive.CleanEntryName(entryName)
	if err != nil {
		return nil, err
	}
	if isDir || clean == "" || !isZipBookEntry(clean) {
		return nil, fmt.Errorf("压缩包内不是可导入的 TXT、EPUB 或 MOBI 文件：%s", entryName)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	backend, err := archive.ForFormat("zip")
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
	tmpDir, err := os.MkdirTemp(tmpBase, "zip-book-*")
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
