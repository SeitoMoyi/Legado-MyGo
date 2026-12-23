package content

import (
	"context"
	"strings"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// annotate writes the readings of a result back into its text.
func annotate(res Result) string {
	runes, out, last := []rune(res.Text), "", 0
	for _, m := range res.Ruby {
		out += string(runes[last:m.Start]) + string(runes[m.Start:m.End]) + "(" + m.Text + ")"
		last = m.End
	}
	return out + string(runes[last:])
}

func TestReadingsFollowTheProcessedText(t *testing.T) {
	r := text.MarkRuby
	raw := "第一話 " + r("凪", "なぎ") + "\n「ねえ" + r("凪", "なぎ") + r("都", "と") + "。あなたは知ってる？」\n広告です。" +
		"\n少女の" + r("艶", "つや") + "やかな黒髪を揺らす。\n" + r("凪", "なぎ") + "は笑った。"
	rule := func(pattern, replacement string) RuleSet {
		return RuleSet{Content: []*model.ReplaceRule{{ID: 1, Pattern: pattern, Replacement: replacement,
			IsEnabled: true, ScopeContent: true, TimeoutMillisecond: 3000}}}
	}
	book := &model.Book{Name: "凪の話"}
	for _, c := range []struct {
		name  string
		title string
		rules RuleSet
		want  string
	}{
		{"unchanged", "別", RuleSet{}, "第一話 凪(なぎ)|「ねえ凪(なぎ)都(と)。あなたは知ってる？」|広告です。|少女の艶(つや)やかな黒髪を揺らす。|凪(なぎ)は笑った。"},
		{"title removed", "第一話 凪", RuleSet{}, "「ねえ凪(なぎ)都(と)。あなたは知ってる？」|広告です。|少女の艶(つや)やかな黒髪を揺らす。|凪(なぎ)は笑った。"},
		{"line removed", "別", rule("広告です。\n", ""), "第一話 凪(なぎ)|「ねえ凪(なぎ)都(と)。あなたは知ってる？」|少女の艶(つや)やかな黒髪を揺らす。|凪(なぎ)は笑った。"},
		{"name replaced", "別", rule("凪都", "ナギト"), "第一話 凪(なぎ)|「ねえナギト。あなたは知ってる？」|広告です。|少女の艶(つや)やかな黒髪を揺らす。|凪(なぎ)は笑った。"},
	} {
		res, err := Process(context.Background(), raw, book, &model.Chapter{Title: c.title}, c.rules, Options{UseReplaceRule: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ReplaceAll(annotate(res), "\n", "|"); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}

	// A Chinese text with pinyin is converted and keeps its readings.
	res, err := Process(context.Background(), "他喜歡"+r("樂", "yuè")+"器，也喜歡讀書。", nil, &model.Chapter{}, RuleSet{},
		Options{ChineseConverter: ChineseTraditionalToSimplified})
	if err != nil || annotate(res) != "他喜欢乐(yuè)器，也喜欢读书。" {
		t.Errorf("converted: %s, %v", annotate(res), err)
	}
}
