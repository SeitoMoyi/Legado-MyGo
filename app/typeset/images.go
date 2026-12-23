package typeset

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"legado-mygo/core/text"
)

const (
	ImageStyleDefault = "DEFAULT"
	ImageStyleFull    = "FULL"
	ImageStyleText    = "TEXT"
	ImageStyleSingle  = "SINGLE"
)

// InlineImage is a picture embedded inside a text line (imageStyle TEXT).
// X and Y are relative to the line's top-left in body coordinates.
type InlineImage struct {
	Src, Alt string
	X, Y     float32
	W, H     float32
}

type inlineObjDesc struct {
	src, alt string
	w, h     float32
}

func normalizeImageStyle(style string) string {
	return strings.ToUpper(strings.TrimSpace(style))
}

func imageMaxBox(c Config) (float32, float32) {
	maxW := c.Width
	maxH := c.Height - 12
	if maxH < 80 {
		maxH = 80
	}
	return maxW, maxH
}

// blockImageBox sizes a standalone image line for FULL, SINGLE or default.
func blockImageBox(style, src string, maxW, maxH float32, sizeFn func(string) (int, int, bool)) (w, h float32) {
	var natW, natH float32
	known := false
	if sizeFn != nil {
		if pw, ph, ok := sizeFn(src); ok && pw > 0 && ph > 0 {
			natW, natH = float32(pw), float32(ph)
			known = true
		}
	}
	switch normalizeImageStyle(style) {
	case ImageStyleFull:
		if known {
			w = maxW
			h = natH * maxW / natW
			if h > maxH {
				w = w * maxH / h
				h = maxH
			}
			return w, h
		}
		return maxW, min(maxH, maxW*0.6)
	case ImageStyleSingle:
		if known {
			w = maxW
			h = natH * maxW / natW
		} else {
			w = maxW
			h = min(maxH, maxW*0.7)
		}
		if h > maxH {
			w = w * maxH / h
			h = maxH
		}
		return w, h
	default:
		if known {
			scale := min(1, maxW/natW, maxH/natH)
			return natW * scale, natH * scale
		}
		return min(maxW, 240), min(160, maxH)
	}
}

// inlineImageBox sizes a TEXT-style inline image to roughly one line box.
func inlineImageBox(src string, fontSize, maxW float32, sizeFn func(string) (int, int, bool)) (w, h float32) {
	h = fontSize * 1.15
	if h < 12 {
		h = 12
	}
	w = h
	if sizeFn != nil {
		if pw, ph, ok := sizeFn(src); ok && pw > 0 && ph > 0 {
			w = h * float32(pw) / float32(ph)
		}
	}
	limit := min(h*4, maxW)
	if limit < 12 {
		limit = 12
	}
	return min(max(w, h*0.35), limit), h
}

type paraPiece struct {
	isImg    bool
	src, alt string
	text     string
	r0, r1   int // rune offsets relative to paragraph start
}

func rawParaPieces(p string, tags []text.ImageTag) []paraPiece {
	if len(tags) == 0 {
		return nil
	}
	pRunes := []rune(p)
	byteToRune := make([]int, len(p)+1)
	r := 0
	for b := 0; b < len(p); {
		byteToRune[b] = r
		_, sz := utf8.DecodeRuneInString(p[b:])
		b += sz
		r++
	}
	byteToRune[len(p)] = r

	pieces := make([]paraPiece, 0, 2*len(tags)+1)
	pos := 0
	for _, t := range tags {
		a, b := byteToRune[min(t.Start, len(p))], byteToRune[min(t.End, len(p))]
		if a < pos {
			continue
		}
		if a > pos {
			pieces = append(pieces, paraPiece{text: string(pRunes[pos:a]), r0: pos, r1: a})
		}
		pieces = append(pieces, paraPiece{isImg: true, src: t.Src, alt: t.Alt, r0: a, r1: b})
		pos = b
	}
	if pos < len(pRunes) {
		pieces = append(pieces, paraPiece{text: string(pRunes[pos:]), r0: pos, r1: len(pRunes)})
	}
	return pieces
}

func trimLeadPieces(pieces []paraPiece) []paraPiece {
	out := make([]paraPiece, 0, len(pieces))
	trimming := true
	for _, pc := range pieces {
		if trimming && !pc.isImg {
			runes := []rune(pc.text)
			skip := 0
			for skip < len(runes) && unicode.IsSpace(runes[skip]) {
				skip++
			}
			if skip == len(runes) {
				continue
			}
			pc.text = string(runes[skip:])
			pc.r0 += skip
		}
		trimming = false
		out = append(out, pc)
	}
	return out
}

// inlineParagraphShapes builds spans and chapter-rune boundary mapping for a
// TEXT-style paragraph. boundary[i] is the chapter rune offset of the caret
// position before layout rune i (len(boundary) == shaped runes + 1).
func inlineParagraphShapes(pieces []paraPiece, runeOff int, fontSize, maxW float32, sizeFn func(string) (int, int, bool), splitDash bool, letterSpacing float32) ([]ui.Span, []int, map[int]inlineObjDesc) {
	totalShaped := 0
	for _, pc := range pieces {
		if pc.isImg {
			totalShaped++
		} else {
			totalShaped += utf8.RuneCountInString(pc.text)
		}
	}
	boundary := make([]int, totalShaped+1)
	objAtRune := make(map[int]inlineObjDesc, len(pieces))
	var spans []ui.Span
	shPos := 0
	for _, pc := range pieces {
		if pc.isImg {
			w, h := inlineImageBox(pc.src, fontSize, maxW, sizeFn)
			boundary[shPos] = runeOff + pc.r0
			spans = append(spans, ui.Span{Text: "￼", ObjectWidth: w, ObjectHeight: h})
			objAtRune[shPos] = inlineObjDesc{src: pc.src, alt: pc.alt, w: w, h: h}
			shPos++
			boundary[shPos] = runeOff + pc.r1
			continue
		}
		for _, sp := range BuildSpans(pc.text, splitDash, letterSpacing, nil) {
			spans = append(spans, sp)
		}
		n := utf8.RuneCountInString(pc.text)
		for k := 0; k < n; k++ {
			boundary[shPos+k] = runeOff + pc.r0 + k
		}
		shPos += n
		boundary[shPos] = runeOff + pc.r1
	}
	return spans, boundary, objAtRune
}

// InlineImageAt returns the inline picture containing (x, y) in body coordinates.
func InlineImageAt(lines []Line, x, y float32) *InlineImage {
	for i := range lines {
		l := &lines[i]
		for j := range l.InlineImages {
			im := &l.InlineImages[j]
			iy := l.Y + im.Y
			ix := l.X + im.X
			if x >= ix && x <= ix+im.W && y >= iy && y <= iy+im.H {
				return im
			}
		}
	}
	return nil
}
