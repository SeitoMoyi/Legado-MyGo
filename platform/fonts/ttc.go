// Package fonts locates and registers CJK reading fonts on Desktop and Android.
package fonts

import (
	"encoding/binary"
	"io"
	"unicode/utf16"
)

// maxTables and maxNameTable are far above what real fonts have; they keep a
// damaged file from asking for much memory.
const (
	maxFaces     = 256
	maxTables    = 512
	maxNameTable = 1 << 20
)

// ttcFace is one font of a TrueType Collection.
type ttcFace struct {
	index  int
	header []byte // the offset table and the table records
}

func (f ttcFace) tables() int { return (len(f.header) - 12) / 16 }

// table returns the tag, offset and length of table t.
func (f ttcFace) table(t int) (tag string, off, ln int64) {
	r := f.header[12+16*t:]
	be := binary.BigEndian
	return string(r[:4]), int64(be.Uint32(r[8:])), int64(be.Uint32(r[12:]))
}

// findFace finds the font with family name want in a TrueType Collection
// (.ttc). It reads only the headers and the names.
func findFace(r io.ReaderAt, want string) (ttcFace, bool) {
	be := binary.BigEndian
	head := readAt(r, 0, 12)
	if head == nil || string(head[:4]) != "ttcf" {
		return ttcFace{}, false
	}
	count := int(be.Uint32(head[8:]))
	if count <= 0 || count > maxFaces {
		return ttcFace{}, false
	}
	offsets := readAt(r, 12, 4*count)
	if offsets == nil {
		return ttcFace{}, false
	}
	for i := range count {
		o := int64(be.Uint32(offsets[4*i:]))
		start := readAt(r, o, 12)
		if start == nil {
			continue
		}
		n := int(be.Uint16(start[4:]))
		if n > maxTables {
			continue
		}
		face := ttcFace{index: i, header: readAt(r, o, 12+16*n)}
		if face.header != nil && hasFamilyName(r, face, want) {
			return face, true
		}
	}
	return ttcFace{}, false
}

// extractFace makes a font file of its own from a font of a collection.
// It returns nil when the file is damaged.
func extractFace(r io.ReaderAt, face ttcFace, fileSize int64) []byte {
	size := int64(len(face.header))
	for t := range face.tables() {
		_, off, ln := face.table(t)
		if off+ln > fileSize {
			return nil
		}
		size += (ln + 3) &^ 3
	}
	if size > 2*fileSize {
		return nil
	}
	out := make([]byte, size)
	at := int64(copy(out, face.header))
	for t := range face.tables() {
		_, off, ln := face.table(t)
		if n, _ := r.ReadAt(out[at:at+ln], off); int64(n) != ln {
			return nil
		}
		binary.BigEndian.PutUint32(out[12+16*t+8:], uint32(at))
		at += (ln + 3) &^ 3
	}
	return out
}

func readAt(r io.ReaderAt, off int64, n int) []byte {
	b := make([]byte, n)
	if got, _ := r.ReadAt(b, off); got != n {
		return nil
	}
	return b
}

func hasFamilyName(r io.ReaderAt, face ttcFace, want string) bool {
	be := binary.BigEndian
	for t := range face.tables() {
		tag, off, ln := face.table(t)
		if tag != "name" || ln < 6 || ln > maxNameTable {
			continue
		}
		nt := readAt(r, off, int(ln))
		if nt == nil {
			continue
		}
		count := int(be.Uint16(nt[2:4]))
		st := int(be.Uint16(nt[4:6]))
		if 6+12*count > len(nt) {
			continue
		}
		for k := range count {
			e := nt[6+12*k:]
			platformID := be.Uint16(e[0:2])
			nameID := be.Uint16(e[6:8])
			if platformID != 3 || (nameID != 1 && nameID != 16) {
				continue
			}
			strLen := int(be.Uint16(e[8:10]))
			strOff := st + int(be.Uint16(e[10:12]))
			if strOff+strLen > len(nt) {
				continue
			}
			raw := nt[strOff : strOff+strLen]
			u := make([]uint16, len(raw)/2)
			for j := range u {
				u[j] = be.Uint16(raw[2*j:])
			}
			if string(utf16.Decode(u)) == want {
				return true
			}
		}
	}
	return false
}
