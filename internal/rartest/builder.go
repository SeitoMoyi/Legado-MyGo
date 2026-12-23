// Package rartest writes small RAR archives for tests.
package rartest

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
)

// File is one file of the archive. Name is written as it is, so tests can use
// names in other encodings.
type File struct {
	Name string
	Body []byte
	// Size is the unpacked size the header claims; 0 means the real one.
	Size uint32
}

// Build returns a RAR 3 archive with files stored without compression.
func Build(files ...File) []byte {
	var out bytes.Buffer
	out.WriteString("Rar!\x1a\x07\x00")
	block(&out, 0x73, 0, make([]byte, 6))
	for _, f := range files {
		size := f.Size
		if size == 0 {
			size = uint32(len(f.Body))
		}
		var h bytes.Buffer
		le := func(v any) { _ = binary.Write(&h, binary.LittleEndian, v) }
		le(uint32(len(f.Body)))
		le(size)
		le(uint8(2)) // made on Windows
		le(crc32.ChecksumIEEE(f.Body))
		le(uint32(0))   // time
		le(uint8(20))   // version needed
		le(uint8(0x30)) // stored
		le(uint16(len(f.Name)))
		le(uint32(0x20))
		h.WriteString(f.Name)
		block(&out, 0x74, 0x8000, h.Bytes())
		out.Write(f.Body)
	}
	block(&out, 0x7b, 0x4000, nil)
	return out.Bytes()
}

func block(out *bytes.Buffer, kind byte, flags uint16, body []byte) {
	var h bytes.Buffer
	h.WriteByte(kind)
	_ = binary.Write(&h, binary.LittleEndian, flags)
	_ = binary.Write(&h, binary.LittleEndian, uint16(7+len(body)))
	h.Write(body)
	_ = binary.Write(out, binary.LittleEndian, uint16(crc32.ChecksumIEEE(h.Bytes())))
	out.Write(h.Bytes())
}
