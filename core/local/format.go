package local

import (
	"path/filepath"
	"strings"
)

// IsArchiveFile reports whether name is a compressed archive that core/local
// can open with ListZipBookEntries.
func IsArchiveFile(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".zip")
}
