package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

func TestTxtTocRulesCRUDOrderResetAndExtra(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	a := &model.TxtTocRule{ID: 2, Name: "乙", Rule: "^乙", Example: "乙1", SerialNumber: 20, Enable: true}
	a.Extra = jre.NewObject()
	a.Extra.Set("future", "keep")
	b := &model.TxtTocRule{ID: 1, Name: "甲", Rule: "^甲", SerialNumber: 10, Enable: false}
	c := &model.TxtTocRule{ID: -1, Name: "默认", Rule: "^默认", SerialNumber: 0, Enable: true}
	if err := s.SaveTxtTocRules(a, b, c); err != nil {
		t.Fatal(err)
	}
	list, err := s.TxtTocRules()
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].ID != -1 || list[1].ID != 1 || list[2].ID != 2 {
		t.Fatalf("order = %d %d %d", list[0].ID, list[1].ID, list[2].ID)
	}
	if v, ok := list[2].Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("extra = %v, %v", v, ok)
	}
	enabled, err := s.EnabledTxtTocRules()
	if err != nil || len(enabled) != 2 || enabled[0].ID != -1 || enabled[1].ID != 2 {
		t.Fatalf("enabled = %+v, %v", enabled, err)
	}
	n, err := s.TxtTocRuleCount()
	if err != nil || n != 3 {
		t.Fatalf("count = %d, %v", n, err)
	}
	one, err := s.TxtTocRule(2)
	if err != nil || one == nil || one.Rule != "^乙" || one.Example != "乙1" {
		t.Fatalf("one = %+v, %v", one, err)
	}
	if missing, err := s.TxtTocRule(999); err != nil || missing != nil {
		t.Fatalf("missing = %+v, %v", missing, err)
	}
	a.Enable = false
	if err := s.SaveTxtTocRule(a); err != nil {
		t.Fatal(err)
	}
	enabled, _ = s.EnabledTxtTocRules()
	if len(enabled) != 1 || enabled[0].ID != -1 {
		t.Fatalf("enabled after disable = %+v", enabled)
	}

	if err := s.ReorderTxtTocRules([]int64{2, 1, -1}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.TxtTocRules()
	if list[0].ID != 2 || list[1].ID != 1 || list[2].ID != -1 || list[0].SerialNumber != 1 || list[2].SerialNumber != 3 {
		t.Fatalf("reordered = %+v", list)
	}
	if err := s.ReorderTxtTocRules([]int64{2, 2}); err == nil {
		t.Fatal("duplicate IDs should fail")
	}
	if err := s.ReorderTxtTocRules([]int64{2, 999}); !errors.Is(err, ErrTxtTocRuleNotFound) {
		t.Fatalf("missing id error = %v", err)
	}

	custom := &model.TxtTocRule{ID: 50, Name: "我的规则", Rule: "^我", SerialNumber: 2, Enable: true}
	defaults := []*model.TxtTocRule{
		{ID: -1, Name: "默认一", Rule: "^一", SerialNumber: 0, Enable: true},
		{ID: -2, Name: "默认二", Rule: "^二", SerialNumber: 1, Enable: false},
	}
	if err := s.ResetDefaultTxtTocRules(append(defaults, custom)); err != nil {
		t.Fatal(err)
	}
	list, _ = s.TxtTocRules()
	if len(list) != 5 {
		t.Fatalf("after reset = %+v", list)
	}
	foundCustom := false
	for _, r := range list {
		if r.ID == 50 && r.Name == "我的规则" {
			foundCustom = true
		}
		if r.ID == -1 && r.Name != "默认一" {
			t.Fatalf("negative default not replaced: %+v", r)
		}
	}
	if !foundCustom {
		t.Fatalf("custom rule lost on reset: %+v", list)
	}

	if err := s.DeleteTxtTocRules(50, 999); err != nil {
		t.Fatal(err)
	}
	list, _ = s.TxtTocRules()
	if len(list) != 4 {
		t.Fatalf("after delete = %+v", list)
	}
	for _, r := range list {
		if r.ID == 50 || r.ID == 999 {
			t.Fatalf("deleted rule still present: %+v", r)
		}
	}
}

func TestTxtTocRulesMigrationAddsExtraAndKeepsRows(t *testing.T) {
	p := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	// Schema at version 4, right before txt_toc_rules.extra was added.
	for _, m := range migrations[:4] {
		if _, err := raw.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec("PRAGMA user_version = 4"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO txt_toc_rules (id, name, rule, example, sort, enabled) VALUES (7, '旧规则', '^旧$', '旧例', 3, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	defer s.Close()
	if v, _ := s.Version(); v != len(migrations) {
		t.Fatalf("version = %d, want %d", v, len(migrations))
	}
	if _, err := s.db.Exec(`UPDATE txt_toc_rules SET extra = '{"new":true}' WHERE id = 7`); err != nil {
		t.Fatalf("extra column missing after migration: %v", err)
	}
	r, err := s.TxtTocRule(7)
	if err != nil || r == nil || r.Name != "旧规则" || r.SerialNumber != 3 || !r.Enable {
		t.Fatalf("row after migration = %+v, %v", r, err)
	}
	if v, ok := r.Extra.Get("new"); !ok || v != true {
		t.Fatalf("extra after migration = %v, %v", v, ok)
	}
}
