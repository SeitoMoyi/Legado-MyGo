// Package mobitest builds synthetic MOBI/KF6/KF8/AZW3 files from the PalmDOC and
// MOBI format definitions. It does not share code with core/local/mobi so tests
// check the parser against independent offset and layout calculations.
package mobitest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

type TOCEntry struct {
	Title    string
	Anchor   string // KF6: substring of HTML used to compute filepos offset
	FID      int    // KF8: fragment id (when 0, derived from section order)
	Off      int    // KF8: byte offset within the starting fragment
	Children []TOCEntry
}

type KF8SectionSpec struct {
	// Parts alternate between skeleton-resident text (even indices) and fragment
	// text (odd indices). Final assembled section text is all parts joined in order.
	Parts []string
	// FIDs gives fragment fids in order (default 100+sec*10+k).
	FIDs []int
}

type Options struct {
	Title         string
	Author        string
	ExtraAuthors  []string
	Description   string
	Subjects      []string
	Publisher     string
	Language      string
	ExthTitle     string
	HTML          string // KF6 uncompressed HTML (and KF8 fallback if no sections)
	Encoding      uint32 // 65001 UTF-8 (default) or 1252 CP1252
	Compression   uint16 // 1 none (default), 2 PalmDoc LZ77, 17480 HUFF/CDIC
	TrailingFlags uint32 // 0, 0x2 (one extra entry) or 0x3 (multibyte + entry)
	Encryption    uint16
	ChunkSize     int // uncompressed bytes per text record (default 4096)

	KF8         bool
	KF8Sections []KF8SectionSpec
	// Flows follow the main text: Flows[0] is kindle:flow:0001.
	Flows []string
	Dual  bool // record 0 KF6 with EXTH boundary pointing to KF8 header

	TOC          []TOCEntry
	NoNCX        bool
	CoverPNG     []byte
	ThumbnailPNG []byte
	// Images are placed first in resources, so Images[0] is relative resource 0
	// (KF6 recindex="1", KF8 kindle:embed:0001).
	Images        [][]byte
	HuffPhrases   []string
	MultiDataINDX bool
	MultiCNCX     bool
	BadBoundary   bool // make EXTH boundary point at a non-MOBI record
}

// Result holds the generated file and layout facts useful for test assertions.
type Result struct {
	Data       []byte
	KF8        bool // active part is KF8 (true for KF8 and Dual builds)
	IsDual     bool
	FIDs       [][]int // per KF8 section, fragment fids
	SectionRaw []int   // uncompressed byte offset of each KF8 section raw block
}

func BuildBytes(opt Options) []byte { return Build(opt).Data }

func PNG(width, height int, c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func putU16(b []byte, off int, v uint16) { binary.BigEndian.PutUint16(b[off:], v) }
func putU32(b []byte, off int, v uint32) { binary.BigEndian.PutUint32(b[off:], v) }

func varint(v uint32) []byte {
	if v == 0 {
		return []byte{0x80}
	}
	var rev []byte
	for v > 0 {
		rev = append(rev, byte(v&0x7f))
		v >>= 7
	}
	out := make([]byte, len(rev))
	for i := 0; i < len(rev); i++ {
		g := rev[len(rev)-1-i]
		if i == len(rev)-1 {
			g |= 0x80
		}
		out[i] = g
	}
	return out
}

func encodeText(s string, enc uint32) []byte {
	if enc == 1252 {
		if b, err := charmap.Windows1252.NewEncoder().Bytes([]byte(s)); err == nil {
			return b
		}
	}
	return []byte(s)
}

func splitBytes(b []byte, n int) [][]byte {
	if n <= 0 {
		n = 4096
	}
	if len(b) == 0 {
		return [][]byte{{}}
	}
	var out [][]byte
	for i := 0; i < len(b); i += n {
		end := i + n
		if end > len(b) {
			end = len(b)
		}
		out = append(out, append([]byte(nil), b[i:end]...))
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// lz77Compress emits valid PalmDOC LZ77 tokens (literals, literal runs,
// space+char escapes and backreferences).
func lz77Compress(src []byte) []byte {
	var out []byte
	i := 0
	for i < len(src) {
		bestLen, bestDist := 0, 0
		maxDist := minInt(i, 0x7ff)
		for d := 1; d <= maxDist && bestLen < 10; d++ {
			l := 0
			for l < 10 && i+l < len(src) && src[i+l] == src[i-d] {
				l++
			}
			if l > bestLen && l >= 3 {
				bestLen, bestDist = l, d
			}
		}
		if bestLen >= 4 {
			v := (bestDist << 3) | (bestLen - 3)
			out = append(out, byte(0x80|(v>>8)), byte(v&0xff))
			i += bestLen
			continue
		}
		if src[i] == ' ' && i+1 < len(src) && src[i+1] >= 0x40 && src[i+1] <= 0x7f {
			out = append(out, src[i+1]|0x80)
			i += 2
			continue
		}
		if c := src[i]; c == 0 || (c >= 0x09 && c <= 0x7f) {
			out = append(out, c)
			i++
		} else {
			j := i
			for j < len(src) && j-i < 8 {
				if c := src[j]; c == 0 || (c >= 0x09 && c <= 0x7f) {
					break
				}
				j++
			}
			out = append(out, byte(j-i))
			out = append(out, src[i:j]...)
			i = j
		}
	}
	return out
}

type huffCodec struct {
	entries  [][]byte
	dec      []bool
	cand     []string
	slotOf   map[string]int
	byteSlot map[byte]byte
}

func newHuffCodec(uncompressed [][]byte, extra []string) *huffCodec {
	usedBytes := make(map[byte]bool)
	for _, u := range uncompressed {
		for _, b := range u {
			usedBytes[b] = true
		}
	}
	maxPhrases := 254 - len(usedBytes) // keep slot 254 free for nested entry
	if maxPhrases < 0 {
		maxPhrases = 0
	}
	candPhrases := append([]string{" the ", " and ", "ing", "tion", "Chapter", " of ", "Hello", "body"}, extra...)
	seen := map[string]bool{}
	var phrases []string
	for _, p := range candPhrases {
		if p != "" && len(p) <= 64 && !seen[p] && len(phrases) < maxPhrases {
			seen[p] = true
			phrases = append(phrases, p)
		}
	}
	hc := &huffCodec{
		entries:  make([][]byte, 256),
		dec:      make([]bool, 256),
		slotOf:   make(map[string]int),
		byteSlot: make(map[byte]byte),
	}
	slot := 0
	for _, p := range phrases {
		hc.entries[slot] = []byte(p)
		hc.dec[slot] = true
		hc.slotOf[p] = slot
		hc.cand = append(hc.cand, p)
		slot++
	}
	var byteList []int
	for b := range usedBytes {
		byteList = append(byteList, int(b))
	}
	sort.Ints(byteList)
	for _, bi := range byteList {
		hc.entries[slot] = []byte{byte(bi)}
		hc.dec[slot] = true
		hc.byteSlot[byte(bi)] = byte(slot)
		slot++
	}
	for i := 0; i < 256; i++ {
		if hc.entries[i] == nil {
			hc.entries[i] = []byte("x")
			hc.dec[i] = true
		}
	}
	aSlot, aOK := hc.byteSlot['a']
	bSlot, bOK := hc.byteSlot['b']
	if aOK && bOK {
		hc.entries[254] = []byte{aSlot, bSlot}
		hc.dec[254] = false
		hc.slotOf["ab"] = 254
		hc.cand = append(hc.cand, "ab")
	}
	sort.SliceStable(hc.cand, func(i, j int) bool { return len(hc.cand[i]) > len(hc.cand[j]) })
	return hc
}

func (hc *huffCodec) compress(src []byte) []byte {
	out := make([]byte, 0, len(src)/2+16)
	i := 0
	for i < len(src) {
		matched := false
		for _, s := range hc.cand {
			if bytes.HasPrefix(src[i:], []byte(s)) {
				out = append(out, byte(hc.slotOf[s]))
				i += len(s)
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, hc.byteSlot[src[i]])
			i++
		}
	}
	return out
}

func (hc *huffCodec) records() [][]byte {
	huff := make([]byte, 1048+256)
	copy(huff[0:4], "HUFF")
	putU32(huff, 4, uint32(len(huff)))
	putU32(huff, 8, 24)
	putU32(huff, 12, 1048)
	for i := 0; i < 256; i++ {
		// codeword byte c=i -> table1[i] maps index i at codelen 8 with 0x80 flag.
		putU32(huff, 24+4*i, uint32(2*i)<<8|0x88)
	}
	for i := 1; i <= 32; i++ {
		putU32(huff, 1048+8*(i-1), 0)
		putU32(huff, 1048+8*(i-1)+4, uint32((1<<uint(i))-1))
	}

	num := len(hc.entries)
	offBase := 16 + 2*num
	cdic := make([]byte, offBase)
	copy(cdic[0:4], "CDIC")
	putU32(cdic, 4, 16)
	putU32(cdic, 8, uint32(num))
	putU32(cdic, 12, 9) // codeLength = 9 -> 1<<9 >= num entries
	var data bytes.Buffer
	for i := 0; i < num; i++ {
		putU16(cdic, 16+2*i, uint16(2*num+data.Len()))
		l := len(hc.entries[i])
		x := uint16(l)
		if hc.dec[i] {
			x |= 0x8000
		}
		var hdr [2]byte
		binary.BigEndian.PutUint16(hdr[:], x)
		data.Write(hdr[:])
		data.Write(hc.entries[i])
	}
	cdic = append(cdic, data.Bytes()...)
	return [][]byte{huff, cdic}
}

func addTrailing(data []byte, flags uint32) []byte {
	out := append([]byte(nil), data...)
	if flags == 0 {
		return out
	}
	if flags&1 != 0 {
		// multibyte byte 0x00 -> 1 extra byte; size varint 0x55,0x82 -> value 2,
		// so total stripped = 2 (trailer entries) + 1 (multibyte) = 3 bytes.
		return append(out, 0x00, 0x55, 0x82)
	}
	return append(out, 0x55, 0x82)
}

type tagSpec struct {
	tag       uint8
	numValues uint8
}

type indexEntrySpec struct {
	label   string           // entry label bytes (and default for string tags)
	strTags map[uint8]string // tag id -> CNCX string to intern
	vals    map[uint8][]uint32
}

// buildIndexGroup emits [master INDX, data INDX..., CNCX...] records.
// TAGX lists real tag k at position 2k with bitmask 1 and controlByte 0, and a
// skip tag (controlByte 1) between them, so real tag k reads control byte
// startPos+k and values follow the numReal control bytes.
func buildIndexGroup(entries []indexEntrySpec, tagOrder []tagSpec, enc uint32, multiData, multiCncx bool) [][]byte {
	tags := append([]tagSpec(nil), tagOrder...)
	sort.Slice(tags, func(i, j int) bool { return tags[i].tag < tags[j].tag })
	numReal := len(tags)

	// Intern CNCX strings in deterministic tag, entry order.
	type cncxRec struct {
		data bytes.Buffer
		keys map[string]uint32
	}
	maxPerRec := 16 << 20
	if multiCncx {
		maxPerRec = 24 // force multiple CNCX records
	}
	var cncxRecs []cncxRec
	var cur *cncxRec
	curLen := 0

	var allStrings []string
	seenS := map[string]bool{}
	for _, t := range tags {
		for _, e := range entries {
			if s, ok := e.strTags[t.tag]; ok && s != "" && !seenS[s] {
				seenS[s] = true
				allStrings = append(allStrings, s)
			}
		}
	}
	for _, s := range allStrings {
		b := encodeText(s, enc)
		entry := append(varint(uint32(len(b))), b...)
		if cur == nil || curLen+len(entry) > maxPerRec {
			cncxRecs = append(cncxRecs, cncxRec{keys: map[string]uint32{}})
			cur = &cncxRecs[len(cncxRecs)-1]
			curLen = 0
		}
		cur.keys[s] = uint32(cur.data.Len())
		cur.data.Write(entry)
		curLen += len(entry)
	}
	// global key = recIdx*0x10000 + local offset (recompute by scanning records' keys)
	globalKeyOf := func(s string) uint32 {
		for ri, cr := range cncxRecs {
			if lk, ok := cr.keys[s]; ok {
				return uint32(ri*0x10000) + lk
			}
		}
		return 0
	}

	// Build TAGX bytes.
	tagx := make([]byte, 12+4*max(1, 2*numReal-1))
	copy(tagx[0:4], "TAGX")
	if numReal == 0 {
		tagx = make([]byte, 12)
		copy(tagx[0:4], "TAGX")
	}
	putU32(tagx, 4, uint32(len(tagx)))
	putU32(tagx, 8, uint32(numReal))
	for k, t := range tags {
		base := 12 + 8*k
		tagx[base] = t.tag
		tagx[base+1] = t.numValues
		tagx[base+2] = 0x01
		tagx[base+3] = 0
		if k+1 < numReal {
			d := base + 4
			tagx[d] = 250
			tagx[d+1] = 0
			tagx[d+2] = 0
			tagx[d+3] = 1
		}
	}

	perData := max(1, len(entries))
	if multiData && len(entries) > 1 {
		perData = (len(entries) + 1) / 2
	}
	var dataRecs [][]byte
	for start := 0; start < len(entries); start += perData {
		end := minInt(start+perData, len(entries))
		sub := entries[start:end]
		rec := make([]byte, 192)
		copy(rec[0:4], "INDX")
		putU32(rec, 4, 192)
		putU32(rec, 24, uint32(len(sub)))
		putU32(rec, 28, enc)
		offsets := make([]uint16, len(sub))
		for i, e := range sub {
			offsets[i] = uint16(len(rec))
			lbl := encodeText(e.label, enc)
			if len(lbl) > 255 {
				lbl = lbl[:255]
			}
			rec = append(rec, byte(len(lbl)))
			rec = append(rec, lbl...)
			cbs := make([]byte, numReal)
			var vals bytes.Buffer
			for k, t := range tags {
				nv := int(t.numValues)
				if nv <= 0 {
					continue
				}
				if s, ok := e.strTags[t.tag]; ok {
					cbs[k] = 1
					v := globalKeyOf(s)
					for n := 0; n < nv; n++ {
						vals.Write(varint(v))
						v = 0
					}
					continue
				}
				v := e.vals[t.tag]
				if len(v) == 0 {
					continue
				}
				cbs[k] = 1
				for n := 0; n < nv; n++ {
					vv := uint32(0)
					if n < len(v) {
						vv = v[n]
					}
					vals.Write(varint(vv))
				}
			}
			rec = append(rec, cbs...)
			rec = append(rec, vals.Bytes()...)
		}
		idxtOff := len(rec)
		putU32(rec, 20, uint32(idxtOff))
		rec = append(rec, 'I', 'D', 'X', 'T')
		for _, o := range offsets {
			var b [2]byte
			binary.BigEndian.PutUint16(b[:], o)
			rec = append(rec, b[:]...)
		}
		dataRecs = append(dataRecs, rec)
	}

	master := make([]byte, 192+len(tagx))
	copy(master[0:4], "INDX")
	putU32(master, 4, 192)
	putU32(master, 20, 0xffffffff)
	putU32(master, 24, uint32(len(dataRecs)))
	putU32(master, 28, enc)
	putU32(master, 52, uint32(len(cncxRecs)))
	copy(master[192:], tagx)

	out := [][]byte{master}
	out = append(out, dataRecs...)
	for _, cr := range cncxRecs {
		out = append(out, cr.data.Bytes())
	}
	return out
}

type exthRec struct {
	typ   uint32
	isInt bool
	str   string
	num   uint32
}

func buildEXTH(items []exthRec) []byte {
	var body bytes.Buffer
	for _, it := range items {
		var payload []byte
		if it.isInt {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], it.num)
			payload = b[:]
		} else {
			payload = []byte(it.str)
		}
		var hdr [8]byte
		binary.BigEndian.PutUint32(hdr[0:4], it.typ)
		binary.BigEndian.PutUint32(hdr[4:8], uint32(8+len(payload)))
		body.Write(hdr[:])
		body.Write(payload)
	}
	pad := (4 - body.Len()%4) % 4
	body.Write(make([]byte, pad))
	total := 12 + body.Len()
	out := make([]byte, total)
	copy(out[0:4], "EXTH")
	putU32(out, 4, uint32(total))
	putU32(out, 8, uint32(len(items)))
	copy(out[12:], body.Bytes())
	return out
}

type mobiRecSpec struct {
	version       uint32
	encoding      uint32
	compression   uint16
	numText       uint16
	recordSize    uint16
	encryption    uint16
	trailingFlags uint32
	resourceStart uint32
	huffcdic      uint32
	numHuffcdic   uint32
	indx          uint32
	title         string
	exth          []exthRec
	fdst          uint32
	frag          uint32
	skel          uint32
}

func buildHeaderRecord(spec mobiRecSpec) []byte {
	mobiLen := uint32(232)
	if spec.version >= 8 {
		mobiLen = 248
	}
	exthOff := 16 + int(mobiLen)
	buf := make([]byte, exthOff)
	copy(buf[16:20], "MOBI")
	putU16(buf, 0, spec.compression)
	putU16(buf, 8, spec.numText)
	putU16(buf, 10, spec.recordSize)
	putU16(buf, 12, spec.encryption)
	putU32(buf, 240, spec.trailingFlags)
	putU32(buf, 20, mobiLen)
	putU32(buf, 24, 2)
	putU32(buf, 28, spec.encoding)
	putU32(buf, 32, 12345)
	putU32(buf, 36, spec.version)
	putU32(buf, 108, spec.resourceStart)
	putU32(buf, 112, spec.huffcdic)
	putU32(buf, 116, spec.numHuffcdic)
	putU32(buf, 244, spec.indx)
	if spec.version >= 8 {
		putU32(buf, 192, spec.fdst)
		putU32(buf, 196, 1)
		putU32(buf, 248, spec.frag)
		putU32(buf, 252, spec.skel)
		putU32(buf, 260, 0xffffffff)
	}
	if len(spec.exth) > 0 {
		exth := buildEXTH(spec.exth)
		putU32(buf, 128, 0x40)
		buf = append(buf, exth...)
	}
	titleBytes := encodeText(spec.title, spec.encoding)
	putU32(buf, 84, uint32(len(buf)))
	putU32(buf, 88, uint32(len(titleBytes)))
	buf = append(buf, titleBytes...)
	if len(buf) < 1024 {
		buf = append(buf, make([]byte, 1024-len(buf))...)
	}
	return buf
}

type flatTOC struct {
	label         string
	level         uint32
	filepos       uint32
	fid, off      uint32
	hasParent     bool
	parent        uint32
	hasFirstChild bool
}

func flattenTOC(entries []TOCEntry, enc uint32, htmlBytes []byte) []flatTOC {
	var out []flatTOC
	var walk func(list []TOCEntry, level int, parentIdx int)
	walk = func(list []TOCEntry, level int, parentIdx int) {
		for _, e := range list {
			idx := len(out)
			fn := flatTOC{label: e.Title, level: uint32(level)}
			if parentIdx >= 0 {
				fn.hasParent = true
				fn.parent = uint32(parentIdx)
			}
			if len(e.Children) > 0 {
				fn.hasFirstChild = true
			}
			fn.fid = uint32(e.FID)
			fn.off = uint32(e.Off)
			if e.Anchor != "" {
				pos := bytes.Index(htmlBytes, encodeText(e.Anchor, enc))
				if pos >= 0 {
					fn.filepos = uint32(pos)
				}
			}
			out = append(out, fn)
			walk(e.Children, level+1, idx)
		}
	}
	walk(entries, 0, -1)
	return out
}

func buildNCXGroup(flat []flatTOC, isKF8 bool, enc uint32, multiData, multiCncx bool) [][]byte {
	tags := []tagSpec{{1, 1}, {3, 1}, {4, 1}, {6, 2}, {21, 1}, {22, 1}}
	specs := make([]indexEntrySpec, len(flat))
	for i, f := range flat {
		lbl := f.label
		if lbl == "" {
			lbl = "item"
		}
		vals := map[uint8][]uint32{4: {f.level}}
		strs := map[uint8]string{}
		if isKF8 {
			vals[6] = []uint32{f.fid, f.off}
		} else {
			vals[1] = []uint32{f.filepos}
		}
		if f.hasParent {
			vals[21] = []uint32{f.parent}
		}
		if f.hasFirstChild {
			vals[22] = []uint32{0} // firstChild index value unused by parser except presence
		}
		specs[i] = indexEntrySpec{label: lbl, strTags: strs, vals: vals}
	}
	// Set label CNCX tag 3 after label bytes decided: labelTag 3 stores label string.
	for i := range specs {
		specs[i].strTags[3] = flat[i].label
	}
	return buildIndexGroup(specs, tags, enc, multiData, multiCncx)
}

func buildSKELFRAGGroups(skels []indexEntrySpec, frags []indexEntrySpec, enc uint32) (skelRecs, fragRecs [][]byte) {
	skelTags := []tagSpec{{1, 1}, {6, 2}}
	fragTags := []tagSpec{{2, 1}, {4, 1}, {6, 2}}
	return buildIndexGroup(skels, skelTags, enc, false, false),
		buildIndexGroup(frags, fragTags, enc, false, false)
}

type kf8SecInfo struct {
	skelOffset int
	skelLength int
	totalLen   int
	fids       []int
	hrefFID    int
}

func buildKF8Content(opt Options, enc uint32, chunk int) (uncompressed []byte, skelSpecs, fragSpecs []indexEntrySpec, info []kf8SecInfo) {
	specs := opt.KF8Sections
	if len(specs) == 0 {
		html := opt.HTML
		if html == "" {
			html = "<html><body><p>KF8 section body</p></body></html>"
		}
		half := len(html) / 2
		specs = []KF8SectionSpec{{Parts: []string{html[:half], html[half:]}}}
	}
	for si, sp := range specs {
		if len(sp.Parts) == 0 {
			sp.Parts = []string{"", ""}
		}
		if len(sp.Parts)%2 == 0 {
			// Ensure odd part count so even indices cover trailing skeleton text.
			sp.Parts = append(sp.Parts, "")
		}
		encParts := make([][]byte, len(sp.Parts))
		for i, p := range sp.Parts {
			encParts[i] = encodeText(p, enc)
		}
		var skelBytes []byte
		for i := 0; i < len(encParts); i += 2 {
			skelBytes = append(skelBytes, encParts[i]...)
		}
		skelOff := len(uncompressed)
		uncompressed = append(uncompressed, skelBytes...)
		fragAreaStart := len(uncompressed)
		var sfrags []indexEntrySpec
		fids := make([]int, 0)
		prevFragBytes := 0
		fidCounter := 0
		prefixLens := make([]int, len(encParts))
		sumP := 0
		for i, eb := range encParts {
			prefixLens[i] = sumP
			sumP += len(eb)
		}
		for i := 1; i < len(encParts); i += 2 {
			fb := encParts[i]
			fid := 100 + si*10 + fidCounter
			if i/2 < len(sp.FIDs) {
				fid = sp.FIDs[i/2]
			}
			fidCounter++
			fids = append(fids, fid)
			fragOff := prevFragBytes
			insertOff := skelOff + prefixLens[i]
			sfrags = append(sfrags, indexEntrySpec{
				label:   strconv.Itoa(insertOff),
				strTags: map[uint8]string{2: "body"},
				vals:    map[uint8][]uint32{4: {uint32(fid)}, 6: {uint32(fragOff), uint32(len(fb))}},
			})
			uncompressed = append(uncompressed, fb...)
			prevFragBytes += len(fb)
		}
		skelSpecs = append(skelSpecs, indexEntrySpec{
			vals: map[uint8][]uint32{1: {uint32(len(sfrags))}, 6: {uint32(skelOff), uint32(len(skelBytes))}},
		})
		hrefFID := 0
		if len(fids) > 0 {
			hrefFID = fids[0]
		}
		info = append(info, kf8SecInfo{
			skelOffset: skelOff, skelLength: len(skelBytes),
			totalLen: len(skelBytes) + (len(uncompressed) - fragAreaStart),
			fids:     fids, hrefFID: hrefFID,
		})
		fragSpecs = append(fragSpecs, sfrags...)
	}
	// Ensure chunks cover full uncompressed text (at least 1 text record).
	_ = chunk
	return uncompressed, skelSpecs, fragSpecs, info
}

func defaultKF6TOC(htmlStr string, enc uint32) []TOCEntry {
	pb := regexp.MustCompile(`(?i)<\s*(?:mbp:)?pagebreak[^>]*>`)
	locs := pb.FindAllStringIndex(htmlStr, -1)
	if len(locs) == 0 {
		return []TOCEntry{{Title: "正文", Anchor: htmlStr[:minInt(len(htmlStr), 24)]}}
	}
	var out []TOCEntry
	prev := 0
	for i, l := range locs {
		anchor := strings.TrimSpace(htmlStr[prev:l[0]])
		if anchor == "" {
			anchor = fmt.Sprintf("part%d", i)
		} else if len(anchor) > 24 {
			anchor = anchor[:24]
		}
		out = append(out, TOCEntry{Title: fmt.Sprintf("第%d节", i+1), Anchor: anchor})
		prev = l[1]
	}
	return out
}

func compressChunks(uncompressed []byte, opt Options, hc *huffCodec) [][]byte {
	chunks := splitBytes(uncompressed, opt.ChunkSize)
	out := make([][]byte, len(chunks))
	for i, u := range chunks {
		var c []byte
		switch opt.Compression {
		case 2:
			c = lz77Compress(u)
		case 17480:
			c = hc.compress(u)
		default:
			c = append([]byte(nil), u...)
		}
		out[i] = addTrailing(c, opt.TrailingFlags)
	}
	return out
}

func buildKF6Part(opt Options, enc uint32, chunk int) (recs [][]byte, huffRel, numHuff, indxRel uint32) {
	htmlStr := opt.HTML
	if htmlStr == "" {
		htmlStr = "<html><head><title>KF6</title></head><body><p>KF6 body</p></body></html>"
	}
	rawHTML := encodeText(htmlStr, enc)
	// Put chunks after header record 0.
	chunks := splitBytes(rawHTML, chunk)
	hc := newHuffCodec(chunks, opt.HuffPhrases)
	textRecs := compressChunks(rawHTML, opt, hc)
	recs = append(recs, nil) // placeholder for header record 0
	recs = append(recs, textRecs...)

	indxRel = 0xffffffff
	if !opt.NoNCX {
		toc := opt.TOC
		if toc == nil {
			toc = defaultKF6TOC(htmlStr, enc)
		}
		flat := flattenTOC(toc, enc, rawHTML)
		group := buildNCXGroup(flat, false, enc, opt.MultiDataINDX, opt.MultiCNCX)
		indxRel = uint32(len(recs))
		recs = append(recs, group...)
	}
	if opt.Compression == 17480 {
		huffRel = uint32(len(recs))
		numHuff = 2
		recs = append(recs, hc.records()...)
	}
	return recs, huffRel, numHuff, indxRel
}

func buildKF8Part(opt Options, enc uint32, chunk int) (recs [][]byte, indxRel, skelRel, fragRel, fdstRel, huffRel, numHuff uint32, info []kf8SecInfo) {
	// All index offsets are relative to this part's header record (index 0).
	uncompressed, skelSpecs, fragSpecs, secInfo := buildKF8Content(opt, enc, chunk)
	flowEnds := []int{len(uncompressed)}
	for _, f := range opt.Flows {
		uncompressed = append(uncompressed, f...)
		flowEnds = append(flowEnds, len(uncompressed))
	}
	chunks := splitBytes(uncompressed, chunk)
	hc := newHuffCodec(chunks, opt.HuffPhrases)
	textRecs := compressChunks(uncompressed, opt, hc)
	recs = append(recs, nil) // header record 0
	recs = append(recs, textRecs...)

	skelRel = uint32(len(recs))
	skelRecs, fragRecs := buildSKELFRAGGroups(skelSpecs, fragSpecs, enc)
	recs = append(recs, skelRecs...)
	fragRel = uint32(len(recs))
	recs = append(recs, fragRecs...)

	indxRel = 0xffffffff
	if !opt.NoNCX {
		fidsOf := func(secIdx int) int {
			if secIdx < len(secInfo) && len(secInfo[secIdx].fids) > 0 {
				return secInfo[secIdx].fids[0]
			}
			return 0
		}
		toc := opt.TOC
		if toc == nil {
			for si := range secInfo {
				toc = append(toc, TOCEntry{Title: fmt.Sprintf("第%d章", si+1), FID: fidsOf(si), Off: 0})
			}
		} else {
			// Fill FID=0 entries in order with successive section start fids.
			nextSec := 0
			var fill func(list []TOCEntry)
			fill = func(list []TOCEntry) {
				for i := range list {
					if list[i].FID == 0 {
						for nextSec < len(secInfo) && len(secInfo[nextSec].fids) == 0 {
							nextSec++
						}
						if nextSec < len(secInfo) {
							list[i].FID = secInfo[nextSec].hrefFID
							nextSec++
						}
					}
					fill(list[i].Children)
				}
			}
			// Deep-copy TOC before mutating so caller slice is untouched.
			var clone func([]TOCEntry) []TOCEntry
			clone = func(in []TOCEntry) []TOCEntry {
				out := make([]TOCEntry, len(in))
				for i, e := range in {
					out[i] = e
					out[i].Children = clone(e.Children)
				}
				return out
			}
			toc = clone(toc)
			fill(toc)
		}
		flat := flattenTOC(toc, enc, nil)
		group := buildNCXGroup(flat, true, enc, opt.MultiDataINDX, opt.MultiCNCX)
		indxRel = uint32(len(recs))
		recs = append(recs, group...)
	}

	fdst := make([]byte, 12+8*len(flowEnds))
	copy(fdst[0:4], "FDST")
	putU32(fdst, 4, 12)
	putU32(fdst, 8, uint32(len(flowEnds)))
	start := 0
	for i, end := range flowEnds {
		putU32(fdst, 12+8*i, uint32(start))
		putU32(fdst, 16+8*i, uint32(end))
		start = end
	}
	fdstRel = uint32(len(recs))
	recs = append(recs, fdst)

	if opt.Compression == 17480 {
		huffRel = uint32(len(recs))
		numHuff = 2
		recs = append(recs, hc.records()...)
	}
	return recs, indxRel, skelRel, fragRel, fdstRel, huffRel, numHuff, secInfo
}

func commonEXTH(opt Options, resourceStart, coverRel, thumbRel uint32, hasCover, hasThumb bool, boundary *uint32) []exthRec {
	items := []exthRec{}
	if opt.Author != "" {
		items = append(items, exthRec{typ: 100, str: opt.Author})
	}
	for _, a := range opt.ExtraAuthors {
		items = append(items, exthRec{typ: 100, str: a})
	}
	if opt.Publisher != "" {
		items = append(items, exthRec{typ: 101, str: opt.Publisher})
	}
	if opt.Description != "" {
		items = append(items, exthRec{typ: 103, str: opt.Description})
	}
	for _, s := range opt.Subjects {
		items = append(items, exthRec{typ: 105, str: s})
	}
	if boundary != nil {
		items = append(items, exthRec{typ: 121, isInt: true, num: *boundary})
	}
	if hasCover {
		items = append(items, exthRec{typ: 201, isInt: true, num: coverRel})
	}
	if hasThumb {
		items = append(items, exthRec{typ: 202, isInt: true, num: thumbRel})
	}
	if opt.ExthTitle != "" {
		items = append(items, exthRec{typ: 503, str: opt.ExthTitle})
	}
	if opt.Language != "" {
		items = append(items, exthRec{typ: 524, str: opt.Language})
	}
	return items
}

func Build(opt Options) Result {
	enc := opt.Encoding
	if enc == 0 {
		enc = 65001
	}
	if opt.Compression == 0 {
		opt.Compression = 1
	}
	chunk := opt.ChunkSize
	if chunk <= 0 {
		chunk = 4096
	}
	rs := uint16(opt.ChunkSize)
	if rs == 0 {
		rs = 4096
	}
	title := opt.Title
	if title == "" {
		title = "MOBI Test Book"
	}

	var res Result

	if opt.Dual {
		opt.Dual = false
		opt.KF8 = false
		kf6Recs, kf6HuffRel, kf6NumHuff, kf6Indx := buildKF6Part(opt, enc, chunk)
		// Now KF8 sub-part spec from caller's KF8 options.
		k8opt := opt
		// Caller passes KF8Sections for the KF8 part; keep KF8=true for builder.
		k8opt.KF8 = true
		opt.KF8 = false // restore
		// Note: kf6 used opt.HTML which may hold KF6 body. KF8Sections carries KF8 body.
		k8Recs, k8Indx, skelRel, fragRel, fdstRel, huffRel, numHuff, secInfo := buildKF8Part(k8opt, enc, chunk)

		boundary := uint32(len(kf6Recs))
		exthBoundary := boundary
		if opt.BadBoundary {
			exthBoundary = 1 // points at a KF6 text record (not a MOBI header)
		}
		resStart := uint32(len(kf6Recs) + len(k8Recs))

		var coverRel, thumbRel uint32
		hasCover, hasThumb := len(opt.CoverPNG) > 0, len(opt.ThumbnailPNG) > 0
		coverRel = uint32(len(opt.Images))
		thumbRel = coverRel
		if hasCover {
			thumbRel++
		}

		// Record 0 is the KF6 header (PDB index 0).
		kf6HTML := opt.HTML
		if kf6HTML == "" {
			kf6HTML = "<html><head><title>KF6</title></head><body><p>KF6 body</p></body></html>"
		}
		kf6NumText := uint16(len(splitBytes(encodeText(kf6HTML, enc), chunk)))
		kf6Recs[0] = buildHeaderRecord(mobiRecSpec{
			version: 6, encoding: enc, compression: opt.Compression,
			numText: kf6NumText, recordSize: rs, encryption: opt.Encryption, trailingFlags: opt.TrailingFlags,
			resourceStart: resStart, huffcdic: kf6HuffRel, numHuffcdic: kf6NumHuff,
			indx: kf6Indx, title: title,
			exth: commonEXTH(opt, resStart, coverRel, thumbRel, hasCover, hasThumb, &exthBoundary),
		})

		// KF8 header at PDB index `boundary`; indices inside KF8 header are relative to boundary.
		k8NumText := uint16(countTextRecordsForKF8(k8opt, chunk))
		exthBoundaryHeader := commonEXTH(opt, resStart, coverRel, thumbRel, hasCover, hasThumb, nil)
		k8Recs[0] = buildHeaderRecord(mobiRecSpec{
			version: 8, encoding: enc, compression: opt.Compression,
			numText: k8NumText, recordSize: rs, encryption: opt.Encryption, trailingFlags: opt.TrailingFlags,
			resourceStart: resStart, huffcdic: huffRel, numHuffcdic: numHuff,
			indx: k8Indx, title: title, exth: exthBoundaryHeader,
			fdst: fdstRel, frag: fragRel, skel: skelRel,
		})
		all := append(append([][]byte(nil), kf6Recs...), k8Recs...)
		for _, im := range opt.Images {
			all = append(all, im)
		}
		if hasCover {
			all = append(all, opt.CoverPNG)
		}
		if hasThumb {
			all = append(all, opt.ThumbnailPNG)
		}
		res.Data = assemblePDB(all)
		res.KF8 = true
		res.IsDual = true
		res.FIDs = make([][]int, len(secInfo))
		res.SectionRaw = make([]int, len(secInfo))
		for i, si := range secInfo {
			res.FIDs[i] = si.fids
			res.SectionRaw[i] = si.skelOffset
		}
		return res
	}

	if opt.KF8 {
		k8Recs, indxRel, skelRel, fragRel, fdstRel, huffRel, numHuff, secInfo := buildKF8Part(opt, enc, chunk)
		numText := countTextRecordsForKF8(opt, chunk)
		resStart := uint32(len(k8Recs))
		var coverRel, thumbRel uint32
		hasCover, hasThumb := len(opt.CoverPNG) > 0, len(opt.ThumbnailPNG) > 0
		coverRel = uint32(len(opt.Images))
		thumbRel = coverRel
		if hasCover {
			thumbRel++
		}
		for _, im := range opt.Images {
			k8Recs = append(k8Recs, im)
		}
		if hasCover {
			k8Recs = append(k8Recs, opt.CoverPNG)
		}
		if hasThumb {
			k8Recs = append(k8Recs, opt.ThumbnailPNG)
		}
		hcd := huffRel
		if opt.Compression != 17480 {
			hcd = 0xffffffff
		}
		k8Recs[0] = buildHeaderRecord(mobiRecSpec{
			version: 8, encoding: enc, compression: opt.Compression,
			numText: numText, recordSize: rs, encryption: opt.Encryption, trailingFlags: opt.TrailingFlags,
			resourceStart: resStart, huffcdic: hcd, numHuffcdic: numHuff,
			indx: indxRel, title: title,
			exth: commonEXTH(opt, resStart, coverRel, thumbRel, hasCover, hasThumb, nil),
			fdst: fdstRel, frag: fragRel, skel: skelRel,
		})
		res.Data = assemblePDB(k8Recs)
		res.KF8 = true
		res.FIDs = make([][]int, len(secInfo))
		res.SectionRaw = make([]int, len(secInfo))
		for i, si := range secInfo {
			res.FIDs[i] = si.fids
			res.SectionRaw[i] = si.skelOffset
		}
		return res
	}

	kf6Recs, huffRel, numHuff, indxRel := buildKF6Part(opt, enc, chunk)
	kf6HTML := opt.HTML
	if kf6HTML == "" {
		kf6HTML = "<html><head><title>KF6</title></head><body><p>KF6 body</p></body></html>"
	}
	numText := uint16(len(splitBytes(encodeText(kf6HTML, enc), chunk)))
	resStart := uint32(len(kf6Recs))
	var coverRel, thumbRel uint32
	hasCover, hasThumb := len(opt.CoverPNG) > 0, len(opt.ThumbnailPNG) > 0
	coverRel = uint32(len(opt.Images))
	thumbRel = coverRel
	if hasCover {
		thumbRel++
	}
	for _, im := range opt.Images {
		kf6Recs = append(kf6Recs, im)
	}
	if hasCover {
		kf6Recs = append(kf6Recs, opt.CoverPNG)
	}
	if hasThumb {
		kf6Recs = append(kf6Recs, opt.ThumbnailPNG)
	}
	hcd := huffRel
	if opt.Compression != 17480 {
		hcd = 0xffffffff
	}
	kf6Recs[0] = buildHeaderRecord(mobiRecSpec{
		version: 6, encoding: enc, compression: opt.Compression,
		numText: numText, recordSize: rs, encryption: opt.Encryption, trailingFlags: opt.TrailingFlags,
		resourceStart: resStart, huffcdic: hcd, numHuffcdic: numHuff,
		indx: indxRel, title: title,
		exth: commonEXTH(opt, resStart, coverRel, thumbRel, hasCover, hasThumb, nil),
	})
	res.Data = assemblePDB(kf6Recs)
	res.KF8 = false
	return res
}

func countTextRecordsForKF8(opt Options, chunk int) uint16 {
	specs := opt.KF8Sections
	if len(specs) == 0 {
		html := opt.HTML
		if html == "" {
			html = "<html><body><p>KF8 section body</p></body></html>"
		}
		return uint16(len(splitBytes(encodeText(html, encOrDefault(opt.Encoding)), chunk)))
	}
	total := 0
	for _, sp := range specs {
		for _, p := range sp.Parts {
			total += len(encodeText(p, encOrDefault(opt.Encoding)))
		}
	}
	for _, f := range opt.Flows {
		total += len(f)
	}
	if total == 0 {
		total = 1
	}
	return uint16(len(splitBytes(make([]byte, total), chunk)))
}

func encOrDefault(e uint32) uint32 {
	if e == 0 {
		return 65001
	}
	return e
}

func assemblePDB(recs [][]byte) []byte {
	num := len(recs)
	headerSize := 78 + 8*num + 2
	offsets := make([]int, num)
	pos := headerSize
	var body bytes.Buffer
	for i, r := range recs {
		offsets[i] = pos
		body.Write(r)
		pos += len(r)
	}
	out := make([]byte, headerSize)
	copy(out[60:64], "BOOK")
	copy(out[64:68], "MOBI")
	putU16(out, 76, uint16(num))
	for i, off := range offsets {
		binary.BigEndian.PutUint32(out[78+8*i:], uint32(off))
	}
	out = append(out, body.Bytes()...)
	return out
}
