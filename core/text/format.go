package text

import (
	"strconv"
	"strings"

	"github.com/longbridgeapp/opencc"
	"sync"

	"legado-mygo/core/jre"
)

var (
	nbsp      = jre.MustRegex(`(&nbsp;)+`)
	esp       = jre.MustRegex(`(&ensp;|&emsp;)`)
	noPrint   = jre.MustRegex("(&thinsp;|&zwnj;|&zwj;|\u2009|\u200C|\u200D)")
	wrapHTML  = jre.MustRegex(`</?(?:div|p|br|hr|h\d|article|dd|dl)[^>]*>`)
	comment   = jre.MustRegex(`<!--[^>]*-->`)
	notImage  = jre.MustRegex(`</?(?!img)[a-zA-Z]+(?=[ >])[^<>]*>`)
	otherHTML = jre.MustRegex(`</?[a-zA-Z]+(?=[ >])[^<>]*>`)
	image     = jre.MustRegex(`(?i)<img[^>]*\ssrc\s*=\s*['"]([^'"{>]*\{(?:[^{}]|\{[^}>]+\})+\})['"][^>]*>|<img[^>]*\s(?:data-src|src)\s*=\s*['"]([^'">]+)['"][^>]*>|<img[^>]*\sdata-[^=>]*=\s*['"]([^'">]*)['"][^>]*>`)
	indent1   = jre.MustRegex(`\s*\n+\s*`)
	indent2   = jre.MustRegex(`^[\n\s]+`)
	tail      = jre.MustRegex(`[\n\s]+$`)

	// OptionStart finds the "," in front of the JSON options of an address.
	OptionStart = jre.MustRegex(`\s*,\s*(?=\{)`)
)

// FormatHTML turns markup into paragraphs that start with two wide spaces.
func FormatHTML(s string) string { return format(s, otherHTML) }

func format(s string, other *jre.Regex) string {
	for _, r := range []struct {
		re *jre.Regex
		to string
	}{
		{nbsp, " "}, {esp, " "}, {noPrint, ""}, {wrapHTML, "\n"}, {comment, ""}, {other, ""},
		{indent1, "\n　　"}, {indent2, "　　"}, {tail, ""},
	} {
		s = r.re.MustReplace(s, r.to)
	}
	return s
}

// FormatKeepImages does the same but keeps images, with full addresses.
func FormatKeepImages(s string, base *jre.URL) string {
	s = format(s, notImage)
	return image.ReplaceFunc(s, func(m *jre.Match) string {
		src, param := "", ""
		switch {
		case m.Groups[1].OK:
			src, param = SplitOption(m.Group(1))
			if param != "" {
				param = "," + param
			}
		case m.Groups[2].OK:
			src = m.Group(2)
		default:
			src = m.Group(3)
		}
		return `<img src="` + ResolveURL(base, src) + param + `">`
	})
}

// SplitOption cuts "address,{json}" into its two parts.
func SplitOption(s string) (address, option string) {
	m, err := OptionStart.Find(s)
	if err != nil || m == nil {
		return s, ""
	}
	return s[:m.Start], s[m.End:]
}

var (
	bookName   = jre.MustRegex(`\s+作\s*者.*|\s+\S+\s+著`)
	bookAuthor = jre.MustRegex(`^\s*作\s*者[:：\s]+|\s+著`)
	titleNum   = jre.MustRegex(`(第)(.+?)(章)`)
	isFalse    = jre.MustRegex(`(?i)^(false|no|not|0)$`)
)

// BookName cleans the name of a book, BookAuthor that of its author.
func BookName(s string) string   { return jre.Trim(bookName.MustReplace(s, "")) }
func BookAuthor(s string) string { return jre.Trim(bookAuthor.MustReplace(s, "")) }

// IsTrue reads a rule result as yes or no.
func IsTrue(s string) bool {
	if jre.IsBlank(s) || s == "null" {
		return false
	}
	return !isFalse.Matches(jre.TrimSpace(s))
}

func enclosed(s, open, close string) bool {
	s = jre.TrimSpace(s)
	return strings.HasPrefix(s, open) && strings.HasSuffix(s, close)
}

// These look only at the first and last character.
func IsJSONObject(s string) bool { return enclosed(s, "{", "}") }
func IsJSONArray(s string) bool  { return enclosed(s, "[", "]") }
func IsJSON(s string) bool       { return IsJSONObject(s) || IsJSONArray(s) }
func IsXML(s string) bool        { return enclosed(s, "<", ">") }

var digits = map[rune]int{'两': 2, '百': 100, '佰': 100, '千': 1000, '仟': 1000, '万': 10000, '亿': 100000000}

func init() {
	for _, s := range []string{"零一二三四五六七八九十", "〇壹贰叁肆伍陆柒捌玖拾"} {
		for i, r := range []rune(s) {
			digits[r] = i
		}
	}
}

// ToHalfWidth turns full-width letters, digits and spaces into plain ones.
func ToHalfWidth(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x3000 {
			return ' '
		}
		if r >= 65281 && r <= 65374 {
			return r - 65248
		}
		return r
	}, s)
}

// ParseNumber reads a number written with digits or in Chinese; -1 if it is
// neither.
func ParseNumber(s string) int {
	s = strings.Join(strings.FieldsFunc(ToHalfWidth(s), func(r rune) bool {
		return r == ' ' || r >= 9 && r <= 13
	}), "")
	if n, err := strconv.ParseInt(s, 10, 32); err == nil {
		return int(n)
	}
	return chineseNumber([]rune(s))
}

func chineseNumber(cn []rune) int {
	var result, tmp, billion int32
	for i, r := range cn {
		v, ok := digits[r]
		if !ok {
			return -1
		}
		n := int32(v)
		switch {
		case n == 100000000:
			result = (result + tmp) * n
			billion = billion*100000000 + result
			result, tmp = 0, 0
		case n == 10000:
			result = (result + tmp) * n
			tmp = 0
		case n >= 10:
			if tmp == 0 {
				tmp = 1
			}
			result += n * tmp
			tmp = 0
		case i >= 2 && i == len(cn)-1 && digits[cn[i-1]] > 10:
			tmp = n * int32(digits[cn[i-1]]) / 10
		default:
			tmp = tmp*10 + n
		}
	}
	return int(result + tmp + billion)
}

// NumberChapter writes the number in "第十二章" with digits.
func NumberChapter(s string) string {
	m, err := titleNum.Find(s)
	if err != nil || m == nil {
		return s
	}
	return m.Group(1) + strconv.Itoa(ParseNumber(m.Group(2))) + m.Group(3)
}

func converter(name string) func() *opencc.OpenCC {
	return sync.OnceValue(func() *opencc.OpenCC {
		c, _ := opencc.New(name)
		return c
	})
}

var t2s, s2t = converter("t2s"), converter("s2t")

func convert(c *opencc.OpenCC, s string) string {
	if c == nil {
		return s
	}
	out, err := c.Convert(s)
	if err != nil {
		return s
	}
	return out
}

// ToSimplified and ToTraditional convert between the Chinese scripts.
func ToSimplified(s string) string  { return convert(t2s(), s) }
func ToTraditional(s string) string { return convert(s2t(), s) }
