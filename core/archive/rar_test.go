package archive

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/internal/rartest"
)

func rarSample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rarNames(t *testing.T, data []byte) []string {
	t.Helper()
	list, err := rarBackend{}.List(bytes.NewReader(data), int64(len(data)), DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name)
	}
	return names
}

// The expected content comes from the unrar program.
func TestRarCompressedSamples(t *testing.T) {
	ctx := context.Background()
	data := rarSample(t, "rar3.rar")
	// The link and the folders of this archive are left out.
	if got := rarNames(t, data); !slices.Equal(got, []string{"test.txt", "testdir/test.txt"}) {
		t.Fatalf("names = %q", got)
	}
	b, err := rarBackend{}.ReadEntry(ctx, bytes.NewReader(data), int64(len(data)), "testdir/test.txt", DefaultLimits())
	if err != nil || string(b) != "test text document\r\n" {
		t.Fatalf("content = %q, %v", b, err)
	}
	if b, err := (rarBackend{}).ReadEntry(ctx, bytes.NewReader(data), int64(len(data)), "missing.txt", DefaultLimits()); b != nil || err != nil {
		t.Fatalf("missing entry = %q, %v", b, err)
	}

	names := rarNames(t, rarSample(t, "rar3-unicode.rar"))
	if !slices.Contains(names, "表だよ/漢字長いファイル名long-filename-in-漢字.txt") {
		t.Fatalf("unicode names = %q", names)
	}

	// Files of a solid archive need the ones before them.
	data = rarSample(t, "rar5-solid.rar")
	dir := t.TempDir()
	files, err := rarBackend{}.Extract(ctx, bytes.NewReader(data), int64(len(data)), dir, func(n string) bool { return n == "test4.bin" }, DefaultLimits())
	if err != nil || len(files) != 1 {
		t.Fatalf("solid extract = %q, %v", files, err)
	}
	if st, err := os.Stat(files[0]); err != nil || st.Size() != 4096 {
		t.Fatalf("solid file = %v, %v", st, err)
	}
}

func TestRarNamesAndGuards(t *testing.T) {
	ctx := context.Background()
	gbk, err := simplifiedchinese.GBK.NewEncoder().String("第一卷\\古书.txt")
	if err != nil {
		t.Fatal(err)
	}
	data := rartest.Build(rartest.File{Name: gbk, Body: []byte("正文")}, rartest.File{Name: "b.txt", Body: []byte("二")})
	if got := rarNames(t, data); !slices.Equal(got, []string{"第一卷/古书.txt", "b.txt"}) {
		t.Fatalf("names = %q", got)
	}
	dir := t.TempDir()
	files, err := rarBackend{}.Extract(ctx, bytes.NewReader(data), int64(len(data)), dir, nil, DefaultLimits())
	if err != nil || len(files) != 2 {
		t.Fatalf("extract = %q, %v", files, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "第一卷", "古书.txt")); string(b) != "正文" {
		t.Fatalf("content = %q", b)
	}

	evil := rartest.Build(rartest.File{Name: "..\\escape.txt", Body: []byte("x")})
	if _, err := (rarBackend{}).Extract(ctx, bytes.NewReader(evil), int64(len(evil)), dir, nil, DefaultLimits()); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("path outside the folder: %v", err)
	}
	big := rartest.Build(rartest.File{Name: "big.txt", Body: []byte("x"), Size: 1 << 30})
	if _, err := (rarBackend{}).Extract(ctx, bytes.NewReader(big), int64(len(big)), dir, nil, DefaultLimits()); !errors.Is(err, ErrArchiveBomb) {
		t.Fatalf("huge claimed size: %v", err)
	}
	// The total limit is reached exactly after the first file.
	limits := DefaultLimits()
	limits.MaxTotalBytes = int64(len("正文"))
	if _, err := (rarBackend{}).Extract(ctx, bytes.NewReader(data), int64(len(data)), t.TempDir(), nil, limits); !errors.Is(err, ErrArchiveBomb) {
		t.Fatalf("total limit: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := (rarBackend{}).Extract(stopped, bytes.NewReader(data), int64(len(data)), dir, nil, DefaultLimits()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestRarUnsupportedKinds(t *testing.T) {
	for file, want := range map[string]string{
		"rar5-encrypted.rar":        "加密",
		"rar3-encrypted-header.rar": "加密",
		"rar5-part1.rar":            "分卷",
	} {
		data := rarSample(t, file)
		_, err := rarBackend{}.Extract(context.Background(), bytes.NewReader(data), int64(len(data)), t.TempDir(), nil, DefaultLimits())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want a message with %q", file, err, want)
		}
	}
	for _, data := range [][]byte{nil, []byte("Rar!\x1a\x07"), []byte("not an archive")} {
		if _, err := (rarBackend{}).List(bytes.NewReader(data), int64(len(data)), DefaultLimits()); err == nil {
			t.Errorf("%q was read", data)
		}
	}
}

// FuzzRar looks for hangs and panics on damaged archives.
func FuzzRar(f *testing.F) {
	list, _ := filepath.Glob("testdata/*.rar")
	for _, p := range list {
		if b, err := os.ReadFile(p); err == nil && len(b) < 2000 {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = rarBackend{}.List(bytes.NewReader(data), int64(len(data)), DefaultLimits())
		_, _ = rarBackend{}.ReadEntry(context.Background(), bytes.NewReader(data), int64(len(data)), "test.txt", DefaultLimits())
	})
}
