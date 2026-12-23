package mobi

import (
	"fmt"
	"math/bits"
	"sync"
)

const (
	compressionPlain    = 1
	compressionPalmDOC  = 2
	compressionHuffCDIC = 17480

	// maxRecordOutput bounds one decompressed text record.
	maxRecordOutput   = 16 << 20
	maxDictEntryBytes = 4 << 20
	maxDictTotalBytes = 64 << 20
	// maxTotalText bounds the whole uncompressed text stream.
	maxTotalText = 512 << 20
)

func removeTrailingEntries(data []byte, flags uint32) ([]byte, error) {
	if flags == 0 {
		return data, nil
	}
	multibyte := flags&1 != 0
	num := bits.OnesCount32(flags >> 1)
	if num > len(data) {
		return nil, fmt.Errorf("too many trailing entries")
	}
	extra := 0
	last := len(data) - 1
	for i := 0; i < num; i++ {
		if last-extra < 0 {
			return nil, fmt.Errorf("trailing entries exceed record size")
		}
		start := last - 4 - extra
		if start < 0 {
			start = 0
		}
		end := last - extra
		if end > len(data)-1 {
			return nil, fmt.Errorf("trailing entry offset out of range")
		}
		value := 0
		for j := start; j <= end; j++ {
			b := data[j]
			if b&0x80 != 0 {
				value = 0
			}
			value = (value << 7) | int(b&0x7f)
		}
		extra += value
	}
	if multibyte {
		idx := len(data) - 1 - extra
		if idx < 0 || idx >= len(data) {
			return nil, fmt.Errorf("multibyte trailing flag out of range")
		}
		extra += (int(data[idx]) & 3) + 1
	}
	if extra > len(data) {
		return nil, fmt.Errorf("trailing data exceeds record size")
	}
	return data[:len(data)-extra], nil
}

func decompressPalmDoc(data []byte) ([]byte, error) {
	out := make([]byte, 0, len(data)*2+64)
	i := 0
	for i < len(data) {
		c := int(data[i])
		i++
		switch {
		case c == 0 || (c >= 0x09 && c <= 0x7f):
			out = append(out, byte(c))
		case c >= 1 && c <= 8:
			n := c
			if i+n > len(data) {
				n = len(data) - i
			}
			out = append(out, data[i:i+n]...)
			i += n
		case c >= 0xc0:
			out = append(out, ' ', byte(c^0x80))
		default: // 0x80..0xbf
			if i >= len(data) {
				return out, nil
			}
			v := (c << 8) | int(data[i])
			i++
			length := (v & 7) + 3
			dist := (v >> 3) & 0x7ff
			if dist > 0 && dist <= len(out) {
				for j := 0; j < length; j++ {
					out = append(out, out[len(out)-dist])
				}
			}
		}
		if len(out) > maxRecordOutput {
			return nil, fmt.Errorf("decompressed record too large")
		}
	}
	return out, nil
}

type cdicEntry struct {
	data []byte
	dec  bool
}

type huffCDIC struct {
	table1    [256]uint32
	mincode   [33]uint64
	maxcode   [33]uint64
	dict      []cdicEntry
	mu        sync.Mutex
	outBudget int
	recMaxOut int
	dictBytes int
}

func newHuffCDIC(readRec func(int) ([]byte, error), huffIndex, count uint32) (*huffCDIC, error) {
	if count < 2 || count > 1024 {
		return nil, fmt.Errorf("invalid HUFF/CDIC record count %d", count)
	}
	rec, err := readRec(int(huffIndex))
	if err != nil {
		return nil, fmt.Errorf("reading HUFF record: %w", err)
	}
	if len(rec) < 16 || string(rec[:4]) != "HUFF" {
		return nil, fmt.Errorf("invalid HUFF record")
	}
	off1, _ := u32At(rec, 8)
	off2, _ := u32At(rec, 12)
	if uint64(off1)+1024 > uint64(len(rec)) || uint64(off2)+256 > uint64(len(rec)) {
		return nil, fmt.Errorf("HUFF tables out of bounds")
	}
	h := &huffCDIC{recMaxOut: maxRecordOutput}
	for i := 0; i < 256; i++ {
		v, _ := u32At(rec, int(off1)+4*i)
		h.table1[i] = v
	}
	for i := 1; i <= 32; i++ {
		mn, _ := u32At(rec, int(off2)+8*(i-1))
		mx, _ := u32At(rec, int(off2)+8*(i-1)+4)
		h.mincode[i] = uint64(mn) << uint(32-i)
		h.maxcode[i] = ((uint64(mx) + 1) << uint(32-i)) - 1
	}
	for i := uint32(1); i < count; i++ {
		if int64(huffIndex)+int64(i) >= int64(^uint32(0)>>1) {
			return nil, fmt.Errorf("HUFF/CDIC index overflow")
		}
		cr, err := readRec(int(huffIndex + i))
		if err != nil {
			return nil, fmt.Errorf("reading CDIC record: %w", err)
		}
		if len(cr) < 16 || string(cr[:4]) != "CDIC" {
			return nil, fmt.Errorf("invalid CDIC record")
		}
		length, _ := u32At(cr, 4)
		numEntries, _ := u32At(cr, 8)
		codeLen, _ := u32At(cr, 12)
		if codeLen == 0 || codeLen > 20 || length < 16 || uint64(length) > uint64(len(cr)) {
			return nil, fmt.Errorf("invalid CDIC header values")
		}
		n := uint32(len(h.dict))
		maxSlots := uint32(1) << codeLen
		remaining := uint32(0)
		if numEntries > n {
			remaining = numEntries - n
		}
		take := maxSlots
		if remaining < take {
			take = remaining
		}
		if len(h.dict)+int(take) > 1<<20 {
			return nil, fmt.Errorf("CDIC dictionary too large")
		}
		for j := uint32(0); j < take; j++ {
			offPos := uint64(length) + uint64(2*j)
			if offPos+2 > uint64(len(cr)) {
				return nil, fmt.Errorf("CDIC offset table out of bounds")
			}
			entryOff, _ := u16At(cr, int(offPos))
			p := uint64(length) + uint64(entryOff)
			if p+2 > uint64(len(cr)) {
				return nil, fmt.Errorf("CDIC entry out of bounds")
			}
			x, _ := u16At(cr, int(p))
			l := uint64(x & 0x7fff)
			if p+2+l > uint64(len(cr)) {
				return nil, fmt.Errorf("CDIC entry data out of bounds")
			}
			buf := make([]byte, l)
			copy(buf, cr[p+2:p+2+l])
			h.dict = append(h.dict, cdicEntry{data: buf, dec: x&0x8000 != 0})
		}
	}
	return h, nil
}

func (h *huffCDIC) decompress(data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.outBudget = 0
	return h.decompressLocked(data, 0)
}

func (h *huffCDIC) decompressLocked(data []byte, depth int) ([]byte, error) {
	if depth > 32 {
		return nil, fmt.Errorf("HUFF dictionary nesting too deep")
	}
	out := make([]byte, 0, len(data)*2+64)
	bitsLeft := len(data) * 8
	bitPos := 0
	for bitsLeft >= 0 {
		var v uint64
		byteIdx := bitPos >> 3
		shiftInByte := uint(bitPos & 7)
		for k := 0; k < 5; k++ {
			var b byte
			if byteIdx+k < len(data) {
				b = data[byteIdx+k]
			}
			v = (v << 8) | uint64(b)
		}
		code := (v >> (8 - shiftInByte)) & 0xffffffff
		t1 := h.table1[(code>>24)&0xff]
		codelen := int(t1 & 0x1f)
		if codelen < 1 || codelen > 32 {
			return nil, fmt.Errorf("invalid HUFF code length %d", codelen)
		}
		maxcode := (((uint64(t1) >> 8) + 1) << uint(32-codelen)) - 1
		if t1&0x80 == 0 {
			for codelen < 32 && code < h.mincode[codelen] {
				codelen++
			}
			maxcode = h.maxcode[codelen]
		}
		bitPos += codelen
		bitsLeft -= codelen
		if bitsLeft < 0 {
			break
		}
		if code > maxcode {
			return nil, fmt.Errorf("HUFF code outside table range")
		}
		index := (maxcode - code) >> uint(32-codelen)
		if index >= uint64(len(h.dict)) {
			return nil, fmt.Errorf("HUFF dictionary index %d out of range", index)
		}
		entry := &h.dict[index]
		if !entry.dec {
			dec, err := h.decompressLocked(entry.data, depth+1)
			if err != nil {
				return nil, err
			}
			entry.data = dec
			entry.dec = true
			h.dictBytes += len(dec)
		}
		limit := h.recMaxOut
		if depth > 0 {
			limit = maxDictEntryBytes
			if h.dictBytes > maxDictTotalBytes {
				return nil, fmt.Errorf("HUFF dictionary cache too large")
			}
		}
		if len(out)+len(entry.data) > limit || (depth > 0 && h.dictBytes+len(out)+len(entry.data) > maxDictTotalBytes) {
			return nil, fmt.Errorf("HUFF output too large")
		}
		out = append(out, entry.data...)
	}
	h.outBudget += len(out)
	return out, nil
}
