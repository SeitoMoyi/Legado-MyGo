package mobi

import (
	"fmt"
	"math/bits"
)

type tagxTag struct {
	tag         uint8
	numValues   int
	bitmask     uint8
	controlByte uint8
}

type indexEntry struct {
	label string
	tags  map[uint32][]uint32
}

func (e *indexEntry) firstTag(id uint32) (uint32, bool) {
	vals := e.tags[id]
	if len(vals) == 0 {
		return 0, false
	}
	return vals[0], true
}

type indexData struct {
	entries []indexEntry
	cncx    map[uint32]string
}

func readVarint(b []byte, pos *int) (uint32, bool) {
	if *pos < 0 || *pos >= len(b) {
		return 0, false
	}
	var v uint32
	n := 0
	for n < 4 && *pos < len(b) {
		bb := b[*pos]
		v = (v << 7) | uint32(bb&0x7f)
		*pos = *pos + 1
		n++
		if bb&0x80 != 0 {
			return v, true
		}
	}
	return v, n > 0
}

func (b *Book) readIndexData(indxIndex uint32) (*indexData, error) {
	rel := int64(b.kf8Boundary) + int64(indxIndex)
	if rel < 0 || rel >= int64(b.pdb.numRecords) {
		return nil, fmt.Errorf("INDX record index %d out of range", indxIndex)
	}
	indxRec, err := b.getRecordAtPDB(rel, 16<<20)
	if err != nil {
		return nil, err
	}
	if len(indxRec) < 56 || string(indxRec[:4]) != "INDX" {
		return nil, fmt.Errorf("invalid master INDX header")
	}
	length, _ := u32At(indxRec, 4)
	numDataRec, _ := u32At(indxRec, 24)
	numCncx, _ := u32At(indxRec, 52)
	if length < 12 || uint64(length) > uint64(len(indxRec)) {
		return nil, fmt.Errorf("invalid INDX header length")
	}
	needRecords := uint64(1) + uint64(numDataRec) + uint64(numCncx)
	if uint64(rel)+needRecords > uint64(b.pdb.numRecords) || numCncx > 4096 {
		return nil, fmt.Errorf("INDX data/CNCX records out of PDB bounds")
	}
	tagxBuf := indxRec[length:]
	if len(tagxBuf) < 12 || string(tagxBuf[:4]) != "TAGX" {
		return nil, fmt.Errorf("missing TAGX header")
	}
	tagxLen, _ := u32At(tagxBuf, 4)
	numControlBytes, _ := u32At(tagxBuf, 8)
	if tagxLen < 12 || uint64(tagxLen) > uint64(len(tagxBuf)) || numControlBytes > 256 {
		return nil, fmt.Errorf("invalid TAGX length or control byte count")
	}
	numTags := int((tagxLen - 12) / 4)
	if numTags > 1024 {
		return nil, fmt.Errorf("too many TAGX tags")
	}
	tags := make([]tagxTag, 0, numTags)
	for i := 0; i < numTags; i++ {
		base := 12 + 4*i
		tags = append(tags, tagxTag{
			tag:         tagxBuf[base],
			numValues:   int(tagxBuf[base+1]),
			bitmask:     tagxBuf[base+2],
			controlByte: tagxBuf[base+3],
		})
	}

	cncx := make(map[uint32]string)
	cncxOffset := uint64(0)
	for i := uint32(0); i < numCncx; i++ {
		rec, err := b.getRecordAtPDB(rel+int64(numDataRec)+int64(i)+1, 16<<20)
		if err != nil {
			return nil, err
		}
		pos := 0
		for pos < len(rec) {
			index := pos
			value, ok := readVarint(rec, &pos)
			if !ok || uint64(value) > uint64(len(rec)-pos) {
				break // damaged or padding: the names read so far are still good
			}
			if len(cncx) >= 1<<20 {
				return nil, fmt.Errorf("too many CNCX strings")
			}
			cncx[uint32(cncxOffset+uint64(index))] = b.decodeString(rec[pos : pos+int(value)])
			pos += int(value)
		}
		cncxOffset += 0x10000
	}

	out := &indexData{cncx: cncx}
	for i := uint32(0); i < numDataRec; i++ {
		rec, err := b.getRecordAtPDB(rel+1+int64(i), 16<<20)
		if err != nil {
			return nil, err
		}
		if len(rec) < 28 || string(rec[:4]) != "INDX" {
			return nil, fmt.Errorf("invalid INDX data record")
		}
		idxt, _ := u32At(rec, 20)
		dCount, _ := u32At(rec, 24)
		if uint64(idxt)+4+2*uint64(dCount) > uint64(len(rec)) {
			return nil, fmt.Errorf("IDXT offsets out of bounds")
		}
		for j := uint32(0); j < dCount; j++ {
			if len(out.entries) >= 1<<20 {
				return nil, fmt.Errorf("too many index entries")
			}
			entryOff, _ := u16At(rec, int(idxt)+4+2*int(j))
			e, err := readIndexEntry(rec, int(entryOff), tags, int(numControlBytes), b.decodeString)
			if err != nil {
				return nil, err
			}
			out.entries = append(out.entries, *e)
		}
	}
	return out, nil
}

func readIndexEntry(rec []byte, idxtOffset int, tags []tagxTag, numControlBytes int, decode func([]byte) string) (*indexEntry, error) {
	if idxtOffset < 0 || idxtOffset >= len(rec) {
		return nil, fmt.Errorf("IDXT entry offset out of bounds")
	}
	labelLen := int(rec[idxtOffset])
	startPos := idxtOffset + 1 + labelLen
	if startPos+numControlBytes > len(rec) {
		return nil, fmt.Errorf("index entry label/control bytes out of bounds")
	}
	label := decode(rec[idxtOffset+1 : startPos])

	type ptagx struct {
		tag        uint8
		numValues  int
		valueCount int // -1 means valueBytes mode
		valueBytes uint32
	}
	var ptags []ptagx
	controlByteIndex := 0
	pos := startPos + numControlBytes
	for _, tag := range tags {
		if tag.controlByte == 1 {
			controlByteIndex++
			continue
		}
		off := startPos + controlByteIndex
		if off < 0 || off >= len(rec) {
			return nil, fmt.Errorf("tag control byte out of bounds")
		}
		value := rec[off] & tag.bitmask
		if value == tag.bitmask {
			if bits.OnesCount8(tag.bitmask) > 1 {
				v, ok := readVarint(rec, &pos)
				if !ok {
					return nil, fmt.Errorf("tag value varint out of bounds")
				}
				ptags = append(ptags, ptagx{tag: tag.tag, numValues: tag.numValues, valueCount: -1, valueBytes: v})
			} else {
				ptags = append(ptags, ptagx{tag: tag.tag, numValues: tag.numValues, valueCount: 1})
			}
		} else {
			mask := tag.bitmask
			v := value
			for mask != 0 && mask&1 == 0 {
				mask >>= 1
				v >>= 1
			}
			ptags = append(ptags, ptagx{tag: tag.tag, numValues: tag.numValues, valueCount: int(v)})
		}
	}

	out := &indexEntry{label: label, tags: make(map[uint32][]uint32)}
	for _, pt := range ptags {
		if pt.numValues <= 0 || pt.numValues > 64 {
			continue
		}
		capHint := 0
		if pt.valueCount >= 0 {
			capHint = minInt(pt.valueCount, 1024) * pt.numValues
		}
		vals := make([]uint32, 0, capHint)
		if pt.valueCount >= 0 {
			total := pt.valueCount * pt.numValues
			if total > 1<<16 {
				return nil, fmt.Errorf("too many values for tag %d", pt.tag)
			}
			for k := 0; k < total; k++ {
				v, ok := readVarint(rec, &pos)
				if !ok {
					return nil, fmt.Errorf("tag values out of bounds")
				}
				vals = append(vals, v)
			}
		} else {
			count := uint32(0)
			for count < pt.valueBytes {
				before := pos
				v, ok := readVarint(rec, &pos)
				if !ok {
					return nil, fmt.Errorf("tag value bytes out of bounds")
				}
				vals = append(vals, v)
				count += uint32(pos - before)
			}
		}
		out.tags[uint32(pt.tag)] = vals
	}
	return out, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
