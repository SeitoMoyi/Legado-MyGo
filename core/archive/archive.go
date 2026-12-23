// Package archive reads compressed archives with path, symlink and bomb
// guards. ZIP uses the standard library and RAR uses rardecode; 7z has no
// Backend yet.
package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

const TempFolderName = "ArchiveTemp"

var (
	ErrUnsafePath        = errors.New("压缩文件只能解压到指定路径")
	ErrUnsupportedFormat = errors.New("不支持的压缩格式")
	ErrArchiveBomb       = errors.New("压缩包解压限制超出安全上限")
)

// Limits bounds how much an archive may expand to.
type Limits struct {
	MaxEntries    int
	MaxTotalBytes int64
	MaxEntryBytes int64
	MaxRatio      uint64
	RatioMinBytes int64 // check ratio only above this uncompressed size
}

func DefaultLimits() Limits {
	return Limits{
		MaxEntries:    10000,
		MaxTotalBytes: 512 << 20,
		MaxEntryBytes: 128 << 20,
		MaxRatio:      200,
		RatioMinBytes: 4 << 20,
	}
}

// Entry is one entry of an archive as reported by List.
type Entry struct {
	Name             string // decoded, slash-separated name
	UncompressedSize uint64
	CompressedSize   uint64
}

// Backend reads one archive format family ("zip", "rar" or "7z").
type Backend interface {
	Format() string
	// List returns non-directory, non-symlink entry names in archive order.
	List(r io.ReaderAt, size int64, limits Limits) ([]Entry, error)
	// Extract writes entries accepted by filter (nil accepts all) into destDir
	// and returns the written paths. It never follows links outside destDir.
	Extract(ctx context.Context, r io.ReaderAt, size int64, destDir string, filter func(string) bool, limits Limits) ([]string, error)
	// ReadEntry returns the bytes of the named non-directory entry, or nil
	// without error when the entry is not present.
	ReadEntry(ctx context.Context, r io.ReaderAt, size int64, name string, limits Limits) ([]byte, error)
}

var (
	backendsMu sync.RWMutex
	backends   = map[string]Backend{}
)

func init() {
	RegisterBackend(zipBackend{})
}

// RegisterBackend installs or replaces a backend for its Format() name.
func RegisterBackend(b Backend) {
	if b == nil {
		return
	}
	f := strings.ToLower(strings.TrimPrefix(b.Format(), "."))
	backendsMu.Lock()
	backends[f] = b
	backendsMu.Unlock()
}

// FormatOfName maps an archive file name to "zip", "rar" or "7z", or "".
func FormatOfName(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ""
	}
	switch strings.ToLower(name[i+1:]) {
	case "zip":
		return "zip"
	case "rar":
		return "rar"
	case "7z":
		return "7z"
	}
	return ""
}

// ForFormat returns the backend for a format name ("zip", ".rar", ...).
func ForFormat(format string) (Backend, error) {
	f := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	backendsMu.RLock()
	b := backends[f]
	backendsMu.RUnlock()
	if b != nil {
		return b, nil
	}
	switch f {
	case "7z":
		return nil, fmt.Errorf("%w：当前版本未集成 %s 解压库", ErrUnsupportedFormat, strings.ToUpper(f))
	default:
		return nil, fmt.Errorf("%w：%s", ErrUnsupportedFormat, format)
	}
}
