package local

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gogs/chardet"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/core/text"
)

const (
	txtDetectLimit      = 512 * 1024
	txtNoTocChunkBytes  = 10 * 1024
	txtLongChapterBytes = 102400
)

// DetectTXTCharset detects the character encoding of a TXT sample.
func DetectTXTCharset(sample []byte) string {
	if len(sample) >= 3 && sample[0] == 0xEF && sample[1] == 0xBB && sample[2] == 0xBF {
		return "UTF-8"
	}
	if len(sample) >= 2 && sample[0] == 0xFF && sample[1] == 0xFE {
		return "UTF-16LE"
	}
	if len(sample) >= 2 && sample[0] == 0xFE && sample[1] == 0xFF {
		return "UTF-16BE"
	}
	// Strip a possibly truncated trailing UTF-8 sequence when the sample was cut mid-rune.
	trimmed := trimIncompleteUTF8Tail(sample)
	if len(trimmed) > 0 && utf8.Valid(trimmed) {
		return "UTF-8"
	}
	res, err := chardet.NewTextDetector().DetectBest(sample)
	if err == nil && res != nil {
		name := normalizeCharsetName(res.Charset)
		// chardet occasionally misclassifies short GBK Chinese text as ISO-8859-1/windows-1252.
		if (name == "ISO-8859-1" || name == "windows-1252") && looksLikeGBK(sample) {
			return "GB18030"
		}
		if _, err := text.LookupCharset(name); err == nil {
			return name
		}
	}
	if looksLikeGBK(sample) {
		return "GB18030"
	}
	return "UTF-8"
}

func trimIncompleteUTF8Tail(b []byte) []byte {
	n := len(b)
	for i := 1; i <= 3 && i <= n; i++ {
		c := b[n-i]
		if c < 0x80 {
			return b
		}
		if c >= 0xC0 {
			if utf8.FullRune(b[n-i:]) {
				return b
			}
			return b[:n-i]
		}
	}
	return b
}

func normalizeCharsetName(name string) string {
	up := strings.ToUpper(strings.TrimSpace(name))
	switch up {
	case "GB-18030", "GB18030", "GBK", "GB2312", "EUC-CN":
		return "GB18030"
	case "UTF-8", "UTF8":
		return "UTF-8"
	}
	return name
}

// looksLikeGBK checks whether non-ASCII bytes in b mostly form valid GBK two-byte sequences.
func looksLikeGBK(b []byte) bool {
	pairs, bad := 0, 0
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			i++
			continue
		}
		if i+1 < len(b) && c >= 0x81 && c <= 0xFE && b[i+1] >= 0x40 && b[i+1] <= 0xFE && b[i+1] != 0x7F {
			pairs++
			i += 2
		} else {
			bad++
			i++
		}
	}
	return pairs >= 2 && pairs >= bad*2
}

func stripBOMForCharset(b []byte, charsetName string) []byte {
	switch strings.ToUpper(charsetName) {
	case "UTF-8":
		if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
			return b[3:]
		}
	case "UTF-16LE":
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
			return b[2:]
		}
	case "UTF-16BE":
		if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
			return b[2:]
		}
	}
	return b
}

func bomLength(b []byte, charsetName string) int64 {
	return int64(len(b) - len(stripBOMForCharset(b, charsetName)))
}

type txtLine struct {
	decStart   int
	text       string
	rawStart   int64
	rawLineEnd int64 // absolute offset of the newline byte (or end of file)
}

type txtDoc struct {
	data        []byte
	charsetName string
	cs          text.Charset
	baseOff     int64
	decoded     string
	lines       []txtLine
	utf8Fast    bool
	utf16LE     bool
	utf16BE     bool
}

func detectTXTCharset(data []byte) string {
	sample := data
	if len(sample) > txtDetectLimit {
		sample = sample[:txtDetectLimit]
	}
	return DetectTXTCharset(sample)
}

func newTXTDocument(data []byte, charsetName string) (*txtDoc, error) {
	if charsetName == "" {
		charsetName = detectTXTCharset(data)
	}
	cs, err := text.LookupCharset(charsetName)
	if err != nil {
		charsetName = "UTF-8"
		cs = text.UTF8
	}
	up := strings.ToUpper(strings.TrimSpace(charsetName))
	d := &txtDoc{
		data:        data,
		charsetName: charsetName,
		cs:          cs,
		baseOff:     bomLength(data, charsetName),
		utf8Fast:    up == "UTF-8" || up == "UTF8",
		utf16LE:     up == "UTF-16LE",
		utf16BE:     up == "UTF-16BE",
	}
	body := data[d.baseOff:]
	var b strings.Builder
	pos := int64(0)
	for pos < int64(len(body)) {
		lineEnd, nextPos := scanRawLine(body, pos, d.utf16LE, d.utf16BE)
		raw := body[pos:lineEnd]
		dec := cs.Decode(raw)
		d.lines = append(d.lines, txtLine{
			decStart:   b.Len(),
			text:       dec,
			rawStart:   d.baseOff + pos,
			rawLineEnd: d.baseOff + lineEnd,
		})
		b.WriteString(dec)
		if nextPos > lineEnd {
			b.WriteByte('\n')
		}
		pos = nextPos
	}
	d.decoded = b.String()
	return d, nil
}

// rawOffset maps a byte offset in decoded text back to a byte offset in the file.
func (d *txtDoc) rawOffset(pos int) int64 {
	if len(d.lines) == 0 {
		return d.baseOff
	}
	if pos < 0 {
		pos = 0
	}
	i := sort.Search(len(d.lines), func(i int) bool { return d.lines[i].decStart > pos }) - 1
	if i < 0 {
		return d.lines[0].rawStart
	}
	ln := d.lines[i]
	local := pos - ln.decStart
	if local <= 0 {
		return ln.rawStart
	}
	if local <= len(ln.text) {
		var n int64
		if d.utf8Fast {
			n = int64(local)
		} else {
			n = int64(len(d.cs.Encode(ln.text[:local])))
		}
		if raw := ln.rawStart + n; raw <= ln.rawLineEnd {
			return raw
		}
		return ln.rawLineEnd
	}
	return ln.rawLineEnd
}

// enabledDefaultRules is the fallback when there is no database.
func enabledDefaultRules() []*model.TxtTocRule {
	all := DefaultAndroidTxtTocRules()
	out := make([]*model.TxtTocRule, 0, len(all))
	for _, r := range all {
		if r != nil && r.Enable {
			out = append(out, r)
		}
	}
	return out
}

// sampleText decodes the beginning of the file the way Android's rule detector does.
func (d *txtDoc) sampleText() string {
	b := d.data
	if len(b) > txtDetectLimit {
		b = b[:txtDetectLimit]
	}
	b = stripBOMForCharset(b, d.charsetName)
	return d.cs.Decode(b)
}

// pickTXTOCRule finds Android's best matching enabled rule from the first 512 KB.
func pickTXTOCRule(sample string, rules []*model.TxtTocRule) *model.TxtTocRule {
	var chosen *model.TxtTocRule
	maxNum := 1
	// Android iterates rules reversed so lower serial numbers win ties.
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if r == nil || !r.Enable || r.Rule == "" {
			continue
		}
		re, err := jre.CompileRegex(r.TextPattern())
		if err != nil {
			continue
		}
		num := 0
		startRune := 0
		byteBase, runeBase := 0, 0
		_ = re.Each(sample, func(m *jre.Match) bool {
			s, e := m.Start, m.End
			if s < byteBase {
				s = byteBase
			}
			if e < s {
				e = s
			}
			ms := runeBase + utf8.RuneCountInString(sample[byteBase:s])
			me := ms + utf8.RuneCountInString(sample[s:e])
			byteBase, runeBase = e, me
			if startRune == 0 || ms-startRune > 1000 {
				num++
				startRune = me
			}
			return true
		})
		if num >= maxNum {
			maxNum = num
			chosen = r
		}
	}
	return chosen
}

// ParseTXT parses a local TXT file, detecting charset and splitting chapters
// with Android's default enabled rules. With no database this is the standalone
// counterpart of ImportToStore.
func ParseTXT(path string) (*model.Book, []*model.Chapter, error) {
	return parseTXTWithRules(path, enabledDefaultRules())
}

// DefaultTXTAuthor is stored as the author of every imported TXT book. Books are
// matched by name and author, so it must not change or be translated.
const DefaultTXTAuthor = "本地书籍"

// DefaultEPUBAuthor is the same for an EPUB that names no author.
const DefaultEPUBAuthor = "未知作者"

func newTXTBook(path string) *model.Book {
	return &model.Book{
		URL:        path,
		Origin:     model.LocalOrigin,
		OriginName: filepath.Base(path),
		Name:       cleanBookName(path),
		Author:     DefaultTXTAuthor,
		Type:       model.BookText | model.BookLocal,
		CanUpdate:  false,
	}
}

func parseTXTWithRules(path string, rules []*model.TxtTocRule) (*model.Book, []*model.Chapter, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, &ReadFileError{Err: err}
	}
	if len(data) == 0 {
		return nil, nil, ErrEmptyTXT
	}
	book := newTXTBook(path)
	book.Charset = detectTXTCharset(data)
	doc, err := newTXTDocument(data, book.Charset)
	if err != nil {
		return nil, nil, err
	}
	book.Charset = doc.charsetName
	if rule := pickTXTOCRule(doc.sampleText(), rules); rule != nil {
		book.TocURL = rule.Rule
	}
	chs, wordCount, err := txtChapters(doc, book, book.TocURL, true)
	if err != nil {
		return nil, nil, err
	}
	book.WordCount = model.FormatWordCount(fmt.Sprintf("%d", wordCount))
	return book, chs, nil
}

// parseTXTForBook parses a TXT re-import. Charset is always detected from the
// new file. A non-empty kept TocURL is kept when it yields chapters; an invalid
// or non-matching rule falls back to detection from enabled rules. An explicitly
// empty TocURL keeps size splitting.
func parseTXTForBook(path string, existing *model.Book, rules []*model.TxtTocRule) (*model.Book, []*model.Chapter, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, &ReadFileError{Err: err}
	}
	if len(data) == 0 {
		return nil, nil, ErrEmptyTXT
	}
	doc, err := newTXTDocument(data, detectTXTCharset(data))
	if err != nil {
		return nil, nil, err
	}
	splitLong := existing.SplitLongChapter()
	tocRule := existing.TocURL
	chs, wordCount, err := txtChapters(doc, existing, tocRule, splitLong)
	if tocRule != "" && (err != nil || len(chs) == 0) {
		tocRule = ""
		if rule := pickTXTOCRule(doc.sampleText(), rules); rule != nil {
			tocRule = rule.Rule
		}
		chs, wordCount, err = txtChapters(doc, existing, tocRule, splitLong)
	}
	if err != nil {
		return nil, nil, err
	}
	book := newTXTBook(path)
	book.TocURL = tocRule
	book.Charset = doc.charsetName
	book.WordCount = model.FormatWordCount(fmt.Sprintf("%d", wordCount))
	return book, chs, nil
}

type rawTXTChapter struct {
	title      string
	start, end int64
}

func txtChapters(doc *txtDoc, book *model.Book, tocURL string, splitLong bool) ([]*model.Chapter, int, error) {
	var raw []rawTXTChapter
	if tocURL != "" {
		re, err := jre.CompileRegex("(?m)" + tocURL)
		if err != nil {
			return nil, 0, &TOCRuleError{Err: err}
		}
		matches, err := re.FindAll(doc.decoded)
		if err != nil {
			return nil, 0, fmt.Errorf("匹配TXT目录失败：%w", err)
		}
		if len(matches) > 0 {
			firstRaw := doc.rawOffset(matches[0].Start)
			if firstRaw > doc.baseOff && strings.TrimSpace(doc.decoded[:matches[0].Start]) != "" {
				raw = append(raw, rawTXTChapter{title: "前言", start: doc.baseOff, end: firstRaw})
			}
			for i, m := range matches {
				start := doc.rawOffset(m.Start)
				end := int64(len(doc.data))
				if i+1 < len(matches) {
					end = doc.rawOffset(matches[i+1].Start)
				}
				raw = append(raw, rawTXTChapter{title: m.Group(0), start: start, end: end})
			}
		}
	} else {
		for _, sp := range doc.splitBySize(doc.baseOff, int64(len(doc.data))) {
			raw = append(raw, rawTXTChapter{title: fmt.Sprintf("第%d章", len(raw)+1), start: sp[0], end: sp[1]})
		}
	}

	if splitLong {
		var split []rawTXTChapter
		for _, ch := range raw {
			if ch.end-ch.start <= txtLongChapterBytes {
				split = append(split, ch)
				continue
			}
			lastTitle := ch.title
			titleBytes := int64(len(doc.cs.Encode(lastTitle)))
			start := ch.start + titleBytes
			if start > ch.end {
				start = ch.end
			}
			spans := doc.splitBySize(start, ch.end)
			if len(spans) == 0 {
				split = append(split, ch)
				continue
			}
			for i, sp := range spans {
				split = append(split, rawTXTChapter{
					title: fmt.Sprintf("%s(%d)", lastTitle, i+1),
					start: sp[0],
					end:   sp[1],
				})
			}
		}
		raw = split
	}

	chapters := make([]*model.Chapter, 0, len(raw))
	for i, ch := range raw {
		chapters = append(chapters, makeTXTChapter(book, i, ch.title, ch.start, ch.end))
	}
	return chapters, utf8.RuneCountInString(doc.decoded), nil
}

// splitBySize splits [start,end) into roughly 10 KB chunks at newline bytes,
// matching Android's analyze() chunking.
func (d *txtDoc) splitBySize(start, end int64) [][2]int64 {
	var spans [][2]int64
	pos := start
	for pos < end {
		rem := end - pos
		if rem <= txtNoTocChunkBytes {
			if rem <= 100 && len(spans) > 0 {
				spans[len(spans)-1][1] = end
			} else {
				spans = append(spans, [2]int64{pos, end})
			}
			break
		}
		target := pos + txtNoTocChunkBytes
		nl := findTXTNewline(d.data, target, end, d.utf16LE, d.utf16BE)
		if nl < 0 {
			// Android takes the rest of the current read buffer when no newline exists.
			if end-pos > txtDetectLimit {
				chunkEnd := pos + txtDetectLimit
				if chunkEnd > end {
					chunkEnd = end
				}
				spans = append(spans, [2]int64{pos, chunkEnd})
				pos = chunkEnd
				continue
			}
			spans = append(spans, [2]int64{pos, end})
			break
		}
		if nl <= pos {
			nl = target
		}
		spans = append(spans, [2]int64{pos, nl})
		if d.utf16LE || d.utf16BE {
			pos = nl + 2
		} else {
			pos = nl
		}
	}
	return spans
}

func findTXTNewline(data []byte, from, end int64, utf16LE, utf16BE bool) int64 {
	if from >= end {
		return -1
	}
	if utf16LE || utf16BE {
		if from%2 != 0 {
			from++
		}
		for i := from; i+1 < end; i += 2 {
			if utf16LE && data[i] == '\n' && data[i+1] == 0 {
				return i
			}
			if utf16BE && data[i] == 0 && data[i+1] == '\n' {
				return i
			}
		}
		return -1
	}
	if idx := bytes.IndexByte(data[from:end], '\n'); idx >= 0 {
		return from + int64(idx)
	}
	return -1
}

func scanRawLine(b []byte, start int64, utf16LE, utf16BE bool) (lineEnd, nextPos int64) {
	n := int64(len(b))
	if utf16LE {
		for i := start; i+1 < n; i += 2 {
			if b[i] == '\n' && b[i+1] == 0 {
				return i, i + 2
			}
		}
		return n, n
	}
	if utf16BE {
		for i := start; i+1 < n; i += 2 {
			if b[i] == 0 && b[i+1] == '\n' {
				return i, i + 2
			}
		}
		return n, n
	}
	if idx := bytes.IndexByte(b[start:], '\n'); idx >= 0 {
		return start + int64(idx), start + int64(idx) + 1
	}
	return n, n
}

// splitTXTBySize is the no-rule chapter splitter used when TocURL is empty.
func splitTXTBySize(data []byte, charsetName string, cs text.Charset, book *model.Book) ([]*model.Chapter, int) {
	doc, err := newTXTDocument(data, charsetName)
	if err != nil {
		return nil, 0
	}
	chs, wc, err := txtChapters(doc, book, "", true)
	if err != nil {
		return nil, 0
	}
	return chs, wc
}

func makeTXTChapter(book *model.Book, idx int, title string, start, end int64) *model.Chapter {
	sum := md5.Sum([]byte(fmt.Sprintf("%s#%d#%s#%d", book.OriginName, idx, title, start)))
	return &model.Chapter{
		BookURL: book.URL,
		URL:     hex.EncodeToString(sum[:8]),
		Title:   title,
		Index:   idx,
		Start:   start,
		End:     end,
	}
}

// ReadTXTChapter reads and decodes a single chapter slice from a local TXT file.
func ReadTXTChapter(book *model.Book, ch *model.Chapter) (string, error) {
	f, err := os.Open(book.URL)
	if err != nil {
		return "", &OpenFileError{Err: err, TXT: true}
	}
	defer f.Close()

	size := ch.End - ch.Start
	if size <= 0 {
		return "", nil
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(f, ch.Start, size), buf); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("读取章节内容失败：%w", err)
	}
	cs, err := text.LookupCharset(book.Charset)
	if err != nil {
		cs = text.UTF8
	}
	raw := strings.ReplaceAll(cs.Decode(buf), "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")

	return normalizeChapterParagraphs(strings.Split(raw, "\n")), nil
}

// normalizeChapterParagraphs cleans extra leading/trailing blank lines and leading indentation
// so the typesetter applies uniform first-line indentation.
func normalizeChapterParagraphs(lines []string) string {
	var out []string
	for _, line := range lines {
		t := strings.TrimSpace(strings.Trim(line, "　\t "))
		if t == "" {
			continue
		}
		out = append(out, t)
	}
	return strings.Join(out, "\n")
}

// ReparseTXTChapters re-splits a local TXT book with its current TocURL and
// SplitLongChapter setting, updates the book and replaces stored chapters.
func ReparseTXTChapters(db *store.Store, book *model.Book) ([]*model.Chapter, error) {
	if book == nil || book.URL == "" {
		return nil, errors.New("无效的本地书籍")
	}
	data, err := os.ReadFile(book.URL)
	if err != nil {
		return nil, &ReadFileError{Err: err}
	}
	if len(data) == 0 {
		return nil, ErrEmptyTXT
	}
	if book.Charset == "" {
		book.Charset = detectTXTCharset(data)
	}
	doc, err := newTXTDocument(data, book.Charset)
	if err != nil {
		return nil, err
	}
	book.Charset = doc.charsetName
	chs, wordCount, err := txtChapters(doc, book, book.TocURL, book.SplitLongChapter())
	if err != nil {
		return nil, err
	}
	book.WordCount = model.FormatWordCount(fmt.Sprintf("%d", wordCount))
	book.TotalChapterNum = len(chs)
	if len(chs) > 0 {
		book.LatestChapterTitle = chs[len(chs)-1].Title
		if book.DurChapterIndex < 0 {
			book.DurChapterIndex = 0
		}
		if book.DurChapterIndex >= len(chs) {
			book.DurChapterIndex = len(chs) - 1
			book.DurChapterPos = 0
		}
		book.DurChapterTitle = chs[book.DurChapterIndex].Title
	} else {
		book.LatestChapterTitle = ""
		book.DurChapterIndex = 0
		book.DurChapterPos = 0
		book.DurChapterTitle = ""
	}
	if db != nil {
		if err := db.SaveBook(book); err != nil {
			return nil, err
		}
		if err := db.ReplaceChapters(book.URL, chs); err != nil {
			return nil, err
		}
	}
	return chs, nil
}
