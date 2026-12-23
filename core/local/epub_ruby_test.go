package local

import (
	"strings"
	"testing"

	"legado-mygo/core/text"
)

func TestEPUBRuby(t *testing.T) {
	r := text.MarkRuby
	for page, want := range map[string]string{
		`<ruby><span class="koboSpan">柳</span><rt>やなぎ</rt><span>野</span><rt>の</rt></ruby>の`: r("柳", "やなぎ") + r("野", "の") + "の",
		`<ruby>凪<rp>(</rp><rt>なぎ</rt><rp>)</rp></ruby>都`:                                    r("凪", "なぎ") + "都",
		`<ruby><rb>東</rb><rb>京</rb><rt>とう</rt><rt>きょう</rt></ruby>`:                          r("東", "とう") + r("京", "きょう"),
		`<ruby><rb>今日</rb><rt>きょう</rt></ruby>は`:                                             r("今日", "きょう") + "は",
		`<ruby><rbc><rb>東</rb><rb>京</rb></rbc><rtc><rt>とう</rt><rt>きょう</rt></rtc></ruby>`:    r("東", "とう") + r("京", "きょう"),
		`<ruby>一<b>二</b><rt>いちに</rt></ruby>`:                                                r("一二", "いちに"),
		`<ruby>空<rt> </rt></ruby>白`:                                                         "空白",
		`前<ruby>一<br/>二<rt>いちに</rt></ruby>後`:                                                "前一|二後",
		`前<ruby>一<rt>いち</rt></ruby><ruby>二<a id="end"/>三<rt>にさん</rt></ruby>後`:               "前" + r("一", "いち") + "二",
	} {
		raw := "<html><body><p>" + page + "</p></body></html>"
		got, err := extractXHTMLText([]byte(raw), "", "end", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got = strings.ReplaceAll(got, "\n", "|"); got != want {
			t.Errorf("%s\n got %q\nwant %q", page, got, want)
		}
	}
}
