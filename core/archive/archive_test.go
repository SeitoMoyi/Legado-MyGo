package archive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"archive/zip"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func buildZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCleanEntryName(t *testing.T) {
	bad := []string{"../a.txt", "a/../../b.txt", "/abs.txt", "C:/evil.txt", "C:\\evil.txt", "a\\..\\..\\evil", "..", "a\x00b"}
	for _, name := range bad {
		if _, _, err := CleanEntryName(name); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("CleanEntryName(%q) error = %v, want ErrUnsafePath", name, err)
		}
	}
	ok := map[string]string{"./a.txt": "a.txt", "dir/a.txt": "dir/a.txt", "dir/./a.txt": "dir/a.txt"}
	for in, want := range ok {
		got, isDir, err := CleanEntryName(in)
		if err != nil || got != want || isDir {
			t.Errorf("CleanEntryName(%q) = %q, %v, %v", in, got, isDir, err)
		}
	}
	if c, isDir, err := CleanEntryName("dir/"); err != nil || !isDir || c != "dir" {
		t.Fatalf("dir/ -> %q %v %v", c, isDir, err)
	}
	if c, _, err := CleanEntryName("./"); err != nil || c != "" {
		t.Fatalf("./ -> %q %v", c, err)
	}
}

func TestZipBackendGBKListExtractAndRead(t *testing.T) {
	gbkName, err := simplifiedchinese.GBK.NewEncoder().String("目录/第一章.txt")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: gbkName, NonUTF8: true, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	gbkText, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("中文正文"))
	_, _ = w.Write(gbkText)
	w2, _ := zw.Create("utf8/第二章.txt")
	_, _ = w2.Write([]byte("utf8 正文"))
	_ = zw.Close()

	data := buf.Bytes()
	r := bytes.NewReader(data)
	b, err := ForFormat("zip")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := b.List(r, int64(len(data)), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "目录/第一章.txt" {
		t.Fatalf("entries = %+v", entries)
	}

	dest := t.TempDir()
	paths, err := b.Extract(context.Background(), bytes.NewReader(data), int64(len(data)), filepath.Join(dest, "out"), func(n string) bool { return strings.HasSuffix(n, ".txt") }, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("paths = %v", paths)
	}
	got, err := os.ReadFile(filepath.Join(dest, "out", "目录", "第一章.txt"))
	if err != nil || !bytes.Equal(got, gbkText) {
		t.Fatalf("extracted bytes mismatch: %v %q", err, got)
	}

	body, err := b.ReadEntry(context.Background(), r, int64(len(data)), "目录/第一章.txt", Limits{})
	if err != nil || !bytes.Equal(body, gbkText) {
		t.Fatalf("ReadEntry = %q, %v", body, err)
	}
	missing, err := b.ReadEntry(context.Background(), r, int64(len(data)), "missing.txt", Limits{})
	if err != nil || missing != nil {
		t.Fatalf("missing entry = %v, %v", missing, err)
	}
}

func TestZipTraversalSymlinkAndLimits(t *testing.T) {
	// Traversal entry
	traversal := buildZip(t, map[string][]byte{"../evil.txt": []byte("bad")})
	dest := filepath.Join(t.TempDir(), "base")
	_, err := zipBackend{}.Extract(context.Background(), bytes.NewReader(traversal), int64(len(traversal)), dest, nil, Limits{})
	if !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("traversal err = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dest), "evil.txt")); !os.IsNotExist(statErr) {
		t.Fatal("escaped file was written")
	}

	// Symlink entry skipped, pre-existing symlink directory refused
	var sbuf bytes.Buffer
	szw := zip.NewWriter(&sbuf)
	lh := &zip.FileHeader{Name: "link.txt"}
	lh.SetMode(fs.ModeSymlink | 0o777)
	lw, _ := szw.CreateHeader(lh)
	_, _ = lw.Write([]byte("/etc/passwd"))
	dh := &zip.FileHeader{Name: "sub/"}
	dh.SetMode(fs.ModeDir | 0o755)
	_, _ = szw.CreateHeader(dh)
	fw, _ := szw.Create("sub/a.txt")
	_, _ = fw.Write([]byte("hello"))
	_ = szw.Close()

	outside := t.TempDir()
	dest2 := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(dest2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dest2, "sub")); err != nil {
		t.Fatal(err)
	}
	data := sbuf.Bytes()
	_, err = zipBackend{}.Extract(context.Background(), bytes.NewReader(data), int64(len(data)), dest2, nil, Limits{})
	if !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("symlink dir err = %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("outside dir written through symlink: %v", entries)
	}

	// Entry, total, ratio and count limits
	big := bytes.Repeat([]byte("0"), 1<<20)
	for name, lim := range map[string]Limits{
		"entry": {MaxEntryBytes: 1024, RatioMinBytes: 1 << 20},
		"total": {MaxTotalBytes: 4096, MaxEntryBytes: 1 << 20, RatioMinBytes: 1 << 20},
		"ratio": {MaxRatio: 10, RatioMinBytes: 1024},
		"count": {MaxEntries: 0},
	} {
		bomb := buildZip(t, map[string][]byte{"a.bin": big, "b.bin": big})
		lim := lim
		if name == "count" {
			lim = Limits{MaxEntries: 1}
		}
		_, err := zipBackend{}.Extract(context.Background(), bytes.NewReader(bomb), int64(len(bomb)), t.TempDir(), nil, lim)
		if !errors.Is(err, ErrArchiveBomb) {
			t.Errorf("%s: err = %v, want ErrArchiveBomb", name, err)
		}
	}

	// Cancelled context
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	zipData := buildZip(t, map[string][]byte{"ok.txt": []byte("x")})
	_, err = zipBackend{}.Extract(ctx, bytes.NewReader(zipData), int64(len(zipData)), t.TempDir(), nil, Limits{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel err = %v", err)
	}
}

type stubBackend struct{ format string }

func (s stubBackend) Format() string                                   { return s.format }
func (s stubBackend) List(io.ReaderAt, int64, Limits) ([]Entry, error) { return nil, nil }
func (s stubBackend) Extract(context.Context, io.ReaderAt, int64, string, func(string) bool, Limits) ([]string, error) {
	return nil, nil
}
func (s stubBackend) ReadEntry(context.Context, io.ReaderAt, int64, string, Limits) ([]byte, error) {
	return nil, nil
}

func TestFormatsAndPluginBackend(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{{"a.zip", "zip"}, {"a.RAR", "rar"}, {"a.7z", "7z"}, {"a.txt", ""}, {"zip", ""}} {
		if got := FormatOfName(tc.in); got != tc.want {
			t.Errorf("FormatOfName(%q) = %q", tc.in, got)
		}
	}
	if _, err := ForFormat("7z"); !errors.Is(err, ErrUnsupportedFormat) || !strings.Contains(err.Error(), "7Z") {
		t.Errorf("ForFormat(7z) err = %v", err)
	}
	RegisterBackend(stubBackend{"7z"})
	t.Cleanup(func() {
		backendsMu.Lock()
		delete(backends, "7z")
		backendsMu.Unlock()
	})
	b, err := ForFormat(".7Z")
	if err != nil || b.Format() != "7z" {
		t.Fatalf("registered 7z backend: %v %v", b, err)
	}
}
