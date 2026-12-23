package local

import (
	"path/filepath"
	"strings"
)

// IsArchiveFile reports whether name is a compressed archive that core/local
// can open with ListArchiveBooks.
func IsArchiveFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	return ext == ".zip" || ext == ".rar"
}
