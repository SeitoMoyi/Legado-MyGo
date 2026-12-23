package typeset

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func geometryChapter() (string, string, Config) {
	body := "　　第一段：渡口见——别带旁人。𪚥字在这里。\n" +
		"第二段：雨落在青石板上，檐下灯笼轻轻摇曳。\n" +
		"第三段：老船夫三更准时开船，hello world 也会出现。"
	return "第一章 夜雨", body, Config{
		Width:       300,
		Height:      160,
		FontSize:    18,
		LineHeight:  1.6,
		ParaGap:     6,
		IndentChars: 2,
		SplitDash:   true,
	}
}

func TestHitTestMapsPointsToBodyUTF16(t *testing.T) {
	title, body, cfg := geometryChapter()
	lay := Layout(title, body, cfg)
	if len(lay.ScrollLines) == 0 {
		t.Fatal("layout has no lines")
	}
	runes := []rune(body)
	u16 := 0
	u16At := make([]int, len(runes)+1)
	for i, r := range runes {
		u16At[i] = u16
		u16 += utf16.RuneLen(r)
	}
	u16At[len(runes)] = u16

	tested := 0
	for _, l := range lay.ScrollLines {
		if l.IsTitle || l.ParaRuneStart < 0 {
			continue
		}
		ln := l.Layout.Lines[l.LineIndex]
		if ln.End <= ln.Start {
			continue
		}
		local := (ln.Start + ln.End) / 2
		x0, y, h := l.Layout.Caret(local)
		x1, _, _ := l.Layout.Caret(local + 1)
		if x1 == x0 {
			continue
		}
		px := (x0 + x1) / 2
		py := (l.Y - ln.Y) + y + h/2
		got, ok := lay.HitTest(lay.ScrollLines, px, py)
		if !ok {
			t.Fatalf("no hit at (%v,%v)", px, py)
		}
		global := l.ParaRuneStart + l.LeadRunes + local
		want := u16At[global]
		if got != want {
			t.Errorf("line %d local %d: hit = %d, want %d (line rune %d %q)", l.LineIndex, local, got, want, global, runes[global])
		}
		tested++
	}
	if tested < 2 {
		t.Fatalf("only tested %d lines", tested)
	}

	// A point on a title line maps to the start of the body rather than
	// producing a negative or out-of-range offset.
	var titleLine *Line
	for i := range lay.Pages[0].Lines {
		if lay.Pages[0].Lines[i].IsTitle {
			titleLine = &lay.Pages[0].Lines[i]
			break
		}
	}
	if titleLine == nil {
		t.Fatal("expected a title line")
	}
	got, ok := lay.HitTest(lay.Pages[0].Lines, 20, titleLine.Y+titleLine.Height/2)
	if !ok || got != 0 {
		t.Fatalf("title hit = %d, %v; want 0, true", got, ok)
	}
}

func TestSelectionRectsAndTextRespectIndentSurrogatesAndDash(t *testing.T) {
	title, body, cfg := geometryChapter()
	lay := Layout(title, body, cfg)
	// "渡口见——别带旁人" starts after the two stripped wide spaces.
	prefix := "　　第一段："
	startRune := len([]rune(prefix))
	word := "渡口见——别带旁人"
	endRune := startRune + len([]rune(word))
	start := UTF16Len(string([]rune(body)[:startRune]))
	end := UTF16Len(string([]rune(body)[:endRune]))
	if got := TextRange(body, start, end); got != word {
		t.Fatalf("TextRange = %q, want %q", got, word)
	}
	rects := lay.SelectionRects(lay.ScrollLines, start, end)
	if len(rects) == 0 {
		t.Fatal("no selection rectangles")
	}
	for _, r := range rects {
		if r.W <= 0 || r.H <= 0 {
			t.Errorf("degenerate rect %+v", r)
		}
	}
	// The first line is indented: the selection starts to the right of the
	// indent, because indentation is drawn but not part of the shaped text.
	if rects[0].X <= 0 {
		t.Errorf("first rect X = %v, expected positive after indent", rects[0].X)
	}

	// Selecting from the indentation through a surrogate pair and across a
	// line break returns the exact original body text, including the spaces
	// that are not shaped.
	s2 := 0
	e2 := strings.Index(body, "字在这里") + len("字在这里")
	sel := TextRange(body, s2, UTF16Len(body[:e2]))
	if !strings.HasPrefix(sel, "　　第一段：") || !strings.HasSuffix(sel, "字在这里") {
		t.Errorf("multi-line selection = %q", sel)
	}
	rects2 := lay.SelectionRects(lay.ScrollLines, s2, UTF16Len(body[:e2]))
	if len(rects2) < 2 {
		t.Fatalf("expected rects on multiple lines, got %d", len(rects2))
	}

	// Title lines are not part of the chapter body, so a selection of the
	// chapter start does not include a rectangle above the first body line.
	for _, r := range rects2 {
		firstBodyY := float32(-1)
		for _, l := range lay.ScrollLines {
			if !l.IsTitle {
				firstBodyY = l.Y
				break
			}
		}
		if firstBodyY >= 0 && r.Y+r.H <= firstBodyY {
			t.Errorf("selection rectangle %+v lies above the first body line %v", r, firstBodyY)
		}
	}
}

func TestWordRangeHanAndLatin(t *testing.T) {
	body := "hello world 渡口见——别带旁人 𪚥字"
	start, end := WordRange(body, UTF16Len("hel"))
	if got := TextRange(body, start, end); got != "hello" {
		t.Fatalf("latin word = %q, want hello", got)
	}
	pos := UTF16Len("hello world ")
	start, end = WordRange(body, pos)
	if got := TextRange(body, start, end); got != "渡" {
		t.Fatalf("han word = %q, want 渡", got)
	}
	surrogate := UTF16Len("hello world 渡口见——别带旁人 ")
	start, end = WordRange(body, surrogate)
	if got := TextRange(body, start, end); got != "𪚥" {
		t.Fatalf("surrogate word = %q, want 𪚥", got)
	}
	if end-start != 2 {
		t.Fatalf("surrogate word UTF-16 length = %d, want 2", end-start)
	}
}

// A press anywhere on a character means that character, not the one whose edge
// is nearest.
func TestHitCharacterIsTheOneUnderThePoint(t *testing.T) {
	title, body, cfg := geometryChapter()
	lay := Layout(title, body, cfg)
	runes := []rune(body)
	tested := 0
	for _, l := range lay.ScrollLines {
		if l.IsTitle || l.ParaRuneStart < 0 {
			continue
		}
		ln := l.Layout.Lines[l.LineIndex]
		at := func(i int) int { return lay.UTF16AtRune(l.ParaRuneStart + l.LeadRunes + i) }
		last := -1
		for i := ln.Start; i < ln.End; i = l.Layout.NextBoundary(i) {
			rects := l.Layout.Selection(i, l.Layout.NextBoundary(i))
			if len(rects) != 1 || rects[0].W < 2 {
				continue
			}
			last = i
			for _, part := range []float32{0.1, 0.4, 0.6, 0.9} {
				got, ok := lay.HitCharacter(lay.ScrollLines, rects[0].X+rects[0].W*part, l.Y+l.Height/2)
				if !ok || got != at(i) {
					t.Fatalf("line %d: %.0f%% into %q hits %d, want %d", l.LineIndex, part*100, runes[l.ParaRuneStart+l.LeadRunes+i], got, at(i))
				}
				tested++
			}
		}
		// Beside the line it is the first or last character of that line.
		if got, _ := lay.HitCharacter(lay.ScrollLines, -50, l.Y+l.Height/2); got != at(ln.Start) {
			t.Errorf("line %d: left of it hits %d, want %d", l.LineIndex, got, at(ln.Start))
		}
		if got, _ := lay.HitCharacter(lay.ScrollLines, cfg.Width+50, l.Y+l.Height/2); last >= 0 && got != at(last) {
			t.Errorf("line %d: right of it hits %d, want %d", l.LineIndex, got, at(last))
		}
	}
	if tested < 40 {
		t.Fatalf("only %d points tested", tested)
	}
}

func TestWordRangeOfPunctuationAndSpace(t *testing.T) {
	body := "渡口见，hello world。"
	for before, want := range map[string]string{"渡口": "见", "渡口见": "，", "渡口见，hello": "hello", "渡口见，hello world": "。", body: "。"} {
		start, end := WordRange(body, UTF16Len(before))
		if got := TextRange(body, start, end); got != want {
			t.Errorf("after %q = %q, want %q", before, got, want)
		}
	}
}
