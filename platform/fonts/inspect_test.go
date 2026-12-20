package fonts

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func TestInspectTrueType(t *testing.T) {
	info, err := Inspect(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	if info.Family == "" || info.Faces != 1 || info.Format != "ttf" {
		t.Fatalf("Inspect = %+v", info)
	}
}

func TestInspectCollectionIfPresent(t *testing.T) {
	for _, path := range candidateTTCPaths() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		info, err := Inspect(data)
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "ttc" || info.Faces < 2 || info.Family == "" {
			t.Fatalf("Inspect(%s) = %+v", path, info)
		}
		return
	}
	t.Skip("no system font collection available")
}

func TestInspectRejectsInvalidFont(t *testing.T) {
	for _, data := range [][]byte{
		nil,
		[]byte("not a font"),
		[]byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x00"),
		goregular.TTF[:len(goregular.TTF)/2],
	} {
		if _, err := Inspect(data); !errors.Is(err, ErrInvalidFont) {
			t.Errorf("Inspect(%d bytes) error = %v, want ErrInvalidFont", len(data), err)
		}
	}
}
