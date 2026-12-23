package typeset

import (
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"legado-mygo/core/text"
)

// Sizes of readings (furigana) in ems of the body text.
const (
	rubySize = 0.5
	// rubyRise is how far a reading's baseline is above that of the text: a
	// Chinese character reaches 0.88 above its baseline and one of the
	// reading 0.06 below its own, with a hair between them.
	rubyRise = 0.96
	// rubyLineHeight is the least line height with room for readings between
	// the lines. The whole chapter gets it, so that its lines stay even.
	rubyLineHeight = 1.6
	// How far a reading may stick out over the characters next to its own.
	// Over a Chinese character less, as it would seem to belong to that.
	rubyOverhang    = 0.5
	rubyOverhangHan = 0.25
)

// RubyMark is a reading to draw above a line, its top left corner relative to
// that of the line.
type RubyMark struct {
	Layout *ui.TextLayout
	X, Y   float32
}

// paraRuby takes the readings of the paragraph of runes [start, end) from the
// front of marks and returns them with offsets into it.
func paraRuby(marks *[]text.Ruby, start, end int) []text.Ruby {
	var out []text.Ruby
	for len(*marks) > 0 {
		m := (*marks)[0]
		if m.Start >= end {
			break
		}
		*marks = (*marks)[1:]
		if m.Start >= start && m.End <= end && m.Start < m.End && m.Text != "" {
			m.Start, m.End = m.Start-start, m.End-start
			out = append(out, m)
		}
	}
	return out
}

// ems estimates the width of text: Latin letters take about half an em.
func ems(runes []rune) float32 {
	w := float32(0)
	for _, r := range runes {
		if r < 0x2000 {
			w += 0.5
		} else {
			w++
		}
	}
	return w
}

// rubyShaper shapes the readings of a chapter, in which names come often.
type rubyShaper struct {
	c      Config
	attrs  s.Attr
	shaped map[string]*ui.TextLayout
}

func newRubyShaper(c Config) *rubyShaper {
	weight := s.Regular
	if c.Bold {
		weight = s.Bold
	}
	return &rubyShaper{
		c:      c,
		attrs:  s.Of(s.FontSize(c.FontSize*rubySize), s.Font(c.Font), s.FontWeight(weight), s.LineHeight(1.2)),
		shaped: map[string]*ui.TextLayout{},
	}
}

func (r *rubyShaper) shape(reading string) *ui.TextLayout {
	l, ok := r.shaped[reading]
	if !ok {
		l = ui.ShapeText(reading, r.attrs, 0)
		r.shaped[reading] = l
	}
	return l
}

// room returns the room to add after each rune of a paragraph so that no
// reading runs into the next or too far over the characters beside its own, or
// nil when they all fit.
func (r *rubyShaper) room(para []rune, marks []text.Ruby) []float32 {
	if len(marks) == 0 {
		return nil
	}
	var room []float32
	size := r.c.FontSize
	spacing := r.c.LetterSpacing / size
	prevEnd, prevOver := -1, float32(0)
	for i, m := range marks {
		n := float32(m.End - m.Start)
		width := ems(para[m.Start:m.End]) + spacing*(n-1)
		reading := r.shape(m.Text).Width / size
		// over is how far the reading sticks out on each side, negative
		// where it ends before its characters do.
		over := (reading - width) / 2
		if over < 0 {
			over /= float32(utf8.RuneCountInString(m.Text))
		}
		limit := float32(rubyOverhang)
		if m.Start > 0 && prevEnd != m.Start && unicode.Is(unicode.Han, para[m.Start-1]) ||
			m.End < len(para) && (i+1 == len(marks) || marks[i+1].Start != m.End) && unicode.Is(unicode.Han, para[m.End]) {
			limit = rubyOverhangHan
		}
		fits := min(over, limit)
		if prevEnd >= 0 {
			// Room right after the reading before is its own to use.
			gap := ems(para[prevEnd:m.Start]) + spacing*float32(m.Start-prevEnd+1)
			fits = min(fits, gap-prevOver)
		}
		if over-fits > 0.03 { // less than a pixel is rounding
			if room == nil {
				room = make([]float32, len(para))
			}
			for k := m.Start; k < m.End; k++ {
				room[k] = 2 * (over - fits) / n * size
			}
			over = fits
		}
		prevEnd, prevOver = m.End, over
	}
	return room
}

// above returns the readings of a paragraph that are above line i of it. One
// whose characters the line's end parts is parted with them.
func (r *rubyShaper) above(para *ui.TextLayout, i int, marks []text.Ruby) []RubyMark {
	var out []RubyMark
	ln := &para.Lines[i]
	for _, m := range marks {
		a, b := max(m.Start, ln.Start), min(m.End, ln.End)
		if a >= b {
			continue
		}
		reading := []rune(m.Text)
		if n := m.End - m.Start; b-a < n {
			reading = reading[len(reading)*(a-m.Start)/n : len(reading)*(b-m.Start)/n]
			if len(reading) == 0 {
				continue
			}
		}
		rects := para.Selection(a, b)
		if len(rects) == 0 {
			continue
		}
		left, right := rects[0].X, rects[0].X+rects[0].W
		for _, rc := range rects[1:] {
			left, right = min(left, rc.X), max(right, rc.X+rc.W)
		}
		width := right - left - r.c.LetterSpacing
		l := r.shape(string(reading))
		x := left + (width-l.Width)/2
		if gap := (width - l.Width) / float32(len(reading)); gap > 0.5 && len(reading) > 1 {
			// Spread over all of its characters, with half a gap at the ends.
			l = ui.ShapeText(string(reading), s.Of(r.attrs, s.LetterSpacing(gap)), 0)
			x = left + gap/2
		} else {
			// Not further over the edge than over a character beside it.
			edge := r.c.FontSize * rubyOverhangHan
			x = max(min(x, r.c.Width+edge-l.Width), -edge)
		}
		if len(l.Lines) == 0 {
			continue
		}
		out = append(out, RubyMark{Layout: l, X: x, Y: ln.Baseline - ln.Y - r.c.FontSize*rubyRise - l.Lines[0].Baseline})
	}
	return out
}
