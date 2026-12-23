// Package typeset handles Chinese chapter typesetting, pagination, continuous scroll
// layout, and UTF-16 reading position mapping on top of MyGo's text engine.
package typeset

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"legado-mygo/core/text"
)

// Config controls how a chapter is shaped and laid out.
type Config struct {
	Width         float32 // body text width in DIPs
	Height        float32 // body text height per page in DIPs
	FontSize      float32 // body font size in DIPs
	LineHeight    float32 // line height multiplier (e.g. 1.7)
	ParaGap       float32 // extra vertical gap between paragraphs in DIPs
	IndentChars   float32 // first-line indent in ems (typically 2)
	Font          string  // font fallback chain
	Bold          bool    // use a bold body font instead of regular
	LetterSpacing float32 // extra spacing between characters in DIPs
	SplitDash     bool    // keep characters the font fuses, such as "——", in separate spans (Android workaround)
	// Ruby are the readings to print above the body's characters.
	Ruby []text.Ruby
	// ImageSize reports the natural pixel size of an image source. When it is
	// nil or returns false, the layout uses a default placeholder box.
	ImageSize func(src string) (w, h int, ok bool)
}

// Line represents a single shaped visual line either on a Page or in Continuous Scroll.
type Line struct {
	Layout    *ui.TextLayout
	LineIndex int
	Y         float32 // top offset within page (paged) or chapter (scroll)
	Height    float32
	IsTitle   bool
	// Image lines represent a standalone image marker paragraph. They have no
	// TextLayout; ImageX/ImageW/ImageH are relative to the body column/page.
	IsImage    bool
	ImageSrc   string
	ImageAlt   string
	ImageX     float32
	ImageW     float32
	ImageH     float32
	StartRune  int
	EndRune    int
	StartUTF16 int
	EndUTF16   int
	ParaFirst  bool
	ParaLast   bool

	// Paragraph mapping for hit testing and selection. ParaRuneStart is the
	// chapter rune offset of the paragraph's first rune (before any stripped
	// leading spaces), LeadRunes how many of those were not shaped, and
	// ParaRuneEnd the rune offset after the paragraph's last rune. Title lines
	// have ParaRuneStart -1.
	ParaRuneStart int
	ParaRuneEnd   int
	LeadRunes     int

	// Ruby are the readings above the line's characters.
	Ruby []RubyMark
}

// Page is one screenful of lines in paginated mode.
type Page struct {
	Lines      []Line
	StartRune  int
	EndRune    int
	StartUTF16 int
	EndUTF16   int
}

// ChapterLayout holds both paginated pages and continuous scroll lines for a chapter.
type ChapterLayout struct {
	Title       string
	Body        string
	Config      Config
	Pages       []Page
	ScrollLines []Line
	TotalHeight float32
	TotalRunes  int
	TotalUTF16  int

	// u16AtRune maps a chapter rune index to its UTF-16 offset. It has one
	// entry per rune plus the total, so u16AtRune[r] is the offset before rune r.
	u16AtRune []int
}

// UTF16Len returns the number of UTF-16 code units in str.
func UTF16Len(str string) int {
	n := 0
	for _, r := range str {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// fuses reports whether Noto Serif CJK draws two characters as one glyph,
// even with its optional ligatures off: a run of either dash, and the two
// halves of the vertical kana repeat mark.
func fuses(a, b rune) bool {
	switch b {
	case '—', '―': // U+2014, U+2015
		return a == b
	case '〵':
		return a == '〳' || a == '〴'
	}
	return false
}

// BuildSpans prepares spans for one paragraph. When splitDash is true, no span
// holds two characters the font fuses (see fuses): MyGo on Android measures
// them together but draws them one by one, which puts the second on top of the
// character after it. widen, when not nil, holds for each rune the room to add
// after it for the readings above (see rubyShaper.room). Rune and UTF-16 offsets
// remain identical.
//
// MyGo joins neighbouring spans of the same style again, so every other
// character of a fused run gets a letter spacing a hair above the text's own.
func BuildSpans(para string, splitDash bool, letterSpacing float32, widen []float32) []ui.Span {
	if !splitDash && widen == nil {
		return []ui.Span{{Text: para}}
	}
	var out []ui.Span
	start, apart, room := 0, false, float32(0)
	flush := func(end int) {
		if end == start && para != "" {
			return
		}
		sp := ui.Span{Text: para[start:end]}
		spacing := letterSpacing + room
		if apart {
			spacing += 0.001
		}
		if spacing != letterSpacing {
			sp.Style = s.LetterSpacing(spacing)
		}
		out = append(out, sp)
		start = end
	}
	var last rune
	n := 0
	for i, r := range para {
		nextApart := splitDash && fuses(last, r) && !apart
		nextRoom := float32(0)
		if widen != nil {
			nextRoom = widen[n]
		}
		if nextApart != apart || nextRoom != room {
			flush(i)
			apart, room = nextApart, nextRoom
		}
		last = r
		n++
	}
	flush(len(para))
	return out
}

// ParseImageTag parses a standalone <img src="..." alt="..."> marker line.
func ParseImageTag(line string) (src, alt string, ok bool) {
	t := strings.TrimSpace(line)
	if len(t) < 5 || t[len(t)-1] != '>' || !strings.EqualFold(t[:4], "<img") {
		return "", "", false
	}
	sep := t[4]
	if sep != ' ' && sep != '\t' && sep != '\n' && sep != '\r' && sep != '/' {
		return "", "", false
	}
	i := 4
	end := len(t) - 1
	for i < end {
		for i < end && (t[i] == ' ' || t[i] == '\t' || t[i] == '\n' || t[i] == '\r' || t[i] == '/') {
			i++
		}
		if i >= end {
			break
		}
		nameStart := i
		for i < end && t[i] != '=' && t[i] != ' ' && t[i] != '\t' && t[i] != '\n' && t[i] != '\r' && t[i] != '/' {
			i++
		}
		name := strings.ToLower(t[nameStart:i])
		if name == "" {
			i++
			continue
		}
		for i < end && (t[i] == ' ' || t[i] == '\t' || t[i] == '\n' || t[i] == '\r') {
			i++
		}
		val := ""
		if i < end && t[i] == '=' {
			i++
			for i < end && (t[i] == ' ' || t[i] == '\t' || t[i] == '\n' || t[i] == '\r') {
				i++
			}
			if i >= end {
				return "", "", false
			}
			if t[i] == '"' || t[i] == '\'' {
				q := t[i]
				i++
				valStart := i
				for i < end && t[i] != q {
					i++
				}
				if i >= end {
					return "", "", false
				}
				val = t[valStart:i]
				i++
			} else {
				valStart := i
				for i < end && t[i] != ' ' && t[i] != '\t' && t[i] != '\n' && t[i] != '\r' && t[i] != '/' {
					i++
				}
				val = t[valStart:i]
			}
			val = html.UnescapeString(val)
			if name == "src" {
				src = val
			} else if name == "alt" {
				alt = val
			}
		} else if i == nameStart {
			i++
		}
	}
	src = strings.TrimSpace(src)
	if src == "" {
		return "", "", false
	}
	return src, strings.TrimSpace(alt), true
}

// Layout shapes title and body text into both paginated Pages and continuous ScrollLines.
func Layout(title, body string, c Config) *ChapterLayout {
	if c.Width < 80 {
		c.Width = 80
	}
	if c.Height < 80 {
		c.Height = 80
	}
	if c.FontSize < 10 {
		c.FontSize = 18
	}
	if c.LineHeight < 1.1 {
		c.LineHeight = 1.6
	}
	if c.ParaGap < 0 {
		c.ParaGap = 0
	}
	if len(c.Ruby) > 0 {
		c.LineHeight = max(c.LineHeight, rubyLineHeight)
	}
	readings := newRubyShaper(c)

	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")

	bodyRunes := []rune(body)
	u16AtRune := make([]int, len(bodyRunes)+1)
	for i, r := range bodyRunes {
		u16AtRune[i+1] = u16AtRune[i] + utf16.RuneLen(r)
	}
	out := &ChapterLayout{
		Title:      strings.TrimSpace(title),
		Body:       body,
		Config:     c,
		TotalRunes: len(bodyRunes),
		TotalUTF16: u16AtRune[len(bodyRunes)],
		u16AtRune:  u16AtRune,
	}

	var curPage Page
	var pageY float32
	var scrollY float32

	pushLine := func(ln Line) {
		// Continuous scroll line
		sl := ln
		sl.Y = scrollY
		out.ScrollLines = append(out.ScrollLines, sl)
		scrollY += ln.Height

		// Paginated line
		if pageY+ln.Height > c.Height && len(curPage.Lines) > 0 {
			finalizePage(&curPage)
			out.Pages = append(out.Pages, curPage)
			curPage = Page{}
			pageY = 0
		}
		pl := ln
		pl.Y = pageY
		curPage.Lines = append(curPage.Lines, pl)
		pageY += ln.Height
	}

	// Optional chapter title header on top of page 0 / start of scroll.
	if out.Title != "" {
		titleAttrs := s.Of(
			s.FontSize(c.FontSize+4),
			s.FontWeight(s.Bold),
			s.LineHeight(1.35),
			s.Font(c.Font),
			s.LetterSpacing(c.LetterSpacing),
		)
		tl := ui.ShapeRichTextWith(BuildSpans(out.Title, c.SplitDash, c.LetterSpacing, nil), titleAttrs, ui.TextShape{
			Width: c.Width,
		})
		for i := range tl.Lines {
			l := &tl.Lines[i]
			pushLine(Line{
				Layout:        tl,
				LineIndex:     i,
				Height:        l.Height,
				IsTitle:       true,
				ParaFirst:     i == 0,
				ParaLast:      i == len(tl.Lines)-1,
				ParaRuneStart: -1,
			})
		}
		titleGap := c.FontSize * 0.9
		pageY += titleGap
		scrollY += titleGap
	}

	bodyWeight := s.Regular
	if c.Bold {
		bodyWeight = s.Bold
	}
	bodyAttrs := s.Of(
		s.FontSize(c.FontSize),
		s.LineHeight(c.LineHeight),
		s.Font(c.Font),
		s.FontWeight(bodyWeight),
		s.LetterSpacing(c.LetterSpacing),
	)

	runeOff := 0
	utf16Off := 0
	paras := strings.Split(body, "\n")

	for pIdx, p := range paras {
		pRunes := []rune(p)
		// Build prefix UTF-16 table for this paragraph so rune->UTF16 mapping is O(1).
		u16Prefix := make([]int, len(pRunes)+1)
		for i, r := range pRunes {
			u16Prefix[i+1] = u16Prefix[i] + utf16.RuneLen(r)
		}

		if src, alt, isImage := ParseImageTag(p); isImage {
			maxW := c.Width
			maxH := c.Height - 12
			if maxH < 80 {
				maxH = 80
			}
			var boxW, boxH float32
			known := false
			if c.ImageSize != nil {
				if w, h, ok := c.ImageSize(src); ok && w > 0 && h > 0 {
					natW, natH := float32(w), float32(h)
					scale := min(1, maxW/natW, maxH/natH)
					boxW = natW * scale
					boxH = natH * scale
					known = true
				}
			}
			if !known {
				boxW = min(maxW, 240)
				boxH = min(160, maxH)
			}
			pushLine(Line{
				Height:        boxH,
				IsImage:       true,
				ImageSrc:      src,
				ImageAlt:      alt,
				ImageX:        (c.Width - boxW) / 2,
				ImageW:        boxW,
				ImageH:        boxH,
				StartRune:     runeOff,
				EndRune:       runeOff + len(pRunes),
				StartUTF16:    utf16Off,
				EndUTF16:      utf16Off + u16Prefix[len(pRunes)],
				ParaFirst:     true,
				ParaLast:      true,
				ParaRuneStart: -1,
				ParaRuneEnd:   runeOff + len(pRunes),
			})
			if pIdx < len(paras)-1 {
				pageY += c.ParaGap
				scrollY += c.ParaGap
			}
		} else if strings.TrimSpace(p) != "" {
			// Online text carries Android's two wide spaces at the start of
			// each paragraph and local text may keep its own. Config.IndentChars
			// is the only indent drawn, so those spaces are not shaped; they
			// still count in the first line's range, as reading positions are
			// offsets into the unchanged body.
			trimmed := strings.TrimLeftFunc(p, unicode.IsSpace)
			lead := len(pRunes) - utf8.RuneCountInString(trimmed)
			ruby := paraRuby(&c.Ruby, runeOff+lead, runeOff+len(pRunes))
			spans := BuildSpans(trimmed, c.SplitDash, c.LetterSpacing, readings.room(pRunes[lead:], ruby))
			layout := ui.ShapeRichTextWith(spans, bodyAttrs, ui.TextShape{
				Width:   c.Width,
				Justify: true,
				Indent:  c.IndentChars * c.FontSize,
			})
			for i := range layout.Lines {
				l := &layout.Lines[i]
				sR := min(max(l.Start+lead, 0), len(pRunes))
				eR := min(max(l.End+lead, sR), len(pRunes))
				if i == 0 {
					sR = 0
				}
				pushLine(Line{
					Layout:        layout,
					LineIndex:     i,
					Height:        l.Height,
					StartRune:     runeOff + sR,
					EndRune:       runeOff + eR,
					StartUTF16:    utf16Off + u16Prefix[sR],
					EndUTF16:      utf16Off + u16Prefix[eR],
					ParaFirst:     i == 0,
					ParaLast:      i == len(layout.Lines)-1,
					ParaRuneStart: runeOff,
					ParaRuneEnd:   runeOff + len(pRunes),
					LeadRunes:     lead,
					Ruby:          readings.above(layout, i, ruby),
				})
			}
			if pIdx < len(paras)-1 {
				pageY += c.ParaGap
				scrollY += c.ParaGap
			}
		}

		// Account for paragraph runes + '\n' separator (except after last paragraph).
		runeOff += len(pRunes)
		utf16Off += u16Prefix[len(pRunes)]
		if pIdx < len(paras)-1 {
			runeOff++
			utf16Off++
		}
	}

	if len(curPage.Lines) > 0 {
		finalizePage(&curPage)
		out.Pages = append(out.Pages, curPage)
	}
	if len(out.Pages) == 0 {
		out.Pages = []Page{{}}
	}
	out.TotalHeight = scrollY
	return out
}

func finalizePage(p *Page) {
	firstBody := false
	for _, l := range p.Lines {
		if l.IsTitle {
			continue
		}
		if !firstBody {
			p.StartRune = l.StartRune
			p.StartUTF16 = l.StartUTF16
			firstBody = true
		}
		p.EndRune = l.EndRune
		p.EndUTF16 = l.EndUTF16
	}
}

// PageForUTF16 returns the 0-based page index containing UTF-16 offset pos.
func (cl *ChapterLayout) PageForUTF16(pos int) int {
	if cl == nil || len(cl.Pages) == 0 {
		return 0
	}
	if pos <= 0 {
		return 0
	}
	for i, pg := range cl.Pages {
		if pos < pg.EndUTF16 {
			return i
		}
	}
	return len(cl.Pages) - 1
}

// YForUTF16 returns the continuous-scroll Y offset for UTF-16 offset pos.
func (cl *ChapterLayout) YForUTF16(pos int) float32 {
	if cl == nil || len(cl.ScrollLines) == 0 || pos <= 0 {
		return 0
	}
	for _, l := range cl.ScrollLines {
		if l.IsTitle {
			continue
		}
		if pos < l.EndUTF16 {
			return l.Y
		}
	}
	last := cl.ScrollLines[len(cl.ScrollLines)-1]
	return last.Y
}

// UTF16AtY returns the UTF-16 offset of the first body line visible at scroll offset y.
func (cl *ChapterLayout) UTF16AtY(y float32) int {
	if cl == nil || len(cl.ScrollLines) == 0 || y <= 0 {
		return 0
	}
	for _, l := range cl.ScrollLines {
		if l.IsTitle {
			continue
		}
		if l.Y+l.Height > y {
			return l.StartUTF16
		}
	}
	for i := len(cl.ScrollLines) - 1; i >= 0; i-- {
		if !cl.ScrollLines[i].IsTitle {
			return cl.ScrollLines[i].StartUTF16
		}
	}
	return 0
}
