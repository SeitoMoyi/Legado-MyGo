package jsonpath

import (
	"encoding/json"
	"fmt"
	"testing"

	"legado-mygo/core/jre"
	"legado-mygo/internal/oracle"
)

// Golden answers come from json-path 2.10.0; see testdata/oracle.
func TestAgainstJayway(t *testing.T) {
	cases, golden := oracle.Load(t, "jsonpath")
	for i, c := range cases {
		for j, q := range c.Queries {
			t.Run(fmt.Sprintf("%d/%s", i, q), func(t *testing.T) {
				doc, err := jre.ParseJSON(c.Doc)
				var got any
				if err == nil {
					got, err = Read(doc, q)
				}
				if oracle.Failed(golden[i][j]) {
					if err == nil {
						t.Fatalf("json-path 会报错（%s），这里得到 %s", golden[i][j], jre.ToString(got))
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var want struct {
					Str, Type string
					Items     []string
				}
				if err := json.Unmarshal(golden[i][j], &want); err != nil {
					t.Fatal(err)
				}
				if s := jre.ToString(got); s != want.Str {
					t.Errorf("\n得到 %s\n应为 %s", s, want.Str)
				}
				if l, ok := got.([]any); ok {
					for k, v := range l {
						if s := jre.ToString(v); k >= len(want.Items) || s != want.Items[k] {
							t.Errorf("第 %d 项得到 %s，应为 %v", k, s, want.Items)
							break
						}
					}
				}
			})
		}
	}
}
