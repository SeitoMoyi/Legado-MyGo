package model

import (
	"strings"

	"legado-mygo/core/jre"
)

// Clone returns a copy of the source that shares no rule or Extra maps with it.
func (s *BookSource) Clone() *BookSource {
	if s == nil {
		return nil
	}
	c := *s
	c.Extra = cloneObject(s.Extra)
	if s.Explore != nil {
		r := *s.Explore
		r.Extra = cloneObject(s.Explore.Extra)
		c.Explore = &r
	}
	if s.Search != nil {
		r := *s.Search
		r.Extra = cloneObject(s.Search.Extra)
		c.Search = &r
	}
	if s.Info != nil {
		r := *s.Info
		r.Extra = cloneObject(s.Info.Extra)
		c.Info = &r
	}
	if s.Toc != nil {
		r := *s.Toc
		r.Extra = cloneObject(s.Toc.Extra)
		c.Toc = &r
	}
	if s.Content != nil {
		r := *s.Content
		r.Extra = cloneObject(s.Content.Extra)
		c.Content = &r
	}
	if s.Review != nil {
		r := *s.Review
		if o, ok := r.Value.(*jre.Object); ok {
			r.Value = cloneObject(o)
		}
		c.Review = &r
	}
	return &c
}

func isInvalidGroup(g string) bool {
	return strings.Contains(g, "失效") || g == "校验超时"
}

func (s *BookSource) invalidGroups() []string {
	var out []string
	for _, g := range s.SourceGroups() {
		if isInvalidGroup(g) {
			out = append(out, g)
		}
	}
	return out
}

// InvalidGroupNames lists the check failure groups, like Android's
// getInvalidGroupNames.
func (s *BookSource) InvalidGroupNames() string {
	return strings.Join(s.invalidGroups(), ", ")
}

// HasInvalidGroup reports whether any check failure group is set.
func (s *BookSource) HasInvalidGroup() bool {
	return len(s.invalidGroups()) > 0
}

// RemoveInvalidGroups drops only failure groups, never the user's own groups.
func (s *BookSource) RemoveInvalidGroups() {
	groups := s.SourceGroups()
	kept := make([]string, 0, len(groups))
	for _, g := range groups {
		if !isInvalidGroup(g) {
			kept = append(kept, g)
		}
	}
	if len(kept) != len(groups) {
		s.Group = strings.Join(kept, ",")
	}
}

// AddErrorComment prepends a "// Error: ..." block above existing comments.
func (s *BookSource) AddErrorComment(msg string) {
	// An empty line ends the entry, so one inside msg would leave its rest
	// among the user's own words at the next check.
	entry := "// Error: " + strings.ReplaceAll(msg, "\n\n", "\n")
	if strings.TrimSpace(s.Comment) == "" {
		s.Comment = entry
	} else {
		s.Comment = entry + "\n\n" + s.Comment
	}
}

// RemoveErrorComment removes "// Error: ..." blocks and keeps the user's own
// comment paragraphs together.
func (s *BookSource) RemoveErrorComment() {
	if s.Comment == "" {
		return
	}
	parts := strings.Split(s.Comment, "\n\n")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if !strings.HasPrefix(p, "// Error: ") {
			kept = append(kept, p)
		}
	}
	s.Comment = strings.Join(kept, "\n\n")
}
