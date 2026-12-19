package jsoup

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"legado-mygo/core/jre"
)

// Evaluator decides whether el matches when a query runs from root.
type Evaluator interface{ match(root, el *Node) bool }

type matchFunc func(root, el *Node) bool

func (f matchFunc) match(root, el *Node) bool { return f(root, el) }

type allOf []Evaluator

func (a allOf) match(root, el *Node) bool {
	for _, e := range a {
		if !e.match(root, el) {
			return false
		}
	}
	return true
}

type anyOf struct{ list []Evaluator }

func (a *anyOf) match(root, el *Node) bool {
	for _, e := range a.list {
		if e.match(root, el) {
			return true
		}
	}
	return false
}

// parentRun matches a > b > c from the right.
type parentRun struct{ list []Evaluator }

func (r *parentRun) match(root, el *Node) bool {
	for i := len(r.list) - 1; i >= 0; i-- {
		if el == nil || !r.list[i].match(root, el) {
			return false
		}
		el = el.Parent
	}
	return true
}

var selectorCache sync.Map // string -> Evaluator or error

// Compile parses a jsoup selector.
func Compile(query string) (Evaluator, error) {
	if v, ok := selectorCache.Load(query); ok {
		if e, ok := v.(error); ok {
			return nil, e
		}
		return v.(Evaluator), nil
	}
	e, err := parseSelector(query)
	if err != nil {
		err = fmt.Errorf("选择器 %q 无法解析：%w", query, err)
		selectorCache.Store(query, err)
		return nil, err
	}
	selectorCache.Store(query, e)
	return e, nil
}

// Select is Element.select: n itself can match.
func (n *Node) Select(query string) ([]*Node, error) {
	e, err := Compile(query)
	if err != nil {
		return nil, err
	}
	return n.Collect(e), nil
}

// Collect returns every matching element under n, n included.
func (n *Node) Collect(e Evaluator) (out []*Node) {
	var walk func(*Node)
	walk = func(c *Node) {
		if e.match(n, c) {
			out = append(out, c)
		}
		for _, k := range c.elems {
			walk(k)
		}
	}
	walk(n)
	return
}

// SelectAll is Elements.select: the union without repeats.
func SelectAll(list []*Node, query string) (out []*Node, err error) {
	e, err := Compile(query)
	if err != nil {
		return nil, err
	}
	seen := map[*Node]bool{}
	for _, n := range list {
		for _, m := range n.Collect(e) {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	return
}

// ByClass, ByTag, ByID and ByOwnText are the getElements... methods.
func (n *Node) ByClass(c string) []*Node {
	return n.Collect(matchFunc(func(_, e *Node) bool { return e.HasClass(c) }))
}

func (n *Node) ByTag(t string) []*Node {
	t = javaTrim(strings.ToLower(t))
	return n.Collect(matchFunc(func(_, e *Node) bool { return e.name == t }))
}

func (n *Node) ByID(id string) []*Node { return n.Collect(idIs(id)) }

func (n *Node) ByOwnText(t string) []*Node { return n.Collect(ownTextHas(t)) }

func idIs(id string) Evaluator {
	return matchFunc(func(_, e *Node) bool { return e.Attr("id") == id })
}

func ownTextHas(t string) Evaluator {
	t = strings.ToLower(NormaliseSpace(t))
	return matchFunc(func(_, e *Node) bool { return strings.Contains(strings.ToLower(e.OwnText()), t) })
}

const combinators = ",>+~ "

type selectorParser struct {
	q     *queue
	evals []Evaluator
}

type selectorError struct{ msg string }

func fail(format string, a ...any) { panic(selectorError{fmt.Sprintf(format, a...)}) }

func parseSelector(query string) (e Evaluator, err error) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(selectorError)
			if !ok {
				panic(r)
			}
			err = errors.New(se.msg)
		}
	}()
	return newSelectorParser(query).parse(), nil
}

func newSelectorParser(query string) *selectorParser {
	if query == "" {
		fail("String must not be empty")
	}
	return &selectorParser{q: &queue{s: []rune(javaTrim(query))}}
}

func (p *selectorParser) parse() Evaluator {
	q := p.q
	q.skipSpace()
	if q.any(combinators) {
		p.evals = append(p.evals, matchFunc(func(root, el *Node) bool { return root == el }))
		p.combine(q.next())
	} else {
		p.evals = append(p.evals, p.one())
	}
	for !q.empty() {
		white := q.skipSpace()
		if q.any(combinators) {
			p.combine(q.next())
		} else if white {
			p.combine(' ')
		} else {
			p.evals = append(p.evals, p.one())
		}
	}
	if len(p.evals) == 1 {
		return p.evals[0]
	}
	return allOf(slices.Clone(p.evals))
}

func (p *selectorParser) combine(c rune) {
	p.q.skipSpace()
	sub := newSelectorParser(p.subQuery()).parse()
	var root, cur Evaluator
	var right *anyOf // the "," list whose last member this combinator extends
	if len(p.evals) == 1 {
		root = p.evals[0]
		cur = root
		if or, ok := root.(*anyOf); ok && c != ',' {
			right = or
			cur = or.list[len(or.list)-1]
		}
	} else {
		root = allOf(slices.Clone(p.evals))
		cur = root
	}
	prev := cur
	switch c {
	case '>':
		run, ok := cur.(*parentRun)
		if !ok {
			run = &parentRun{list: []Evaluator{cur}}
		}
		run.list = append(run.list, sub)
		cur = run
	case ' ':
		cur = allOf{sub, matchFunc(func(root, el *Node) bool {
			if root == el {
				return false
			}
			for a := el.Parent; a != nil; a = a.Parent {
				if prev.match(root, a) {
					return true
				}
				if a == root {
					break
				}
			}
			return false
		})}
	case '+':
		cur = allOf{sub, matchFunc(func(root, el *Node) bool {
			if root == el {
				return false
			}
			s := el.PrevElement()
			return s != nil && prev.match(root, s)
		})}
	case '~':
		cur = allOf{sub, matchFunc(func(root, el *Node) bool {
			if root == el || el.Parent == nil {
				return false
			}
			for _, s := range el.Parent.elems {
				if s == el {
					break
				}
				if prev.match(root, s) {
					return true
				}
			}
			return false
		})}
	case ',':
		or, ok := cur.(*anyOf)
		if !ok {
			or = &anyOf{list: []Evaluator{cur}}
		}
		or.list = append(or.list, sub)
		cur = or
	}
	if right != nil {
		right.list[len(right.list)-1] = cur
	} else {
		root = cur
	}
	p.evals = []Evaluator{root}
}

func (p *selectorParser) subQuery() string {
	var b strings.Builder
	q := p.q
	for !q.empty() {
		switch {
		case q.has("("):
			b.WriteString("(" + q.balanced('(', ')') + ")")
		case q.has("["):
			b.WriteString("[" + q.balanced('[', ']') + "]")
		case q.any(combinators):
			if b.Len() > 0 {
				return b.String()
			}
			q.next()
		default:
			b.WriteRune(q.next())
		}
	}
	return b.String()
}

func (p *selectorParser) one() Evaluator {
	q := p.q
	switch {
	case q.chomp("#"):
		return idIs(notEmpty(q.identifier("-", "_")))
	case q.chomp("."):
		c := javaTrim(notEmpty(q.identifier("-", "_")))
		return matchFunc(func(_, e *Node) bool { return e.HasClass(c) })
	case q.word() || q.has("*|"):
		return p.byTag()
	case q.has("["):
		return p.byAttr()
	case q.chomp("*"):
		return matchFunc(func(_, _ *Node) bool { return true })
	case q.chomp(":"):
		return p.pseudo()
	}
	fail("unexpected token at '%s'", q.rest())
	return nil
}

func notEmpty(s string) string {
	if s == "" {
		fail("String must not be empty")
	}
	return s
}

func (p *selectorParser) byTag() Evaluator {
	t := notEmpty(javaTrim(strings.ToLower(p.q.identifier("*|", "|", "_", "-"))))
	if plain, ok := strings.CutPrefix(t, "*|"); ok {
		return matchFunc(func(_, e *Node) bool { return e.name == plain || strings.HasSuffix(e.name, ":"+plain) })
	}
	t = strings.ReplaceAll(t, "|", ":")
	return matchFunc(func(_, e *Node) bool { return e.name == t })
}

func (p *selectorParser) byAttr() Evaluator {
	q := &queue{s: []rune(p.q.balanced('[', ']'))}
	key := notEmpty(q.until("=", "!=", "^=", "$=", "*=", "~="))
	q.skipSpace()
	if q.empty() {
		if pre, ok := strings.CutPrefix(key, "^"); ok {
			pre = strings.ToLower(notEmpty(pre))
			return matchFunc(func(_, e *Node) bool {
				return slices.ContainsFunc(e.Attrs, func(a Attr) bool { return strings.HasPrefix(strings.ToLower(a.Key), pre) })
			})
		}
		return matchFunc(func(_, e *Node) bool { return e.HasAttr(key) })
	}
	for _, op := range []string{"=", "!=", "^=", "$=", "*=", "~="} {
		if !q.chomp(op) {
			continue
		}
		val := q.rest()
		if op == "~=" {
			re := regex(val)
			key = javaTrim(strings.ToLower(key))
			return matchFunc(func(_, e *Node) bool { return e.HasAttr(key) && re.Contains(e.Attr(key)) })
		}
		key = javaTrim(strings.ToLower(notEmpty(key)))
		notEmpty(val)
		quoted := val[0] == '\'' && strings.HasSuffix(val, "'") || val[0] == '"' && strings.HasSuffix(val, `"`)
		if quoted {
			if len(val) < 2 {
				fail("Could not parse attribute query")
			}
			val = val[1 : len(val)-1]
		}
		val = strings.ToLower(val)
		if !quoted || op != "^=" && op != "$=" {
			val = javaTrim(val)
		}
		test := map[string]func(string) bool{
			"=":  func(v string) bool { return strings.EqualFold(val, javaTrim(v)) },
			"^=": func(v string) bool { return strings.HasPrefix(strings.ToLower(v), val) },
			"$=": func(v string) bool { return strings.HasSuffix(strings.ToLower(v), val) },
			"*=": func(v string) bool { return strings.Contains(strings.ToLower(v), val) },
		}[op]
		if op == "!=" {
			return matchFunc(func(_, e *Node) bool { return !strings.EqualFold(val, e.Attr(key)) })
		}
		return matchFunc(func(_, e *Node) bool { return e.HasAttr(key) && test(e.Attr(key)) })
	}
	fail("Could not parse attribute query: unexpected token at '%s'", q.rest())
	return nil
}

func regex(p string) *jre.Regex {
	re, err := jre.CompileRegex(p)
	if err != nil {
		fail("%v", err)
	}
	return re
}

func (n *Node) underElement() bool { return n.Parent != nil && n.Parent.Kind == Element }

func (p *selectorParser) pseudo() Evaluator {
	q := p.q
	name := q.identifier("-", "_")
	arg := func() string { return notEmpty(q.balanced('(', ')')) }
	index := func() int {
		n, err := strconv.Atoi(javaTrim(q.balanced('(', ')')))
		if err != nil || n < 0 {
			fail("Index must be numeric")
		}
		return n
	}
	textTest := func(get func(*Node) string) Evaluator {
		t := strings.ToLower(NormaliseSpace(unescape(arg())))
		return matchFunc(func(_, e *Node) bool { return strings.Contains(strings.ToLower(get(e)), t) })
	}
	wholeTest := func(get func(*Node) string) Evaluator {
		t := unescape(arg())
		return matchFunc(func(_, e *Node) bool { return strings.Contains(get(e), t) })
	}
	rxTest := func(get func(*Node) string) Evaluator {
		re := regex(arg())
		return matchFunc(func(_, e *Node) bool { return re.Contains(get(e)) })
	}
	switch name {
	case "lt":
		i := index()
		return matchFunc(func(root, e *Node) bool { return root != e && e.ElementIndex() < i })
	case "gt":
		i := index()
		return matchFunc(func(_, e *Node) bool { return e.ElementIndex() > i })
	case "eq":
		i := index()
		return matchFunc(func(_, e *Node) bool { return e.ElementIndex() == i })
	case "has":
		sub := newSelectorParser(arg()).parse()
		return matchFunc(func(_, e *Node) bool {
			var find func(*Node) bool
			find = func(c *Node) bool { return sub.match(e, c) || slices.ContainsFunc(c.elems, find) }
			return slices.ContainsFunc(e.elems, find)
		})
	case "not":
		sub := newSelectorParser(arg()).parse()
		return matchFunc(func(root, e *Node) bool { return !sub.match(root, e) })
	case "contains":
		return textTest((*Node).Text)
	case "containsOwn":
		return textTest((*Node).OwnText)
	case "containsWholeText":
		return wholeTest((*Node).WholeText)
	case "containsWholeOwnText":
		return wholeTest((*Node).wholeOwnText)
	case "containsData":
		t := strings.ToLower(unescape(arg()))
		return matchFunc(func(_, e *Node) bool { return strings.Contains(strings.ToLower(e.DataText()), t) })
	case "matches":
		return rxTest((*Node).Text)
	case "matchesOwn":
		return rxTest((*Node).OwnText)
	case "matchesWholeText":
		return rxTest((*Node).WholeText)
	case "matchesWholeOwnText":
		return rxTest((*Node).wholeOwnText)
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		a, b := nth(javaTrim(strings.ToLower(q.balanced('(', ')'))))
		return nthTest(a, b, strings.Contains(name, "last"), strings.HasSuffix(name, "type"))
	case "first-child":
		return matchFunc(func(_, e *Node) bool { return e.underElement() && e.eindex == 0 })
	case "last-child":
		return matchFunc(func(_, e *Node) bool { return e.underElement() && e.eindex == len(e.Parent.elems)-1 })
	case "first-of-type":
		return nthTest(0, 1, false, true)
	case "last-of-type":
		return nthTest(0, 1, true, true)
	case "only-child":
		return matchFunc(func(_, e *Node) bool { return e.underElement() && len(e.Parent.elems) == 1 })
	case "only-of-type":
		return matchFunc(func(_, e *Node) bool {
			return e.underElement() && typePos(e, false) == 1 && typePos(e, true) == 1
		})
	case "empty":
		return matchFunc(func(_, e *Node) bool {
			for _, c := range e.Children {
				switch c.Kind {
				case Text, CData:
					return isBlank(c.Data)
				case Comment, Declaration, Doctype:
				default:
					return false
				}
			}
			return true
		})
	case "root":
		return matchFunc(func(root, e *Node) bool {
			if root.Kind == Document {
				return len(root.elems) > 0 && root.elems[0] == e
			}
			return root == e
		})
	}
	fail("unexpected token at '%s'", q.rest())
	return nil
}

func typePos(e *Node, last bool) (pos int) {
	for _, s := range e.Parent.elems {
		if s.name == e.name && (!last && s.eindex <= e.eindex || last && s.eindex >= e.eindex) {
			pos++
		}
	}
	return
}

func nthTest(a, b int, last, ofType bool) Evaluator {
	return matchFunc(func(_, e *Node) bool {
		if !e.underElement() {
			return false
		}
		var pos int
		switch {
		case ofType:
			pos = typePos(e, last)
		case last:
			pos = len(e.Parent.elems) - e.eindex
		default:
			pos = e.eindex + 1
		}
		if a == 0 {
			return pos == b
		}
		return (pos-b)*a >= 0 && (pos-b)%a == 0
	})
}

var (
	nthAB = jre.MustRegex(`(?i)(([+-])?(\d+)?)n(\s*([+-])?\s*\d+)?`)
	nthB  = jre.MustRegex(`([+-])?(\d+)`)
)

func nth(arg string) (a, b int) {
	switch arg {
	case "odd":
		return 2, 1
	case "even":
		return 2, 0
	}
	num := func(s string) int {
		n, err := strconv.Atoi(strings.TrimPrefix(s, "+"))
		if err != nil {
			fail("For input string: %q", s)
		}
		return n
	}
	if nthAB.Matches(arg) {
		m, _ := nthAB.Find(arg)
		a = 1
		if m.Groups[3].OK {
			a = num(m.Group(1))
		}
		if m.Groups[4].OK {
			b = num(m.Group(4))
		}
		return
	}
	if nthB.Matches(arg) {
		return 0, num(arg)
	}
	fail("Could not parse nth-index '%s': unexpected format", arg)
	return
}

// queue is jsoup's TokenQueue.
type queue struct {
	s   []rune
	pos int
}

func (q *queue) empty() bool { return q.pos >= len(q.s) }

func (q *queue) next() rune {
	if q.empty() {
		fail("String index out of range: %d", q.pos)
	}
	q.pos++
	return q.s[q.pos-1]
}

func (q *queue) has(seq string) bool {
	i := q.pos
	for _, r := range seq {
		if i >= len(q.s) || q.s[i] != r {
			return false
		}
		i++
	}
	return true
}

func (q *queue) any(set string) bool { return !q.empty() && strings.ContainsRune(set, q.s[q.pos]) }

func (q *queue) chomp(seq string) bool {
	if q.has(seq) {
		q.pos += len(seq)
		return true
	}
	return false
}

func (q *queue) skipSpace() (seen bool) {
	for !q.empty() && isSpace(q.s[q.pos]) {
		q.pos++
		seen = true
	}
	return
}

func (q *queue) word() bool {
	return !q.empty() && (unicode.IsLetter(q.s[q.pos]) || unicode.IsDigit(q.s[q.pos]))
}

func (q *queue) rest() string {
	r := string(q.s[q.pos:])
	q.pos = len(q.s)
	return r
}

func (q *queue) until(seqs ...string) string {
	b := q.pos
	for ; !q.empty(); q.pos++ {
		if slices.ContainsFunc(seqs, q.has) {
			break
		}
	}
	return string(q.s[b:q.pos])
}

func (q *queue) identifier(extra ...string) string {
	b, escaped := q.pos, false
	for !q.empty() {
		if q.s[q.pos] == '\\' && len(q.s)-q.pos > 1 {
			escaped = true
			q.pos += 2
		} else if q.word() || slices.ContainsFunc(extra, q.has) {
			q.pos++
		} else {
			break
		}
	}
	s := string(q.s[b:q.pos])
	if escaped {
		return unescape(s)
	}
	return s
}

func (q *queue) balanced(open, close rune) string {
	start, end, depth := -1, -1, 0
	var last rune
	single, double, inQE := false, false, false
	for {
		if q.empty() {
			break
		}
		c := q.next()
		if last != '\\' {
			if c == '\'' && c != open && !double {
				single = !single
			} else if c == '"' && c != open && !single {
				double = !double
			}
			if single || double || inQE {
				last = c
				if depth > 0 {
					continue
				}
				break
			}
			if c == open {
				depth++
				if start == -1 {
					start = q.pos
				}
			} else if c == close {
				depth--
			}
		} else if c == 'Q' {
			inQE = true
		} else if c == 'E' {
			inQE = false
		}
		if depth > 0 && last != 0 {
			end = q.pos
		}
		last = c
		if depth <= 0 {
			break
		}
	}
	out := ""
	if end >= 0 {
		out = string(q.s[start:end])
	}
	if depth > 0 {
		fail("Did not find balanced marker at '%s'", out)
	}
	return out
}

func unescape(s string) string {
	var b strings.Builder
	var last rune
	for _, c := range s {
		if c == '\\' {
			if last == '\\' {
				b.WriteRune(c)
				c = 0
			}
		} else {
			b.WriteRune(c)
		}
		last = c
	}
	return b.String()
}
