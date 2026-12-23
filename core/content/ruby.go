package content

import (
	"strings"
	"unicode/utf8"

	"legado-mygo/core/text"
)

// rubyContext is how many characters on a side tell where a reading belongs.
const rubyContext = 8

// moveRuby finds the places of readings again after the text around them was
// changed by replace rules, the conversion or the removal of a title. Each is
// looked for with its surroundings, in order. One whose surroundings changed
// on both sides is dropped: no reading is better than a wrong one.
func moveRuby(before, after string, marks []text.Ruby, convert func(string) string) []text.Ruby {
	if len(marks) == 0 || before == after {
		return marks
	}
	old := []rune(before)
	var out []text.Ruby
	at, runes := 0, 0 // where the last one found ends in after
	for _, m := range marks {
		left := string(old[max(m.Start-rubyContext, 0):m.Start])
		base := string(old[m.Start:m.End])
		right := string(old[m.End:min(m.End+rubyContext, len(old))])
		start, end := findRuby(after, at, left, base, right)
		if start < 0 {
			start, end = findRuby(after, at, convert(left), convert(base), convert(right))
		}
		if start < 0 {
			continue
		}
		s := runes + utf8.RuneCountInString(after[at:start])
		runes = s + utf8.RuneCountInString(after[start:end])
		at = end
		out = append(out, text.Ruby{Start: s, End: runes, Text: m.Text})
	}
	return out
}

// findRuby returns the byte range of base in s from offset from on, with both
// surroundings or else one of them.
func findRuby(s string, from int, left, base, right string) (start, end int) {
	for _, c := range [][2]string{{left, right}, {left, ""}, {"", right}} {
		if utf8.RuneCountInString(c[0])+utf8.RuneCountInString(c[1]) < rubyContext/2 {
			continue
		}
		lo := max(from-len(c[0]), 0)
		if i := strings.Index(s[lo:], c[0]+base+c[1]); i >= 0 {
			start = lo + i + len(c[0])
			return start, start + len(base)
		}
	}
	return -1, -1
}
