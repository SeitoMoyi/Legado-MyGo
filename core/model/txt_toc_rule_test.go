package model

import (
	"encoding/json"
	"strings"
	"testing"

	"legado-mygo/core/jre"
)

func TestParseTxtTocRulesObjectArrayBOMAndExtra(t *testing.T) {
	single := "\ufeff" + `{"id":7,"name":" 自定义 ","rule":"^第.+章$","example":"第一章","serialNumber":4,"enable":false,"future":{"x":1}}`
	rules, skipped, err := ParseTxtTocRules([]byte(single))
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 0 || len(rules) != 1 {
		t.Fatalf("rules=%+v skipped=%d", rules, skipped)
	}
	r := rules[0]
	if r.ID != 7 || r.Name != "自定义" || r.Rule != "^第.+章$" || r.Example != "第一章" || r.SerialNumber != 4 || r.Enable {
		t.Fatalf("rule = %+v", r)
	}
	if v, ok := r.Extra.Get("future"); !ok || v == nil {
		t.Fatalf("extra future missing: %v, %v", v, ok)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(r.JSON()), &obj); err != nil {
		t.Fatalf("rule JSON: %v (%s)", err, r.JSON())
	}
	if obj["future"] == nil || obj["enable"] != false {
		t.Fatalf("rule JSON fields = %v", obj)
	}

	raw := `[
		{"name":"甲","rule":"^第.+章$"},
		{"name":"","rule":"^第.+章$"},
		{"name":"坏正则","rule":"("},
		"not-an-object",
		{"id":9,"name":"乙","rule":"","enable":false,"serialNumber":2,"keep":"yes"}
	]`
	rules, skipped, err = ParseTxtTocRules([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 3 || len(rules) != 2 {
		t.Fatalf("rules=%+v skipped=%d", rules, skipped)
	}
	if !rules[0].Enable || rules[0].SerialNumber != -1 || rules[0].ID <= 0 {
		t.Fatalf("defaults not applied: %+v", rules[0])
	}
	if rules[1].Enable || rules[1].SerialNumber != 2 || rules[1].ID != 9 {
		t.Fatalf("explicit values lost: %+v", rules[1])
	}
	if v, ok := rules[1].Extra.Get("keep"); !ok || v != "yes" {
		t.Fatalf("extra keep = %v, %v", v, ok)
	}
	if !strings.Contains(TxtTocRulesJSON(rules), `"keep":"yes"`) {
		t.Fatalf("JSON list lost extra: %s", TxtTocRulesJSON(rules))
	}
	if _, _, err := ParseTxtTocRules([]byte(`{"name":`)); err == nil {
		t.Fatal("malformed JSON should fail")
	}
	if _, _, err := ParseTxtTocRules([]byte(`"text"`)); err == nil {
		t.Fatal("non-object JSON should fail")
	}
}

func TestTxtTocRuleValidateAndDefaults(t *testing.T) {
	r := NewTxtTocRule()
	if r.ID <= 0 || r.SerialNumber != -1 || !r.Enable {
		t.Fatalf("new rule defaults = %+v", r)
	}
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "规则名称不能为空") {
		t.Fatalf("empty name error = %v", err)
	}
	r.Name = "空规则"
	if err := r.Validate(); err != nil {
		t.Fatalf("empty rule pattern should be allowed: %v", err)
	}
	r.Rule = "("
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "正则表达式无效") {
		t.Fatalf("invalid regex error = %v", err)
	}
	if r.Valid() {
		t.Fatal("invalid rule should not be Valid")
	}
	r.Rule = "^第.+章$"
	if r.TextPattern() != "(?m)^第.+章$" || !r.Valid() {
		t.Fatalf("TextPattern = %q", r.TextPattern())
	}
}

func TestBookSplitLongChapterDefaults(t *testing.T) {
	plain := &Book{Name: "书"}
	if !plain.SplitLongChapter() {
		t.Fatal("split long chapter should default to true without ReadConfig")
	}
	plain.SetUseReplaceRule(false)
	if !plain.SplitLongChapter() {
		t.Fatal("SetUseReplaceRule must not turn split-long off")
	}
	plain.SetSplitLongChapter(false)
	if plain.SplitLongChapter() {
		t.Fatal("explicit split-long off ignored")
	}
	if plain.ReadConfig == nil || plain.ReadConfig.UseReplaceRule == nil || *plain.ReadConfig.UseReplaceRule {
		t.Fatal("SetSplitLongChapter should preserve existing ReadConfig")
	}

	cfg, err := ParseReadConfig(`{"splitLongChapter":false,"useReplaceRule":true,"future":"keep"}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SplitLongChapter {
		t.Fatalf("explicit false lost: %+v", cfg)
	}
	if v, ok := cfg.Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("readConfig extra = %v, %v", v, ok)
	}
	withExtra, err := ParseReadConfig(`{"splitLongChapter":false,"future":"keep"}`)
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := withExtra.toJSON().(*jre.Object); !ok || o == nil {
		t.Fatalf("toJSON = %T", withExtra.toJSON())
	} else if v, ok := o.Get("future"); !ok || v != "keep" {
		t.Fatalf("readConfig extra lost on encode: %v, %v", v, ok)
	}
	cfg, err = ParseReadConfig(`{"useReplaceRule":false}`)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SplitLongChapter {
		t.Fatalf("missing splitLongChapter should default true: %+v", cfg)
	}
}
