package xpath

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"legado-mygo/core/rule/jsoup"
	"legado-mygo/internal/oracle"
)

// Golden answers come from JsoupXpath 2.5.3; see testdata/oracle.
func TestAgainstJsoupXpath(t *testing.T) {
	cases, golden := oracle.Load(t, "xpath")
	for i, c := range cases {
		for j, q := range c.Queries {
			t.Run(fmt.Sprintf("%d/%s", i, q), func(t *testing.T) {
				doc := jsoup.Parse(c.Doc)
				if c.XML {
					doc = jsoup.ParseXML(c.Doc)
				}
				got, err := Select(doc.Elements(), q)
				if oracle.Failed(golden[i][j]) {
					if err == nil {
						t.Fatalf("JsoupXpath 会报错，这里得到 %v", got)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var want [][3]string
				if err := json.Unmarshal(golden[i][j], &want); err != nil {
					t.Fatal(err)
				}
				var a, b []string
				for _, x := range got {
					k := "val"
					if x.Node != nil {
						k = "el"
					}
					a = append(a, k+" "+x.String())
				}
				for _, x := range want {
					b = append(b, x[0]+" "+x[1])
				}
				if strings.Contains(q, "descendant") || strings.Contains(q, "..") {
					// JsoupXpath collects these in a HashSet, so Java's order is random.
					slices.Sort(a)
					slices.Sort(b)
				}
				if !slices.Equal(a, b) {
					t.Errorf("\n得到 %q\n应为 %q", a, b)
				}
			})
		}
	}
}
