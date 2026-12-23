// Package mobi parses Kindle MOBI, KF8 and AZW3 (Palm Database) files.
// It never decrypts protected books and bounds every count, offset and buffer
// read from the file so damaged files fail with an error instead of panicking.
package mobi

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"golang.org/x/text/encoding/charmap"
)

var (
	ErrDRM         = errors.New("mobi drm protected")
	ErrCharset     = errors.New("mobi unsupported charset")
	ErrCompression = errors.New("mobi unsupported compression")
	ErrNoChapters  = errors.New("mobi has no readable chapters")
)

// maxTextCacheBytes bounds the decompressed text record LRU cache.
const maxTextCacheBytes = 8 << 20

type Metadata struct {
	Title       string
	Authors     []string
	Publisher   string
	Description string // EXTH description, may contain HTML markup
	Language    string
	Subjects    []string
}

type Chapter struct {
	Title    string
	URL      string // Android chapter url, e.g. "3:kindle:pos:..."
	Href     string // pure href without "N:" or "skip:N:" prefix
	NextHref string // next chapter's pure href ("" on last chapter)
	IsVolume bool
	Skip     bool // volume entry duplicated by its first child; content empty
}

type palmDocHeader struct {
	compression    uint16
	numTextRecords uint16
	recordSize     uint16
	encryption     uint16
}

type mobiHeader struct {
	length        uint32
	encoding      uint32
	version       uint32
	titleOffset   uint32
	titleLength   uint32
	resourceStart uint32
	huffcdic      uint32
	numHuffcdic   uint32
	exthFlag      uint32
	trailingFlags uint32
	indx          uint32
}

type kf8Header struct {
	fdst  uint32
	skel  uint32
	frag  uint32
	guide uint32
}

type exthData struct {
	creators       []string
	subjects       []string
	publisher      string
	description    string
	title          string
	language       string
	boundary       uint32
	hasBoundary    bool
	coverOffset    uint32
	hasCoverOffset bool
	thumbOffset    uint32
	hasThumbOffset bool
}

type Book struct {
	path          string
	pdb           *pdbReader
	kf8Boundary   int
	isKF8         bool
	resourceStart uint32
	palm          palmDocHeader
	mobi          mobiHeader
	exth          exthData
	kf8           kf8Header
	huff          *huffCDIC

	utf8        bool
	textOffsets []int
	textTotal   int

	cacheMu    sync.Mutex
	recCache   map[int][]byte
	recOrder   []int
	cacheBytes int

	meta     Metadata
	chapters []Chapter

	kf6Secs  []kf6Section
	kf8Secs  []kf8Section
	fdst     [][2]uint32
	secIDMap map[int]bool
}

// Open parses the MOBI/AZW3 container, index tables and chapter list.
func Open(path string) (*Book, error) {
	pdb, err := openPDB(path)
	if err != nil {
		return nil, err
	}
	rec0, err := pdb.readRecord(0, maxRawRecordBytes)
	titleRec := rec0
	if err != nil {
		return nil, err
	}
	palm, mh, exth, kf8h, err := parseEntryHeaders(rec0)
	if err != nil {
		return nil, err
	}
	if palm.encryption != 0 {
		return nil, ErrDRM
	}
	b := &Book{
		path:          path,
		pdb:           pdb,
		resourceStart: mh.resourceStart,
		palm:          palm,
		mobi:          mh,
		exth:          exth,
		kf8:           kf8h,
		isKF8:         mh.version >= 8,
		recCache:      make(map[int][]byte),
	}
	if !b.isKF8 && exth.hasBoundary && exth.boundary != 0xffffffff {
		boundary := exth.boundary
		if bRec, bErr := pdb.readRecord(int(boundary), maxRawRecordBytes); bErr == nil {
			bp, bm, be, bk, hErr := parseEntryHeaders(bRec)
			if hErr == nil && bm.version >= 8 {
				b.palm, b.mobi, b.exth, b.kf8 = bp, bm, be, bk
				b.kf8Boundary = int(boundary)
				b.isKF8 = true
				titleRec = bRec
			}
		}
	}
	if b.palm.encryption != 0 {
		return nil, ErrDRM
	}
	switch b.mobi.encoding {
	case 65001:
		b.utf8 = true
	case 1252:
		b.utf8 = false
	default:
		return nil, fmt.Errorf("%w: %d", ErrCharset, b.mobi.encoding)
	}
	if b.palm.numTextRecords == 0 {
		return nil, fmt.Errorf("MOBI has no text records")
	}
	if int64(b.kf8Boundary)+int64(b.palm.numTextRecords)+1 > int64(b.pdb.numRecords) {
		return nil, fmt.Errorf("text records exceed PDB record count")
	}
	switch b.palm.compression {
	case compressionPlain, compressionPalmDOC:
	case compressionHuffCDIC:
		b.huff, err = newHuffCDIC(func(i int) ([]byte, error) { return b.getRecord(i, maxRawRecordBytes) }, b.mobi.huffcdic, b.mobi.numHuffcdic)
		if err != nil {
			return nil, fmt.Errorf("loading HUFF/CDIC tables: %w", err)
		}
	default:
		return nil, fmt.Errorf("%w: %d", ErrCompression, b.palm.compression)
	}
	if err := b.buildTextOffsets(); err != nil {
		return nil, err
	}
	b.meta = b.readMetadata(titleRec)

	if b.isKF8 {
		b.readFdstTable()
		if err := b.loadKF8Tables(); err != nil {
			return nil, err
		}
	} else {
		if err := b.buildKF6Sections(); err != nil {
			return nil, err
		}
	}
	if err := b.loadTOCAndChapters(); err != nil {
		return nil, err
	}
	if len(b.chapters) == 0 {
		return nil, ErrNoChapters
	}
	return b, nil
}

// Close is provided for symmetry; records are read via short-lived file handles.
func (b *Book) Close() {}

func (b *Book) Metadata() Metadata { return b.meta }

func (b *Book) IsKF8() bool { return b.isKF8 }

func (b *Book) CharsetName() string {
	if b.utf8 {
		return "UTF-8"
	}
	return "windows-1252"
}

func (b *Book) Chapters() []Chapter {
	out := make([]Chapter, len(b.chapters))
	copy(out, b.chapters)
	return out
}

func parseEntryHeaders(rec []byte) (palmDocHeader, mobiHeader, exthData, kf8Header, error) {
	var ph palmDocHeader
	var mh mobiHeader
	var eh exthData
	var kh kf8Header
	if len(rec) < 248 {
		return ph, mh, eh, kh, fmt.Errorf("record 0 too small for PalmDOC/MOBI header (%d)", len(rec))
	}
	c, _ := u16At(rec, 0)
	ntr, _ := u16At(rec, 8)
	rs, _ := u16At(rec, 10)
	encFlag, _ := u16At(rec, 12)
	ph = palmDocHeader{compression: c, numTextRecords: ntr, recordSize: rs, encryption: encFlag}
	if string(rec[16:20]) != "MOBI" {
		return ph, mh, eh, kh, fmt.Errorf("missing MOBI header identifier")
	}
	length, _ := u32At(rec, 20)
	encoding, _ := u32At(rec, 28)
	version, _ := u32At(rec, 36)
	titleOff, _ := u32At(rec, 84)
	titleLen, _ := u32At(rec, 88)
	resStart, _ := u32At(rec, 108)
	huff, _ := u32At(rec, 112)
	numHuff, _ := u32At(rec, 116)
	exthFlag, _ := u32At(rec, 128)
	trail, _ := u32At(rec, 240)
	indx, _ := u32At(rec, 244)
	mh = mobiHeader{
		length: length, encoding: encoding, version: version,
		titleOffset: titleOff, titleLength: titleLen, resourceStart: resStart,
		huffcdic: huff, numHuffcdic: numHuff, exthFlag: exthFlag,
		trailingFlags: trail, indx: indx,
	}
	if version >= 8 {
		if len(rec) < 264 {
			return ph, mh, eh, kh, fmt.Errorf("KF8 MOBI header truncated")
		}
		fdst, _ := u32At(rec, 192)
		frag, _ := u32At(rec, 248)
		skel, _ := u32At(rec, 252)
		guide, _ := u32At(rec, 260)
		kh = kf8Header{fdst: fdst, skel: skel, frag: frag, guide: guide}
	}
	if exthFlag&0x40 != 0 {
		exthOff := uint64(length) + 16
		if exthOff+12 > uint64(len(rec)) {
			return ph, mh, eh, kh, fmt.Errorf("EXTH offset out of bounds")
		}
		parsed, err := parseEXTH(rec, int(exthOff))
		if err != nil {
			return ph, mh, eh, kh, err
		}
		eh = parsed
	}
	return ph, mh, eh, kh, nil
}

func parseEXTH(rec []byte, off int) (exthData, error) {
	var e exthData
	if off < 0 || off+12 > len(rec) || string(rec[off:off+4]) != "EXTH" {
		return e, fmt.Errorf("invalid EXTH header")
	}
	exthLen, _ := u32At(rec, off+4)
	count, _ := u32At(rec, off+8)
	end := uint64(len(rec))
	if uint64(exthLen) >= 12 && uint64(off)+uint64(exthLen) < end {
		end = uint64(off) + uint64(exthLen)
	}
	if uint64(count) > (end-uint64(off)-12)/8+1 {
		return e, fmt.Errorf("EXTH item count out of range")
	}
	pos := uint64(off) + 12
	for i := uint32(0); i < count; i++ {
		if pos+8 > end {
			return e, fmt.Errorf("EXTH items exceed EXTH length")
		}
		p := int(pos)
		typ, _ := u32At(rec, p)
		length, _ := u32At(rec, p+4)
		if length < 8 || pos+uint64(length) > end {
			return e, fmt.Errorf("invalid EXTH item length %d", length)
		}
		data := rec[p+8 : int(pos+uint64(length))]
		readUint := func() (uint32, bool) {
			if len(data) < 4 {
				return 0, false
			}
			v, _ := u32At(data, 0)
			return v, true
		}
		switch typ {
		case 100:
			e.creators = append(e.creators, cleanExthString(data))
		case 101:
			e.publisher = cleanExthString(data)
		case 103:
			e.description = cleanExthString(data)
		case 105:
			e.subjects = append(e.subjects, cleanExthString(data))
		case 121:
			if v, ok := readUint(); ok {
				e.boundary, e.hasBoundary = v, true
			}
		case 201:
			if v, ok := readUint(); ok {
				e.coverOffset, e.hasCoverOffset = v, true
			}
		case 202:
			if v, ok := readUint(); ok {
				e.thumbOffset, e.hasThumbOffset = v, true
			}
		case 503:
			e.title = cleanExthString(data)
		case 524:
			if e.language == "" {
				e.language = cleanExthString(data)
			}
		}
		pos += uint64(length)
	}
	return e, nil
}

func cleanExthString(b []byte) string {
	return strings.TrimSpace(strings.TrimRight(string(b), "\x00"))
}

func (b *Book) decodeString(raw []byte) string {
	if b.utf8 {
		return strings.ToValidUTF8(string(raw), "\ufffd")
	}
	dec := charmap.Windows1252.NewDecoder()
	out, err := dec.Bytes(raw)
	if err != nil {
		return strings.ToValidUTF8(string(raw), "\ufffd")
	}
	return string(out)
}

func (b *Book) readMetadata(rec0 []byte) Metadata {
	title := b.mobiTitle(rec0)
	if b.exth.title != "" {
		title = b.exth.title
	}
	m := Metadata{
		Title:       title,
		Authors:     append([]string(nil), b.exth.creators...),
		Publisher:   b.exth.publisher,
		Description: b.exth.description,
		Language:    b.exth.language,
		Subjects:    append([]string(nil), b.exth.subjects...),
	}
	return m
}

func (b *Book) mobiTitle(rec0 []byte) string {
	if b.mobi.titleLength == 0 || b.mobi.titleLength > 1<<20 {
		return ""
	}
	start := uint64(b.mobi.titleOffset)
	end := start + uint64(b.mobi.titleLength)
	if end > uint64(len(rec0)) || end < start {
		return ""
	}
	// EXTH on a boundary header may have a different charset; decode with chosen charset.
	return strings.TrimSpace(b.decodeString(rec0[start:end]))
}

func (b *Book) getRecord(relIndex int, maxBytes int64) ([]byte, error) {
	return b.getRecordAtPDB(int64(b.kf8Boundary)+int64(relIndex), maxBytes)
}

func (b *Book) getRecordAtPDB(pdbIndex int64, maxBytes int64) ([]byte, error) {
	if pdbIndex < 0 || pdbIndex >= int64(b.pdb.numRecords) {
		return nil, fmt.Errorf("PDB record index %d out of range", pdbIndex)
	}
	return b.pdb.readRecord(int(pdbIndex), maxBytes)
}

func (b *Book) decompressTextRecord(i int) ([]byte, error) {
	raw, err := b.getRecord(i+1, maxRawRecordBytes)
	if err != nil {
		return nil, err
	}
	raw, err = removeTrailingEntries(raw, b.mobi.trailingFlags)
	if err != nil {
		return nil, fmt.Errorf("text record %d trailing data: %w", i, err)
	}
	var out []byte
	switch b.palm.compression {
	case compressionPlain:
		out = raw
	case compressionPalmDOC:
		out, err = decompressPalmDoc(raw)
	case compressionHuffCDIC:
		out, err = b.huff.decompress(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("decompressing text record %d: %w", i, err)
	}
	if len(out) > maxRecordOutput {
		return nil, fmt.Errorf("text record %d exceeds uncompressed size limit", i)
	}
	return out, nil
}

func (b *Book) buildTextOffsets() error {
	n := int(b.palm.numTextRecords)
	b.textOffsets = make([]int, n)
	total := 0
	for i := 0; i < n; i++ {
		rec, err := b.decompressTextRecord(i)
		if err != nil {
			return err
		}
		if total+len(rec) > maxTotalText {
			return fmt.Errorf("uncompressed book text exceeds %d MB", maxTotalText>>20)
		}
		total += len(rec)
		b.textOffsets[i] = total
		b.cachePut(i, rec)
	}
	b.textTotal = total
	return nil
}

func (b *Book) textRecord(i int) ([]byte, error) {
	b.cacheMu.Lock()
	if rec, ok := b.recCache[i]; ok {
		b.touchLocked(i)
		b.cacheMu.Unlock()
		return rec, nil
	}
	b.cacheMu.Unlock()
	rec, err := b.decompressTextRecord(i)
	if err != nil {
		return nil, err
	}
	b.cacheMu.Lock()
	b.cachePutLocked(i, rec)
	b.cacheMu.Unlock()
	return rec, nil
}

func (b *Book) cachePut(i int, rec []byte) {
	b.cacheMu.Lock()
	b.cachePutLocked(i, rec)
	b.cacheMu.Unlock()
}

func (b *Book) touchLocked(i int) {
	for idx, v := range b.recOrder {
		if v == i {
			b.recOrder = append(b.recOrder[:idx], b.recOrder[idx+1:]...)
			break
		}
	}
	b.recOrder = append(b.recOrder, i)
}

func (b *Book) cachePutLocked(i int, rec []byte) {
	if len(rec) > maxTextCacheBytes {
		return
	}
	if old, ok := b.recCache[i]; ok {
		b.cacheBytes -= len(old)
		delete(b.recCache, i)
	}
	for b.cacheBytes+len(rec) > maxTextCacheBytes && len(b.recOrder) > 0 {
		victim := b.recOrder[0]
		b.recOrder = b.recOrder[1:]
		if v, ok := b.recCache[victim]; ok {
			b.cacheBytes -= len(v)
			delete(b.recCache, victim)
		}
	}
	b.recCache[i] = rec
	b.recOrder = append(b.recOrder, i)
	b.cacheBytes += len(rec)
}

// readTextRange returns uncompressed text bytes [off, off+length).
func (b *Book) readTextRange(off, length int) ([]byte, error) {
	if off < 0 || length < 0 || off > b.textTotal || length > b.textTotal-off {
		return nil, fmt.Errorf("text range [%d, %d) outside uncompressed text (size %d)", off, off+length, b.textTotal)
	}
	out := make([]byte, length)
	if length == 0 {
		return out, nil
	}
	pos := 0
	for pos < length {
		global := off + pos
		r := sort.SearchInts(b.textOffsets, global+1)
		if r >= len(b.textOffsets) {
			return nil, fmt.Errorf("text range exceeds record offsets")
		}
		rec, err := b.textRecord(r)
		if err != nil {
			return nil, err
		}
		recStart := 0
		if r > 0 {
			recStart = b.textOffsets[r-1]
		}
		rel := global - recStart
		if rel < 0 || rel >= len(rec) {
			return nil, fmt.Errorf("text record %d inconsistent size", r)
		}
		n := copy(out[pos:], rec[rel:])
		if n == 0 {
			return nil, fmt.Errorf("no progress reading text record")
		}
		pos += n
	}
	return out, nil
}

// Resource reads a resource record by its index relative to resourceStart.
func (b *Book) Resource(relIndex int) ([]byte, error) {
	if relIndex < 0 || relIndex > 1<<20 {
		return nil, fmt.Errorf("invalid resource index %d", relIndex)
	}
	return b.pdb.readRecord(int(uint64(b.resourceStart)+uint64(relIndex)), maxRawResourceBytes)
}

const maxRawResourceBytes = 32 << 20

// Cover returns the embedded cover (EXTH coverOffset, else thumbnailOffset).
func (b *Book) Cover(maxBytes int64) ([]byte, error) {
	var rel uint32
	found := false
	if b.exth.hasCoverOffset && b.exth.coverOffset != 0xffffffff {
		rel = b.exth.coverOffset
		found = true
	} else if b.exth.hasThumbOffset && b.exth.thumbOffset != 0xffffffff {
		rel = b.exth.thumbOffset
		found = true
	}
	if !found {
		return nil, nil
	}
	pdbIdx := int64(b.resourceStart) + int64(rel)
	if pdbIdx < 0 || pdbIdx >= int64(b.pdb.numRecords) {
		return nil, nil
	}
	data, err := b.pdb.readRecord(int(pdbIdx), maxBytes)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	return data, nil
}

// ResolveImageSrc maps a MOBI/KF8 image reference to an index relative to
// resourceStart: recindex:N and bare N give N-1, kindle:embed:BASE32 gives id-1.
// kindle:flow: references need the book: see Book.ResolveImage.
func ResolveImageSrc(rawSrc string) (int, bool) {
	s := strings.TrimSpace(rawSrc)
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "recindex:") {
		n, ok := parseDecID(s[len("recindex:"):])
		return n - 1, ok && n >= 1
	}
	if strings.HasPrefix(lower, "kindle:") {
		m := kindleResourceRe.FindStringSubmatch(s)
		if m == nil || m[1] == "flow" {
			return 0, false
		}
		id, ok := parseBase32(m[2])
		if !ok || id < 1 {
			return 0, false
		}
		return int(id) - 1, true
	}
	if n, ok := parseDecID(s); ok && n >= 1 {
		return n - 1, true
	}
	return 0, false
}

const maxSVGFlowBytes = 1 << 20

// ResolveImage is ResolveImageSrc that also follows kindle:flow: references.
// Converters move an SVG cover page out of the text into a flow that only wraps
// one embedded picture; the reference then gives that picture. Real drawings
// (no embedded picture, or several) are not resolved. Android skips every flow.
func (b *Book) ResolveImage(rawSrc string) (int, bool) {
	if rel, ok := ResolveImageSrc(rawSrc); ok {
		return rel, true
	}
	m := kindleResourceRe.FindStringSubmatch(strings.TrimSpace(rawSrc))
	if m == nil || m[1] != "flow" {
		return 0, false
	}
	id, ok := parseBase32(m[2])
	if !ok || id < 1 || id >= uint64(len(b.fdst)) {
		return 0, false
	}
	start, end := b.fdst[id][0], b.fdst[id][1]
	if end <= start || end-start > maxSVGFlowBytes {
		return 0, false
	}
	svg, err := b.readTextRange(int(start), int(end-start))
	if err != nil || !bytes.Contains(bytes.ToLower(svg), []byte("<svg")) {
		return 0, false
	}
	found, rel := false, 0
	for _, ref := range kindleResourceRe.FindAllString(string(svg), -1) {
		n, ok := ResolveImageSrc(ref)
		if !ok || (found && n != rel) {
			return 0, false
		}
		found, rel = true, n
	}
	return rel, found
}
