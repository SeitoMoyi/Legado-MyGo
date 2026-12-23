package mobi

import (
	"bytes"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	kindleResourceRe = regexp.MustCompile("kindle:(flow|embed):(\\w+)(?:\\?mime=(\\w+/[-+.\\w]+))?")
	kindlePosRe      = regexp.MustCompile("kindle:pos:fid:(\\w+):off:(\\w+)")
	pagebreakRe      = regexp.MustCompile("(?i)<\\s*(?:mbp:)?pagebreak[^>]*>")
	titleTagRe       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	htmlTagStripRe   = regexp.MustCompile(`<[^>]*>`)
)

const maxSectionOutput = 64 << 20

type kf6Section struct {
	index  int
	start  int
	end    int
	length int
	href   string
}

type skeleton struct {
	index   int
	label   string
	numFrag int
	offset  int
	length  int
}

type fragment struct {
	insertOffset int
	index        int
	offset       int
	length       int
}

type kf8Section struct {
	index  int
	skel   skeleton
	frags  []fragment
	length int
	href   string
}

type tocItem struct {
	label    string
	href     string
	children []*tocItem
	isVolume bool
}

func parseDecID(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 || end != len(s) {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 31)
	if err != nil {
		return 0, false
	}
	return int(v), true
}

func parseBase32(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 32, 31)
	if err != nil {
		return 0, false
	}
	return v, true
}

func padNum(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

func makePosURI(fid, off int) string {
	return "kindle:pos:fid:" + padNum(strings.ToUpper(strconv.FormatUint(uint64(fid), 32)), 4) +
		":off:" + padNum(strings.ToUpper(strconv.FormatUint(uint64(off), 32)), 10)
}

func parsePosURI(href string) (fid, off int, ok bool) {
	m := kindlePosRe.FindStringSubmatch(href)
	if m == nil {
		return 0, 0, false
	}
	f, ok1 := parseBase32(m[1])
	o, ok2 := parseBase32(m[2])
	if !ok1 || !ok2 || f > math.MaxInt32 || o > math.MaxInt32 {
		return 0, 0, false
	}
	return int(f), int(o), true
}

func (b *Book) readFdstTable() {
	if b.kf8.fdst == 0xffffffff {
		return
	}
	rec, err := b.getRecord(int(b.kf8.fdst), 1<<20)
	if err != nil || len(rec) < 12 || string(rec[:4]) != "FDST" {
		return
	}
	num, _ := u32At(rec, 8)
	if uint64(num)*8+12 > uint64(len(rec)) || num > 1<<16 {
		return
	}
	b.fdst = make([][2]uint32, 0, num)
	for i := uint32(0); i < num; i++ {
		start, _ := u32At(rec, 12+int(i)*8)
		end, _ := u32At(rec, 16+int(i)*8)
		b.fdst = append(b.fdst, [2]uint32{start, end})
	}
}

// FDSTFlows returns the parsed FDST flow byte ranges, if the record is present.
func (b *Book) FDSTFlows() [][2]uint32 {
	out := make([][2]uint32, len(b.fdst))
	copy(out, b.fdst)
	return out
}

func (b *Book) loadKF8Tables() error {
	skelData, err := b.readIndexData(b.kf8.skel)
	if err != nil {
		return fmt.Errorf("reading SKEL index: %w", err)
	}
	if len(skelData.entries) > 1<<20 {
		return fmt.Errorf("too many skeleton entries")
	}
	skels := make([]skeleton, 0, len(skelData.entries))
	for i := range skelData.entries {
		e := &skelData.entries[i]
		numFrag, ok1 := e.firstTag(1)
		t6 := e.tags[6]
		if !ok1 || len(t6) < 2 || uint64(t6[0])+uint64(t6[1]) > maxTotalText {
			return fmt.Errorf("invalid SKEL entry %d", i)
		}
		skels = append(skels, skeleton{
			index: i, label: e.label, numFrag: int(numFrag),
			offset: int(t6[0]), length: int(t6[1]),
		})
	}
	fragData, err := b.readIndexData(b.kf8.frag)
	if err != nil {
		return fmt.Errorf("reading FRAG index: %w", err)
	}
	frags := make([]fragment, 0, len(fragData.entries))
	for i := range fragData.entries {
		e := &fragData.entries[i]
		insertOff, ok0 := parseDecID(e.label)
		fid, ok1 := e.firstTag(4)
		t6 := e.tags[6]
		if !ok0 || !ok1 || len(t6) < 2 || uint64(t6[0])+uint64(t6[1]) > maxTotalText {
			return fmt.Errorf("invalid FRAG entry %d", i)
		}
		frags = append(frags, fragment{
			insertOffset: insertOff, index: int(fid),
			offset: int(t6[0]), length: int(t6[1]),
		})
	}

	secs := make([]kf8Section, 0, len(skels))
	fragStart := 0
	for i, sk := range skels {
		fragEnd := fragStart + sk.numFrag
		if sk.numFrag < 0 || fragEnd > len(frags) || fragEnd < fragStart {
			return fmt.Errorf("SKEL %d fragment range out of bounds", i)
		}
		sfrags := append([]fragment(nil), frags[fragStart:fragEnd]...)
		length := sk.length
		for _, f := range sfrags {
			if length+f.length > maxSectionOutput*4 {
				return fmt.Errorf("KF8 section %d too large", i)
			}
			length += f.length
		}
		href := ""
		if len(sfrags) > 0 {
			href = makePosURI(sfrags[0].index, 0)
		}
		secs = append(secs, kf8Section{index: i, skel: sk, frags: sfrags, length: length, href: href})
		fragStart = fragEnd
	}
	b.kf8Secs = secs
	return nil
}

func (b *Book) buildKF6Sections() error {
	const carryMax = 65536
	var pending []byte
	base := 0
	nextStart := 0
	lastEnd := 0
	for i := 0; i < int(b.palm.numTextRecords); i++ {
		rec, err := b.textRecord(i)
		if err != nil {
			return err
		}
		pending = append(pending, rec...)
		for _, m := range pagebreakRe.FindAllIndex(pending, -1) {
			gms, gme := base+m[0], base+m[1]
			if gms < lastEnd || gms > b.textTotal {
				continue
			}
			if gme > b.textTotal {
				break
			}
			start := nextStart
			b.kf6Secs = append(b.kf6Secs, kf6Section{
				index: len(b.kf6Secs), start: start, end: gms,
				length: gms - start, href: "filepos:" + padNum(strconv.Itoa(start), 10),
			})
			nextStart = gme
			lastEnd = gme
		}
		// A page break holds no '>' before its end, so only an unfinished tag can
		// go on in the next record.
		keep := len(pending)
		if open := bytes.IndexByte(pending[bytes.LastIndexByte(pending, '>')+1:], '<'); open >= 0 {
			keep = bytes.LastIndexByte(pending, '>') + 1 + open
		}
		keep = max(keep, len(pending)-carryMax)
		base += keep
		pending = append([]byte(nil), pending[keep:]...)
	}
	if nextStart < b.textTotal {
		start := nextStart
		b.kf6Secs = append(b.kf6Secs, kf6Section{
			index: len(b.kf6Secs), start: start, end: b.textTotal,
			length: b.textTotal - start, href: "filepos:" + padNum(strconv.Itoa(start), 10),
		})
	}
	return nil
}

func (b *Book) kf6IndexByHref(href string) int {
	p := strings.Index(href, "filepos:")
	if p < 0 {
		return -1
	}
	s := href[p+len("filepos:"):]
	// Take leading decimal digits.
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	if n == 0 {
		return -1
	}
	fp, ok := parseDecID(s[:n])
	if !ok {
		return -1
	}
	idx := sortSearchFirst(len(b.kf6Secs), func(i int) bool { return b.kf6Secs[i].end > fp })
	if idx < 0 || idx >= len(b.kf6Secs) {
		return -1
	}
	return idx
}

func sortSearchFirst(n int, pred func(int) bool) int {
	lo, hi := 0, n
	for lo < hi {
		mid := (lo + hi) / 2
		if pred(mid) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

func (b *Book) kf8IndexByFID(fid int) int {
	for _, s := range b.kf8Secs {
		for _, f := range s.frags {
			if f.index == fid {
				return s.index
			}
		}
	}
	return -1
}

func (b *Book) getIndexByHref(href string) int {
	if b.isKF8 {
		fid, _, ok := parsePosURI(href)
		if !ok {
			return -1
		}
		return b.kf8IndexByFID(fid)
	}
	return b.kf6IndexByHref(href)
}

type ncxEntry struct {
	index         int
	label         string
	level         int
	hasLevel      bool
	filepos       int
	hasFilepos    bool
	posVals       []uint32
	parent        uint32
	hasParent     bool
	hasFirstChild bool
}

func (b *Book) loadTOCAndChapters() error {
	b.secIDMap = make(map[int]bool)
	var toc []*tocItem
	if b.mobi.indx != 0xffffffff && b.mobi.indx != 0 {
		idxData, err := b.readIndexData(b.mobi.indx)
		if err != nil {
			return fmt.Errorf("reading NCX index: %w", err)
		}
		entries := make([]ncxEntry, 0, len(idxData.entries))
		for i := range idxData.entries {
			ie := &idxData.entries[i]
			en := ncxEntry{index: i, posVals: ie.tags[6]}
			if lkey, ok := ie.firstTag(3); ok {
				en.label = idxData.cncx[lkey]
			}
			if lv, ok := ie.firstTag(4); ok {
				en.level, en.hasLevel = int(lv), true
			}
			if fp, ok := ie.firstTag(1); ok {
				en.filepos, en.hasFilepos = int(fp), true
			}
			if p, ok := ie.firstTag(21); ok {
				en.parent, en.hasParent = p, true
			}
			_, en.hasFirstChild = ie.firstTag(22)
			entries = append(entries, en)
		}
		byPos := make(map[int]ncxEntry, len(entries))
		parentMap := make(map[uint32][]int)
		for i := range entries {
			en := entries[i]
			byPos[en.index] = en
			if en.hasParent {
				parentMap[en.parent] = append(parentMap[en.parent], en.index)
			}
		}
		makeHref := func(en ncxEntry) string {
			if b.isKF8 {
				if len(en.posVals) < 2 {
					return ""
				}
				return makePosURI(int(en.posVals[0]), int(en.posVals[1]))
			}
			if !en.hasFilepos {
				return ""
			}
			return "filepos:" + padNum(strconv.Itoa(en.filepos), 10)
		}
		validIdx := make(map[int]bool)
		for i := range entries {
			if makeHref(entries[i]) != "" {
				validIdx[entries[i].index] = true
			}
		}
		var buildItem func(idx int, visiting map[int]bool, depth int) *tocItem
		buildItem = func(idx int, visiting map[int]bool, depth int) *tocItem {
			en, ok := byPos[idx]
			if !ok || depth > 64 || visiting[idx] {
				return nil
			}
			href := makeHref(en)
			if href == "" {
				return nil
			}
			visiting[idx] = true
			item := &tocItem{label: en.label, href: href}
			if en.hasFirstChild {
				kids := parentMap[uint32(idx)]
				for _, k := range kids {
					child := buildItem(k, visiting, depth+1)
					if child != nil {
						item.children = append(item.children, child)
					}
				}
			}
			item.isVolume = len(item.children) > 0
			delete(visiting, idx)
			return item
		}
		var roots []ncxEntry
		for _, en := range entries {
			if en.hasLevel && en.level == 0 {
				roots = append(roots, en)
			}
		}
		if len(roots) == 0 {
			for _, en := range entries {
				if !en.hasParent || !validIdx[int(en.parent)] {
					roots = append(roots, en)
				}
			}
		}
		for _, r := range roots {
			if it := buildItem(r.index, make(map[int]bool), 0); it != nil {
				toc = append(toc, it)
			}
		}
	}

	var markSections func(items []*tocItem, depth int)
	markSections = func(items []*tocItem, depth int) {
		if depth > 64 {
			return
		}
		for _, it := range items {
			if idx := b.getIndexByHref(it.href); idx >= 0 {
				b.secIDMap[idx] = true
			}
			markSections(it.children, depth+1)
		}
	}
	markSections(toc, 0)
	b.chapters = b.buildChapters(toc)
	return nil
}

func extractHTMLTitle(s string) string {
	m := titleTagRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	t := htmlTagStripRe.ReplaceAllString(m[1], "")
	return strings.TrimSpace(html.UnescapeString(t))
}

func (b *Book) buildChapters(toc []*tocItem) []Chapter {
	out := make([]Chapter, 0)
	// Without a usable TOC, split into one chapter per non-empty Android section
	// so the whole book is readable instead of dropping everything past section 0.
	if len(toc) == 0 {
		type secRef struct {
			href string
			text func() (string, error)
		}
		var refs []secRef
		if b.isKF8 {
			for _, s := range b.kf8Secs {
				if s.href != "" && len(s.frags) > 0 {
					sec := s
					refs = append(refs, secRef{href: s.href, text: func() (string, error) { return b.kf8SectionString(sec) }})
				}
			}
		} else {
			for _, s := range b.kf6Secs {
				if s.length > 0 {
					sec := s
					refs = append(refs, secRef{href: s.href, text: func() (string, error) { return b.kf6SectionString(sec) }})
				}
			}
		}
		for _, r := range refs {
			txt, err := r.text()
			if err != nil || strings.TrimSpace(txt) == "" {
				continue
			}
			title := extractHTMLTitle(txt)
			if title == "" {
				title = fmt.Sprintf("第%d章", len(out)+1)
			}
			if len(out) > 0 {
				out[len(out)-1].NextHref = r.href
			}
			out = append(out, Chapter{Title: title, URL: fmt.Sprintf("%d:%s", len(out), r.href), Href: r.href})
		}
		return out
	}
	addFront := func(href string, secText string) {
		title := extractHTMLTitle(secText)
		if title == "" {
			title = "卷首"
		}
		out = append(out, Chapter{Title: title, URL: "0:" + href, Href: href})
	}
	if !b.secIDMap[0] {
		if b.isKF8 {
			for _, sec := range b.kf8Secs {
				if sec.href != "" {
					if txt, err := b.kf8SectionString(sec); err == nil {
						addFront(sec.href, txt)
					}
					break
				}
			}
		} else if len(b.kf6Secs) > 0 {
			if txt, err := b.kf6SectionString(b.kf6Secs[0]); err == nil {
				addFront(b.kf6Secs[0].href, txt)
			}
		}
	}

	var appendTOC func(items []*tocItem, depth int)
	appendTOC = func(items []*tocItem, depth int) {
		if depth > 64 {
			return
		}
		for _, ref := range items {
			if ref.href == "" {
				continue
			}
			ch := Chapter{
				Title: ref.label, URL: fmt.Sprintf("%d:%s", len(out), ref.href),
				Href: ref.href, IsVolume: ref.isVolume,
			}
			if len(out) > 0 {
				last := &out[len(out)-1]
				if last.IsVolume && last.Href == ref.href {
					last.URL = "skip:" + last.URL
					last.Skip = true
				}
				last.NextHref = ref.href
			}
			out = append(out, ch)
			appendTOC(ref.children, depth+1)
		}
	}
	appendTOC(toc, 0)

	return out
}

func (b *Book) kf6SectionString(sec kf6Section) (string, error) {
	raw, err := b.readTextRange(sec.start, sec.length)
	if err != nil {
		return "", err
	}
	return b.decodeString(raw), nil
}

func insertFragBytes(buf, raw []byte, ins, srcStart, keepLen int) ([]byte, error) {
	if keepLen < 0 || ins < 0 || ins > len(buf) || srcStart < 0 || keepLen > len(raw)-srcStart {
		return nil, fmt.Errorf("fragment insertion out of bounds")
	}
	if len(buf)+keepLen > maxSectionOutput {
		return nil, fmt.Errorf("assembled section too large")
	}
	out := make([]byte, len(buf)+keepLen)
	copy(out, buf[:ins])
	copy(out[ins:ins+keepLen], raw[srcStart:srcStart+keepLen])
	copy(out[ins+keepLen:], buf[ins:])
	return out, nil
}

func (b *Book) kf8SectionString(sec kf8Section) (string, error) {
	skelLen := sec.skel.length
	raw, err := b.readTextRange(sec.skel.offset, sec.length)
	if err != nil {
		return "", err
	}
	if skelLen > len(raw) {
		return "", fmt.Errorf("skeleton length exceeds raw slice")
	}
	buf := append([]byte(nil), raw[:skelLen]...)
	for _, f := range sec.frags {
		ins := f.insertOffset - sec.skel.offset
		srcStart := skelLen + f.offset
		var err error
		buf, err = insertFragBytes(buf, raw, ins, srcStart, f.length)
		if err != nil {
			return "", err
		}
	}
	return b.decodeString(buf), nil
}

func (b *Book) kf8TextByPos(href, nextHref string) (string, error) {
	posFid, posOff, ok := parsePosURI(href)
	if !ok {
		return "", fmt.Errorf("invalid chapter pos URI %q", href)
	}
	nextPosFid, nextPosOff := 0, 0
	hasNext := false
	if nextHref != "" {
		nf, no, ok := parsePosURI(nextHref)
		if ok {
			nextPosFid, nextPosOff, hasNext = nf, no, true
		}
	}
	index := b.kf8IndexByFID(posFid)
	if index < 0 {
		return "", fmt.Errorf("chapter fid %d not found in skeleton sections", posFid)
	}
	nextIndex := -1
	if hasNext {
		nextIndex = b.kf8IndexByFID(nextPosFid)
	}
	sameSection := hasNext && index == nextIndex
	startFid := posFid
	endFid := math.MaxInt32
	if sameSection {
		endFid = nextPosFid
	}
	sec := b.kf8Secs[index]
	droppedLen := 0
	for _, f := range sec.frags {
		if f.index < startFid {
			droppedLen += f.length
		}
	}
	kept := make([]fragment, 0, len(sec.frags))
	for _, f := range sec.frags {
		if f.index >= startFid && f.index <= endFid {
			kept = append(kept, f)
		}
	}
	if len(kept) == 0 {
		return "", fmt.Errorf("no fragments for chapter href %q", href)
	}
	lastDrop := 0
	if sameSection {
		lastDrop = kept[len(kept)-1].length - nextPosOff
		if lastDrop < 0 {
			lastDrop = 0
		}
	}
	raw, err := b.readTextRange(sec.skel.offset, sec.length)
	if err != nil {
		return "", err
	}
	if sec.skel.length > len(raw) {
		return "", fmt.Errorf("skeleton length exceeds raw slice")
	}
	buf := append([]byte(nil), raw[:sec.skel.length]...)
	curDropped := droppedLen
	for i, f := range kept {
		firstDrop := 0
		if i == 0 {
			firstDrop = posOff
			if firstDrop > f.length {
				firstDrop = f.length
			}
		}
		lastDropF := 0
		if i == len(kept)-1 && sameSection {
			lastDropF = lastDrop
		}
		keepLen := f.length - firstDrop - lastDropF
		if keepLen < 0 {
			return "", fmt.Errorf("fragment trim exceeds fragment length")
		}
		ins := f.insertOffset - sec.skel.offset - curDropped
		srcStart := sec.skel.length + f.offset + firstDrop
		buf, err = insertFragBytes(buf, raw, ins, srcStart, keepLen)
		if err != nil {
			return "", err
		}
		if i == 0 {
			curDropped += posOff
		}
	}
	return b.decodeString(buf), nil
}

// ChapterHTML returns the chapter's HTML as UTF-8 bytes. Skipped duplicate volume
// entries return empty bytes without error.
func (b *Book) ChapterHTML(href, nextHref string, skip bool) ([]byte, error) {
	if skip {
		return []byte{}, nil
	}
	var sb strings.Builder
	if b.isKF8 {
		fid, _, ok := parsePosURI(href)
		if !ok {
			return nil, fmt.Errorf("invalid chapter pos URI %q", href)
		}
		cur := b.kf8IndexByFID(fid)
		if cur < 0 {
			return nil, fmt.Errorf("chapter section not found for %q", href)
		}
		first, err := b.kf8TextByPos(href, nextHref)
		if err != nil {
			return nil, err
		}
		sb.WriteString(first)
		nextFid, _, hasNextPos := parsePosURI(nextHref)
		for {
			if hasNextPos {
				found := false
				for _, f := range b.kf8Secs[cur].frags {
					if f.index == nextFid {
						found = true
						break
					}
				}
				if found {
					break
				}
			}
			cur++
			if cur >= len(b.kf8Secs) {
				break
			}
			s := b.kf8Secs[cur]
			if len(s.frags) == 0 {
				continue
			}
			if s.href == nextHref {
				break
			}
			if b.secIDMap[s.index] {
				break
			}
			txt, err := b.kf8SectionString(s)
			if err != nil {
				return nil, err
			}
			sb.WriteString(txt)
		}
		return []byte(sb.String()), nil
	}

	idx := b.kf6IndexByHref(href)
	if idx < 0 {
		return nil, fmt.Errorf("chapter section not found for %q", href)
	}
	for {
		txt, err := b.kf6SectionString(b.kf6Secs[idx])
		if err != nil {
			return nil, err
		}
		sb.WriteString(txt)
		idx++
		if idx >= len(b.kf6Secs) {
			break
		}
		nextSec := b.kf6Secs[idx]
		if nextHref != "" && nextSec.href == nextHref {
			break
		}
		if b.secIDMap[nextSec.index] {
			break
		}
	}
	return []byte(sb.String()), nil
}
