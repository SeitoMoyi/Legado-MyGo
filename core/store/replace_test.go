package store

import (
	"testing"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

func replaceRule(id int64, name, pattern string, content, title bool) *model.ReplaceRule {
	return &model.ReplaceRule{
		ID: id, Name: name, Pattern: pattern, ScopeContent: content, ScopeTitle: title,
		IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000,
	}
}

func TestReplaceRulesCRUDOrderAndExtra(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := replaceRule(1, "一", "a", true, false)
	first.Order = 20
	first.Extra = jre.NewObject()
	first.Extra.Set("future", "keep")
	second := replaceRule(2, "二", "b", true, false)
	second.Order = 10
	if err := s.SaveReplaceRules(first, second); err != nil {
		t.Fatal(err)
	}
	list, err := s.ReplaceRules()
	if err != nil || len(list) != 2 || list[0].ID != 2 || list[1].ID != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if v, ok := list[1].Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("extra = %v, %v", v, ok)
	}
	first.Pattern = "changed"
	if err := s.SaveReplaceRules(first); err != nil {
		t.Fatal(err)
	}
	one, err := s.ReplaceRule(1)
	if err != nil || one == nil || one.Pattern != "changed" {
		t.Fatalf("get = %+v, %v", one, err)
	}
	if err := s.SetReplaceRuleEnabled(1, false); err != nil {
		t.Fatal(err)
	}
	enabled, _ := s.EnabledReplaceRules("书", "origin")
	if len(enabled) != 1 || enabled[0].ID != 2 {
		t.Fatalf("enabled = %+v", enabled)
	}
	if err := s.ReorderReplaceRules([]int64{1, 2}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ReplaceRules()
	if list[0].ID != 1 || list[1].ID != 2 {
		t.Fatalf("reordered IDs = %d,%d", list[0].ID, list[1].ID)
	}
	if err := s.DeleteReplaceRules(2); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ReplaceRule(2); got != nil {
		t.Fatalf("deleted rule still there: %+v", got)
	}
}

func TestEnabledReplaceRulesScopeContentTitle(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	all := replaceRule(1, "all", "a", true, true)
	byName := replaceRule(2, "name", "b", true, true)
	byName.Scope = "书甲"
	byOrigin := replaceRule(3, "origin", "c", true, true)
	byOrigin.Scope = "https://a.test"
	excluded := replaceRule(4, "excluded", "d", true, true)
	excluded.ExcludeScope = "书甲"
	contentOnly := replaceRule(5, "content", "e", true, false)
	titleOnly := replaceRule(6, "title", "f", false, true)
	disabled := replaceRule(7, "off", "g", true, true)
	disabled.IsEnabled = false
	if err := s.SaveReplaceRules(all, byName, byOrigin, excluded, contentOnly, titleOnly, disabled); err != nil {
		t.Fatal(err)
	}
	content, err := s.EnabledReplaceRulesForContent("书甲", "https://a.test")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[int64]bool{}
	for _, r := range content {
		ids[r.ID] = true
	}
	for _, id := range []int64{1, 2, 3, 5} {
		if !ids[id] {
			t.Errorf("content rule %d missing", id)
		}
	}
	for _, id := range []int64{4, 6, 7} {
		if ids[id] {
			t.Errorf("content rule %d should not apply", id)
		}
	}
	titles, err := s.EnabledReplaceRulesForTitle("书甲", "https://a.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(titles) != 4 || titles[0].ID != 1 || titles[1].ID != 2 || titles[2].ID != 3 || titles[3].ID != 6 {
		t.Fatalf("title IDs = %+v", titles)
	}
}

func TestBookUseReplaceRuleRoundTrip(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b := &model.Book{URL: "https://example.test/b", Origin: "https://example.test", Name: "书", Author: "作者", Type: model.BookText}
	b.SetUseReplaceRule(false)
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.Book(b.URL)
	if err != nil || got == nil || got.UseReplaceRule() {
		t.Fatalf("book switch = %+v, %v", got, err)
	}
}
