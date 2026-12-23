// Package ttf parses TrueType fonts for contour lookup like Android's QueryTTF.
package ttf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	maxCmapSteps   = 1 << 20 // guard runaway segment loops in damaged fonts
	maxFlagPoints  = 1 << 18
	maxGlyfEntries = 1 << 16
)

// Font holds the glyph contours and code-point mappings of one font.
type Font struct {
	numGlyphs        int
	glyfByID         []*string // nil entry means no glyf data (Java null)
	unicodeToGlyph   map[int]*string
	glyphToUnicode   map[string]int
	unicodeToGlyphID map[int]int
}

// UnicodeToGlyph returns a copy of the unicode -> contour string map (nil
// value where the font has no contour data).
func (f *Font) UnicodeToGlyph() map[int]*string {
	out := make(map[int]*string, len(f.unicodeToGlyph))
	for k, v := range f.unicodeToGlyph {
		out[k] = v
	}
	return out
}

// GlyphToUnicodeMap returns a copy of the contour string -> unicode map.
func (f *Font) GlyphToUnicodeMap() map[string]int {
	out := make(map[string]int, len(f.glyphToUnicode))
	for k, v := range f.glyphToUnicode {
		out[k] = v
	}
	return out
}

// UnicodeToGlyphID returns a copy of the raw unicode -> glyph index map.
func (f *Font) UnicodeToGlyphID() map[int]int {
	out := make(map[int]int, len(f.unicodeToGlyphID))
	for k, v := range f.unicodeToGlyphID {
		out[k] = v
	}
	return out
}

// GetGlyfID mirrors getGlyfIdByUnicode: 0 when the code point is unmapped.
func (f *Font) GetGlyfID(unicode int) int {
	return f.unicodeToGlyphID[unicode]
}

// GetGlyfByUnicode mirrors getGlyfByUnicode: nil when absent or glyphless.
func (f *Font) GetGlyfByUnicode(unicode int) *string {
	return f.unicodeToGlyph[unicode]
}

// GetGlyfByID mirrors getGlyfById; ids outside the font return nil.
func (f *Font) GetGlyfByID(id int) *string {
	if id < 0 || id >= len(f.glyfByID) {
		return nil
	}
	return f.glyfByID[id]
}

// GetUnicodeByGlyf mirrors getUnicodeByGlyf: 0 when not found.
func (f *Font) GetUnicodeByGlyf(glyph string) int {
	return f.glyphToUnicode[glyph]
}

// IsBlankUnicode mirrors QueryTTF.isBlankUnicode.
func IsBlankUnicode(unicode int) bool {
	switch unicode {
	case 0x0009, 0x0020, 0x00A0, 0x2002, 0x2003, 0x2007, 0x200A,
		0x200B, 0x200C, 0x200D, 0x202F, 0x205F:
		return true
	default:
		return false
	}
}

type tableSpan struct {
	off uint64
	len uint64
}

type parser struct {
	data  []byte
	spans map[string]tableSpan
}

func (p *parser) span(tag string) (tableSpan, error) {
	s, ok := p.spans[tag]
	if !ok {
		return tableSpan{}, fmt.Errorf("字体缺少 %s 表", tag)
	}
	if s.off+s.len > uint64(len(p.data)) {
		return tableSpan{}, fmt.Errorf("字体 %s 表超出文件范围", tag)
	}
	return s, nil
}

func (p *parser) u8(at uint64) (uint64, error) {
	if at >= uint64(len(p.data)) {
		return 0, errors.New("字体数据越界")
	}
	return uint64(p.data[at]), nil
}

func (p *parser) u16(at uint64) (uint64, error) {
	if at+2 > uint64(len(p.data)) {
		return 0, errors.New("字体数据越界")
	}
	return uint64(binary.BigEndian.Uint16(p.data[at : at+2])), nil
}

func (p *parser) u32(at uint64) (uint64, error) {
	if at+4 > uint64(len(p.data)) {
		return 0, errors.New("字体数据越界")
	}
	return uint64(binary.BigEndian.Uint32(p.data[at : at+4])), nil
}

// cursor is a bounds-checked big-endian reader over the whole font file.
type cursor struct {
	p   *parser
	pos uint64
}

func (c *cursor) u8() (int, error) {
	v, err := c.p.u8(c.pos)
	c.pos++
	return int(v), err
}

func (c *cursor) u16() (int, error) {
	v, err := c.p.u16(c.pos)
	c.pos += 2
	return int(v), err
}

func (c *cursor) i16() (int, error) {
	v, err := c.u16()
	return int(int16(uint16(v))), err
}

func (c *cursor) i8() (int, error) {
	v, err := c.u8()
	return int(int8(uint8(v))), err
}

func (c *cursor) u32() (uint64, error) {
	v, err := c.p.u32(c.pos)
	c.pos += 4
	return v, err
}

// Parse parses a TrueType sfnt font. Broken or truncated inputs return an
// error instead of panicking.
func Parse(data []byte) (*Font, error) {
	if len(data) < 12 {
		return nil, errors.New("字体文件太小")
	}
	p := &parser{data: data, spans: map[string]tableSpan{}}
	numTables64, err := p.u16(4)
	if err != nil {
		return nil, err
	}
	if 12+numTables64*16 > uint64(len(data)) {
		return nil, errors.New("字体目录不完整")
	}
	for i := uint64(0); i < numTables64; i++ {
		base := 12 + i*16
		tagBytes := data[base : base+4]
		off, err1 := p.u32(base + 8)
		length, err2 := p.u32(base + 12)
		if err1 != nil || err2 != nil {
			return nil, errors.New("字体目录越界")
		}
		tag := string(tagBytes)
		p.spans[tag] = tableSpan{off: off, len: length}
	}
	for _, tag := range []string{"name", "head", "cmap", "loca", "maxp", "glyf"} {
		s, err := p.span(tag)
		if err != nil {
			return nil, err
		}
		if tag == "name" && s.len < 6 {
			return nil, errors.New("name 表不完整")
		}
	}

	head, _ := p.span("head")
	if head.len < 52 {
		return nil, errors.New("head 表不完整")
	}
	locFormatU, err := p.u16(head.off + 50)
	if err != nil {
		return nil, err
	}
	locFormat := int16(uint16(locFormatU))

	maxp, _ := p.span("maxp")
	if maxp.len < 10 {
		return nil, errors.New("maxp 表不完整")
	}
	numGlyphsU, err := p.u16(maxp.off + 4)
	if err != nil {
		return nil, err
	}
	maxContoursU, err := p.u16(maxp.off + 8)
	if err != nil {
		return nil, err
	}
	numGlyphs := int(numGlyphsU)
	maxContours := int(maxContoursU)
	if numGlyphs+1 > maxGlyfEntries {
		return nil, errors.New("字形数量超出上限")
	}

	cmapSpan, _ := p.span("cmap")
	unicodeToGlyphID := map[int]int{}
	var insertOrder []int
	if err := p.readCmap(cmapSpan, unicodeToGlyphID, &insertOrder); err != nil {
		return nil, err
	}

	locaSpan, _ := p.span("loca")
	entryBytes := uint64(4)
	if locFormat == 0 {
		entryBytes = 2
	}
	if locaSpan.len/entryBytes < uint64(numGlyphs+1) {
		return nil, errors.New("loca 表长度不足")
	}
	loca := make([]int64, numGlyphs+1)
	for i := 0; i <= numGlyphs; i++ {
		at := locaSpan.off + uint64(i)*entryBytes
		if locFormat == 0 {
			v, err := p.u16(at)
			if err != nil {
				return nil, err
			}
			loca[i] = int64(v) * 2
		} else {
			v, err := p.u32(at)
			if err != nil {
				return nil, err
			}
			loca[i] = int64(int32(uint32(v)))
		}
	}

	glyfSpan, _ := p.span("glyf")
	glyfByID := make([]*string, numGlyphs)
	for i := 0; i < numGlyphs; i++ {
		start, end := loca[i], loca[i+1]
		if start == end {
			continue
		}
		if start < 0 || end < start || start >= int64(glyfSpan.len) || uint64(end) > glyfSpan.len {
			return nil, fmt.Errorf("字形 %d 的 loca 偏移越界", i)
		}
		s, err := p.readGlyf(glyfSpan.off+uint64(start), maxContours)
		if err != nil {
			return nil, fmt.Errorf("解析字形 %d 失败：%w", i, err)
		}
		glyfByID[i] = s
	}

	keys := javaHashMapOrder(insertOrder)
	unicodeToGlyph := make(map[int]*string, len(keys))
	glyphToUnicode := map[string]int{}
	for _, key := range keys {
		val := unicodeToGlyphID[key]
		if val < 0 || val >= len(glyfByID) {
			continue
		}
		s := glyfByID[val]
		unicodeToGlyph[key] = s
		if s != nil {
			glyphToUnicode[*s] = key
		}
	}
	return &Font{
		numGlyphs:        numGlyphs,
		glyfByID:         glyfByID,
		unicodeToGlyph:   unicodeToGlyph,
		glyphToUnicode:   glyphToUnicode,
		unicodeToGlyphID: unicodeToGlyphID,
	}, nil
}

// javaHashMapOrder returns keys in the iteration order of a Java 8+ HashMap
// after inserting each distinct key once. Resizes split bucket chains without
// reordering keys inside a final bucket, so per-bucket insertion order holds.
func javaHashMapOrder(insertOrder []int) []int {
	cap := 16
	threshold := 12
	size := 0
	for range insertOrder {
		size++
		if size > threshold {
			cap *= 2
			threshold = (cap * 3) / 4
		}
	}
	buckets := make([][]int, cap)
	for _, k := range insertOrder {
		h := uint32(k)
		h = h ^ (h >> 16)
		idx := int(h & uint32(cap-1))
		buckets[idx] = append(buckets[idx], k)
	}
	out := make([]int, 0, len(insertOrder))
	for _, b := range buckets {
		out = append(out, b...)
	}
	return out
}

func (p *parser) putGlyph(unicode, glyph int, out map[int]int, order *[]int) {
	if _, ok := out[unicode]; !ok {
		*order = append(*order, unicode)
	}
	out[unicode] = glyph
}

func (p *parser) readCmap(table tableSpan, out map[int]int, order *[]int) error {
	if table.len < 4 {
		return errors.New("cmap 表不完整")
	}
	c := &cursor{p: p, pos: table.off}
	if _, err := c.u16(); err != nil {
		return err
	}
	numTables, err := c.u16()
	if err != nil {
		return err
	}
	if 4+numTables*8 > int(table.len) {
		return errors.New("cmap 编码记录越界")
	}
	type rec struct{ off uint64 }
	recs := make([]rec, 0, numTables)
	for i := 0; i < numTables; i++ {
		if _, err := c.u16(); err != nil {
			return err // platformID
		}
		if _, err := c.u16(); err != nil {
			return err // encodingID
		}
		off, err := c.u32()
		if err != nil {
			return err
		}
		recs = append(recs, rec{off})
	}
	seen := map[uint64]bool{}
	for _, r := range recs {
		if seen[r.off] {
			continue
		}
		seen[r.off] = true
		if r.off >= table.len {
			return errors.New("cmap 子表偏移越界")
		}
		sub := &cursor{p: p, pos: table.off + r.off}
		format, err := sub.u16()
		if err != nil {
			return err
		}
		length, err := sub.u16()
		if err != nil {
			return err
		}
		if r.off+uint64(length) > table.len {
			return errors.New("cmap 子表长度越界")
		}
		if _, err := sub.u16(); err != nil { // language
			return err
		}
		switch format {
		case 0:
			n := length - 6
			if n < 0 {
				return errors.New("cmap format 0 长度非法")
			}
			if n > maxCmapSteps {
				return errors.New("cmap format 0 过大")
			}
			for u := 0; u < n; u++ {
				g, err := sub.u8()
				if err != nil {
					return err
				}
				if g != 0 {
					p.putGlyph(u, g, out, order)
				}
			}
		case 4:
			segCountX2, err := sub.u16()
			if err != nil {
				return err
			}
			segCount := segCountX2 / 2
			if segCount <= 0 || 16+segCount*8 > length {
				return errors.New("cmap format 4 长度非法")
			}
			for i := 0; i < 3; i++ { // searchRange, entrySelector, rangeShift
				if _, err := sub.u16(); err != nil {
					return err
				}
			}
			endCode := make([]int, segCount)
			startCode := make([]int, segCount)
			idDelta := make([]int, segCount)
			idRangeOffset := make([]int, segCount)
			for i := 0; i < segCount; i++ {
				if endCode[i], err = sub.u16(); err != nil {
					return err
				}
			}
			if _, err := sub.u16(); err != nil { // reservedPad
				return err
			}
			for i := 0; i < segCount; i++ {
				if startCode[i], err = sub.u16(); err != nil {
					return err
				}
			}
			for i := 0; i < segCount; i++ {
				if idDelta[i], err = sub.i16(); err != nil {
					return err
				}
			}
			for i := 0; i < segCount; i++ {
				if idRangeOffset[i], err = sub.u16(); err != nil {
					return err
				}
			}
			glyphLen := (length - 16 - segCount*8) / 2
			glyphIDs := make([]int, glyphLen)
			for i := 0; i < glyphLen; i++ {
				if glyphIDs[i], err = sub.u16(); err != nil {
					return err
				}
			}
			steps := 0
			for seg := 0; seg < segCount; seg++ {
				start, end := startCode[seg], endCode[seg]
				for u := start; u <= end; u++ {
					steps++
					if steps > maxCmapSteps {
						return errors.New("cmap format 4 映射数量超出安全上限")
					}
					glyphID := 0
					if idRangeOffset[seg] == 0 {
						glyphID = (u + idDelta[seg]) & 0xFFFF
					} else {
						gIndex := (idRangeOffset[seg] / 2) + u - start + seg - segCount
						if gIndex >= 0 && gIndex < glyphLen {
							glyphID = glyphIDs[gIndex] + idDelta[seg]
						}
					}
					if glyphID != 0 {
						p.putGlyph(u, glyphID, out, order)
					}
				}
			}
		case 6:
			firstCode, err := sub.u16()
			if err != nil {
				return err
			}
			entryCount, err := sub.u16()
			if err != nil {
				return err
			}
			if entryCount > maxCmapSteps || 10+entryCount*2 > length {
				return errors.New("cmap format 6 长度非法")
			}
			for i := 0; i < entryCount; i++ {
				g, err := sub.u16()
				if err != nil {
					return err
				}
				p.putGlyph(firstCode+i, g, out, order)
			}
		default:
			// Formats 2, 8, 10, 12, 13, 14 are ignored by QueryTTF too.
		}
	}
	return nil
}

func (p *parser) readGlyf(offset uint64, maxContours int) (*string, error) {
	c := &cursor{p: p, pos: offset}
	nContours, err := c.i16()
	if err != nil {
		return nil, err
	}
	if nContours > maxContours {
		return nil, nil
	}
	// xMin, yMin, xMax, yMax
	for i := 0; i < 4; i++ {
		if _, err := c.i16(); err != nil {
			return nil, err
		}
	}
	if nContours == 0 {
		return nil, nil
	}
	if nContours > 0 {
		endPts := make([]int, nContours)
		for i := 0; i < nContours; i++ {
			if endPts[i], err = c.u16(); err != nil {
				return nil, err
			}
		}
		instrLen, err := c.u16()
		if err != nil {
			return nil, err
		}
		for i := 0; i < instrLen; i++ {
			if _, err := c.u8(); err != nil {
				return nil, err
			}
		}
		flagLen := endPts[len(endPts)-1] + 1
		if flagLen <= 0 || flagLen > maxFlagPoints {
			return nil, errors.New("轮廓点数超出上限")
		}
		flags := make([]int, flagLen)
		for n := 0; n < flagLen; n++ {
			f, err := c.u8()
			if err != nil {
				return nil, err
			}
			flags[n] = f
			if f&0x08 != 0 {
				rep, err := c.u8()
				if err != nil {
					return nil, err
				}
				for m := 0; m < rep; m++ {
					n++
					if n >= flagLen {
						return nil, errors.New("轮廓标志重复次数越界")
					}
					flags[n] = f
				}
			}
		}
		xs := make([]int, flagLen)
		for i, f := range flags {
			switch f & 0x12 {
			case 0x02:
				v, err := c.u8()
				if err != nil {
					return nil, err
				}
				xs[i] = -v
			case 0x12:
				v, err := c.u8()
				if err != nil {
					return nil, err
				}
				xs[i] = v
			case 0x10:
				xs[i] = 0
			case 0x00:
				v, err := c.i16()
				if err != nil {
					return nil, err
				}
				xs[i] = v
			}
		}
		ys := make([]int, flagLen)
		for i, f := range flags {
			switch f & 0x24 {
			case 0x04:
				v, err := c.u8()
				if err != nil {
					return nil, err
				}
				ys[i] = -v
			case 0x24:
				v, err := c.u8()
				if err != nil {
					return nil, err
				}
				ys[i] = v
			case 0x20:
				ys[i] = 0
			case 0x00:
				v, err := c.i16()
				if err != nil {
					return nil, err
				}
				ys[i] = v
			}
		}
		parts := make([]string, flagLen)
		for i := 0; i < flagLen; i++ {
			parts[i] = strconv.Itoa(xs[i]) + "," + strconv.Itoa(ys[i])
		}
		s := strings.Join(parts, "|")
		return &s, nil
	}
	var comps []string
	for {
		flags, err := c.u16()
		if err != nil {
			return nil, err
		}
		glyphIndex, err := c.u16()
		if err != nil {
			return nil, err
		}
		var arg1, arg2 int
		switch flags & 3 {
		case 0:
			if arg1, err = c.u8(); err != nil {
				return nil, err
			}
			if arg2, err = c.u8(); err != nil {
				return nil, err
			}
		case 2:
			if arg1, err = c.i8(); err != nil {
				return nil, err
			}
			if arg2, err = c.i8(); err != nil {
				return nil, err
			}
		case 1:
			if arg1, err = c.u16(); err != nil {
				return nil, err
			}
			if arg2, err = c.u16(); err != nil {
				return nil, err
			}
		case 3:
			if arg1, err = c.i16(); err != nil {
				return nil, err
			}
			if arg2, err = c.i16(); err != nil {
				return nil, err
			}
		}
		var xScale, scale01, scale10, yScale float32
		switch flags & 0xC8 {
		case 0x08:
			s, err := c.f2dot14()
			if err != nil {
				return nil, err
			}
			xScale, yScale = s, s
		case 0x40:
			if xScale, err = c.f2dot14(); err != nil {
				return nil, err
			}
			if yScale, err = c.f2dot14(); err != nil {
				return nil, err
			}
		case 0x80:
			if xScale, err = c.f2dot14(); err != nil {
				return nil, err
			}
			if scale01, err = c.f2dot14(); err != nil {
				return nil, err
			}
			if scale10, err = c.f2dot14(); err != nil {
				return nil, err
			}
			if yScale, err = c.f2dot14(); err != nil {
				return nil, err
			}
		}
		comps = append(comps, fmt.Sprintf("{flags:%d,glyphIndex:%d,arg1:%d,arg2:%d,xScale:%s,scale01:%s,scale10:%s,yScale:%s}",
			flags, glyphIndex, arg1, arg2, javaFloat(xScale), javaFloat(scale01), javaFloat(scale10), javaFloat(yScale)))
		if flags&0x20 == 0 {
			break
		}
	}
	s := "[" + strings.Join(comps, ",") + "]"
	return &s, nil
}

func (c *cursor) f2dot14() (float32, error) {
	v, err := c.u16()
	return float32(v) / 16384.0, err
}

// javaFloat formats a float32 like Java's Float.toString.
func javaFloat(f float32) string {
	if f == 0 {
		if math.Signbit(float64(f)) {
			return "-0.0"
		}
		return "0.0"
	}
	abs := math.Abs(float64(f))
	if abs >= 1e-3 && abs < 1e7 {
		s := strconv.FormatFloat(float64(f), 'f', -1, 32)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	s := strconv.FormatFloat(float64(f), 'e', -1, 32)
	mant, exp, _ := strings.Cut(s, "e")
	if !strings.Contains(mant, ".") {
		mant += ".0"
	}
	sign := ""
	if strings.HasPrefix(exp, "+") || strings.HasPrefix(exp, "-") {
		sign = exp[:1]
		if sign == "+" {
			sign = ""
		}
		exp = exp[1:]
	}
	exp = strings.TrimLeft(exp, "0")
	if exp == "" {
		exp = "0"
	}
	return mant + "E" + sign + exp
}
