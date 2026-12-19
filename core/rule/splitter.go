// Package rule evaluates the selector rules of a book source: the jsoup
// shorthand, CSS, XPath, JSONPath and regular expressions, with the "&&", "||"
// and "%%" combinations. Behaviour follows CCSSNE/legado (see NOTICE.md).
package rule

import (
	"errors"
	"fmt"
	"strings"
)

// Splitter cuts a rule string at separators that are outside brackets. It is
// a port of RuleAnalyzer: which separator wins, and when, is part of the rule
// language, so its order of steps is kept.
//
// All separators are ASCII, so byte positions are safe.
type Splitter struct {
	s        string
	pos      int
	start    int
	startX   int
	rules    []string
	step     int
	code     bool
	Operator string // the separator that split the rule, "" when none did
}

var errRange = errors.New("规则不完整，读到了末尾之外")

// NewSplitter makes a splitter. With code set, brackets balance as in JSON or
// JavaScript; otherwise as in a selector.
func NewSplitter(s string, code bool) *Splitter { return &Splitter{s: s, code: code} }

// Trim skips "@" and white space in front of the rule.
func (a *Splitter) Trim() error {
	skip := func() (bool, error) {
		if a.pos >= len(a.s) {
			return false, errRange
		}
		return a.s[a.pos] == '@' || a.s[a.pos] < '!', nil
	}
	moved := false
	for {
		more, err := skip()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		a.pos++
		moved = true
	}
	if moved {
		a.start, a.startX = a.pos, a.pos
	}
	return nil
}

// Reset lets the splitter be used again for Inner.
func (a *Splitter) Reset() { a.pos, a.startX = 0, 0 }

func (a *Splitter) consumeTo(seq string) bool {
	a.start = a.pos
	if a.pos > len(a.s) {
		return false
	}
	i := strings.Index(a.s[a.pos:], seq)
	if i < 0 {
		return false
	}
	a.pos += i
	return true
}

func (a *Splitter) consumeToAny(seqs []string) bool {
	for p := a.pos; p < len(a.s); p++ {
		for _, s := range seqs {
			if strings.HasPrefix(a.s[p:], s) {
				a.step, a.pos = len(s), p
				return true
			}
		}
	}
	return false
}

func (a *Splitter) findBracket() int {
	if i := strings.IndexAny(a.s[a.pos:], "[("); i >= 0 {
		return a.pos + i
	}
	return -1
}

func (a *Splitter) balancedCode(open, close byte) (bool, error) {
	pos, depth, other := a.pos, 0, 0
	var single, double bool
	for {
		if pos == len(a.s) {
			break
		}
		if pos > len(a.s) {
			return false, errRange
		}
		c := a.s[pos]
		pos++
		if c == '\\' {
			pos++
		} else {
			if c == '\'' && !double {
				single = !single
			} else if c == '"' && !single {
				double = !double
			}
			if !single && !double {
				switch {
				case c == '[':
					depth++
				case c == ']':
					depth--
				case depth == 0 && c == open:
					other++
				case depth == 0 && c == close:
					other--
				}
			}
		}
		if depth <= 0 && other <= 0 {
			break
		}
	}
	if depth > 0 || other > 0 {
		return false, nil
	}
	a.pos = pos
	return true, nil
}

func (a *Splitter) balancedRule(open, close byte) (bool, error) {
	pos, depth := a.pos, 0
	var single, double bool
	for {
		if pos == len(a.s) {
			break
		}
		if pos > len(a.s) {
			return false, errRange
		}
		c := a.s[pos]
		pos++
		if c == '\'' && !double {
			single = !single
		} else if c == '"' && !single {
			double = !double
		}
		switch {
		case single || double:
		case c == '\\':
			pos++
		case c == open:
			depth++
		case c == close:
			depth--
		}
		if depth <= 0 {
			break
		}
	}
	if depth > 0 {
		return false, nil
	}
	a.pos = pos
	return true, nil
}

func (a *Splitter) skipBracket(at int) error {
	a.pos = at
	open, close := a.s[at], byte(')')
	if open == '[' {
		close = ']'
	}
	f := a.balancedRule
	if a.code {
		f = a.balancedCode
	}
	ok, err := f(open, close)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s后未平衡", a.s[:a.start])
	}
	return nil
}

func (a *Splitter) rest(from int) string {
	if from >= len(a.s) {
		return ""
	}
	return a.s[from:]
}

// Split cuts the rule. With several separators the first one found decides,
// and the others are then left inside the parts.
func (a *Splitter) Split(seps ...string) ([]string, error) {
	a.rules = nil
	if len(seps) == 1 {
		a.Operator = seps[0]
		if !a.consumeTo(a.Operator) {
			return append(a.rules, a.rest(a.startX)), nil
		}
		a.step = len(a.Operator)
		return a.splitNext()
	}
	for {
		if !a.consumeToAny(seps) {
			return append(a.rules, a.rest(a.startX)), nil
		}
		end := a.pos
		a.pos = a.start
		for {
			st := a.findBracket()
			if st == -1 || st > end {
				a.rules = []string{a.s[a.startX:end]}
				a.Operator = a.s[end : end+a.step]
				return a.take(end, st)
			}
			if err := a.skipBracket(st); err != nil {
				return nil, err
			}
			if end <= a.pos {
				break
			}
		}
		a.start = a.pos
	}
}

// take adds the parts after end up to the next bracket at st.
func (a *Splitter) take(end, st int) ([]string, error) {
	a.pos = end + a.step
	for a.consumeTo(a.Operator) && (st == -1 || a.pos < st) {
		a.rules = append(a.rules, a.s[a.start:a.pos])
		a.pos += a.step
	}
	if st != -1 && a.pos > st {
		a.startX = a.start
		return a.splitNext()
	}
	a.rules = append(a.rules, a.rest(a.pos))
	return a.rules, nil
}

func (a *Splitter) splitNext() ([]string, error) {
	for {
		end := a.pos
		a.pos = a.start
		for {
			st := a.findBracket()
			if st == -1 || st > end {
				a.rules = append(a.rules, a.s[a.startX:end])
				return a.take(end, st)
			}
			if err := a.skipBracket(st); err != nil {
				return nil, err
			}
			if end <= a.pos {
				break
			}
		}
		a.start = a.pos
		if !a.consumeTo(a.Operator) {
			return append(a.rules, a.rest(a.startX)), nil
		}
	}
}

// Inner replaces every balanced "{…}" that begins with prefix by what f
// returns. It returns "" when nothing was replaced. f gets the text between
// the braces.
func (a *Splitter) Inner(prefix string, f func(string) (string, error)) (string, error) {
	var b strings.Builder
	for a.consumeTo(prefix) {
		before := a.pos
		ok, err := a.balancedCode('{', '}')
		if err != nil {
			return "", err
		}
		if ok {
			v, err := f(a.s[before+1 : a.pos-1])
			if err != nil {
				return "", err
			}
			if v != "" {
				b.WriteString(a.s[a.startX:before])
				b.WriteString(v)
				a.startX = a.pos
				continue
			}
		}
		a.pos += len(prefix)
	}
	if a.startX == 0 {
		return "", nil
	}
	b.WriteString(a.rest(a.startX))
	return b.String(), nil
}

// ReplaceBetween replaces every open…close pair in s by what f returns for the
// text between them.
func ReplaceBetween(s, open, close string, f func(string) (string, error)) (string, error) {
	var b strings.Builder
	rest := s
	for {
		i := strings.Index(rest, open)
		if i < 0 {
			break
		}
		j := strings.Index(rest[i+len(open):], close)
		if j < 0 {
			break
		}
		v, err := f(rest[i+len(open) : i+len(open)+j])
		if err != nil {
			return "", err
		}
		b.WriteString(rest[:i])
		b.WriteString(v)
		rest = rest[i+len(open)+j+len(close):]
	}
	b.WriteString(rest)
	return b.String(), nil
}
