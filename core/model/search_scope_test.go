package model

import (
	"reflect"
	"testing"
)

func TestSearchScopeEncoding(t *testing.T) {
	if got := string(AllSearchScope()); got != "" {
		t.Fatalf("all scope = %q, want empty", got)
	}
	if got := string(GroupSearchScope([]string{" 玄幻 ", "轻小说", "", "玄幻"})); got != "玄幻,轻小说" {
		t.Fatalf("group scope = %q", got)
	}
	src := &BookSource{Name: "书:源::名", URL: "https://example.com"}
	s := SourceSearchScope(src)
	if got, want := string(s), "书源名::https://example.com"; got != want {
		t.Fatalf("source scope = %q, want %q", got, want)
	}
	if !s.IsSource() || s.IsAll() {
		t.Fatal("source scope not recognized as single source")
	}
	if s.SourceName() != "书源名" || s.SourceURL() != "https://example.com" {
		t.Fatalf("source parts = %q, %q", s.SourceName(), s.SourceURL())
	}
	if got, want := s.Description(), "仅搜索 书源名"; got != want {
		t.Fatalf("source description = %q, want %q", got, want)
	}
	if string(SourceSearchScope(nil)) != "" {
		t.Fatal("nil source should mean all")
	}
}

func TestSearchScopeParsingAndDescriptions(t *testing.T) {
	all := ParseSearchScope("  ")
	if !all.IsAll() || all.IsSource() || all.Description() != "全部书源" {
		t.Fatalf("all scope parsed wrongly: %q %q", all, all.Description())
	}
	groups := ParseSearchScope(" 玄幻, 轻小说 ,, ")
	if groups.IsAll() || groups.IsSource() {
		t.Fatal("group scope misclassified")
	}
	if got, want := groups.Groups(), []string{"玄幻", "轻小说"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %v, want %v", got, want)
	}
	if got, want := groups.Description(), "分组（玄幻、轻小说）"; got != want {
		t.Fatalf("description = %q, want %q", got, want)
	}
	src := ParseSearchScope("显示名::https://example.com/a::b")
	if got := src.SourceName(); got != "显示名" {
		t.Fatalf("name = %q", got)
	}
	if got := src.SourceURL(); got != "https://example.com/a::b" {
		t.Fatalf("url = %q", got)
	}
}

func TestSearchScopeSingleGroup(t *testing.T) {
	cases := []struct {
		scope SearchScope
		want  string
	}{
		{"", ""},
		{"玄幻", "玄幻"},
		{"玄幻,轻小说", ""},
		{"玄幻,", ""},
		{"名::https://example.com", ""},
	}
	for _, c := range cases {
		if got := c.scope.SingleGroup(); got != c.want {
			t.Errorf("SingleGroup(%q) = %q, want %q", c.scope, got, c.want)
		}
	}
}

func TestResolveSearchScopeGroups(t *testing.T) {
	// The sources are in custom order; the union must preserve it and not
	// duplicate a source that belongs to both groups.
	sources := []*BookSource{
		{URL: "u1", Name: "一", Group: "玄幻,都市"},
		{URL: "u2", Name: "二", Group: "轻小说"},
		{URL: "u3", Name: "三", Group: "历史"},
	}
	res := ResolveSearchScope("轻小说,玄幻", sources)
	if got, want := sourceURLs(res.Sources), []string{"u1", "u2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %v, want %v", got, want)
	}
	if res.Changed || res.MissingSource {
		t.Fatalf("unexpected resolution flags: %+v", res)
	}
	if res.Scope != "轻小说,玄幻" {
		t.Fatalf("scope changed to %q", res.Scope)
	}
}

func TestResolveSearchScopeExactGroupMatch(t *testing.T) {
	sources := []*BookSource{
		{URL: "u1", Name: "一", Group: "玄幻都市"},
		{URL: "u2", Name: "二", Group: "玄幻"},
	}
	res := ResolveSearchScope("玄幻", sources)
	if got, want := sourceURLs(res.Sources), []string{"u2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %v, want %v", got, want)
	}
}

func TestResolveSearchScopePrunesAndFallsBack(t *testing.T) {
	sources := []*BookSource{
		{URL: "u1", Name: "一", Group: "玄幻"},
		{URL: "u2", Name: "二", Group: "都市"},
	}
	// One missing group is dropped and the remaining group still applies.
	res := ResolveSearchScope("不存在,都市", sources)
	if got, want := sourceURLs(res.Sources), []string{"u2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %v, want %v", got, want)
	}
	if !res.Changed || string(res.Scope) != "都市" {
		t.Fatalf("pruned scope = %q changed=%v", res.Scope, res.Changed)
	}

	// No group matches any source: fall back to all sources and clear the scope.
	res = ResolveSearchScope("不存在,也没有", sources)
	if got, want := sourceURLs(res.Sources), []string{"u1", "u2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback sources = %v, want %v", got, want)
	}
	if !res.Changed || !res.Scope.IsAll() {
		t.Fatalf("fallback scope = %q changed=%v", res.Scope, res.Changed)
	}
}

func TestResolveSearchScopeAllAndSingleSource(t *testing.T) {
	sources := []*BookSource{
		{URL: "u1", Name: "一", Group: "玄幻"},
		{URL: "u2", Name: "二", Group: "都市"},
	}
	res := ResolveSearchScope("", sources)
	if got, want := sourceURLs(res.Sources), []string{"u1", "u2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("all sources = %v, want %v", got, want)
	}
	if res.Changed || res.MissingSource {
		t.Fatalf("unexpected all flags: %+v", res)
	}

	src := SourceSearchScope(sources[1])
	res = ResolveSearchScope(src, sources)
	if got, want := sourceURLs(res.Sources), []string{"u2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("single source = %v, want %v", got, want)
	}
	if res.Changed || res.MissingSource || res.Scope != src {
		t.Fatalf("unexpected single resolution: %+v", res)
	}

	// Disabled or unsupported sources are not in searchable, so the scope is
	// reported missing rather than silently searching another source.
	missing := SourceSearchScope(&BookSource{Name: "停", URL: "gone"})
	res = ResolveSearchScope(missing, sources)
	if len(res.Sources) != 0 || !res.MissingSource || res.Changed || res.Scope != missing {
		t.Fatalf("missing single source = %+v", res)
	}
}

func sourceURLs(sources []*BookSource) []string {
	out := make([]string, 0, len(sources))
	for _, src := range sources {
		out = append(out, src.URL)
	}
	return out
}
