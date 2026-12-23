package local

import (
	"path/filepath"
	"strings"
)

// IsSupportedBookFile reports whether name is a book file format that
// core/local can import directly. Formats added to local import later (such as
// MOBI) should be listed here so callers do not keep their own extension lists.
func IsSupportedBookFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".text", ".epub":
		return true
	}
	return false
}

// IsArchiveFile reports whether name is a compressed archive that core/local
// can open with ListZipBookEntries.
func IsArchiveFile(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".zip")
}

// IsSupportedArchiveEntry reports whether an entry inside an archive can be
// imported with ImportZipEntryToStore.
func IsSupportedArchiveEntry(name string) bool {
	return isZipBookEntry(name)
}
