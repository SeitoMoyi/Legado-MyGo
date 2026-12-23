package local

import (
	"path/filepath"
	"strings"
)

// SupportedExts returns the extensions (with dot, lowercase) of local book
// formats that core/local can import.
func SupportedExts() []string {
	return []string{".txt", ".text", ".epub", ".mobi", ".azw3", ".azw"}
}

// IsSupportedFile reports whether name has an extension core/local imports.
func IsSupportedFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	for _, e := range SupportedExts() {
		if ext == e {
			return true
		}
	}
	return false
}
