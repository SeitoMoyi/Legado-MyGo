package store

import (
	"errors"
	"testing"

	"legado-mygo/core/model"
)

func TestRuleSubStoreCRUDAndReorder(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := model.NewRuleSub()
	a.Name, a.URL, a.Type, a.CustomOrder = "书源A", "https://example.test/a", model.RuleSubTypeBookSource, 1
	b := model.NewRuleSub()
	b.Name, b.URL, b.Type, b.CustomOrder = "替换B", "https://example.test/b", model.RuleSubTypeReplaceRule, 2
	c := model.NewRuleSub()
	c.Name, c.URL, c.Type, c.CustomOrder = "RSS C", "https://example.test/c", model.RuleSubTypeRSS, 3
	c.AutoUpdate = true
	c.Extra = nil
	if err := s.SaveRuleSubs(a, b, c); err != nil {
		t.Fatal(err)
	}

	list, err := s.RuleSubs()
	if err != nil || len(list) != 3 {
		t.Fatalf("RuleSubs = %v, %v", list, err)
	}
	if list[0].ID != a.ID || list[2].ID != c.ID {
		t.Fatalf("order = %v", list)
	}

	found, err := s.RuleSubByURL("https://example.test/b")
	if err != nil || found == nil || found.Name != "替换B" {
		t.Fatalf("RuleSubByURL = %+v, %v", found, err)
	}
	if maxOrder, err := s.MaxRuleSubOrder(); err != nil || maxOrder != 3 {
		t.Fatalf("MaxRuleSubOrder = %d, %v", maxOrder, err)
	}

	if err := s.ReorderRuleSubs([]int64{c.ID, a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.RuleSubs()
	if list[0].ID != c.ID || list[1].ID != a.ID || list[2].ID != b.ID || list[0].CustomOrder != 1 {
		t.Fatalf("after reorder = %+v %+v %+v", list[0], list[1], list[2])
	}
	if !list[0].AutoUpdate {
		t.Fatal("AutoUpdate flag lost")
	}

	if err := s.ReorderRuleSubs([]int64{c.ID, c.ID}); err == nil {
		t.Fatal("duplicate IDs accepted in reorder")
	}
	if err := s.ReorderRuleSubs([]int64{c.ID, 999999}); !errors.Is(err, ErrRuleSubNotFound) {
		t.Fatalf("missing ID reorder err = %v", err)
	}

	if err := s.DeleteRuleSubs(a.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RuleSub(a.ID); got != nil {
		t.Fatal("deleted subscription still present")
	}
}
