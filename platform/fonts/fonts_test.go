package fonts

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/image/font/sfnt"
)

// makeCollection makes a collection of fonts that have only a name table and
// a table "data" with the name as its content.
func makeCollection(names ...string) []byte {
	be := binary.BigEndian
	out := append([]byte("ttcf\x00\x01\x00\x00"), 0, 0, 0, 0)
	be.PutUint32(out[8:], uint32(len(names)))
	out = append(out, make([]byte, 4*len(names))...)
	for i, name := range names {
		u := utf16.Encode([]rune(name))
		table := make([]byte, 6+12, 6+12+2*len(u))
		be.PutUint16(table[2:], 1)
		be.PutUint16(table[4:], 6+12)
		be.PutUint16(table[6:], 3)
		be.PutUint16(table[6+6:], 1)
		be.PutUint16(table[6+8:], uint16(2*len(u)))
		for _, c := range u {
			table = be.AppendUint16(table, c)
		}
		at := len(out)
		be.PutUint32(out[12+4*i:], uint32(at))
		header := make([]byte, 12+2*16)
		copy(header, "OTTO")
		be.PutUint16(header[4:], 2)
		copy(header[12:], "name")
		be.PutUint32(header[12+8:], uint32(at+len(header)))
		be.PutUint32(header[12+12:], uint32(len(table)))
		copy(header[28:], "data")
		be.PutUint32(header[28+8:], uint32(at+len(header)+len(table)))
		be.PutUint32(header[28+12:], uint32(len(name)))
		out = append(append(append(out, header...), table...), name...)
	}
	return out
}

func TestFindAndExtractFace(t *testing.T) {
	ttc := makeCollection("Some JP", "Some KR!", "Some SC")
	r := bytes.NewReader(ttc)
	for i, name := range []string{"Some JP", "Some KR!", "Some SC"} {
		face, ok := findFace(r, name)
		if !ok || face.index != i {
			t.Fatalf("%s: found %v at %d, want %d", name, ok, face.index, i)
		}
		out := extractFace(r, face, int64(len(ttc)))
		if len(out)%4 != 0 || string(out[:4]) != "OTTO" {
			t.Fatalf("%s: extracted %d bytes, %q", name, len(out), out)
		}
		tag, off, ln := ttcFace{header: out[:len(face.header)]}.table(1)
		if tag != "data" || string(out[off:off+ln]) != name {
			t.Fatalf("%s: table %q has %q", name, tag, out[off:off+ln])
		}
	}
	if _, ok := findFace(r, "Some TC"); ok {
		t.Fatal("found a font the collection lacks")
	}
}

func TestDamagedCollections(t *testing.T) {
	ttc := makeCollection("Some SC")
	for _, b := range [][]byte{nil, []byte("not a ttc file"), ttc[:20], ttc[:60]} {
		if _, ok := findFace(bytes.NewReader(b), "Some SC"); ok {
			t.Fatalf("found a font in %q", b)
		}
	}
	short := ttc[:len(ttc)-3]
	r := bytes.NewReader(short)
	face, ok := findFace(r, "Some SC")
	if !ok {
		t.Fatal("the names are whole")
	}
	if out := extractFace(r, face, int64(len(short))); out != nil {
		t.Fatalf("extracted %d bytes of a cut file", len(out))
	}
}

func TestExtractFaceSystemTTCIfPresent(t *testing.T) {
	for _, p := range candidateTTCPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		r := bytes.NewReader(b)
		face, ok := findFace(r, "Noto Serif CJK SC")
		if !ok {
			t.Fatalf("no simplified Chinese font in %s", p)
		}
		out := extractFace(r, face, int64(len(b)))
		if _, err := sfnt.Parse(out); err != nil {
			t.Fatalf("extracted font of %d bytes: %v", len(out), err)
		}
		return
	}
	t.Skip("no system NotoSerifCJK-Regular.ttc found on this host")
}

// FontsPlugin.kt reaches into MyGo for the fonts it registered. This fails when
// a MyGo upgrade changes that, which on a phone only costs memory unseen.
func TestMyGoStillKeepsFontsWhereThePluginLooks(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/egoist/mygo").Output()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)),
		"internal/mobile/android/mygo/src/main/java/dev/mygo/Text.kt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(src, []byte("private val registered = HashMap<String, ArrayList<Typeface>>()")) {
		t.Fatal("dev.mygo.Text.registered changed: update FontsPlugin.kt")
	}
}
