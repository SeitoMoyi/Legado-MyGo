package typeset

import (
	"sort"
	"unicode"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"
)

// UTF16AtRune converts a chapter rune index to its UTF-16 offset.
func (cl *ChapterLayout) UTF16AtRune(runeIdx int) int {
	if cl == nil || len(cl.u16AtRune) == 0 {
		return 0
	}
	runeIdx = min(max(runeIdx, 0), len(cl.u16AtRune)-1)
	return cl.u16AtRune[runeIdx]
}

// RuneAtUTF16 returns the chapter rune index at UTF-16 offset pos.
func (cl *ChapterLayout) RuneAtUTF16(pos int) int {
	if cl == nil || len(cl.u16AtRune) == 0 {
		return 0
	}
	pos = min(max(pos, 0), cl.u16AtRune[len(cl.u16AtRune)-1])
	i := sort.Search(len(cl.u16AtRune), func(i int) bool { return cl.u16AtRune[i] >= pos })
	if i < len(cl.u16AtRune) && cl.u16AtRune[i] > pos && i > 0 {
		i--
	}
	return min(i, len(cl.u16AtRune)-1)
}

// RuneEndAtUTF16 returns the chapter rune index after UTF-16 offset pos.
func (cl *ChapterLayout) RuneEndAtUTF16(pos int) int {
	if cl == nil || len(cl.u16AtRune) == 0 {
		return 0
	}
	pos = min(max(pos, 0), cl.u16AtRune[len(cl.u16AtRune)-1])
	return sort.Search(len(cl.u16AtRune), func(i int) bool { return cl.u16AtRune[i] >= pos })
}

// TextRange returns the chapter text between UTF-16 offsets start and end.
func TextRange(body string, start, end int) string {
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	var b []rune
	u16 := 0
	for _, r := range body {
		n := utf16.RuneLen(r)
		if u16 >= start && u16+n <= end {
			b = append(b, r)
		}
		u16 += n
		if u16 >= end {
			break
		}
	}
	return string(b)
}

// HitTest maps a point in body coordinates to a UTF-16 offset in the
// chapter. x is relative to the text column's left edge and y relative to
// the top of the lines (the page body top in paged mode, the scroll content
// top in scroll mode). It returns false when there are no body lines.
func (cl *ChapterLayout) HitTest(lines []Line, x, y float32) (int, bool) {
	if cl == nil || len(lines) == 0 {
		return 0, false
	}
	// Find the body line containing y; in a gap between paragraphs keep the
	// line above it, and above the first line take the first.
	var chosen *Line
	for i := range lines {
		l := &lines[i]
		if l.IsTitle || l.IsImage || l.Layout == nil {
			continue
		}
		if y < l.Y {
			if chosen == nil {
				chosen = l
			}
			break
		}
		chosen = l
		if y <= l.Y+l.Height {
			break
		}
	}
	if chosen == nil {
		return 0, false
	}
	if y < chosen.Y {
		// Above the first body line (for example on the chapter title).
		return cl.UTF16AtRune(chosen.ParaRuneStart), true
	}
	if chosen.LineIndex < 0 || chosen.LineIndex >= len(chosen.Layout.Lines) {
		return 0, false
	}
	ln := chosen.Layout.Lines[chosen.LineIndex]
	// Layout coordinates place the shaped paragraph with its chosen line at
	// chosen.Y in body coordinates.
	localY := y - (chosen.Y - ln.Y)
	pos := chosen.Layout.PositionAt(x, localY)
	runeIdx := chosen.ParaRuneStart + chosen.LeadRunes + pos.Index
	runeIdx = min(max(runeIdx, chosen.ParaRuneStart), chosen.ParaRuneEnd)
	return cl.UTF16AtRune(runeIdx), true
}

// SelectionRects returns the rectangles covering the UTF-16 range [start,end)
// on the given lines, in body coordinates (x from the column's left edge,
// y from the top of the lines). Title lines are not part of the chapter body
// and are skipped.
func (cl *ChapterLayout) SelectionRects(lines []Line, start, end int) []ui.Rect {
	if cl == nil || start == end || len(lines) == 0 {
		return nil
	}
	if start > end {
		start, end = end, start
	}
	start = min(max(start, 0), cl.TotalUTF16)
	end = min(max(end, 0), cl.TotalUTF16)
	if start >= end {
		return nil
	}
	sr := cl.RuneAtUTF16(start)
	er := cl.RuneEndAtUTF16(end)
	if sr >= er {
		return nil
	}
	var out []ui.Rect
	for i := range lines {
		l := &lines[i]
		if l.IsTitle || l.IsImage || l.ParaRuneStart < 0 || l.Layout == nil {
			continue
		}
		if l.LineIndex < 0 || l.LineIndex >= len(l.Layout.Lines) {
			continue
		}
		ln := l.Layout.Lines[l.LineIndex]
		base := l.ParaRuneStart + l.LeadRunes
		ls := base + ln.Start
		le := base + ln.End
		a, b := max(ls, sr), min(le, er)
		if a >= b {
			continue
		}
		rects := l.Layout.Selection(a-base, b-base)
		dy := l.Y - ln.Y
		for _, r := range rects {
			out = append(out, ui.Rect{X: r.X, Y: r.Y + dy, W: r.W, H: r.H})
		}
	}
	return out
}

// WordRange returns the UTF-16 range of the word (or single Han character)
// under UTF-16 offset pos. Latin letters, digits, underscores and combining
// marks form a run; Han characters and other symbols are selected one at a
// time, following Android's BreakIterator closely enough for touch selection.
func WordRange(body string, pos int) (start, end int) {
	runes := []rune(body)
	if len(runes) == 0 {
		return 0, 0
	}
	prefix := make([]int, len(runes)+1)
	for i, r := range runes {
		prefix[i+1] = prefix[i] + utf16.RuneLen(r)
	}
	pos = min(max(pos, 0), prefix[len(runes)])
	idx := sort.Search(len(prefix), func(i int) bool { return prefix[i] >= pos })
	if idx > 0 && (idx == len(prefix) || prefix[idx] != pos) {
		idx--
	}
	if idx >= len(runes) {
		idx = len(runes) - 1
	}
	if idx < 0 {
		return 0, 0
	}
	// A caret at the end of a word selects the word before it.
	if idx > 0 && !isWordRune(runes[idx]) && isWordRune(runes[idx-1]) {
		idx--
	}
	r := runes[idx]
	if unicode.Is(unicode.Han, r) {
		return prefix[idx], prefix[idx+1]
	}
	if isWordRune(r) {
		a, b := idx, idx+1
		for a > 0 && isWordRune(runes[a-1]) && !unicode.Is(unicode.Han, runes[a-1]) {
			a--
		}
		for b < len(runes) && isWordRune(runes[b]) && !unicode.Is(unicode.Han, runes[b]) {
			b++
		}
		return prefix[a], prefix[b]
	}
	return prefix[idx], prefix[idx+1]
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_' || r == '\''
}

// HitImage returns the image line containing (x, y) in body coordinates, or nil.
func HitImage(lines []Line, x, y float32) *Line {
	for i := range lines {
		l := &lines[i]
		if !l.IsImage {
			continue
		}
		if x >= l.ImageX && x <= l.ImageX+l.ImageW && y >= l.Y && y <= l.Y+l.ImageH {
			return l
		}
	}
	return nil
}

// HitImage is the ChapterLayout method form of the package HitImage helper.
func (cl *ChapterLayout) HitImage(lines []Line, x, y float32) *Line {
	if cl == nil {
		return nil
	}
	return HitImage(lines, x, y)
}
