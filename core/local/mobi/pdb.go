package mobi

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

const pdbHeaderLen = 78

// maxRawRecordBytes caps a single PDB record allocation. Compressed text and
// index records are tiny and embedded images are well under this limit.
const maxRawRecordBytes = 64 << 20

type pdbReader struct {
	path       string
	numRecords int
	starts     []uint32
	size       int64
}

func openPDB(path string) (*pdbReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	if size < pdbHeaderLen {
		return nil, fmt.Errorf("file smaller than PDB header (%d bytes)", size)
	}
	var hdr [pdbHeaderLen]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil {
		return nil, fmt.Errorf("reading PDB header: %w", err)
	}
	num := int(binary.BigEndian.Uint16(hdr[76:78]))
	if num <= 0 {
		return nil, fmt.Errorf("PDB has no records")
	}
	listEnd := pdbHeaderLen + 8*num
	if int64(listEnd) > size {
		return nil, fmt.Errorf("PDB record list exceeds file size")
	}
	list := make([]byte, 8*num)
	if _, err := f.ReadAt(list, pdbHeaderLen); err != nil {
		return nil, fmt.Errorf("reading PDB record list: %w", err)
	}
	starts := make([]uint32, num)
	var prev uint32
	for i := 0; i < num; i++ {
		off := binary.BigEndian.Uint32(list[i*8:])
		if int64(off) > size || (i > 0 && off < prev) {
			return nil, fmt.Errorf("invalid PDB record %d offset %d", i, off)
		}
		starts[i] = off
		prev = off
	}
	return &pdbReader{path: path, numRecords: num, starts: starts, size: size}, nil
}

func (p *pdbReader) recordRange(i int) (off int64, n int, err error) {
	if i < 0 || i >= p.numRecords {
		return 0, 0, fmt.Errorf("PDB record %d out of range (0..%d)", i, p.numRecords)
	}
	start := int64(p.starts[i])
	end := p.size
	if i+1 < p.numRecords {
		end = int64(p.starts[i+1])
	}
	if start < 0 || end < start || end > p.size {
		return 0, 0, fmt.Errorf("PDB record %d invalid bounds", i)
	}
	length := end - start
	if length > maxRawRecordBytes {
		return 0, 0, fmt.Errorf("PDB record %d too large (%d bytes)", i, length)
	}
	return start, int(length), nil
}

func (p *pdbReader) readRecord(i int, maxBytes int64) ([]byte, error) {
	off, n, err := p.recordRange(i)
	if err != nil {
		return nil, err
	}
	if int64(n) > maxBytes {
		return nil, fmt.Errorf("PDB record %d exceeds size limit (%d bytes)", i, n)
	}
	f, err := os.Open(p.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	if n == 0 {
		return buf, nil
	}
	if _, err := io.ReadFull(io.NewSectionReader(f, off, int64(n)), buf); err != nil {
		return nil, fmt.Errorf("reading PDB record %d: %w", i, err)
	}
	return buf, nil
}

func u16At(b []byte, off int) (uint16, bool) {
	if off < 0 || off+2 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint16(b[off:]), true
}

func u32At(b []byte, off int) (uint32, bool) {
	if off < 0 || off+4 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[off:]), true
}
