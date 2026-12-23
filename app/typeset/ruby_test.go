package typeset

import (
	"strings"
	"testing"

	"legado-mygo/core/text"
)

func TestReadingsSitAboveTheirCharacters(t *testing.T) {
	r := text.MarkRuby
	para := "「" + r("柳", "やなぎ") + r("野", "の") + "の" + r("凪", "なぎ") + r("都", "と") + "君、" + r("志", "こころざし") + r("志", "こころざし") +
		"高く" + r("依依恋恋", "いいれんれん") + "たる" + r("大人", "おとな") + "――" + r("承", "うけたまわ") + "った。"
	body, marks := text.SplitRuby("短い一行。\n" + strings.Repeat(para, 6) + "\n\n" + r("凪", "なぎ"))
	for _, c := range []Config{
		{Width: 320, Height: 500, FontSize: 20, LineHeight: 1.3, IndentChars: 2, SplitDash: true, Ruby: marks},
		{Width: 217, Height: 500, FontSize: 17, LineHeight: 2, IndentChars: 2, LetterSpacing: 1.4, Bold: true, Ruby: marks},
	} {
		lay := Layout("題", body, c)
		if lay.Config.LineHeight < rubyLineHeight {
			t.Errorf("line height %v leaves no room for readings", lay.Config.LineHeight)
		}
		count, readings := 0, ""
		for _, l := range lay.ScrollLines {
			end := float32(-c.FontSize)
			for _, m := range l.Ruby {
				count++
				readings += string(m.Layout.Runes)
				if m.X < end-0.5 {
					t.Errorf("reading %q at %.1f runs into the one before, which ends at %.1f", string(m.Layout.Runes), m.X, end)
				}
				end = m.X + m.Layout.Width
				if end > c.Width+c.FontSize/2 {
					t.Errorf("reading %q ends at %.1f outside the column of %.0f", string(m.Layout.Runes), end, c.Width)
				}
				ln := l.Layout.Lines[l.LineIndex]
				base := m.Y + m.Layout.Lines[0].Baseline
				if text := ln.Baseline - ln.Y; base > text-0.9*c.FontSize || base < 0 {
					t.Errorf("reading %q has its baseline at %.1f, the text at %.1f", string(m.Layout.Runes), base, text)
				}
			}
		}
		want := ""
		for _, m := range marks {
			want += m.Text
		}
		if readings != want {
			t.Errorf("readings drawn = %q, want %q", readings, want)
		}
		if count < len(marks) {
			t.Errorf("%d readings drawn of %d", count, len(marks))
		}
	}

	// Without readings nothing changes.
	if lay := Layout("題", body, Config{Width: 320, Height: 500, FontSize: 20, LineHeight: 1.3}); lay.Config.LineHeight != 1.3 {
		t.Errorf("line height changed to %v", lay.Config.LineHeight)
	}
}
