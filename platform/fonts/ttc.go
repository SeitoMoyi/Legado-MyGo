// Package fonts locates and registers CJK reading fonts on Desktop and Android.
package fonts

import (
	"encoding/binary"
	"unicode/utf16"
)

// ExtractFace extracts the standalone TTF/OTF font matching family name want
// from a TrueType Collection (.ttc) byte slice. Returns nil if not found or invalid.
func ExtractFace(b []byte, want string) []byte {
	be := binary.BigEndian
	if len(b) < 12 || string(b[:4]) != "ttcf" {
		return nil
	}
	numFonts := int(be.Uint32(b[8:12]))
	if numFonts <= 0 || 12+4*numFonts > len(b) {
		return nil
	}
	for i := range numFonts {
		o := int(be.Uint32(b[12+4*i:]))
		if o < 0 || o+12 > len(b) {
			continue
		}
		n := int(be.Uint16(b[o+4:]))
		if o+12+16*n > len(b) {
			continue
		}
		if !hasFamilyName(b, o, n, want) {
			continue
		}
		out := append([]byte{}, b[o:o+12+16*n]...)
		for t := range n {
			r := 12 + 16*t
			off, ln := int(be.Uint32(out[r+8:])), int(be.Uint32(out[r+12:]))
			if off < 0 || ln < 0 || off+ln > len(b) {
				return nil
			}
			be.PutUint32(out[r+8:], uint32(len(out)))
			out = append(out, b[off:off+ln]...)
			for len(out)%4 != 0 {
				out = append(out, 0)
			}
		}
		return out
	}
	return nil
}

func hasFamilyName(b []byte, o, n int, want string) bool {
	be := binary.BigEndian
	for t := range n {
		r := o + 12 + 16*t
		if string(b[r:r+4]) != "name" {
			continue
		}
		ntOff := int(be.Uint32(b[r+8:]))
		if ntOff < 0 || ntOff+6 > len(b) {
			continue
		}
		nt := b[ntOff:]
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
			if strOff < 0 || strLen < 0 || strOff+strLen > len(nt) {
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
