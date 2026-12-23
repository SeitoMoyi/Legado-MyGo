package model

import "testing"

func TestRuleSubJSONPreservesFieldsAndUnknownKeys(t *testing.T) {
	raw := []byte(`[
		{"id": 10, "name": "源", "url": "https://a.test/src.json", "type": 0, "customOrder": 1, "autoUpdate": true, "update": 99, "future": "x"},
		{"id": 11, "name": "RSS", "url": "https://a.test/rss.json", "type": 1, "customOrder": 2},
		{"id": 12, "name": "未知类型", "url": "https://a.test/u", "type": 7, "customOrder": 3}
	]`)
	list, skipped, err := ParseRuleSubs(raw)
	if err != nil || skipped != 0 || len(list) != 3 {
		t.Fatalf("ParseRuleSubs = %v, %d, %v", list, skipped, err)
	}
	if list[0].ID != 10 || !list[0].AutoUpdate || list[0].Update != 99 {
		t.Fatalf("row 0 = %+v", list[0])
	}
	out := list[0].Object()
	if v, _ := out.Get("future"); v != "x" {
		t.Fatalf("unknown field lost: %v", out)
	}
	if list[1].Type != RuleSubTypeRSS || list[2].Type != 7 {
		t.Fatalf("types = %d, %d", list[1].Type, list[2].Type)
	}

	parsed, _, err := ParseRuleSubs([]byte(RuleSubsJSON(list)))
	if err != nil || len(parsed) != 3 || parsed[0].Update != 99 || parsed[0].Type != 0 {
		t.Fatalf("round-trip = %+v, %v", parsed, err)
	}
	if err := (&RuleSub{Name: "", URL: "https://a.test"}).Validate(); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := (&RuleSub{Name: "n", URL: " "}).Validate(); err == nil {
		t.Fatal("blank url accepted")
	}
}
