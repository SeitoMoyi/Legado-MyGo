package ttf

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
)

type goldenFile struct {
	ByID    map[string]*string            `json:"byId"`
	Cmap    map[string][3]json.RawMessage `json:"cmap"`
	MapKeys map[string]*string            `json:"mapKeys"`
	U2ID    map[string]int                `json:"u2id"`
}

func TestParseMatchesJavaOracle(t *testing.T) {
	for _, name := range []string{"synth1", "synth2"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + name + ".ttf")
			if err != nil {
				t.Fatal(err)
			}
			gb, err := os.ReadFile("testdata/" + name + ".golden.json")
			if err != nil {
				t.Fatal(err)
			}
			var g goldenFile
			if err := json.Unmarshal(gb, &g); err != nil {
				t.Fatal(err)
			}
			f, err := Parse(data)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}

			for id := -3; id < 40; id++ {
				got := f.GetGlyfByID(id)
				want, ok := g.ByID[strconv.Itoa(id)]
				if !ok {
					want = nil
				}
				if (got == nil) != (want == nil) || (got != nil && want != nil && *got != *want) {
					t.Fatalf("GetGlyfByID(%d) = %v, want %v", id, ptrStr(got), ptrStr(want))
				}
			}

			// Check full map contents including keys mapped to null glyf data
			u2g := f.UnicodeToGlyph()
			if len(u2g) != len(g.MapKeys) {
				t.Fatalf("unicodeToGlyph len = %d, want %d", len(u2g), len(g.MapKeys))
			}
			for ks, want := range g.MapKeys {
				k, _ := strconv.Atoi(ks)
				got, ok := u2g[k]
				if !ok || (got == nil) != (want == nil) || (got != nil && want != nil && *got != *want) {
					t.Fatalf("unicodeToGlyph[%d] mismatch", k)
				}
			}
			u2id := f.UnicodeToGlyphID()
			if len(u2id) != len(g.U2ID) {
				t.Fatalf("unicodeToGlyphId len = %d, want %d", len(u2id), len(g.U2ID))
			}
			for ks, want := range g.U2ID {
				k, _ := strconv.Atoi(ks)
				if got, ok := u2id[k]; !ok || got != want {
					t.Fatalf("unicodeToGlyphId[%d] = %d, want %d", k, got, want)
				}
			}

			for ks, arr := range g.Cmap {
				cp, _ := strconv.Atoi(ks)
				var id int
				var glyf *string
				var rev int
				_ = json.Unmarshal(arr[0], &id)
				_ = json.Unmarshal(arr[1], &glyf)
				_ = json.Unmarshal(arr[2], &rev)
				if got := f.GetGlyfID(cp); got != id {
					t.Errorf("GetGlyfID(%d) = %d, want %d", cp, got, id)
				}
				gotG := f.GetGlyfByUnicode(cp)
				if (gotG == nil) != (glyf == nil) || (gotG != nil && glyf != nil && *gotG != *glyf) {
					t.Errorf("GetGlyfByUnicode(%d) = %v, want %v", cp, ptrStr(gotG), ptrStr(glyf))
				}
				glyphStr := ""
				if glyf != nil {
					glyphStr = *glyf
				}
				if gotRev := f.GetUnicodeByGlyf(glyphStr); gotRev != rev {
					t.Errorf("GetUnicodeByGlyf(%q) = %d, want %d", glyphStr, gotRev, rev)
				}
			}
		})
	}
}

func ptrStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func TestIsBlankUnicode(t *testing.T) {
	for _, cp := range []int{0x0009, 0x0020, 0x00A0, 0x2002, 0x2003, 0x2007, 0x200A, 0x200B, 0x200C, 0x200D, 0x202F, 0x205F} {
		if !IsBlankUnicode(cp) {
			t.Errorf("IsBlankUnicode(%#x) should be true", cp)
		}
	}
	for _, cp := range []int{0, 0x000A, 0x000D, 0x1680, 0x2000, 0x2001, 0x2004, 0x3000, 'A'} {
		if IsBlankUnicode(cp) {
			t.Errorf("IsBlankUnicode(%#x) should be false", cp)
		}
	}
}

func TestBrokenFontsNeverPanic(t *testing.T) {
	base, err := os.ReadFile("testdata/synth1.ttf")
	if err != nil {
		t.Fatal(err)
	}
	exercise := func(t *testing.T, b []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic on broken font: %v", r)
			}
		}()
		f, err := Parse(b)
		if err != nil {
			return
		}
		for _, cp := range []int{math.MinInt, -1, 0, 1, 0x41, 0x2000, 0xFFFF, 0x10000, math.MaxInt} {
			_ = f.GetGlyfID(cp)
			_ = f.GetGlyfByUnicode(cp)
			_ = IsBlankUnicode(cp)
		}
		for _, id := range []int{math.MinInt, -1, 0, 1, 100000, math.MaxInt} {
			_ = f.GetGlyfByID(id)
		}
		for _, m := range f.UnicodeToGlyph() {
			_ = m
		}
	}
	for n := 0; n < len(base); n++ {
		exercise(t, base[:n])
	}
	// Flip every byte position's low/high bit and a few table offsets
	mutated := 0
	for i := 0; i < len(base); i += 7 {
		for _, mask := range []byte{0x01, 0x80, 0xff} {
			b := append([]byte(nil), base...)
			b[i] ^= mask
			exercise(t, b)
			mutated++
		}
	}
	// Explicit out-of-bounds format 4 gIndex (negative and too large)
	crafted := makeCraftedFormat4Font(t, 0xFFFE, 1) // idRangeOffset tiny with segCount big -> negative gIndex
	exercise(t, crafted)
	crafted2 := makeCraftedFormat4Font(t, 0xFFFF, 40000)
	exercise(t, crafted2)
	t.Logf("exercised %d mutated fonts + %d truncations without panic", mutated, len(base))
}

func makeCraftedFormat4Font(t *testing.T, rangeOff, delta int) []byte {
	t.Helper()
	body := packBytes(u16b(2), u16b(0), u16b(0), u16b(0))
	body = append(body, u16b(0x0050)...)
	body = append(body, u16b(0)...)
	body = append(body, u16b(0x0040)...)
	body = append(body, u16b(int16b(delta))...)
	body = append(body, u16b(rangeOff)...)
	body = append(body, u16b(5)...)
	fmt4 := append(append(u16b(4), u16b(16+16+2)...), u16b(0)...)
	fmt4 = append(fmt4, body...)

	cmap := packBytes(u16b(0), u16b(1))
	cmap = append(cmap, u16b(3)...)
	cmap = append(cmap, u16b(1)...)
	cmap = append(cmap, u32b(12)...)
	cmap = append(cmap, fmt4...)

	glyf := packBytes(i16b(1), i16b(0), i16b(0), i16b(10), i16b(10), u16b(0), u16b(0), byte(0x12|0x24), byte(1), byte(2))
	loca := packBytes(u16b(0), u16b(len(glyf)/2))
	return buildTestFont(cmap, glyf, loca)
}

func u16b(v int) []byte    { return []byte{byte(v >> 8), byte(v)} }
func i16b(v int) []byte    { return u16b(v & 0xFFFF) }
func int16b(v int) int     { return v & 0xFFFF }
func u32b(v uint32) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }
func packBytes(parts ...any) []byte {
	var out []byte
	for _, p := range parts {
		switch x := p.(type) {
		case []byte:
			out = append(out, x...)
		case byte:
			out = append(out, x)
		}
	}
	return out
}

func buildTestFont(cmap, glyf, loca []byte) []byte {
	tables := []struct {
		tag  string
		data []byte
	}{
		{"cmap", cmap}, {"glyf", glyf}, {"head", make([]byte, 54)}, {"loca", loca}, {"maxp", make([]byte, 32)}, {"name", make([]byte, 6)},
	}
	binary.BigEndian.PutUint16(tables[4].data[4:], 2)
	binary.BigEndian.PutUint16(tables[4].data[8:], 1)
	out := packBytes(u32b(0x00010000), u16b(len(tables)))
	out = append(out, u16b(0)...)
	out = append(out, u16b(0)...)
	out = append(out, u16b(0)...)
	off := 12 + 16*len(tables)
	for _, t := range tables {
		out = append(out, []byte(t.tag)...)
		out = append(out, u32b(0)...)
		out = append(out, u32b(uint32(off))...)
		out = append(out, u32b(uint32(len(t.data)))...)
		off += (len(t.data) + 3) &^ 3
	}
	for _, t := range tables {
		out = append(out, t.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

func TestMissingAndUnsupportedTables(t *testing.T) {
	base, err := os.ReadFile("testdata/synth1.ttf")
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt a table tag so a required table is missing
	b := append([]byte(nil), base...)
	// Find 'name' tag in directory and overwrite it
	idx := -1
	for i := 12; i+4 < 12+16*6; i += 16 {
		if string(b[i:i+4]) == "name" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("name tag not found")
	}
	copy(b[idx:idx+4], "xxxx")
	if _, err := Parse(b); err == nil {
		t.Fatal("expected error for missing name table")
	}
	if _, err := Parse([]byte("not a font")); err == nil {
		t.Fatal("expected error for tiny garbage")
	}
}

func FuzzQueryTTF(f *testing.F) {
	for _, n := range []string{"synth1.ttf", "synth2.ttf"} {
		b, err := os.ReadFile("testdata/" + n)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte{0, 1, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := Parse(data)
		if err != nil {
			return
		}
		_ = font.GetGlyfID(0x41)
		_ = font.GetGlyfByUnicode(0x2000)
		_ = font.GetGlyfByID(3)
		_ = font.GetGlyfByID(-1)
		_ = font.GetUnicodeByGlyf("10,20")
	})
}
