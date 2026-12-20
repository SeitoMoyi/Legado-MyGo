package model

import (
	"regexp"
	"strings"
)

var sourceGroupSplit = regexp.MustCompile(`[,;，；]`)

// SplitSourceGroups reads the group list as Android's
// AppPattern.splitGroupRegex does: comma, Chinese comma, or semicolon.
func SplitSourceGroups(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range sourceGroupSplit.Split(raw, -1) {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// CollectSourceGroups lists the distinct groups of sources in first-seen order.
func CollectSourceGroups(sources []*BookSource) []string {
	var out []string
	seen := map[string]bool{}
	for _, src := range sources {
		if src == nil {
			continue
		}
		for _, group := range SplitSourceGroups(src.Group) {
			if !seen[group] {
				seen[group] = true
				out = append(out, group)
			}
		}
	}
	return out
}

// SourceGroups returns the source's groups as a clean list.
func (s *BookSource) SourceGroups() []string { return SplitSourceGroups(s.Group) }

// HasSourceGroup reports whether the source is in exactly this group.
func (s *BookSource) HasSourceGroup(group string) bool {
	group = strings.TrimSpace(group)
	if group == "" {
		return false
	}
	for _, item := range s.SourceGroups() {
		if item == group {
			return true
		}
	}
	return false
}

// AddSourceGroups adds groups without duplicates. Groups may be passed one by
// one or separated like a stored group list.
func (s *BookSource) AddSourceGroups(groups ...string) {
	current := s.SourceGroups()
	seen := map[string]bool{}
	for _, group := range current {
		seen[group] = true
	}
	changed := false
	for _, raw := range groups {
		for _, group := range SplitSourceGroups(raw) {
			if !seen[group] {
				seen[group] = true
				current = append(current, group)
				changed = true
			}
		}
	}
	if changed || (len(current) > 0 && s.Group == "") {
		s.Group = strings.Join(current, ",")
	}
}

// RemoveSourceGroups removes exact group names and leaves the rest in order.
func (s *BookSource) RemoveSourceGroups(groups ...string) {
	remove := map[string]bool{}
	for _, raw := range groups {
		for _, group := range SplitSourceGroups(raw) {
			remove[group] = true
		}
	}
	if len(remove) == 0 {
		return
	}
	current := s.SourceGroups()
	out := current[:0]
	changed := false
	for _, group := range current {
		if remove[group] {
			changed = true
			continue
		}
		out = append(out, group)
	}
	if changed {
		s.Group = strings.Join(out, ",")
	}
}
