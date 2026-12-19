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
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/gogs/chardet"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

const (
	txtDetectLimit     = 512 * 1024
	txtNoTocChunkBytes = 10 * 1024
)

// DefaultTxtTocRules are the enabled chapter-heading patterns from CCSSNE/legado's
// defaultData/txtTocRule.json.
var DefaultTxtTocRules = []struct {
	Name string
	Rule string
}{
	{
		Name: "目录",
		Rule: `(?m)^[ 　\t]{0,4}(?:序章|楔子|正文(?!完|结)|终章|后记|尾声|番外|第\s{0,4}[\d〇零一二两三四五六七八九十百千万壹贰叁肆伍陆柒捌玖拾佰仟]+?\s{0,4}(?:章|节(?!课)|卷|集(?![合和])|部(?![分赛游])|篇(?!张))).{0,30}$`,
	},
	{
		Name: "数字 分隔符 标题名称",
		Rule: `(?m)^[ 　\t]{0,4}\d{1,5}[:：,.， 、_—\-].{1,30}$`,
	},
	{
		Name: "大写数字 分隔符 标题名称",
		Rule: `(?m)^[ 　\t]{0,4}(?:序章|楔子|正文(?!完|结)|终章|后记|尾声|番外|[零一二两三四五六七八九十百千万壹贰叁肆伍陆柒捌玖拾佰仟]{1,8}章?)[ 、_—\-].{1,30}$`,
	},
	{
		Name: "正文 标题/序号",
		Rule: `(?m)^[ 　\t]{0,4}正文[ 　]{1,4}.{0,20}$`,
	},
	{
		Name: "Chapter/Section/Part/Episode 序号 标题",
		Rule: `(?m)^[ 　\t]{0,4}(?:[Cc]hapter|[Ss]ection|[Pp]art|ＰＡＲＴ|[Nn][oO][.、]|[Ee]pisode|(?:内容|文章)?简介|文案|前言|序章|楔子|正文(?!完|结)|终章|后记|尾声|番外)\s{0,4}\d{1,4}.{0,30}$`,
	},
	{
		Name: "特殊符号 序号 标题",
		Rule: `(?m)^[ 　\t]{0,4}[【〔〖「『〈［\[](?:第|[Cc]hapter)[\d零一二两三四五六七八九十百千万壹贰叁肆伍陆柒捌玖拾佰仟]{1,10}[章节].{0,20}$`,
	},
}

var (
	tocRulesOnce sync.Once
	tocRulesComp []*jre.Regex
)

func compiledTocRules() []*jre.Regex {
	tocRulesOnce.Do(func() {
		for _, r := range DefaultTxtTocRules {
			if re, err := jre.CompileRegex(r.Rule); err == nil {
				tocRulesComp = append(tocRulesComp, re)
			}
		}
	})
	return tocRulesComp
}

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
			// Leading byte at n-i: check if full rune fits.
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

// ParseTXT parses a local TXT file, detecting charset and splitting chapters.
func ParseTXT(path string) (*model.Book, []*model.Chapter, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("读取 TXT 文件失败：%w", err)
	}
	if len(data) == 0 {
		return nil, nil, errors.New("TXT 文件为空")
	}

	sample := data
	if len(sample) > txtDetectLimit {
		sample = sample[:txtDetectLimit]
	}
	charsetName := DetectTXTCharset(sample)
	cs, err := text.LookupCharset(charsetName)
	if err != nil {
		charsetName = "UTF-8"
		cs = text.UTF8
	}

	book := &model.Book{
		URL:        path,
		Origin:     model.LocalOrigin,
		OriginName: filepath.Base(path),
		Name:       cleanBookName(path),
		Author:     "本地书籍",
		Charset:    charsetName,
		Type:       model.BookText | model.BookLocal,
		CanUpdate:  false,
	}

	// Pick best matching rule on the decoded prefix.
	sampleBytes := stripBOMForCharset(sample, charsetName)
	sampleText := strings.ReplaceAll(cs.Decode(sampleBytes), "\r\n", "\n")
	ruleIdx := pickBestTocRule(sampleText)

	var chapters []*model.Chapter
	var wordCount int
	if ruleIdx >= 0 {
		book.TocURL = DefaultTxtTocRules[ruleIdx].Rule
		chapters, wordCount = splitTXTByRule(data, charsetName, cs, compiledTocRules()[ruleIdx], book)
	}
	if len(chapters) == 0 {
		chapters, wordCount = splitTXTBySize(data, charsetName, cs, book)
	}
	book.WordCount = model.FormatWordCount(fmt.Sprintf("%d", wordCount))
	return book, chapters, nil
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
	switch strings.ToUpper(charsetName) {
	case "UTF-8":
		if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
			return 3
		}
	case "UTF-16LE":
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
			return 2
		}
	case "UTF-16BE":
		if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
			return 2
		}
	}
	return 0
}

func pickBestTocRule(sampleText string) int {
	rules := compiledTocRules()
	bestIdx := -1
	bestCount := 0
	for i, re := range rules {
		matches, err := re.FindAll(sampleText)
		if err != nil {
			continue
		}
		if len(matches) > bestCount {
			bestCount = len(matches)
			bestIdx = i
		}
	}
	return bestIdx
}

type txtMatch struct {
	byteStart int64
	title     string
}

func splitTXTByRule(data []byte, charsetName string, cs text.Charset, re *jre.Regex, book *model.Book) ([]*model.Chapter, int) {
	baseOff := bomLength(data, charsetName)
	body := data[baseOff:]

	// Split line by line in raw bytes so byte offsets stay exact for every charset (UTF-8, GBK, UTF-16).
	var matches []txtMatch
	var wordCount int

	isUTF16LE := strings.EqualFold(charsetName, "UTF-16LE")
	isUTF16BE := strings.EqualFold(charsetName, "UTF-16BE")

	var pos int64
	for pos < int64(len(body)) {
		lineStart := pos
		lineEnd, nextPos := scanRawLine(body, pos, isUTF16LE, isUTF16BE)
		lineText := strings.TrimRight(cs.Decode(body[lineStart:lineEnd]), "\r\n")
		wordCount += utf8.RuneCountInString(lineText)
		if trimmed := strings.TrimSpace(lineText); trimmed != "" {
			if m, err := re.Find(lineText); err == nil && m != nil {
				matches = append(matches, txtMatch{
					byteStart: baseOff + lineStart,
					title:     strings.TrimSpace(m.Group(0)),
				})
			}
		}
		pos = nextPos
	}

	if len(matches) == 0 {
		return nil, wordCount
	}

	var chapters []*model.Chapter
	// If there is non-whitespace prologue content before the first matched chapter heading, keep it as "前言".
	if matches[0].byteStart > baseOff {
		pre := strings.TrimSpace(cs.Decode(data[baseOff:matches[0].byteStart]))
		if pre != "" {
			chapters = append(chapters, makeTXTChapter(book, len(chapters), "前言", baseOff, matches[0].byteStart))
		}
	}
	for i, m := range matches {
		end := int64(len(data))
		if i+1 < len(matches) {
			end = matches[i+1].byteStart
		}
		chapters = append(chapters, makeTXTChapter(book, len(chapters), m.title, m.byteStart, end))
	}
	return chapters, wordCount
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

func splitTXTBySize(data []byte, charsetName string, cs text.Charset, book *model.Book) ([]*model.Chapter, int) {
	baseOff := bomLength(data, charsetName)
	isUTF16LE := strings.EqualFold(charsetName, "UTF-16LE")
	isUTF16BE := strings.EqualFold(charsetName, "UTF-16BE")

	var chapters []*model.Chapter
	var wordCount int
	pos := baseOff
	n := int64(len(data))
	for pos < n {
		target := pos + txtNoTocChunkBytes
		if target >= n {
			target = n
		} else {
			// Advance to end of current line so we never split mid-character or mid-paragraph.
			_, next := scanRawLine(data, target, isUTF16LE, isUTF16BE)
			target = next
		}
		chunk := cs.Decode(data[pos:target])
		wordCount += utf8.RuneCountInString(chunk)
		title := fmt.Sprintf("第%d章", len(chapters)+1)
		chapters = append(chapters, makeTXTChapter(book, len(chapters), title, pos, target))
		pos = target
	}
	return chapters, wordCount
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
		return "", fmt.Errorf("打开本地 TXT 失败：%w", err)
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

	// Strip the leading title line if it matches the chapter title.
	lines := strings.Split(raw, "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == strings.TrimSpace(ch.Title) {
		lines = lines[1:]
	}
	return normalizeChapterParagraphs(lines), nil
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
