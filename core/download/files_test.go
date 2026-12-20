package download

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClearCacheDirRemovesContentsButProtectsData(t *testing.T) {
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache")
	if err := os.MkdirAll(filepath.Join(cacheDir, "covers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "covers", "cover.jpg"), []byte("cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "script.js"), []byte("var x=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, "legado.db")
	if err := os.WriteFile(dbPath, []byte("book data"), 0o600); err != nil {
		t.Fatal(err)
	}
	freed, err := ClearCacheDir(cacheDir, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if freed == 0 {
		t.Fatal("clear reported no freed bytes")
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("cache directory contents = %v, %v", entries, err)
	}
	if raw, err := os.ReadFile(dbPath); err != nil || string(raw) != "book data" {
		t.Fatalf("protected db changed: %q, %v", raw, err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ClearCacheDir(cacheDir, cacheDir); err == nil {
		t.Fatal("accepted a protected path inside the cache root")
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "keep.txt")); err != nil {
		t.Fatalf("refused clear removed files: %v", err)
	}
	if _, err := ClearCacheDir(root, dbPath); err == nil || !strings.Contains(err.Error(), "拒绝") {
		t.Fatalf("unsafe parent root error = %v", err)
	}
}
