package local

import "testing"

func TestSupportedFileHelpers(t *testing.T) {
	for _, s := range []string{"a.txt", "B.EPUB", "x.text", "dir/name.TXT"} {
		if !IsSupportedBookFile(s) {
			t.Errorf("IsSupportedBookFile(%q) = false", s)
		}
	}
	for _, s := range []string{"a.pdf", "a.azw3", "a.mobi", "a.zip", "noext", "evil.txt.exe"} {
		if IsSupportedBookFile(s) {
			t.Errorf("IsSupportedBookFile(%q) = true", s)
		}
	}
	if !IsArchiveFile("a.zip") || !IsArchiveFile("A.ZIP") || IsArchiveFile("a.rar") || IsArchiveFile("a.zip.txt") {
		t.Fatal("IsArchiveFile mismatch")
	}
	if !IsSupportedArchiveEntry("a/book.epub") || IsSupportedArchiveEntry("a/book.pdf") || IsSupportedArchiveEntry("dir/") {
		t.Fatal("IsSupportedArchiveEntry mismatch")
	}
}
