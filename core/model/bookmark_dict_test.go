package model

import (
	"strings"
	"testing"

	"legado-mygo/core/jre"
)

func TestBookmarkJSONAndMarkdownMatchAndroid(t *testing.T) {
	b := NewBookmark("书", "作者", 2, 30, "第二章", "原文")
	b.Content = "备注"
	b.Extra = jre.NewObject()
	b.Extra.Set("future", "keep")
	o := b.Object()
	for _, key := range []string{"time", "bookName", "bookAuthor", "chapterIndex", "chapterPos", "chapterName", "bookText", "content", "future"} {
		if _, ok := o.Get(key); !ok {
			t.Errorf("bookmark JSON missing %q: %s", key, b.JSON())
		}
	}
	if v, _ := o.Get("future"); v != "keep" {
		t.Errorf("extra = %v", v)
	}
	md := BookmarksMarkdown([]*Bookmark{b, NewBookmark("书", "作者", 3, 0, "第三章", "又原文")})
	wantPrefix := "## 书 作者\n\n#### 第二章\n\n###### 原文\n 原文\n\n###### 摘要\n 备注\n\n#### 第三章\n\n###### 原文\n 又原文\n\n###### 摘要\n \n\n"
	if md != wantPrefix {
		t.Errorf("markdown:\n%s\nwant:\n%s", md, wantPrefix)
	}
}

func TestParseDictRulesKeepsExtraAndSkipsInvalid(t *testing.T) {
	raw := `[
		{"name":"甲","urlRule":"https://a.test/?q={{key}}","showRule":"#x@text","enabled":false,"sortNumber":3,"future":"keep"},
		{"name":"","urlRule":"https://bad.test"},
		{"name":"乙","urlRule":""},
		{"name":"丙","urlRule":"https://c.test/{{key}}"}
	]`
	rules, skipped, err := ParseDictRules(raw)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 2 || len(rules) != 2 {
		t.Fatalf("rules=%+v skipped=%d", rules, skipped)
	}
	if rules[0].Enabled || rules[0].SortNumber != 3 {
		t.Errorf("first rule = %+v", rules[0])
	}
	if v, ok := rules[0].Extra.Get("future"); !ok || v != "keep" {
		t.Errorf("extra = %v, %v", v, ok)
	}
	if !rules[1].Enabled {
		t.Errorf("missing enabled should default to true: %+v", rules[1])
	}
	if !strings.Contains(rules[0].JSON(), `"sortNumber":3`) {
		t.Errorf("JSON = %s", rules[0].JSON())
	}
}
