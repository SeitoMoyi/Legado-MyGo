package model

import (
	"strings"
	"testing"
	"time"

	"legado-mygo/core/jre"
)

func TestParseReplaceRulesCurrentOldAndInvalid(t *testing.T) {
	raw := `[
		{"id":101,"name":"清理","group":"正文","pattern":"foo","replacement":"bar","scope":"书一","scopeTitle":true,"scopeContent":false,"excludeScope":"排除","isEnabled":false,"isRegex":false,"timeoutMillisecond":0,"order":7,"futureField":{"x":1}},
		{"id":102,"pattern":"","regex":"舊字","replaceSummary":"旧规则","replacement":"新字","isRegex":true,"useTo":"书二","enable":true,"serialNumber":3,"oldExtra":"keep"},
		{"id":103,"pattern":"("},
		{"id":104,"pattern":"a|"},
		{"id":105,"pattern":"a|"},
		{"id":106,"pattern":"a\\|"},
		"not-an-object"
	]`
	rules, skipped, err := ParseReplaceRules(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 3 || skipped != 4 {
		t.Fatalf("len=%d skipped=%d, want 3 and 4", len(rules), skipped)
	}
	r := rules[0]
	if r.ID != 101 || r.TimeoutMillisecond != 0 || r.Timeout() != 3*time.Second || !r.ScopeTitle || r.ScopeContent || r.IsEnabled || r.IsRegex {
		t.Fatalf("current fields = %+v", r)
	}
	if v, ok := r.Extra.Get("futureField"); !ok || v == nil {
		t.Fatalf("futureField lost: %v, %v", v, ok)
	}
	old := rules[1]
	if old.ID != 102 || old.Pattern != "舊字" || old.Name != "旧规则" || old.Scope != "书二" || !old.IsEnabled || old.Order != 3 || !old.ScopeContent || old.ScopeTitle {
		t.Fatalf("old fields = %+v", old)
	}
	if v, ok := old.Extra.Get("oldExtra"); !ok || v != "keep" {
		t.Fatalf("oldExtra = %v, %v", v, ok)
	}
	if _, ok := old.Extra.Get("regex"); ok {
		t.Fatal("old alias leaked into extra fields")
	}
	reloaded, err := ParseReplaceRule(r.JSON())
	if err != nil || !reloaded.Same(r) {
		t.Fatalf("round trip: %+v, %v", reloaded, err)
	}
	oldRound, err := ParseReplaceRule(old.JSON())
	if err != nil || oldRound.Pattern != old.Pattern || oldRound.Extra == nil {
		t.Fatalf("old round trip: %+v, %v", oldRound, err)
	}
}

func TestReplaceRuleValidationAndDefaults(t *testing.T) {
	r := NewReplaceRule()
	if !r.IsEnabled || !r.IsRegex || !r.ScopeContent || r.ScopeTitle || r.Timeout() != 3*time.Second {
		t.Fatalf("defaults = %+v", r)
	}
	for _, tc := range []struct {
		pattern string
		valid   bool
	}{
		{"", false},
		{"(", false},
		{"abc|", false},
		{`abc\|`, true},
		{`abc\\|`, false},
	} {
		r := NewReplaceRule()
		r.Pattern = tc.pattern
		if got := r.Valid(); got != tc.valid {
			t.Errorf("pattern %q valid=%v, want %v", tc.pattern, got, tc.valid)
		}
	}
	if got := (&ReplaceRule{Pattern: `a\|`, IsRegex: true}).Timeout(); got != 3*time.Second {
		t.Errorf("non-positive timeout = %v", got)
	}
}

func TestReplaceRulesJSONKeepsUnknownFields(t *testing.T) {
	v, err := jre.ParseJSON(`{"id":1,"pattern":"x","future":"yes"}`)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseReplaceRule(jre.JSON(v))
	if err != nil {
		t.Fatal(err)
	}
	out := ReplaceRulesJSON([]*ReplaceRule{r})
	if !strings.Contains(out, `"future":"yes"`) || !strings.HasPrefix(out, "[") {
		t.Fatalf("export = %s", out)
	}
}

func TestBookUseReplaceRuleDefaults(t *testing.T) {
	normal := &Book{Name: "书"}
	if !normal.UseReplaceRule() {
		t.Fatal("normal book should use replacement rules by default")
	}
	epub := &Book{Name: "书", Origin: LocalOrigin, Type: BookText | BookLocal, OriginName: "book.epub"}
	if epub.UseReplaceRule() {
		t.Fatal("local EPUB should disable replacement rules by default")
	}
	epub.SetUseReplaceRule(true)
	if !epub.UseReplaceRule() || epub.ReadConfig == nil || epub.ReadConfig.UseReplaceRule == nil || !*epub.ReadConfig.UseReplaceRule {
		t.Fatal("explicit EPUB switch was not saved")
	}
	normal.SetUseReplaceRule(false)
	if normal.UseReplaceRule() {
		t.Fatal("explicit switch off was ignored")
	}
}
