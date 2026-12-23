package text

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ImageTag is one <img ...> tag in a chapter text.
type ImageTag struct {
	// Start and End are byte offsets of the whole tag in the source string.
	Start, End int
	Src, Alt   string
}

type imageSpan struct {
	start, end int
	closed     bool
	src, alt   string
}

func isHTMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func foldByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func imgTagAt(s string, i int) bool {
	if i+4 > len(s) || s[i] != '<' || foldByte(s[i+1]) != 'i' || foldByte(s[i+2]) != 'm' || foldByte(s[i+3]) != 'g' {
		return false
	}
	if i+4 == len(s) {
		return true
	}
	switch s[i+4] {
	case ' ', '\t', '\n', '\r', '\f', '/', '>':
		return true
	}
	return false
}

func hasImgPrefix(s string) bool {
	for i := 0; i+4 <= len(s); i++ {
		if s[i] == '<' && imgTagAt(s, i) {
			return true
		}
	}
	return false
}

// parseImgAt parses the tag starting at s[start] == '<'. Closed reports a
// terminating '>'; open tags end at len(s) so callers can strip fragments.
func parseImgAt(s string, start int) (imageSpan, int) {
	sp := imageSpan{start: start}
	i := start + 4
	end := len(s)
	for i < end {
		for i < end && (isHTMLSpace(s[i]) || s[i] == '/') {
			i++
		}
		if i >= end {
			break
		}
		if s[i] == '>' {
			sp.end = i + 1
			sp.closed = true
			break
		}
		nameStart := i
		for i < end && !isHTMLSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		if i == nameStart {
			i++
			continue
		}
		name := strings.ToLower(s[nameStart:i])
		for i < end && isHTMLSpace(s[i]) {
			i++
		}
		if i >= end || s[i] != '=' {
			if i < end && s[i] == '>' {
				sp.end = i + 1
				sp.closed = true
				break
			}
			continue
		}
		i++
		for i < end && isHTMLSpace(s[i]) {
			i++
		}
		if i >= end {
			break
		}
		val := ""
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			i++
			valStart := i
			closedQuote := false
			inOptions, depth, inStr, esc := false, 0, false, false
			for i < end {
				c := s[i]
				if inOptions {
					if esc {
						esc = false
					} else if inStr {
						switch c {
						case '\\':
							esc = true
						case '"':
							inStr = false
						}
					} else {
						switch c {
						case '"':
							inStr = true
						case '{':
							depth++
						case '}':
							depth--
							if depth == 0 {
								inOptions = false
							}
						}
					}
					i++
					continue
				}
				if c == q {
					val = s[valStart:i]
					i++
					closedQuote = true
					break
				}
				if c == ',' {
					j := i + 1
					for j < end && isHTMLSpace(s[j]) {
						j++
					}
					if j < end && s[j] == '{' {
						inOptions, depth = true, 1
						i = j + 1
						continue
					}
				}
				i++
			}
			if !closedQuote {
				sp.end = len(s)
				return sp, sp.end
			}
		} else {
			valStart := i
			for i < end && !isHTMLSpace(s[i]) && s[i] != '>' {
				i++
			}
			val = s[valStart:i]
		}
		val = html.UnescapeString(val)
		switch name {
		case "src":
			sp.src = val
		case "data-src":
			if sp.src == "" {
				sp.src = val
			}
		case "alt":
			sp.alt = val
		}
	}
	if !sp.closed {
		sp.end = len(s)
	}
	return sp, sp.end
}

func scanImageSpans(s string) []imageSpan {
	if !hasImgPrefix(s) {
		return nil
	}
	var out []imageSpan
	for i := 0; i+4 <= len(s); i++ {
		if !imgTagAt(s, i) {
			continue
		}
		sp, next := parseImgAt(s, i)
		if sp.end <= i {
			break
		}
		out = append(out, sp)
		i = next - 1
	}
	return out
}

// FindImageTags finds all closed <img> tags in s with their raw src (including
// any ,{...} options) and alt text.
func FindImageTags(s string) []ImageTag {
	var out []ImageTag
	for _, sp := range scanImageSpans(s) {
		if sp.closed {
			out = append(out, ImageTag{Start: sp.start, End: sp.end, Src: strings.TrimSpace(sp.src), Alt: strings.TrimSpace(sp.alt)})
		}
	}
	return out
}

// ImageSrcs returns the non-empty image addresses in order, without repeats.
func ImageSrcs(s string) []string {
	tags := FindImageTags(s)
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(tags))
	var out []string
	for _, t := range tags {
		if t.Src != "" && !seen[t.Src] {
			seen[t.Src] = true
			out = append(out, t.Src)
		}
	}
	return out
}

// SingleImageTag parses a standalone <img src="..." alt="..."> marker line.
func SingleImageTag(line string) (src, alt string, ok bool) {
	t := strings.TrimSpace(line)
	if len(t) < 5 || t[len(t)-1] != '>' || !strings.EqualFold(t[:4], "<img") {
		return "", "", false
	}
	sep := t[4]
	if sep != ' ' && sep != '\t' && sep != '\n' && sep != '\r' && sep != '/' {
		return "", "", false
	}
	sp, next := parseImgAt(t, 0)
	if !sp.closed || next != len(t) {
		return "", "", false
	}
	src = strings.TrimSpace(sp.src)
	if src == "" {
		return "", "", false
	}
	return src, strings.TrimSpace(sp.alt), true
}

// MapOutsideImages runs fn on every stretch of text outside <img> tags and
// leaves tags (including an unclosed trailing <img fragment) byte-identical.
func MapOutsideImages(s string, fn func(string) string) string {
	spans := scanImageSpans(s)
	if len(spans) == 0 {
		return fn(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	pos := 0
	for _, sp := range spans {
		if sp.start > pos {
			b.WriteString(fn(s[pos:sp.start]))
		}
		b.WriteString(s[sp.start:sp.end])
		pos = sp.end
	}
	if pos < len(s) {
		b.WriteString(fn(s[pos:]))
	}
	return b.String()
}

// StripImages removes <img> tags and returns the stripped text with, for each
// rune of it, the rune index it came from in s (nil map when nothing changed).
// Lines left holding only spaces after a tag is removed are dropped.
func StripImages(s string) (string, []int) {
	spans := scanImageSpans(s)
	if len(spans) == 0 {
		return s, nil
	}
	runes := []rune(s)
	if len(runes) == 0 {
		return "", nil
	}
	runeAtByte := make([]int, len(s)+1)
	for r, b := 0, 0; r < len(runes); r++ {
		sz := utf8.RuneLen(runes[r])
		for i := 0; i < sz; i++ {
			runeAtByte[b+i] = r
		}
		b += sz
	}
	runeAtByte[len(s)] = len(runes)

	type spanR struct{ a, b int }
	sr := make([]spanR, len(spans))
	for i, sp := range spans {
		sr[i] = spanR{runeAtByte[sp.start], runeAtByte[min(sp.end, len(s))]}
	}

	type keptLine struct {
		idx  []int
		nl   int
		text string
	}
	var lines []keptLine
	spIdx := 0
	for pos := 0; pos < len(runes); {
		nl := -1
		for k := pos; k < len(runes); k++ {
			if runes[k] == '\n' {
				nl = k
				break
			}
		}
		lineEnd := len(runes)
		next := len(runes)
		if nl >= 0 {
			lineEnd = nl
			next = nl + 1
		}
		for spIdx < len(sr) && sr[spIdx].b <= pos {
			spIdx++
		}
		var kept []int
		var txtRunes []rune
		cur := pos
		touched := false
		for j := spIdx; j < len(sr) && sr[j].a < lineEnd; j++ {
			a, b := max(sr[j].a, pos), min(sr[j].b, lineEnd)
			if a < b {
				touched = true
			}
			for cur < a {
				kept = append(kept, cur)
				txtRunes = append(txtRunes, runes[cur])
				cur++
			}
			if cur < b {
				cur = b
			}
		}
		for cur < lineEnd {
			kept = append(kept, cur)
			txtRunes = append(txtRunes, runes[cur])
			cur++
		}
		if !(touched && strings.TrimSpace(string(txtRunes)) == "") {
			lines = append(lines, keptLine{idx: kept, nl: nl, text: string(txtRunes)})
		}
		pos = next
	}

	var b strings.Builder
	orig := make([]int, 0, len(runes))
	for i, kl := range lines {
		if i > 0 {
			b.WriteByte('\n')
			orig = append(orig, lines[i-1].nl)
		}
		b.WriteString(kl.text)
		orig = append(orig, kl.idx...)
	}
	untrimmed := b.String()
	out := strings.TrimSpace(untrimmed)
	untrimmedRunes := []rune(untrimmed)
	trimmedRunes := []rune(out)
	left := 0
	for left < len(untrimmedRunes) && unicode.IsSpace(untrimmedRunes[left]) {
		left++
	}
	if left+len(trimmedRunes) <= len(orig) {
		return out, orig[left : left+len(trimmedRunes)]
	}
	return out, orig
}

// StripImageTags removes <img> tags, leaving clean text for copying, search
// and bookmarks. Text without image tags is returned unchanged.
func StripImageTags(s string) string {
	out, _ := StripImages(s)
	return out
}
