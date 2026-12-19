package xpath

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule/jsoup"
)

// value holds what JsoupXpath's XValue does: elems, []string, string, int, int64,
// float64, bool, time.Time or nil. int and float64 differ, as Integer and Double do.
type value = any

type elems []*jsoup.Node

const textTag = "JX_TEXT"

type textInfo struct{ index, total int }

type scope struct {
	ctx    elems
	deep   bool // after "//"
	parent *scope
}

type processor struct {
	root  elems
	stack []*scope
	texts map[*jsoup.Node]textInfo // positions of the elements that stand for text
}

// Item is one result: an element, or a plain value.
type Item struct {
	Node *jsoup.Node
	Val  any
}

// String is JXNode.toString.
func (i Item) String() string {
	if i.Node == nil {
		return str(i.Val, false)
	}
	if i.Node.Tag == textTag {
		return i.Node.OwnText()
	}
	return i.Node.OuterHTML()
}

// Select runs an expression against a list of top elements.
func Select(roots []*jsoup.Node, expr string) (out []Item, err error) {
	n, err := compile(expr)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("XPath %q 执行失败：%w", expr, err)
		}
	}()
	defer guard(&err)
	p := &processor{root: roots, texts: map[*jsoup.Node]textInfo{}}
	p.push(roots, &scope{ctx: roots})
	switch v := n.eval(p).(type) {
	case nil:
		return []Item{{Val: ""}}, nil
	case elems:
		for _, e := range v {
			out = append(out, Item{Node: e})
		}
	case []string:
		for _, s := range v {
			out = append(out, Item{Val: s})
		}
	case string:
		out = []Item{{Val: jre.Trim(v)}}
	default:
		out = []Item{{Val: v}}
	}
	return
}

func (p *processor) cur() *scope { return p.stack[len(p.stack)-1] }

func (p *processor) push(ctx elems, parent *scope) *scope {
	s := &scope{ctx: append(elems(nil), ctx...), parent: parent}
	p.stack = append(p.stack, s)
	return s
}

func (p *processor) pop() { p.stack = p.stack[:len(p.stack)-1] }

func (p *processor) single(s *scope) *jsoup.Node {
	if len(s.ctx) != 1 {
		fail("current context is more than one el,total = %d", len(s.ctx))
	}
	return s.ctx[0]
}

// str is XValue.asString, or String.valueOf when trim is false.
func str(v value, trim bool) (s string) {
	switch x := v.(type) {
	case nil:
		return "null"
	case elems:
		var b strings.Builder
		for _, e := range x {
			b.WriteString(e.OwnText())
		}
		return b.String()
	case []string:
		return strings.Join(x, ",")
	case string:
		s = x
	case float64:
		s = jre.DoubleString(x)
	case time.Time:
		s = x.Format("Mon Jan 02 15:04:05 MST 2006")
	default:
		s = fmt.Sprint(x)
	}
	if trim {
		s = jre.Trim(s)
	}
	return
}

func asString(v value) string { return str(v, true) }

func asBool(v value) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return v != nil && !jre.IsBlank(asString(v))
}

func parseNumber(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		fail("cast to number fail. vale = %s", s)
	}
	return f
}

func asDouble(v value) float64 {
	switch x := v.(type) {
	case string:
		return parseNumber(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case float64:
		return x
	}
	fail("cast to number fail. vale = %v", v)
	return 0
}

func asInt(v value) int {
	if s, ok := v.(string); ok {
		return int(math.Round(parseNumber(s)))
	}
	return int(asDouble(v))
}

func isNumber(v value) bool {
	switch v.(type) {
	case int, int64, float64:
		return true
	}
	return false
}

func equal(a, b value) bool {
	switch x := a.(type) {
	case elems:
		y, ok := b.(elems)
		if !ok {
			break
		}
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if x[i] != y[i] {
				return false
			}
		}
		return true
	case []string:
		if y, ok := b.([]string); ok {
			return strings.Join(x, "\x00") == strings.Join(y, "\x00") && len(x) == len(y)
		}
	case nil:
		if b == nil {
			return true
		}
	default:
		if fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b) {
			return a == b
		}
	}
	return asString(a) == asString(b)
}

func compare(a, b value) int {
	if fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b) && equal(a, b) {
		return 0
	}
	if b == nil {
		return 1
	}
	if a == nil {
		return -1
	}
	if _, ok := a.(string); ok {
		return strings.Compare(asString(a), asString(b))
	}
	if !isNumber(a) {
		fail("Unsupported comparable XValue")
	}
	return cmp.Compare(asDouble(a), asDouble(b))
}

func (n binary) eval(p *processor) value {
	l := n.l.eval(p)
	r := n.r.eval(p)
	switch n.op {
	case "=":
		return equal(l, r)
	case "!=":
		return !equal(l, r)
	case ">":
		return compare(l, r) > 0
	case ">=":
		return compare(l, r) >= 0
	case "<":
		return compare(l, r) < 0
	case "<=":
		return compare(l, r) <= 0
	}
	a, b := asString(l), asString(r)
	switch n.op {
	case "^=":
		return strings.HasPrefix(a, b)
	case "$=":
		return strings.HasSuffix(a, b)
	case "*=":
		return strings.Contains(a, b)
	}
	re, err := jre.CompileRegex(b)
	if err != nil {
		fail("%v", err)
	}
	return re.Matches(a) == (n.op == "~=")
}

func (n logic) eval(p *processor) value {
	res := !n.or
	for _, x := range n.list {
		if b := asBool(x.eval(p)); n.or {
			res = res || b
		} else {
			res = res && b
		}
	}
	return res
}

func (n sum) eval(p *processor) value {
	res := asDouble(n.list[0].eval(p))
	for i, op := range n.ops {
		x := asDouble(n.list[i+1].eval(p))
		if op == "-" {
			x = -x
		}
		res += x
	}
	return res
}

func (n product) eval(p *processor) value {
	l, r := asDouble(n.l.eval(p)), asDouble(n.r.eval(p))
	switch n.op {
	case "*":
		return l * r
	case "`div`":
		return l / r
	}
	return math.Mod(l, r)
}

func (n negate) eval(p *processor) value { return -asDouble(n.x.eval(p)) }

func (n literal) eval(*processor) value { return n.s }

func (n number) eval(*processor) value { return n.f }

func wrapped(v value) *jsoup.Node {
	e := jsoup.NewElementNamed("V")
	e.Append(jsoup.NewText(asString(v)))
	return e
}

func (n union) eval(p *processor) value {
	l := n.l.eval(p)
	p.push(p.cur().parentCtx(), p.cur().parent)
	r := n.r.eval(p)
	p.pop()
	le, lok := l.(elems)
	re, rok := r.(elems)
	_, rs := r.(string)
	switch {
	case lok && rok:
		return append(le, re...)
	case lok:
		return append(le, wrapped(r))
	}
	switch l.(type) {
	case string:
		if rok {
			return append(re, wrapped(l))
		}
		return asString(l) + asString(r)
	case bool:
		if b, ok := r.(bool); ok {
			return l.(bool) || b
		}
	}
	if _, isBool := l.(bool); isBool || isNumber(l) {
		if rok {
			return append(re, wrapped(l))
		}
		if rs {
			return asString(l) + asString(r)
		}
		fail("can not merge val1=%s,val2=%s", asString(l), asString(r))
	}
	var parts []string
	for _, v := range []value{l, r} {
		if s := asString(v); !jre.IsBlank(s) {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ",")
}

func (s *scope) parentCtx() elems {
	if s.parent == nil {
		fail("no enclosing scope")
	}
	return s.parent.ctx
}

func (n absPath) eval(p *processor) value {
	p.push(p.root, p.cur()).deep = n.deep
	v := n.path.eval(p)
	p.pop()
	return v
}

func (n filterPath) eval(p *processor) value {
	if n.deep {
		p.cur().deep = true
	}
	return n.path.eval(p)
}

func (n *relPath) eval(p *processor) (v value) {
	for i := range n.steps {
		if i > 0 {
			p.cur().deep = n.deep[i-1]
		}
		v = n.steps[i].eval(p)
		if e, ok := v.(elems); ok {
			p.cur().ctx = e
		}
	}
	return
}

func (s *step) eval(p *processor) value {
	c := p.cur()
	switch s.abbr {
	case ".":
		return c.ctx
	case "..":
		var out elems
		seen := map[*jsoup.Node]bool{}
		for _, e := range c.ctx {
			if e.Parent != nil && !seen[e.Parent] {
				seen[e.Parent] = true
				out = append(out, e.Parent)
			}
		}
		return out
	}
	if s.axis != "" && !s.attr {
		c.ctx = axes[s.axis](c.ctx)
	}
	switch {
	case s.attr:
		name := s.name
		if s.test != "" {
			name = asString(p.nodeTest(s.test))
		}
		return attrs(c, name)
	case s.test != "":
		v := p.nodeTest(s.test)
		e, ok := v.(elems)
		if !ok {
			return v
		}
		c.ctx = e
	case s.raw:
		return s.name
	case c.deep:
		e, err := jsoup.SelectAll(c.ctx, s.name)
		if err != nil {
			fail("%v", err)
		}
		c.ctx = e
	default:
		var out elems
		for _, e := range c.ctx {
			list := []*jsoup.Node{e}
			if s.axis == "" {
				list = e.Elements()
			}
			for _, x := range list {
				if s.name == "*" || x.Tag == s.name {
					out = append(out, x)
				}
			}
		}
		c.ctx = out
	}
	for _, pred := range s.preds {
		c.ctx = p.filter(c, pred)
	}
	return c.ctx
}

func attrs(c *scope, name string) value {
	list := c.ctx
	if c.deep {
		list = nil
		for _, e := range c.ctx {
			found, err := e.Select("[" + name + "]")
			if err != nil {
				fail("%v", err)
			}
			list = append(list, found...)
		}
	} else if len(list) == 1 {
		return list[0].Attr(name)
	}
	out := []string{}
	for _, e := range list {
		out = append(out, e.Attr(name))
	}
	return out
}

// position counts e among its siblings of the same tag that are in the context.
func position(e *jsoup.Node, in map[*jsoup.Node]bool) int {
	if e.Parent == nil {
		fail("element has no parent")
	}
	i := 1
	for _, c := range e.Parent.Elements() {
		if c == e && in[e] {
			break
		}
		if c.Tag == e.Tag && in[c] {
			i++
		}
	}
	return i
}

func sameTags(e *jsoup.Node, in map[*jsoup.Node]bool) (n int) {
	if e.Parent == nil {
		fail("element has no parent")
	}
	for _, c := range e.Parent.ByTag(e.Tag) {
		if in[c] {
			n++
		}
	}
	return
}

func (s *scope) set() map[*jsoup.Node]bool {
	m := make(map[*jsoup.Node]bool, len(s.ctx))
	for _, e := range s.ctx {
		m[e] = true
	}
	return m
}

func (p *processor) filter(c *scope, pred node) (out elems) {
	var in map[*jsoup.Node]bool
	// The position of every element of one parent is worked out together, so that
	// a long chapter list does not take quadratic time.
	pos := map[*jsoup.Node]int{}
	positionOf := func(e *jsoup.Node) int {
		if e.Parent == nil {
			fail("element has no parent")
		}
		if _, ok := pos[e]; !ok {
			count := map[string]int{}
			for _, x := range e.Parent.Elements() {
				if in[x] {
					count[x.Tag]++
					pos[x] = count[x.Tag]
				}
			}
			if pos[e] == 0 {
				pos[e] = position(e, in)
			}
		}
		return pos[e]
	}
	out = elems{}
	for _, e := range c.ctx {
		p.push(elems{e}, c)
		v := pred.eval(p)
		p.pop()
		keep := false
		switch x := v.(type) {
		case nil:
			fail("unknown expr val")
		case bool:
			keep = x
		case string:
			keep = !jre.IsBlank(asString(x))
		case elems:
			keep = len(x) > 0
		case []string:
			keep = len(x) > 0
		default:
			if !isNumber(v) {
				fail("unknown expr val")
			}
			if in == nil {
				in = c.set()
			}
			i := asInt(v)
			t, isText := p.texts[e]
			if i < 0 {
				if isText {
					i += t.total + 1
				} else {
					i += sameTags(e, in) + 1
				}
				if i < 0 {
					i = 1
				}
			}
			if isText {
				keep = i == t.index
			} else {
				keep = i == positionOf(e)
			}
		}
		if keep {
			out = append(out, e)
		}
	}
	return
}

func (p *processor) textElement(s string, index, total int) *jsoup.Node {
	e := jsoup.NewElementNamed(textTag)
	e.Append(jsoup.NewText(s))
	p.texts[e] = textInfo{index, total}
	return e
}

func (p *processor) nodeTest(name string) value {
	c := p.cur()
	each := func(f func(*jsoup.Node) string) value {
		out := []string{}
		for _, e := range c.ctx {
			out = append(out, f(e))
		}
		return out
	}
	allText := func(e *jsoup.Node) string {
		if e.Tag == "script" {
			return e.DataText()
		}
		return e.Text()
	}
	switch name {
	case "allText":
		return each(allText)
	case "html":
		return each((*jsoup.Node).HTML)
	case "outerHtml":
		return each((*jsoup.Node).OuterHTML)
	case "num":
		m, _ := numPattern.Find(strings.Join(each(allText).([]string), ""))
		if m == nil {
			return nil
		}
		f := parseNumber(m.Group(0))
		if f == math.Trunc(f) && math.Abs(f) < 1e18 {
			return int64(f)
		}
		return f
	case "node":
		out := elems{}
		for _, e := range c.ctx {
			out = append(out, e.Elements()...)
			if !jre.IsBlank(e.OwnText()) {
				fail("Tag name must not be empty") // so does jsoup, in JsoupXpath's node()
			}
		}
		return out
	case "text":
		return p.text(c)
	}
	fail("not support nodeTest: %s", name)
	return nil
}

func (p *processor) text(c *scope) value {
	out := elems{}
	if !c.deep {
		for _, e := range c.ctx {
			if e.Tag == "script" {
				out = append(out, p.textElement(e.DataText(), 1, 1))
				continue
			}
			list := e.TextNodes()
			for i, t := range list {
				out = append(out, p.textElement(t.Data, i+1, len(list)))
			}
		}
		return out
	}
	for _, e := range c.ctx {
		e.Walk(func(t *jsoup.Node) {
			if t.Kind != jsoup.Text && t.Kind != jsoup.CData {
				return
			}
			list := t.Parent.TextNodes()
			for i, x := range list {
				if x == t {
					n := p.textElement(t.Data, i+1, len(list))
					n.Adopt(t.Parent)
					out = append(out, n)
				}
			}
		})
	}
	return out
}

var numPattern = jre.MustRegex(`\d*\.?\d+`)

var axes = map[string]func(elems) elems{
	"self":       func(c elems) elems { return c },
	"child":      func(c elems) elems { return flat(c, (*jsoup.Node).Elements) },
	"parent":     func(c elems) elems { return flat(c, func(e *jsoup.Node) []*jsoup.Node { return some(e.Parent) }) },
	"ancestor":   func(c elems) elems { return flat(c, (*jsoup.Node).Parents) },
	"descendant": func(c elems) elems { return descendants(c, false) },
	"ancestor-or-self": func(c elems) elems {
		return flat(c, func(e *jsoup.Node) []*jsoup.Node { return append(e.Parents(), e) })
	},
	"descendant-or-self":    func(c elems) elems { return descendants(c, true) },
	"following-sibling-one": func(c elems) elems { return flat(c, func(e *jsoup.Node) []*jsoup.Node { return some(e.NextElement()) }) },
	"preceding-sibling-one": func(c elems) elems { return flat(c, func(e *jsoup.Node) []*jsoup.Node { return some(e.PrevElement()) }) },
	"following-sibling":     func(c elems) elems { return flat(c, func(e *jsoup.Node) []*jsoup.Node { return siblings(e, 1) }) },
	"preceding-sibling":     func(c elems) elems { return flat(c, func(e *jsoup.Node) []*jsoup.Node { return siblings(e, -1) }) },
	"following": func(c elems) elems {
		return flat(c, func(e *jsoup.Node) (out []*jsoup.Node) {
			for _, x := range append(e.Parents(), e) {
				for _, s := range siblings(x, 1) {
					out = append(out, descendants(elems{s}, true)...)
				}
			}
			return
		})
	},
	"preceding": func(c elems) elems {
		return flat(c, func(e *jsoup.Node) (out []*jsoup.Node) {
			for _, x := range append(e.Parents(), e) {
				out = append(out, siblings(x, -1)...)
			}
			return
		})
	},
}

func some(e *jsoup.Node) []*jsoup.Node {
	if e == nil {
		return nil
	}
	return []*jsoup.Node{e}
}

func flat(c elems, f func(*jsoup.Node) []*jsoup.Node) (out elems) {
	for _, e := range c {
		out = append(out, f(e)...)
	}
	return
}

func descendants(c elems, self bool) (out elems) {
	seen := map[*jsoup.Node]bool{}
	for _, e := range c {
		e.Walk(func(n *jsoup.Node) {
			if n.Kind <= jsoup.Element && !seen[n] && (self || n != e) {
				seen[n] = true
				out = append(out, n)
			}
		})
	}
	return
}

// siblings walks one way and turns text nodes into <text> elements.
func siblings(e *jsoup.Node, dir int) (out []*jsoup.Node) {
	if e.Parent == nil {
		return nil
	}
	for i := e.Index() + dir; i >= 0 && i < len(e.Parent.Children); i += dir {
		switch n := e.Parent.Children[i]; n.Kind {
		case jsoup.Element:
			out = append(out, n)
		case jsoup.Text, jsoup.CData:
			t := jsoup.NewElement("text")
			t.Append(jsoup.NewText(n.Text()))
			out = append(out, t)
		}
	}
	return
}

func (n call) eval(p *processor) value {
	args := make([]value, len(n.args))
	for i, a := range n.args {
		c := p.cur()
		p.push(c.ctx, c)
		args[i] = a.eval(p)
		p.pop()
	}
	s := func(i int) string {
		if i >= len(args) {
			fail("%s() 缺少参数", n.name)
		}
		return asString(args[i])
	}
	c := p.cur()
	switch n.name {
	case "concat":
		var b strings.Builder
		for i := range args {
			b.WriteString(s(i))
		}
		return b.String()
	case "contains":
		return strings.Contains(s(0), s(1))
	case "starts-with":
		return strings.HasPrefix(s(0), s(1))
	case "count":
		if len(args) == 0 {
			return 0
		}
		e, ok := args[0].(elems)
		if !ok {
			fail("count() 的参数不是节点")
		}
		return len(e)
	case "first":
		return 1
	case "last":
		return sameTags(p.single(c), c.parent.set())
	case "position":
		return position(p.single(c), c.parent.set())
	case "not":
		if len(args) != 1 {
			fail("error param in not(bool) function.Please check.")
		}
		return !asBool(args[0])
	case "string-length":
		if len(args) == 0 {
			return 0
		}
		return jre.Len(s(0))
	case "substring", "substring-ex":
		t := s(0)
		s(2)
		from, to, size := asInt(args[1]), asInt(args[2]), jre.Len(t)
		if n.name == "substring" {
			from = max(from-1, 0)
			return jre.Slice(t, from, max(min(from+to, size), 0))
		}
		if from < 0 {
			from += size
		}
		if to < 0 {
			to += size
		}
		return jre.Slice(t, from, to)
	case "substring-after":
		if _, a, ok := strings.Cut(s(0), s(1)); ok {
			return a
		}
		return ""
	case "substring-before":
		b, _, _ := strings.Cut(s(0), s(1))
		return b
	case "substring-after-last":
		if i := strings.LastIndex(s(0), s(1)); i >= 0 && s(1) != "" {
			return s(0)[i+len(s(1)):]
		}
		return ""
	case "substring-before-last":
		if i := strings.LastIndex(s(0), s(1)); i >= 0 && s(1) != "" {
			return s(0)[:i]
		}
		return s(0)
	case "format-date":
		t, err := jre.ParseDate(s(1), s(0), time.Local)
		if err != nil {
			fail("date format exception! %v", err)
		}
		return t
	case "sum":
		total := 0.0
		add := func(t string) bool {
			if !numPattern.Matches(t) {
				return false
			}
			total += parseNumber(t)
			return true
		}
		for _, a := range args {
			switch x := a.(type) {
			case string:
				if !add(asString(x)) {
					return nil
				}
			case elems:
				for _, e := range x {
					if !add(e.OwnText()) {
						return nil
					}
				}
			case int, int64, float64:
				total += asDouble(x)
			}
		}
		if total == math.Trunc(total) {
			return int64(total)
		}
		return total
	}
	fail("not support function: %s", n.name)
	return nil
}
