package text

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Ruby is a reading printed above some characters, such as なぎ above 凪.
// Start and End are rune offsets into the text it belongs to.
type Ruby struct {
	Start, End int
	Text       string
}

// Unicode's own marks for a reading inside plain text: before the characters,
// between them and the reading, and after it.
const (
	rubyOpen  = "\uFFF9"
	rubyMid   = "\uFFFA"
	rubyClose = "\uFFFB"
)

var rubyMarks = regexp.MustCompile(`\x{FFF9}([^\x{FFF9}-\x{FFFB}\n]+)\x{FFFA}([^\x{FFF9}-\x{FFFB}\n]+)\x{FFFB}`)

// MarkRuby returns base carrying its reading, for SplitRuby to take apart.
func MarkRuby(base, reading string) string {
	if strings.TrimSpace(base) == "" || strings.TrimSpace(reading) == "" {
		return base
	}
	return rubyOpen + base + rubyMid + reading + rubyClose
}

// SplitRuby separates a text from the readings MarkRuby put in it.
func SplitRuby(s string) (string, []Ruby) {
	if !strings.Contains(s, rubyOpen) {
		return s, nil
	}
	var (
		out   strings.Builder
		marks []Ruby
		runes int
		last  int
	)
	out.Grow(len(s))
	for _, m := range rubyMarks.FindAllStringSubmatchIndex(s, -1) {
		before, base := s[last:m[0]], s[m[2]:m[3]]
		out.WriteString(before)
		out.WriteString(base)
		start := runes + utf8.RuneCountInString(before)
		runes = start + utf8.RuneCountInString(base)
		marks = append(marks, Ruby{Start: start, End: runes, Text: s[m[4]:m[5]]})
		last = m[1]
	}
	out.WriteString(s[last:])
	return out.String(), marks
}
