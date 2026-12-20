package model

import "strings"

// SearchScopeSetting is the SQLite settings key and Android config.xml key.
const SearchScopeSetting = "searchScope"

// SearchScope is the user's search range in the same encoding Android stores.
// "" means every enabled searchable source, a value with "::" names one source
// as "name::url", and anything else is a comma-separated list of groups.
type SearchScope string

// AllSearchScope searches every enabled searchable source.
func AllSearchScope() SearchScope { return "" }

// GroupSearchScope searches the union of the given groups.
func GroupSearchScope(groups []string) SearchScope {
	clean := make([]string, 0, len(groups))
	seen := map[string]bool{}
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group == "" || seen[group] {
			continue
		}
		seen[group] = true
		clean = append(clean, group)
	}
	return SearchScope(strings.Join(clean, ","))
}

// SourceSearchScope searches only src. The name has colons removed so the first
// "::" always separates the name from the URL.
func SourceSearchScope(src *BookSource) SearchScope {
	if src == nil {
		return AllSearchScope()
	}
	return SearchScope(strings.ReplaceAll(src.Name, ":", "") + "::" + src.URL)
}

// ParseSearchScope reads a stored scope value.
func ParseSearchScope(raw string) SearchScope { return SearchScope(strings.TrimSpace(raw)) }

func (s SearchScope) raw() string { return strings.TrimSpace(string(s)) }

// IsAll reports whether the scope covers every searchable source.
func (s SearchScope) IsAll() bool { return s.raw() == "" }

// IsSource reports whether the scope names one book source.
func (s SearchScope) IsSource() bool { return strings.Contains(s.raw(), "::") }

// SourceName returns the display name of a single-source scope.
func (s SearchScope) SourceName() string {
	if !s.IsSource() {
		return ""
	}
	name, _, _ := strings.Cut(s.raw(), "::")
	return name
}

// SourceURL returns the book source URL of a single-source scope.
func (s SearchScope) SourceURL() string {
	if !s.IsSource() {
		return ""
	}
	_, url, _ := strings.Cut(s.raw(), "::")
	return url
}

// Groups splits a group scope into its trimmed, non-empty group names.
func (s SearchScope) Groups() []string {
	if s.IsAll() || s.IsSource() {
		return nil
	}
	var out []string
	for _, item := range strings.Split(s.raw(), ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

// Description is the short Chinese text shown on the search scope bar.
func (s SearchScope) Description() string {
	if s.IsAll() {
		return "全部书源"
	}
	if s.IsSource() {
		name := s.SourceName()
		if name == "" {
			name = s.SourceURL()
		}
		return "仅搜索 " + name
	}
	return "分组（" + strings.Join(s.Groups(), "、") + "）"
}

// SingleGroup is the group Android saves in config.xml's searchGroup: present
// only when the scope is exactly one group. Android checks the raw string, so
// a comma or "::" anywhere keeps it empty.
func (s SearchScope) SingleGroup() string {
	if s.IsAll() || s.IsSource() || strings.Contains(s.raw(), ",") {
		return ""
	}
	return s.raw()
}

// SearchScopeResolution is what a scope resolves to against the current
// enabled searchable sources.
type SearchScopeResolution struct {
	Sources       []*BookSource
	Scope         SearchScope
	Changed       bool // the persisted scope should be updated
	MissingSource bool // the single source is not enabled and searchable
}

// ResolveSearchScope selects the sources a scope searches. Groups with no
// matching source are dropped, and when none remain the scope falls back to all
// searchable sources, as Android does.
func ResolveSearchScope(scope SearchScope, searchable []*BookSource) SearchScopeResolution {
	raw := scope.raw()
	res := SearchScopeResolution{Scope: SearchScope(raw)}
	if raw == "" {
		res.Sources = append([]*BookSource(nil), searchable...)
		return res
	}
	if strings.Contains(raw, "::") {
		url := scope.SourceURL()
		for _, src := range searchable {
			if src != nil && src.URL == url {
				res.Sources = []*BookSource{src}
				return res
			}
		}
		res.MissingSource = true
		return res
	}

	groups := scope.Groups()
	valid := make([]string, 0, len(groups))
	seenGroup := map[string]bool{}
	for _, group := range groups {
		if seenGroup[group] {
			continue
		}
		matched := false
		for _, src := range searchable {
			if src != nil && src.HasSourceGroup(group) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		seenGroup[group] = true
		valid = append(valid, group)
	}
	if len(valid) == 0 {
		res.Sources = append([]*BookSource(nil), searchable...)
		res.Scope = AllSearchScope()
		res.Changed = true
		return res
	}

	for _, src := range searchable {
		if src == nil {
			continue
		}
		for _, group := range valid {
			if src.HasSourceGroup(group) {
				res.Sources = append(res.Sources, src)
				break
			}
		}
	}
	next := GroupSearchScope(valid)
	res.Scope = next
	res.Changed = string(next) != raw
	return res
}
