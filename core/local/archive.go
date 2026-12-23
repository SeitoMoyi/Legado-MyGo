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
	case ".txt", ".epub":
		return true
	default:
		return false
	}
}

// ImportZipEntryToStore extracts one TXT or EPUB entry and imports it into db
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
		return nil, fmt.Errorf("压缩包内不是可导入的 TXT 或 EPUB 文件：%s", entryName)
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
	b, err := backend.ReadEntry(ctx, f, st.Size(), clean, archive.DefaultLimits())
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, fmt.Errorf("压缩包内未找到文件：%s", clean)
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
	baseName := path.Base(clean)
	tmpPath := filepath.Join(tmpDir, baseName)
	if rel, err := filepath.Rel(tmpDir, tmpPath); err != nil || rel != baseName {
		return nil, fmt.Errorf("非法的压缩包内文件名：%s", entryName)
	}
	if err := os.WriteFile(tmpPath, b, 0o600); err != nil {
		return nil, err
	}
	book, _, err := ImportToStorePersistent(db, tmpPath, userDataDir)
	if err != nil {
		return nil, err
	}
	return book, nil
}
