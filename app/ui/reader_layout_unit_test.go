package ui

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestDoublePageForModes(t *testing.T) {
	cases := []struct {
		mode   string
		scroll bool
		w, h   float32
		want   bool
	}{
		{"0", false, 1200, 800, false},
		{"1", false, 400, 900, true},
		{"1", true, 400, 900, false},
		{"2", false, 1000, 700, true},
		{"2", false, 700, 1000, false},
		{"2", true, 1000, 700, false},
		{"3", false, 800, 1200, true}, // tablet-ish width >= 600
		{"3", false, 700, 600, true},
		{"3", false, 500, 800, false},
		{"3", true, 800, 1200, false},
		{"bad", false, 1200, 800, false},
	}
	for _, c := range cases {
		p := DefaultPrefs()
		p.DoublePage = c.mode
		p.ScrollMode = c.scroll
		if got := doublePageFor(c.w, c.h, p); got != c.want {
			t.Errorf("doublePageFor(%q, scroll=%v, %.0fx%.0f) = %v, want %v", c.mode, c.scroll, c.w, c.h, got, c.want)
		}
	}
	if doublePageFor(0, 0, DefaultPrefs()) {
		t.Error("zero size should not be double")
	}
}

func TestReaderPrefsLayoutJSONDefaultsAndClamp(t *testing.T) {
	d := DefaultPrefs()
	if d.DoublePage != "0" || d.AutoReadSpeed != 10 || d.BgAlphaPaper != 100 || d.BgAlphaNight != 100 {
		t.Fatalf("defaults = %+v", d)
	}
	var p ReaderPrefs
	if err := json.Unmarshal([]byte(`{"doublePage":"3","autoReadSpeed":0,"bgAlphaPaper":140,"bgAlphaNight":-5,"bgImagePaper":"../secret.png","bgImageDay":"ok.png","futureKey":77}`), &p); err != nil {
		t.Fatal(err)
	}
	p = p.clamped()
	if p.DoublePage != "3" || p.AutoReadSpeed != 1 || p.BgAlphaPaper != 100 || p.BgAlphaNight != 0 {
		t.Fatalf("clamped = %+v", p)
	}
	if p.BgImagePaper != "" || p.BgImageDay != "ok.png" {
		t.Fatalf("bg name clean failed: %q / %q", p.BgImagePaper, p.BgImageDay)
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	if m["futureKey"] != float64(77) {
		t.Fatalf("unknown field lost on round-trip: %v", m)
	}

	// Missing bgAlpha defaults to 100, not 0.
	var p2 ReaderPrefs
	if err := json.Unmarshal([]byte(`{"bgImageNight":"n.png"}`), &p2); err != nil {
		t.Fatal(err)
	}
	if file, a := p2.BgImageFor("night"); a != 100 || file != "n.png" {
		t.Fatalf("night BgImageFor = (%q, %d), want (n.png, 100)", file, a)
	}
}

func writeSolidPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8((x + y) % 255), G: 100, B: 150, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pngChunk(typ string, data []byte) []byte {
	var out bytes.Buffer
	_ = binary.Write(&out, binary.BigEndian, uint32(len(data)))
	out.WriteString(typ)
	out.Write(data)
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	return out.Bytes()
}

func TestImportReaderBgScalesAndValidates(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "big.png")
	writeSolidPNG(t, src, 2400, 1200)
	destDir := filepath.Join(dir, "bg")

	name, err := importReaderBg(src, destDir)
	if err != nil {
		t.Fatal(err)
	}
	if cleanBgImageName(name) != name || filepath.Ext(name) != ".png" {
		t.Fatalf("unexpected imported name %q", name)
	}
	f, err := os.Open(filepath.Join(destDir, name))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(f)
	_ = f.Close()
	if err != nil || cfg.Width != 1920 || cfg.Height != 960 {
		t.Fatalf("stored size = %+v, err=%v, want 1920x960", cfg, err)
	}

	// Same content imports to the same content-addressed file name.
	again, err := importReaderBg(src, destDir)
	if err != nil || again != name {
		t.Fatalf("second import = %q, %v; want %q", again, err, name)
	}

	bad := filepath.Join(dir, "bad.png")
	_ = os.WriteFile(bad, []byte("not an image"), 0o600)
	if _, err := importReaderBg(bad, destDir); err == nil {
		t.Fatal("expected error for non-image file")
	}

	// Huge IHDR dimensions rejected without decoding pixels.
	huge := filepath.Join(dir, "huge.png")
	var hb bytes.Buffer
	hb.Write([]byte{137, 80, 78, 71, 13, 10, 26, 10})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 10000)
	binary.BigEndian.PutUint32(ihdr[4:], 10000)
	ihdr[8] = 8
	ihdr[9] = 2
	hb.Write(pngChunk("IHDR", ihdr))
	hb.Write(pngChunk("IDAT", []byte{0}))
	hb.Write(pngChunk("IEND", nil))
	_ = os.WriteFile(huge, hb.Bytes(), 0o600)
	if _, err := importReaderBg(huge, destDir); err == nil {
		t.Fatal("expected error for 10000x10000 image")
	}
}
