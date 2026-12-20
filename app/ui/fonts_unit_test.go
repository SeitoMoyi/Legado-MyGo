package ui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func TestSafeFontFileName(t *testing.T) {
	cases := map[string]string{
		"../../思源 宋体?.ttf":               "思源_宋体",
		"dir/file name.otf":              "file_name",
		"..ttf":                          "font",
		strings.Repeat("长", 40) + ".ttc": strings.Repeat("长", 32),
	}
	for source, want := range cases {
		if got := safeFontBase(source); got != want {
			t.Errorf("safeFontBase(%q) = %q, want %q", source, got, want)
		}
	}
	for _, unsafe := range []string{"../x.ttf", "a/b.ttf", ".hidden.ttf", "font.woff", "font.exe"} {
		if storedFontFileName(unsafe) {
			t.Errorf("storedFontFileName(%q) accepted unsafe name", unsafe)
		}
	}
}

func TestImportFontFileValidatesAndCopies(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "Go Regular.ttf")
	if err := os.WriteFile(source, goregular.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	fontsDir := filepath.Join(root, "fonts")
	id, info, err := importFontFile(fontsDir, source)
	if err != nil {
		t.Fatal(err)
	}
	if !storedFontFileName(id) || !strings.Contains(id, "Go_Regular.ttf") {
		t.Fatalf("stored id = %q", id)
	}
	if info.Family == "" || !strings.HasSuffix(storedFontDisplayName(id), "Go_Regular.ttf") {
		t.Fatalf("inspect/display = %+v / %q", info, storedFontDisplayName(id))
	}
	got, err := os.ReadFile(filepath.Join(fontsDir, id))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, goregular.TTF) {
		t.Fatal("copied font bytes differ from source")
	}

	invalid := filepath.Join(root, "broken.ttf")
	if err := os.WriteFile(invalid, []byte("not a font"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := importFontFile(fontsDir, invalid); !errors.Is(err, errFontInvalid) {
		t.Fatalf("invalid font error = %v", err)
	}
	wrongExt := filepath.Join(root, "font.woff")
	if err := os.WriteFile(wrongExt, goregular.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := importFontFile(fontsDir, wrongExt); !errors.Is(err, errFontExtension) {
		t.Fatalf("wrong extension error = %v", err)
	}
}

func TestImportedFamilyAliasSeparatesDifferentFontFiles(t *testing.T) {
	first := importedFontFamily(goregular.TTF)
	secondData := append(append([]byte(nil), goregular.TTF...), 0)
	second := importedFontFamily(secondData)
	if first == second {
		t.Fatalf("different font data shared alias %q", first)
	}
	if !strings.HasPrefix(first, "LegadoImport_") {
		t.Fatalf("alias = %q", first)
	}
}
