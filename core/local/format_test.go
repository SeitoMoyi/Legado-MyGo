package local

import "testing"

func TestSupportedFileHelpers(t *testing.T) {
	for _, s := range []string{"a.txt", "B.EPUB", "x.text", "dir/name.TXT", "a.azw3", "a.mobi"} {
		if !IsSupportedFile(s) {
			t.Errorf("IsSupportedFile(%q) = false", s)
		}
	}
	for _, s := range []string{"a.pdf", "a.zip", "noext", "evil.txt.exe"} {
		if IsSupportedFile(s) {
			t.Errorf("IsSupportedFile(%q) = true", s)
		}
	}
	if !IsArchiveFile("a.zip") || !IsArchiveFile("A.ZIP") || !IsArchiveFile("a.RAR") || IsArchiveFile("a.7z") || IsArchiveFile("a.zip.txt") {
		t.Fatal("IsArchiveFile mismatch")
	}
}
