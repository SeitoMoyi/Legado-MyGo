package rule

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule/jsoup"
	"legado-mygo/core/rule/xpath"
)

// HTML evaluates jsoup-shorthand and CSS rules.
type HTML struct{ el *jsoup.Node }

// NewHTML accepts an element, an XPath result, or anything that prints as HTML.
func NewHTML(doc any) *HTML {
	switch d := doc.(type) {
	case *jsoup.Node:
		return &HTML{d}
	case xpath.Item:
		if d.Node != nil {
			return &HTML{d.Node}
		}
	}
	s := Text(doc)
	if hasPrefixFold(s, "<?xml") {
		return &HTML{jsoup.ParseXML(s)}
	}
	return &HTML{jsoup.Parse(s)}
}

func hasPrefixFold(s, p string) bool { return len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) }

func cssRule(s string) (string, bool) {
	if hasPrefixFold(s, "@CSS:") {
		return jre.Trim(s[5:]), true
	}
	return s, false
}

// Elements returns the elements the rule selects.
func (h *HTML) Elements(rule string) ([]*jsoup.Node, error) { return elementsOf(h.el, rule) }

func elementsOf(el *jsoup.Node, rule string) ([]*jsoup.Node, error) {
	if rule == "" {
		return nil, nil
	}
	body, css := cssRule(rule)
	sp := NewSplitter(body, false)
	parts, err := sp.Split(listOps...)
	if err != nil {
		return nil, err
	}
	// Unlike the string lists, an empty list keeps its place here: with "%%"
	// the length of the first list decides.
	var lists [][]*jsoup.Node
	for _, p := range parts {
		var l []*jsoup.Node
		if css {
			l, err = el.Select(p)
		} else {
			l, err = elementsPath(el, p)
		}
		if err != nil {
			return nil, err
		}
		lists = append(lists, l)
		if len(l) > 0 && sp.Operator == "||" {
			break
		}
	}
	return merge(lists, sp.Operator), nil
}

func elementsPath(el *jsoup.Node, rule string) ([]*jsoup.Node, error) {
	sp := NewSplitter(rule, false)
	if err := sp.Trim(); err != nil {
		return nil, err
	}
	steps, err := sp.Split("@")
	if err != nil {
		return nil, err
	}
	if len(steps) == 1 {
		return single(el, rule)
	}
	cur := []*jsoup.Node{el}
	for _, st := range steps {
		var next []*jsoup.Node
		for _, e := range cur {
			l, err := elementsOf(e, st)
			if err != nil {
				return nil, err
			}
			next = append(next, l...)
		}
		cur = next
	}
	return cur, nil
}

// Strings returns the texts the rule selects.
func (h *HTML) Strings(rule string) ([]string, error) {
	if rule == "" {
		return nil, nil
	}
	body, css := cssRule(rule)
	if body == "" {
		return []string{dataOf(h.el)}, nil
	}
	sp := NewSplitter(body, false)
	parts, err := sp.Split(listOps...)
	if err != nil {
		return nil, err
	}
	return combine(parts, sp.Operator, func(p string) ([]string, error) {
		if !css {
			return h.stringsPath(p)
		}
		i := strings.LastIndexByte(p, '@')
		if i < 0 {
			return nil, fmt.Errorf("CSS 规则缺少 @ 取值部分：%s", p)
		}
		l, err := h.el.Select(p[:i])
		if err != nil {
			return nil, err
		}
		return take(l, p[i+1:])
	})
}

func dataOf(e *jsoup.Node) string { return e.DataText() }

func (h *HTML) stringsPath(rule string) ([]string, error) {
	if rule == "" {
		return nil, nil
	}
	sp := NewSplitter(rule, false)
	if err := sp.Trim(); err != nil {
		return nil, err
	}
	steps, err := sp.Split("@")
	if err != nil {
		return nil, err
	}
	cur := []*jsoup.Node{h.el}
	last := len(steps) - 1
	for _, st := range steps[:last] {
		var next []*jsoup.Node
		for _, e := range cur {
			l, err := single(e, st)
			if err != nil {
				return nil, err
			}
			next = append(next, l...)
		}
		cur = next
	}
	if len(cur) == 0 {
		return nil, nil
	}
	return take(cur, steps[last])
}

// String joins Strings with new lines. ok is false when there are none.
func (h *HTML) String(rule string) (s string, ok bool, err error) {
	l, err := h.Strings(rule)
	return strings.Join(l, "\n"), len(l) > 0, err
}

// First returns the first of Strings, or "".
func (h *HTML) First(rule string) (string, error) {
	l, err := h.Strings(rule)
	if len(l) == 0 {
		return "", err
	}
	return l[0], err
}

// take reads the last step of a rule: a kind of text, or an attribute.
func take(els []*jsoup.Node, what string) (out []string, err error) {
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	switch what {
	case "text":
		for _, e := range els {
			add(e.Text())
		}
	case "textNodes":
		for _, e := range els {
			var l []string
			for _, t := range e.TextNodes() {
				if s := jre.Trim(jsoup.NormaliseSpace(t.Data)); s != "" {
					l = append(l, s)
				}
			}
			add(strings.Join(l, "\n"))
		}
	case "ownText":
		for _, e := range els {
			add(e.OwnText())
		}
	case "html":
		for _, q := range []string{"script", "style"} {
			l, err := jsoup.SelectAll(els, q)
			if err != nil {
				return nil, err
			}
			for _, e := range l {
				e.Remove()
			}
		}
		add(OuterHTML(els))
	case "all":
		out = append(out, OuterHTML(els))
	default:
		for _, e := range els {
			v := e.Attr(what)
			if jre.IsBlank(v) || slices.Contains(out, v) {
				continue
			}
			out = append(out, v)
		}
	}
	return out, nil
}

// OuterHTML is Elements.outerHtml.
func OuterHTML(els []*jsoup.Node) string {
	l := make([]string, len(els))
	for i, e := range els {
		l[i] = e.OuterHTML()
	}
	return strings.Join(l, "\n")
}

// span is an index range; a nil end means it was left out.
type span struct {
	from, to *int
	step     int
}

type picker struct {
	mode   byte // '.' picks, '!' drops, ' ' keeps all
	before string
	plain  []int
	ranges []span
	boxed  bool // written as […]
}

// single runs one step such as "tag.li.0", "class.item!0:1" or "dd[0:-1]".
func single(el *jsoup.Node, rule string) ([]*jsoup.Node, error) {
	p, err := parsePicker(rule)
	if err != nil {
		return nil, err
	}
	var els []*jsoup.Node
	if p.before == "" {
		els = el.Elements()
	} else {
		parts := strings.Split(p.before, ".")
		arg := func(f func(string) []*jsoup.Node, mayBeEmpty bool) error {
			if len(parts) < 2 {
				return fmt.Errorf("规则 %q 缺少名称", rule)
			}
			if parts[1] == "" && !mayBeEmpty {
				return fmt.Errorf("规则 %q 的名称为空", rule)
			}
			els = f(parts[1])
			return nil
		}
		switch parts[0] {
		case "children":
			els = el.Elements()
		case "class":
			err = arg(el.ByClass, false)
		case "tag":
			err = arg(el.ByTag, false)
		case "id":
			err = arg(el.ByID, false)
		case "text":
			err = arg(el.ByOwnText, true)
		default:
			els, err = el.Select(p.before)
		}
		if err != nil {
			return nil, err
		}
	}
	if p.mode == ' ' {
		return els, nil
	}
	set := p.indexes(len(els))
	if p.mode == '!' {
		drop := map[int]bool{}
		for _, i := range set {
			if i < 0 {
				return nil, fmt.Errorf("规则 %q 的序号越界", rule)
			}
			drop[i] = true
		}
		var out []*jsoup.Node
		for i, e := range els {
			if !drop[i] {
				out = append(out, e)
			}
		}
		return out, nil
	}
	var out []*jsoup.Node
	for _, i := range set {
		if i < 0 {
			return nil, fmt.Errorf("规则 %q 的序号越界", rule)
		}
		out = append(out, els[i])
	}
	return out, nil
}

// indexes lists the positions to use, in order and without repeats. A range on
// an empty list can yield -1, which the caller reports as an error, as the
// original does.
func (p *picker) indexes(n int) (out []int) {
	seen := map[int]bool{}
	add := func(i int) {
		if !seen[i] {
			seen[i] = true
			out = append(out, i)
		}
	}
	one := func(i int) {
		if i >= 0 && i < n {
			add(i)
		} else if i < 0 && n >= -i {
			add(i + n)
		}
	}
	if !p.boxed {
		for i := len(p.plain) - 1; i >= 0; i-- {
			one(p.plain[i])
		}
		return
	}
	for i := len(p.ranges) - 1; i >= 0; i-- {
		r := p.ranges[i]
		if r.step == 0 && r.to == nil && r.from != nil {
			one(*r.from)
			continue
		}
		start, end := 0, n-1
		if r.from != nil {
			start = *r.from
		}
		if r.to != nil {
			end = *r.to
		}
		if start < 0 {
			start += n
		}
		if end < 0 {
			end += n
		}
		if start < 0 && end < 0 || start >= n && end >= n {
			continue
		}
		start = clamp(start, n)
		end = clamp(end, n)
		step := r.step - rangeBase
		if start == end || step >= n {
			add(start)
			continue
		}
		if step <= 0 {
			if -step < n {
				step += n
			} else {
				step = 1
			}
		}
		if end > start {
			for j := start; j <= end; j += step {
				add(j)
			}
		} else {
			for j := start; j >= end; j -= step {
				add(j)
			}
		}
	}
	return
}

// rangeBase marks a span as a range: a plain index has step 0, a range stores
// rangeBase plus its step.
const rangeBase = 1 << 40

func clamp(i, n int) int {
	if i >= n {
		return n - 1
	}
	return max(i, 0)
}

var errIndex = errors.New("序号写法有误")

func parsePicker(rule string) (*picker, error) {
	s := jre.Trim(rule)
	if s == "" {
		return nil, errors.New("规则的一段是空的")
	}
	p := &picker{mode: '.'}
	n := len(s)
	digits, minus := "", false
	number := func() (*int, error) {
		if digits == "" {
			return nil, nil
		}
		v, err := strconv.ParseInt(digits, 10, 32)
		if err != nil {
			return nil, err
		}
		i := int(v)
		if minus {
			i = -i
		}
		return &i, nil
	}
	whole := func() (*picker, error) { return &picker{mode: ' ', before: s}, nil }

	if s[n-1] != ']' {
		for i := n - 1; ; i-- {
			if i < 0 {
				return nil, fmt.Errorf("规则 %q：%w", rule, errIndex)
			}
			c := s[i]
			switch {
			case c == ' ':
			case c >= '0' && c <= '9':
				digits = string(c) + digits
			case c == '-':
				minus = true
			case c == '!' || c == '.' || c == ':':
				v, err := number()
				if err != nil || v == nil {
					return nil, fmt.Errorf("规则 %q：%w", rule, errIndex)
				}
				p.plain = append(p.plain, *v)
				if c != ':' {
					p.mode, p.before = c, s[:i]
					return p, nil
				}
				digits, minus = "", false
			default:
				return whole()
			}
		}
	}

	p.boxed = true
	var cur []*int
	for i := n - 2; ; i-- {
		if i < 0 {
			return nil, fmt.Errorf("规则 %q：%w", rule, errIndex)
		}
		c := s[i]
		switch {
		case c == ' ':
			continue
		case c >= '0' && c <= '9':
			digits = string(c) + digits
			continue
		case c == '-':
			minus = true
			continue
		}
		v, err := number()
		if err != nil {
			return nil, fmt.Errorf("规则 %q：%w", rule, errIndex)
		}
		if c == ':' {
			cur = append(cur, v)
		} else {
			if len(cur) == 0 {
				if v == nil { // an attribute selector, not a list of indexes
					return whole()
				}
				p.ranges = append(p.ranges, span{from: v})
			} else {
				step := 1
				if len(cur) == 2 {
					if cur[0] == nil {
						return nil, fmt.Errorf("规则 %q：%w", rule, errIndex)
					}
					step = *cur[0]
				}
				p.ranges = append(p.ranges, span{v, cur[len(cur)-1], step + rangeBase})
				cur = nil
			}
			if c == '!' {
				p.mode = '!'
				for {
					i--
					if i < 0 {
						return nil, fmt.Errorf("规则 %q：%w", rule, errIndex)
					}
					c = s[i]
					if i == 0 || c != ' ' {
						break
					}
				}
			}
			if c == '[' {
				p.before = s[:i]
				return p, nil
			}
			if c != ',' {
				return whole()
			}
		}
		digits, minus = "", false
	}
}
