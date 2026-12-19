package jsoup

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"legado-mygo/internal/oracle"
)

// Known difference: around a tag the parser ignores, such as a stray </span>,
// jsoup leaves two text nodes where x/net/html leaves one. White space outside
// <html> is not kept either. Both only show in "textNodes".
var splitText = map[string]bool{"1/div": true, "6/body": true, "16/body": true}

// Golden answers come from jsoup 1.16.2; see testdata/oracle.
func TestAgainstJsoup(t *testing.T) {
	cases, golden := oracle.Load(t, "css")
	for i, c := range cases {
		for j, q := range c.Queries {
			t.Run(fmt.Sprintf("%d/%s", i, q), func(t *testing.T) {
				doc := Parse(c.Doc)
				if c.XML {
					doc = ParseXML(c.Doc)
				}
				got, err := doc.Select(q)
				if oracle.Failed(golden[i][j]) {
					if err == nil {
						t.Fatal("jsoup 会报错，这里没有")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var want [][5]string
				if err := json.Unmarshal(golden[i][j], &want); err != nil {
					t.Fatal(err)
				}
				if len(got) != len(want) {
					t.Errorf("数量 %d，应为 %d", len(got), len(want))
				}
				for k := range min(len(got), len(want)) {
					n := got[k]
					var b strings.Builder
					for _, x := range n.TextNodes() {
						b.WriteString("[" + x.Text() + "]")
					}
					for f, g := range [5]string{n.OuterHTML(), n.Text(), n.OwnText(), n.DataText(), b.String()} {
						if f == 4 && (n.Kind == Document || splitText[fmt.Sprintf("%d/%s", i, q)]) {
							continue
						}
						if g != want[k][f] {
							t.Errorf("第 %d 个元素的 %s\n得到 %q\n应为 %q", k, [5]string{"outerHtml", "text", "ownText", "data", "textNodes"}[f], cut(g, want[k][f]), cut(want[k][f], g))
						}
					}
				}
			})
		}
	}
}

// cut keeps what surrounds the first difference.
func cut(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return a[max(0, i-40):min(len(a), i+60)]
}
