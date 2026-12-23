package typeset

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func sampleChapterText() string {
	para1 := "雨从黄昏时分就开始落了下来，细细密密地打在青石板街上。檐下灯笼轻轻摇曳，把半条长街照得暖黄而模糊。陈砚收起油纸伞，在茶馆门口抖落肩头水珠，低声道：“渡口见——别带旁人。”"
	para2 := "掌柜抬头看了他一眼，把温好的黄酒推过来，笑道：“外头风紧，客官先暖暖身子。今夜江面雾大，渡船怕是要晚些才开。不过老船夫向来守信，只要说好三更，便绝不误时。”"
	para3 := "窗外偶尔传来一两声更鼓，远处的山影沉在墨色里，连星光也被厚云遮尽。案上摊开的旧书页边微微卷起，夹着一枚早年摘下的银杏叶，叶脉清晰如初，仿佛时光从未走远。"
	var b strings.Builder
	for range 12 {
		b.WriteString(para1)
		b.WriteByte('\n')
		b.WriteString(para2)
		b.WriteByte('\n')
		b.WriteString(para3)
		b.WriteByte('\n')
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func TestPaginationCoverageAlignmentAndReflow(t *testing.T) {
	ch := sampleChapterText()
	runes := []rune(ch)
	cfg := Config{
		Width:       344,
		Height:      640,
		FontSize:    19,
		LineHeight:  1.7,
		ParaGap:     8,
		IndentChars: 2,
		Font:        "Noto Serif CJK SC, Noto Sans CJK SC",
	}

	lay := Layout("第一章 江南夜雨", ch, cfg)
	if len(lay.Pages) < 3 {
		t.Fatalf("expected >= 3 pages, got %d", len(lay.Pages))
	}

	lastRune := 0
	gaps, overflow, kinsoku, unjust, indentBad := 0, 0, 0, 0, 0
	for pIdx, pg := range lay.Pages {
		if len(pg.Lines) == 0 {
			t.Fatalf("page %d has no lines", pIdx)
		}
		lastLine := pg.Lines[len(pg.Lines)-1]
		if lastLine.Y+lastLine.Height > cfg.Height+0.5 {
			overflow++
		}
		for _, l := range pg.Lines {
			if l.IsTitle {
				continue
			}
			if l.StartRune != lastRune && strings.TrimSpace(string(runes[lastRune:l.StartRune])) != "" {
				gaps++
			}
			lastRune = l.EndRune
			ln := l.Layout.Lines[l.LineIndex]
			if l.EndRune > l.StartRune && !l.ParaFirst && strings.ContainsRune("，。！？；：”’」』）》、…", runes[l.StartRune]) {
				kinsoku++
			}
			if !l.ParaLast {
				if math.Abs(float64(ln.X+ln.Width-cfg.Width)) > 1.5 {
					unjust++
				}
			}
			if l.ParaFirst && math.Abs(float64(ln.X-2*cfg.FontSize)) > 1.0 {
				indentBad++
			}
		}
	}

	if lastRune != len(runes) {
		t.Errorf("coverage incomplete: lastRune=%d, total=%d", lastRune, len(runes))
	}
	if gaps != 0 || overflow != 0 || kinsoku != 0 || unjust != 0 || indentBad != 0 {
		t.Errorf("layout quality issues: gaps=%d overflow=%d kinsoku=%d unjust=%d indentBad=%d",
			gaps, overflow, kinsoku, unjust, indentBad)
	}

	// Reflow position preservation across font-size change.
	anchor := lay.Pages[2].StartUTF16
	if anchor <= 0 {
		t.Fatalf("expected positive anchor on page 2, got %d", anchor)
	}
	cfgLarge := cfg
	cfgLarge.FontSize = 24
	layLarge := Layout("第一章 江南夜雨", ch, cfgLarge)
	newPage := layLarge.PageForUTF16(anchor)
	pg := layLarge.Pages[newPage]
	if anchor < pg.StartUTF16 || anchor >= pg.EndUTF16 {
		t.Errorf("reflow page %d [%d,%d) does not contain anchor %d", newPage, pg.StartUTF16, pg.EndUTF16, anchor)
	}

	// Continuous scroll Y <-> UTF-16 round-trip.
	y := lay.YForUTF16(anchor)
	gotAnchor := lay.UTF16AtY(y)
	if gotAnchor != anchor {
		t.Errorf("scroll round-trip: anchor=%d -> y=%v -> %d", anchor, y, gotAnchor)
	}
}

func TestUTF16SurrogatePairsAndDashSplit(t *testing.T) {
	// Include supplementary-plane CJK char U+2A6A5 (2 UTF-16 units) and "——".
	body := "第一段：𪚥字占两个UTF-16单元。\n第二段：渡口见——别带旁人。"
	cfg := Config{
		Width:       260,
		Height:      400,
		FontSize:    18,
		LineHeight:  1.6,
		ParaGap:     8,
		IndentChars: 2,
		SplitDash:   true,
	}

	spans := BuildSpans("渡口见——别带旁人。", true, 0, nil)
	if len(spans) < 3 {
		t.Fatalf("expected em-dash split into >=3 spans, got %+v", spans)
	}
	var joined strings.Builder
	for _, sp := range spans {
		joined.WriteString(sp.Text)
	}
	if joined.String() != "渡口见——别带旁人。" {
		t.Fatalf("split spans altered text: %q", joined.String())
	}

	lay := Layout("", body, cfg)
	if lay.TotalUTF16 != lay.TotalRunes+1 {
		t.Fatalf("UTF16Len(%q) = %d, TotalRunes = %d (want +1 for surrogate pair)", body, lay.TotalUTF16, lay.TotalRunes)
	}
	lastPage := lay.Pages[len(lay.Pages)-1]
	if lastPage.EndUTF16 != lay.TotalUTF16 {
		t.Errorf("lastPage.EndUTF16 = %d, want %d", lastPage.EndUTF16, lay.TotalUTF16)
	}
}

func TestHeadlessRenderPage(t *testing.T) {
	lay := Layout("序章", sampleChapterText(), Config{
		Width:       320,
		Height:      500,
		FontSize:    18,
		LineHeight:  1.6,
		ParaGap:     8,
		IndentChars: 2,
	})
	pg := lay.Pages[0]
	img := ui.Render(func() {
		bg, fg := s.Hex("#f5ecd9"), s.Hex("#3b3226")
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, bg, 0)
			for _, l := range pg.Lines {
				ln := l.Layout.Lines[l.LineIndex]
				y := r.Y + 20 + l.Y
				p.Clip(ui.Rect{X: r.X, Y: y, W: r.W, H: ln.Height}, 0, func() {
					p.Text(l.Layout, r.X+20, y-ln.Y, fg)
				})
			}
		})
	}, 360, 560, 1)
	if img.Bounds().Dx() != 360 || img.Bounds().Dy() != 560 {
		t.Fatalf("unexpected render size: %v", img.Bounds())
	}
}

// Paragraphs keep one indent whatever spaces the text brings along, and line
// ranges still count those spaces.
func TestLeadingSpacesDoNotAddToIndent(t *testing.T) {
	para := strings.Repeat("雨落在青石板上😀，檐下灯笼轻轻摇曳。", 8)
	cfg := Config{Width: 340, Height: 600, FontSize: 19, LineHeight: 1.7, ParaGap: 8, IndentChars: 2, Font: "Noto Serif CJK SC"}
	want := Layout("", para+"\n"+para, cfg)
	for _, lead := range []string{"　　", "  ", "\t", "\u00a0　"} {
		body := lead + para + "\n" + lead + "\n" + lead + para
		got := Layout("", body, cfg)
		if len(got.ScrollLines) != len(want.ScrollLines) {
			t.Fatalf("lead %q: %d lines, want %d", lead, len(got.ScrollLines), len(want.ScrollLines))
		}
		units := utf16.Encode([]rune(body))
		runes := []rune(body)
		prev := 0
		for i, l := range got.ScrollLines {
			g, w := l.Layout.Lines[l.LineIndex], want.ScrollLines[i].Layout.Lines[want.ScrollLines[i].LineIndex]
			if g.X != w.X || g.Width != w.Width {
				t.Errorf("lead %q line %d at x=%v w=%v, want x=%v w=%v", lead, i, g.X, g.Width, w.X, w.Width)
			}
			if a, b := string(utf16.Decode(units[l.StartUTF16:l.EndUTF16])), string(runes[l.StartRune:l.EndRune]); a != b {
				t.Errorf("lead %q line %d: UTF-16 range %q, rune range %q", lead, i, a, b)
			}
			if gap := string(utf16.Decode(units[prev:l.StartUTF16])); strings.TrimSpace(gap) != "" {
				t.Errorf("lead %q line %d skips %q", lead, i, gap)
			}
			if l.ParaFirst && !strings.HasPrefix(string(runes[l.StartRune:l.EndRune]), lead) {
				t.Errorf("lead %q line %d does not start at its paragraph", lead, i)
			}
			prev = l.EndUTF16
		}
		if prev != len(units) {
			t.Errorf("lead %q: lines end at %d of %d", lead, prev, len(units))
		}
	}
}

func TestBodyWeightLetterSpacingAndChosenFontKeepCoverage(t *testing.T) {
	body := strings.Repeat("雨落青石，渡口见——别带旁人；灯火明灭。", 20)
	base := Config{
		Width:       280,
		Height:      420,
		FontSize:    19,
		LineHeight:  1.7,
		ParaGap:     10,
		IndentChars: 2,
		Font:        "monospace",
		SplitDash:   true,
	}
	plain := Layout("第一章 夜雨", body, base)
	styledCfg := base
	styledCfg.Bold = true
	styledCfg.LetterSpacing = 1.6
	styled := Layout("第一章 夜雨", body, styledCfg)

	if len(styled.ScrollLines) <= len(plain.ScrollLines) {
		t.Fatalf("letter spacing did not affect layout: %d lines vs %d", len(styled.ScrollLines), len(plain.ScrollLines))
	}
	if styled.TotalUTF16 != plain.TotalUTF16 || styled.TotalUTF16 != UTF16Len(body) {
		t.Fatalf("chosen font changed text coverage: %d vs %d (%d)", styled.TotalUTF16, plain.TotalUTF16, UTF16Len(body))
	}
	got, want := "", ""
	for _, line := range styled.ScrollLines {
		if !line.IsTitle {
			got += string([]rune(body)[line.StartRune:line.EndRune])
		}
	}
	want = strings.ReplaceAll(body, "\n", "")
	if strings.Join(strings.Fields(got), "") != strings.Join(strings.Fields(want), "") {
		t.Fatal("chosen font layout lost or reordered text")
	}
	spans := BuildSpans("渡口见——别带旁人。", true, 0, nil)
	var joined strings.Builder
	for _, span := range spans {
		joined.WriteString(span.Text)
	}
	if joined.String() != "渡口见——别带旁人。" {
		t.Fatalf("dash workaround changed text: %q", joined.String())
	}
}

// Characters the serif font fuses must land in neighbouring spans of different
// styles, or MyGo shapes them together and Android draws them overlapping.
func TestBuildSpansKeepsFusedCharactersApart(t *testing.T) {
	for para, want := range map[string]string{
		"「——、俺は」":    "「—|*—|、俺は」",
		"「――、俺は」":    "「―|*―|、俺は」",
		"「俺、も、――」":   "「俺、も、―|*―|」",
		"あ―――い":      "あ―|*―|―い",
		"――――":       "―|*―|―|*―",
		"――あ――":      "―|*―|あ―|*―",
		"いよ〳〵、たま〴〵だ": "いよ〳|*〵|、たま〴|*〵|だ",
		"—―あ……":      "—―あ……",
		"":           "",
	} {
		var got []string
		for _, sp := range BuildSpans(para, true, 1.5, nil) {
			mark := ""
			if !reflect.ValueOf(sp.Style).IsZero() {
				mark = "*"
			}
			got = append(got, mark+sp.Text)
		}
		if g := strings.Join(got, "|"); g != want {
			t.Errorf("BuildSpans(%q) = %q, want %q", para, g, want)
		}
		if sp := BuildSpans(para, false, 1.5, nil); len(sp) != 1 || sp[0].Text != para {
			t.Errorf("BuildSpans(%q) split without being asked: %+v", para, sp)
		}
	}
}
