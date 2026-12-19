// Package xpath evaluates XPath the way JsoupXpath 2.5.3 does.
//
// A standard XPath engine is of no use here: book sources are written against
// JsoupXpath, whose grammar has its own operators and node tests, whose
// positions count elements of the same tag within the context, and whose text()
// yields elements. The grammar and the evaluation follow that library
// (Apache-2.0, see NOTICE.md).
package xpath

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"
)

type tokKind uint8

const (
	tEOF tokKind = iota
	tOp
	tNodeType
	tAxis
	tNumber
	tLiteral
	tName
)

type token struct {
	kind tokKind
	text string
}

var nodeTypes = map[string]bool{"comment": true, "text": true, "processing-instruction": true, "node": true, "num": true, "allText": true, "outerHtml": true, "html": true}

var operators = []string{"`div`", "`mod`", "//", "..", "<=", ">=", "!=", "^=", "$=", "*=", "~=", "!~", "::",
	"/", "(", ")", "[", "]", "-", "+", ".", "*", "@", ",", "|", "<", ">", "=", ":", "$"}

func nameStart(r rune) bool {
	in := func(lo, hi rune) bool { return r >= lo && r <= hi }
	return in('A', 'Z') || in('a', 'z') || r == '_' || in(0xC0, 0xD6) || in(0xD8, 0xF6) || in(0xF8, 0x2FF) ||
		in(0x370, 0x37D) || in(0x37F, 0x1FFF) || in(0x200C, 0x200D) || in(0x2070, 0x218F) || in(0x2C00, 0x2FEF) ||
		in(0x3001, 0xD7FF) || in(0xF900, 0xFDCF) || in(0xFDF0, 0xFFFD)
}

func nameChar(r rune) bool {
	return nameStart(r) || r == '-' || r == '.' || r >= '0' && r <= '9' || r == 0xB7 || r >= 0x300 && r <= 0x36F || r >= 0x203F && r <= 0x2040
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

// lex splits s; characters that start no token are skipped, as ANTLR does.
func lex(s string) (out []token) {
next:
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			continue
		case c == '"' || c == '\'':
			if e := strings.IndexByte(s[i+1:], c); e >= 0 {
				out = append(out, token{tLiteral, s[i : i+e+2]})
				i += e + 2
				continue
			}
			out = append(out, token{tOp, s[i : i+1]})
			i++
			continue
		case digit(c) || c == '.' && i+1 < len(s) && digit(s[i+1]):
			j := i
			for j < len(s) && digit(s[j]) {
				j++
			}
			if j < len(s) && s[j] == '.' {
				j++
				for j < len(s) && digit(s[j]) {
					j++
				}
			}
			out = append(out, token{tNumber, s[i:j]})
			i = j
			continue
		}
		if r, n := utf8.DecodeRuneInString(s[i:]); nameStart(r) {
			j := i + n
			for j < len(s) {
				r, n := utf8.DecodeRuneInString(s[j:])
				if !nameChar(r) {
					break
				}
				j += n
			}
			w := s[i:j]
			k := tName
			switch {
			case nodeTypes[w]:
				k = tNodeType
			case w == "or" || w == "and":
				k = tOp
			case axes[w] != nil || w == "attribute":
				k = tAxis
			}
			out = append(out, token{k, w})
			i = j
			continue
		}
		for _, op := range operators {
			if strings.HasPrefix(s[i:], op) {
				out = append(out, token{tOp, op})
				i += len(op)
				continue next
			}
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		i += n
	}
	return append(out, token{})
}

type node interface{ eval(*processor) value }

type (
	binary struct { // = != and the relational operators
		op   string
		l, r node
	}
	logic struct {
		or   bool
		list []node
	}
	sum struct {
		list []node
		ops  []string
	}
	product struct {
		op   string
		l, r node
	}
	negate  struct{ x node }
	union   struct{ l, r node }
	absPath struct {
		deep bool
		path *relPath
	}
	relPath struct {
		steps []step
		deep  []bool // deep[i]: "//" stands before steps[i+1]
	}
	step struct {
		abbr  string // "." or ".."
		axis  string
		attr  bool
		test  string // a node type
		name  string
		raw   bool // a prefixed name, which JsoupXpath hands back as a string
		preds []node
	}
	filterPath struct { // primary//path; JsoupXpath ignores the primary
		deep bool
		path *relPath
	}
	literal struct{ s string }
	number  struct{ f float64 }
	call    struct {
		name string
		args []node
	}
)

type parser struct {
	t []token
	i int
}

type xpathError struct{ error }

func fail(format string, a ...any) { panic(xpathError{fmt.Errorf(format, a...)}) }

func guard(err *error) {
	if r := recover(); r != nil {
		e, ok := r.(xpathError)
		if !ok {
			panic(r)
		}
		*err = e.error
	}
}

var cache sync.Map

func compile(s string) (n node, err error) {
	if v, ok := cache.Load(s); ok {
		if e, ok := v.(error); ok {
			return nil, e
		}
		return v.(node), nil
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("XPath %q 无法解析：%w", s, err)
			cache.Store(s, err)
		} else {
			cache.Store(s, n)
		}
	}()
	defer guard(&err)
	p := &parser{t: lex(s)}
	return p.or(), nil // what follows a complete expression is ignored
}

func (p *parser) peek() token { return p.t[p.i] }

func (p *parser) at(n int) token { return p.t[min(p.i+n, len(p.t)-1)] }

func (p *parser) is(ops ...string) bool {
	t := p.peek()
	if t.kind != tOp {
		return false
	}
	for _, o := range ops {
		if t.text == o {
			return true
		}
	}
	return false
}

func (p *parser) next() token {
	t := p.t[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

func (p *parser) want(op string) {
	if !p.is(op) {
		fail("此处应为 %q，却是 %q", op, p.peek().text)
	}
	p.i++
}

func (p *parser) or() node {
	l := []node{p.and()}
	for p.is("or") {
		p.next()
		l = append(l, p.and())
	}
	if len(l) == 1 {
		return l[0]
	}
	return logic{true, l}
}

func (p *parser) and() node {
	l := []node{p.equality()}
	for p.is("and") {
		p.next()
		l = append(l, p.equality())
	}
	if len(l) == 1 {
		return l[0]
	}
	return logic{false, l}
}

func (p *parser) chain(sub func() node, ops ...string) node {
	l := sub()
	if !p.is(ops...) {
		return l
	}
	op := p.next().text
	r := sub()
	if p.is(ops...) {
		fail("error equalityExpr near: %s", p.peek().text)
	}
	return binary{op, l, r}
}

func (p *parser) equality() node { return p.chain(p.relational, "=", "!=") }

func (p *parser) relational() node {
	return p.chain(p.additive, "<", ">", "<=", ">=", "^=", "$=", "*=", "~=", "!~")
}

func (p *parser) additive() node {
	s := sum{list: []node{p.multiplicative()}}
	for p.is("+", "-") {
		s.ops = append(s.ops, p.next().text)
		s.list = append(s.list, p.multiplicative())
	}
	if len(s.ops) == 0 {
		return s.list[0]
	}
	return s
}

func (p *parser) multiplicative() node {
	neg := p.is("-")
	if neg {
		p.next()
	}
	l := p.union()
	if neg {
		l = negate{l}
	}
	if p.is("*", "`div`", "`mod`") {
		op := p.next().text
		return product{op, l, p.multiplicative()}
	}
	return l
}

func (p *parser) union() node {
	l := p.path()
	if p.is("|") {
		p.next()
		return union{l, p.union()}
	}
	return l
}

func (p *parser) path() node {
	if p.is("/", "//") {
		deep := p.next().text == "//"
		return absPath{deep, p.relative()}
	}
	if p.isStep() {
		return p.relative()
	}
	prim := p.primary()
	for p.is("[") { // parsed, then ignored, as JsoupXpath does
		p.next()
		p.or()
		p.want("]")
	}
	if p.is("/", "//") {
		deep := p.next().text == "//"
		return filterPath{deep, p.relative()}
	}
	return prim
}

func (p *parser) isStep() bool {
	switch t := p.peek(); t.kind {
	case tNodeType:
		return true
	case tName, tAxis:
		n := 1
		if p.at(1) == (token{tOp, ":"}) {
			n = 3
		}
		return p.at(n) != token{tOp, "("}
	}
	return p.is("*", "@", ".", "..")
}

func (p *parser) relative() *relPath {
	r := &relPath{steps: []step{p.step()}}
	for p.is("/", "//") {
		r.deep = append(r.deep, p.next().text == "//")
		r.steps = append(r.steps, p.step())
	}
	return r
}

func (p *parser) step() (s step) {
	if p.is(".", "..") {
		s.abbr = p.next().text
		return
	}
	if p.peek().kind == tAxis && p.at(1) == (token{tOp, "::"}) {
		s.axis = p.next().text
		s.attr = s.axis == "attribute"
		p.next()
	} else if p.is("@") {
		p.next()
		s.attr = true
	}
	switch t := p.next(); {
	case t.kind == tNodeType:
		s.test = t.text
		p.want("(")
		p.want(")")
	case t == token{tOp, "*"}:
		s.name = "*"
	case t.kind == tName || t.kind == tAxis:
		s.name = t.text
		if p.is(":") {
			p.next()
			if p.is("*") {
				p.next()
				break
			}
			s.name += ":" + p.name()
			s.raw = true
		}
	default:
		fail("此处应为节点名，却是 %q", t.text)
	}
	for p.is("[") {
		p.next()
		s.preds = append(s.preds, p.or())
		p.want("]")
	}
	return
}

func (p *parser) name() string {
	t := p.next()
	if t.kind != tName && t.kind != tAxis {
		fail("此处应为名称，却是 %q", t.text)
	}
	return t.text
}

func (p *parser) primary() node {
	t := p.next()
	switch {
	case t.kind == tLiteral:
		return literal{unquote(t.text)}
	case t.kind == tNumber:
		return number{parseNumber(t.text)}
	case t == token{tOp, "("}:
		e := p.or()
		p.want(")")
		return e
	case t.kind == tName || t.kind == tAxis:
		name := t.text
		if p.is(":") {
			p.next()
			name += ":" + p.name()
		}
		p.want("(")
		c := call{name: name}
		if !p.is(")") {
			c.args = append(c.args, p.or())
			for p.is(",") {
				p.next()
				c.args = append(c.args, p.or())
			}
		}
		p.want(")")
		return c
	}
	if t.kind == tEOF {
		fail("表达式不完整")
	}
	panic(xpathError{errors.New("无法识别 " + t.text)})
}

func unquote(s string) string {
	s = strings.TrimPrefix(s, "'")
	s = strings.TrimPrefix(s, `"`)
	s = strings.TrimSuffix(s, "'")
	return strings.TrimSuffix(s, `"`)
}
