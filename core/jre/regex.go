// Package jre reproduces the small parts of the Java and Android runtime that
// book sources observe: regular expressions, URLs, escaping, dates, charsets.
package jre

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dlclark/regexp2/v2"
)

// RegexTimeout bounds a single match, so that a source's pattern cannot hang a task.
var RegexTimeout = 3 * time.Second

func init() {
	// goja compiles its own patterns with these defaults.
	regexp2.DefaultMatchTimeout = time.Second
	regexp2.DefaultOptimizationOptions.MaxBacktrackingStackSize = 4 << 20
}

// Regex is a java.util.regex.Pattern as Android runs it: the ICU syntax, with
// \w, \d, \s and \b aware of Unicode.
type Regex struct {
	re     *regexp2.Regexp
	groups int
}

type cachedRegex struct {
	re  *Regex
	err error
}

var (
	regexMu    sync.Mutex
	regexCache = map[string]cachedRegex{}
)

// CompileRegex compiles a Java pattern. Results are cached.
func CompileRegex(pattern string) (*Regex, error) {
	regexMu.Lock()
	c, ok := regexCache[pattern]
	regexMu.Unlock()
	if ok {
		return c.re, c.err
	}
	t, err := translateRegex(pattern)
	if err == nil {
		var re *regexp2.Regexp
		if re, err = regexp2.Compile(t, regexp2.None, regexp2.OptionMaintainCaptureOrder()); err == nil {
			re.MatchTimeout = RegexTimeout
			c.re = &Regex{re: re, groups: len(re.GetGroupNumbers()) - 1}
		}
	}
	c.err = err
	regexMu.Lock()
	if len(regexCache) > 2000 {
		clear(regexCache)
	}
	regexCache[pattern] = c
	regexMu.Unlock()
	return c.re, err
}

// MustRegex is CompileRegex for constant patterns.
func MustRegex(pattern string) *Regex {
	r, err := CompileRegex(pattern)
	if err != nil {
		panic(fmt.Sprintf("regex %q: %v", pattern, err))
	}
	return r
}

// Match is one match. Groups that did not take part have OK false.
type Match struct {
	Groups     []MatchGroup
	Start, End int // byte offsets
	names      func(string) int
}

type MatchGroup struct {
	Text string
	OK   bool
}

// Group returns the text of group i, or "" when it took no part.
func (m *Match) Group(i int) string { return m.Groups[i].Text }

func (r *Regex) wrap(m *regexp2.Match) *Match {
	gs := m.Groups()
	out := &Match{Groups: make([]MatchGroup, len(gs)), names: r.re.GroupNumberFromName}
	for i := range gs {
		if len(gs[i].Captures) > 0 {
			out.Groups[i] = MatchGroup{gs[i].String(), true}
		}
	}
	s, n := m.ByteRange()
	out.Start, out.End = s, s+n
	return out
}

// GroupCount is Matcher.groupCount.
func (r *Regex) GroupCount() int { return r.groups }

// Each calls f for every match until f returns false.
func (r *Regex) Each(s string, f func(*Match) bool) error {
	m, err := r.re.FindStringMatch(s)
	for m != nil && err == nil {
		if !f(r.wrap(m)) {
			return nil
		}
		m, err = r.re.FindNextMatch(m)
	}
	return err
}

// Find returns the first match or nil.
func (r *Regex) Find(s string) (*Match, error) {
	m, err := r.re.FindStringMatch(s)
	if m == nil || err != nil {
		return nil, err
	}
	return r.wrap(m), nil
}

// FindAll returns every match.
func (r *Regex) FindAll(s string) (out []*Match, err error) {
	err = r.Each(s, func(m *Match) bool { out = append(out, m); return true })
	return
}

// Contains reports whether the pattern is found in s. A timeout counts as no match.
func (r *Regex) Contains(s string) bool { ok, _ := r.re.MatchString(s); return ok }

// Matches is String.matches: the whole of s must match.
func (r *Regex) Matches(s string) bool {
	m, err := r.re.FindStringMatch(s)
	if err != nil || m == nil {
		return false
	}
	if b, n := m.ByteRange(); b == 0 && n == len(s) {
		return true
	}
	// A shorter alternative may have won; anchor the pattern and try again.
	full, err := regexp2.Compile(`\A(?:`+r.re.String()+`)\z`, regexp2.None)
	if err != nil {
		return false
	}
	full.MatchTimeout = RegexTimeout
	ok, _ := full.MatchString(s)
	return ok
}

// ReplaceAll is Matcher.replaceAll with Java's $1, ${name} and \ escapes.
// Like Java it fails on a malformed replacement, but only if something matched.
func (r *Regex) ReplaceAll(s, repl string) (string, error) { return r.replace(s, repl, -1) }

// ReplaceFirst is Matcher.replaceFirst.
func (r *Regex) ReplaceFirst(s, repl string) (string, error) { return r.replace(s, repl, 1) }

func (r *Regex) replace(s, repl string, n int) (string, error) {
	var b strings.Builder
	last, count := 0, 0
	var bad error
	err := r.Each(s, func(m *Match) bool {
		b.WriteString(s[last:m.Start])
		if bad = expand(&b, repl, m); bad != nil {
			return false
		}
		last = m.End
		count++
		return count != n
	})
	if bad != nil {
		return "", bad
	}
	if err != nil {
		return "", err
	}
	if count == 0 {
		return s, nil
	}
	b.WriteString(s[last:])
	return b.String(), nil
}

// ReplaceFunc replaces every match by f's result, taken literally.
func (r *Regex) ReplaceFunc(s string, f func(*Match) string) string {
	var b strings.Builder
	last := 0
	if err := r.Each(s, func(m *Match) bool {
		b.WriteString(s[last:m.Start])
		b.WriteString(f(m))
		last = m.End
		return true
	}); err != nil {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// MustReplace is ReplaceAll for constant, valid replacements; on a timeout it returns s.
func (r *Regex) MustReplace(s, repl string) string {
	if out, err := r.ReplaceAll(s, repl); err == nil {
		return out
	}
	return s
}

// Split is Pattern.split with a negative limit: trailing empty strings stay.
func (r *Regex) Split(s string) []string {
	var out []string
	last := 0
	r.Each(s, func(m *Match) bool {
		if m.End == 0 {
			return true // no leading empty string for a zero-width match
		}
		out = append(out, s[last:m.Start])
		last = m.End
		return true
	})
	return append(out, s[last:])
}

func expand(b *strings.Builder, repl string, m *Match) error {
	for i := 0; i < len(repl); i++ {
		switch c := repl[i]; c {
		case '\\':
			i++
			if i == len(repl) {
				return errors.New("character to be escaped is missing")
			}
			b.WriteByte(repl[i])
		case '$':
			i++
			if i == len(repl) {
				return errors.New("Illegal group reference: group index is missing")
			}
			if repl[i] == '{' {
				e := strings.IndexByte(repl[i:], '}')
				if e < 2 {
					return errors.New("named capturing group is missing trailing '}'")
				}
				n := m.names(repl[i+1 : i+e])
				if n < 0 || n >= len(m.Groups) {
					return fmt.Errorf("No group with name {%s}", repl[i+1:i+e])
				}
				b.WriteString(m.Groups[n].Text)
				i += e
				continue
			}
			if repl[i] < '0' || repl[i] > '9' {
				return errors.New("Illegal group reference")
			}
			n := int(repl[i] - '0')
			if n >= len(m.Groups) {
				return fmt.Errorf("No group %d", n)
			}
			for i+1 < len(repl) && repl[i+1] >= '0' && repl[i+1] <= '9' {
				next := n*10 + int(repl[i+1]-'0')
				if next >= len(m.Groups) {
					break
				}
				n = next
				i++
			}
			b.WriteString(m.Groups[n].Text)
		default:
			b.WriteByte(c)
		}
	}
	return nil
}

// QuoteReplacement is Matcher.quoteReplacement.
func QuoteReplacement(s string) string {
	return strings.NewReplacer(`\`, `\\`, `$`, `\$`).Replace(s)
}
