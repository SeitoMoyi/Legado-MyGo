package rule

import (
	"fmt"
	"strings"

	"legado-mygo/core/jre"
)

// narrow applies every pattern but the last: each keeps only what it matched.
func narrow(s string, patterns []string) (string, *jre.Regex, error) {
	for i, p := range patterns {
		re, err := jre.CompileRegex(p)
		if err != nil {
			return "", nil, fmt.Errorf("正则 %q：%w", p, err)
		}
		if i == len(patterns)-1 {
			return s, re, nil
		}
		var b strings.Builder
		if err := re.Each(s, func(m *jre.Match) bool { b.WriteString(m.Group(0)); return true }); err != nil {
			return "", nil, err
		}
		s = b.String()
	}
	return s, nil, nil
}

// RegexGroups returns the groups of the first match, or nil. Like the original
// it fails when a group took no part in the match.
func RegexGroups(s string, patterns []string) ([]string, error) {
	s, re, err := narrow(s, patterns)
	if err != nil || re == nil {
		return nil, err
	}
	m, err := re.Find(s)
	if err != nil || m == nil {
		return nil, err
	}
	out := make([]string, len(m.Groups))
	for i, g := range m.Groups {
		if !g.OK {
			return nil, fmt.Errorf("正则 %q 的第 %d 组没有内容", patterns[len(patterns)-1], i)
		}
		out[i] = g.Text
	}
	return out, nil
}

// RegexAll returns the groups of every match.
func RegexAll(s string, patterns []string) (all [][]string, err error) {
	s, re, err := narrow(s, patterns)
	if err != nil || re == nil {
		return nil, err
	}
	err = re.Each(s, func(m *jre.Match) bool {
		out := make([]string, len(m.Groups))
		for i, g := range m.Groups {
			out[i] = g.Text
		}
		all = append(all, out)
		return true
	})
	return
}
