package store

import (
	"testing"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

func TestDictRulesCRUDOrderAndDefaults(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := &model.DictRule{Name: "乙", URLRule: "https://b.test/?q={{key}}", ShowRule: "@js:result", Enabled: true, SortNumber: 20}
	first.Extra = jre.NewObject()
	first.Extra.Set("future", "keep")
	second := &model.DictRule{Name: "甲", URLRule: "https://a.test/?q={{key}}", Enabled: false, SortNumber: 10}
	if err := s.SaveDictRules(first, second); err != nil {
		t.Fatal(err)
	}
	list, err := s.DictRules()
	if err != nil || len(list) != 2 || list[0].Name != "甲" || list[1].Name != "乙" {
		t.Fatalf("rules = %+v, %v", list, err)
	}
	if v, ok := list[1].Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("extra = %v, %v", v, ok)
	}
	enabled, _ := s.EnabledDictRules()
	if len(enabled) != 1 || enabled[0].Name != "乙" {
		t.Fatalf("enabled = %+v", enabled)
	}
	first.Enabled = false
	if err := s.SaveDictRules(first); err != nil {
		t.Fatal(err)
	}
	enabled, _ = s.EnabledDictRules()
	if len(enabled) != 0 {
		t.Fatalf("enabled after disable = %+v", enabled)
	}
	if err := s.ReorderDictRules([]string{"乙", "甲"}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.DictRules()
	if list[0].Name != "乙" || list[1].Name != "甲" {
		t.Fatalf("reordered = %+v", list)
	}
	if err := s.DeleteDictRules("乙"); err != nil {
		t.Fatal(err)
	}
	list, _ = s.DictRules()
	if len(list) != 1 || list[0].Name != "甲" {
		t.Fatalf("after delete = %+v", list)
	}
	if err := s.ImportDefaultDictRules(); err != nil {
		t.Fatal(err)
	}
	list, _ = s.DictRules()
	if len(list) != 4 {
		t.Fatalf("after defaults = %d rules: %+v", len(list), list)
	}
	one, err := s.DictRule("海词英文")
	if err != nil || one == nil || one.URLRule != "https://apii.dict.cn/mini.php?q={{key}}" {
		t.Fatalf("default rule = %+v, %v", one, err)
	}
}

func TestReplaceDictRuleRenamesInOneTransaction(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := &model.DictRule{Name: "旧名", URLRule: "https://a.test/{{key}}", Enabled: true}
	if err := s.SaveDictRules(old); err != nil {
		t.Fatal(err)
	}
	renamed := &model.DictRule{Name: "新名", URLRule: "https://b.test/{{key}}", Enabled: false}
	if err := s.ReplaceDictRule("旧名", renamed); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.DictRule("旧名"); got != nil {
		t.Fatalf("old rule survived rename: %+v", got)
	}
	got, _ := s.DictRule("新名")
	if got == nil || got.URLRule != "https://b.test/{{key}}" || got.Enabled {
		t.Fatalf("renamed rule = %+v", got)
	}
}
