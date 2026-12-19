// Package jsonpath evaluates JSONPath as Jayway's json-path 2.10.0 does with its
// default settings. Its treatment of missing keys, of definite and indefinite
// paths and of deep scans shows through in book sources, so the compiler and the
// evaluation follow that library (Apache-2.0, see NOTICE.md).
package jsonpath

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"legado-mygo/core/jre"
)

// ErrNotFound is PathNotFoundException.
var ErrNotFound = errors.New("没有符合路径的结果")

type kind uint8

const (
	kRoot kind = iota
	kProperty
	kIndex
	kSlice
	kScan
	kWildcard
	kFilter
	kFunction
)

type tok struct {
	kind     kind
	props    []string
	indexes  []int
	from, to *int
	filter   expr
	fn       string
	args     []arg
	root     bool // "$" rather than "@"
	text     string
}

type arg struct {
	path *Path
	json string
}

// Path is a compiled path.
type Path struct {
	src    string
	tokens []*tok
}

type pathError struct{ error }

func fail(format string, a ...any) { panic(pathError{fmt.Errorf(format, a...)}) }

func guard(err *error) {
	if r := recover(); r != nil {
		e, ok := r.(pathError)
		if !ok {
			panic(r)
		}
		*err = e.error
	}
}

var cache sync.Map

// Read evaluates expr against doc.
func Read(doc any, expr string) (v any, err error) {
	p, err := Compile(expr)
	if err != nil {
		return nil, err
	}
	defer guard(&err)
	v, ok := p.eval(doc, doc, false)
	if !ok {
		return nil, ErrNotFound
	}
	return v, nil
}

// Compile parses a path; a missing "$." is added.
func Compile(expr string) (p *Path, err error) {
	if v, ok := cache.Load(expr); ok {
		if e, ok := v.(error); ok {
			return nil, e
		}
		return v.(*Path), nil
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("JSONPath %q 无法解析：%w", expr, err)
			cache.Store(expr, err)
		} else {
			cache.Store(expr, p)
		}
	}()
	defer guard(&err)
	return compile(expr), nil
}

func compile(expr string) *Path {
	s := strings.TrimRight(expr, " ")
	if s == "" {
		fail("路径为空")
	}
	if s[0] != '$' && s[0] != '@' { // so " $.x" fails, as it does on Android
		s = "$." + s
	}
	if strings.HasSuffix(s, ".") {
		fail("Path must not end with a '.' or '..'")
	}
	c := &compiler{scanner: scanner{s: s}}
	p := &Path{src: s}
	c.p = p
	p.tokens = append(p.tokens, &tok{kind: kRoot, root: s[0] == '$'})
	c.i = 1
	if c.i < len(s) {
		if s[1] != '.' && s[1] != '[' {
			fail("Illegal character at position 1 expected '.' or '['")
		}
		c.next()
	}
	return p.invert()
}

func (p *Path) last() *tok { return p.tokens[len(p.tokens)-1] }

// invert turns "$..x.length()" into a function over the whole scan.
func (p *Path) invert() *Path {
	if p.last().kind != kFunction || len(p.tokens) < 2 || p.tokens[1].kind != kScan {
		return p
	}
	for i, t := range p.tokens {
		if t.kind != kFunction {
			continue
		}
		inner := &Path{src: p.src, tokens: p.tokens[:i:i]}
		f := *t
		f.args = []arg{{path: inner}}
		return &Path{src: p.src, tokens: append([]*tok{{kind: kRoot, root: true}, &f}, p.tokens[i+1:]...)}
	}
	return p
}

type scanner struct {
	s string
	i int
}

func (c *scanner) in(i int) bool { return i >= 0 && i < len(c.s) }

func (c *scanner) at(i int) byte {
	if !c.in(i) {
		fail("表达式不完整")
	}
	return c.s[i]
}

// sig returns the index of the next character after i that is not a space.
func (c *scanner) sig(i int) int {
	for i++; c.in(i) && c.s[i] == ' '; i++ {
	}
	return i
}

func (c *scanner) sigChar(i int) byte {
	if i = c.sig(i); c.in(i) {
		return c.s[i]
	}
	return ' '
}

func (c *scanner) quoteEnd(i int, q byte) int {
	esc := false
	for j := i + 1; j < len(c.s); j++ {
		if esc {
			esc = false
		} else if c.s[j] == '\\' {
			esc = true
		} else if c.s[j] == q {
			return j
		}
	}
	return -1
}

func (c *scanner) match(i int, open, close byte, regex bool) int {
	depth := 1
	for j := i + 1; j < len(c.s); j++ {
		if q := c.s[j]; q == '\'' || q == '"' {
			if j = c.quoteEnd(j, q); j < 0 {
				fail("Could not find matching close quote for %c when parsing : %s", q, c.s)
			}
			j++
		}
		if regex && c.at(j) == '/' {
			if j = c.quoteEnd(j, '/'); j < 0 {
				fail("Could not find matching close for / when parsing regex in : %s", c.s)
			}
			j++
		}
		switch c.at(j) {
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return j
			}
		}
	}
	return -1
}

type compiler struct {
	scanner
	p *Path
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

func (c *compiler) add(t *tok) {
	c.p.tokens = append(c.p.tokens, t)
	if c.i < len(c.s)-1 { // a single left-over character is ignored, as in Jayway
		c.next()
	}
}

func (c *compiler) next() {
	switch c.at(c.i) {
	case '[':
		c.bracket()
	case '.':
		if c.in(c.i+1) && c.s[c.i+1] == '.' {
			c.p.tokens = append(c.p.tokens, &tok{kind: kScan, text: ".."})
			c.i += 2
		} else if c.i++; c.i >= len(c.s) {
			fail("Path must not end with a '.")
		}
		if c.at(c.i) == '.' {
			fail("Character '.' on position %d is not valid.", c.i)
		}
		c.next()
	case '*':
		c.i++
		c.add(&tok{kind: kWildcard, text: "[*]"})
	default:
		c.name()
	}
}

func (c *compiler) bracket() {
	switch n := c.sigChar(c.i); {
	case n == '\'' || n == '"':
		c.properties(n)
		return
	case digit(n) || n == '-' || n == ':':
		if c.array() {
			return
		}
	case n == '*':
		e := c.sig(c.sig(c.i))
		if c.at(e) != ']' {
			fail("Expected wildcard token to end with ']' on position %d", e)
		}
		c.i = e + 1
		c.add(&tok{kind: kWildcard, text: "[*]"})
		return
	case n == '?':
		q := c.sig(c.i)
		if o := c.sig(q); c.in(o) && c.s[o] == '(' {
			if e := c.match(o, '(', ')', true); e > 0 && c.sigChar(e) == ']' {
				end := c.sig(e)
				f := compileFilter(c.s[o : e+1])
				c.i = end + 1
				c.add(&tok{kind: kFilter, filter: f, text: "[?]"})
				return
			}
		}
	}
	fail("Could not parse token starting at position %d. Expected ?, ', 0-9, * ", c.i)
}

func (c *compiler) array() bool {
	e := strings.IndexByte(c.s[c.i:], ']')
	if e < 0 {
		return false
	}
	x := jre.Trim(c.s[c.i+1 : c.i+e])
	for i := 0; i < len(x); i++ {
		if !digit(x[i]) && strings.IndexByte(",-: ", x[i]) < 0 {
			return false
		}
	}
	c.i += e + 1
	num := func(s string) int {
		n, err := strconv.Atoi(jre.Trim(s))
		if err != nil {
			fail("Failed to parse token in ArrayIndexOperation: %s", s)
		}
		return n
	}
	if !strings.Contains(x, ":") {
		t := &tok{kind: kIndex, text: "[" + strings.ReplaceAll(x, " ", "") + "]"}
		for _, s := range strings.Split(strings.TrimRight(x, ","), ",") {
			t.indexes = append(t.indexes, num(s))
		}
		c.add(t)
		return true
	}
	if strings.ContainsAny(x, ", ") {
		fail("Failed to parse SliceOperation: %s", x)
	}
	t := &tok{kind: kSlice, text: "[" + x + "]"}
	for i, s := range strings.Split(x, ":") {
		if s == "" || i > 1 {
			continue
		}
		n := num(s)
		if i == 0 {
			t.from = &n
		} else {
			t.to = &n
		}
	}
	if t.from == nil && t.to == nil {
		fail("Failed to parse SliceOperation: %s", x)
	}
	c.add(t)
	return true
}

func (c *compiler) properties(q byte) {
	t := &tok{kind: kProperty}
	open, esc, comma := false, false, false
	start, end := 0, 0
loop:
	for i := c.i + 1; c.in(i); i++ {
		switch ch := c.s[i]; {
		case esc:
			esc = false
		case ch == '\\':
			esc = true
		case ch == ']' && !open:
			if comma {
				fail("Found empty property at index %d", i)
			}
			break loop
		case ch == q:
			if open {
				if n := c.sigChar(i); n != ']' && n != ',' {
					fail("Property must be separated by comma or Property must be terminated close square bracket at index %d", i)
				}
				end = i
				t.props = append(t.props, unescape(c.s[start:i]))
				open = false
			} else {
				start, open, comma = i+1, true, false
			}
		case ch == ',' && !open:
			if comma {
				fail("Found empty property at index %d", i)
			}
			comma = true
		}
	}
	if open {
		fail("Property has not been closed - missing closing %c", q)
	}
	e := c.sig(end)
	if c.at(e) != ']' {
		fail("Property has not been closed - missing closing ]")
	}
	t.text = "['" + strings.Join(t.props, "','") + "']"
	c.i = e + 1
	c.add(t)
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	v, err := jre.ParseJSON(`"` + strings.ReplaceAll(s, `"`, `\"`) + `"`)
	if err != nil {
		return s
	}
	return v.(string)
}

func (c *compiler) name() {
	if c.s[c.i] == ' ' {
		fail("Could not parse token starting at position %d", c.i)
	}
	b := c.i
	for ; c.in(c.i) && c.s[c.i] != '.' && c.s[c.i] != '[' && c.s[c.i] != '('; c.i++ {
		if c.s[c.i] == ' ' {
			fail("Use bracket notion ['my prop'] if your property contains blank characters. position: %d", b)
		}
	}
	name := c.s[b:c.i]
	if !c.in(c.i) || c.s[c.i] != '(' {
		c.add(&tok{kind: kProperty, props: []string{name}, text: "['" + name + "']"})
		return
	}
	e := c.match(c.i, '(', ')', false)
	if e < 0 {
		fail("Arguments to function: '%s' are not closed properly.", name)
	}
	t := &tok{kind: kFunction, fn: name, text: "." + name + "()"}
	for _, a := range splitArgs(c.s[c.i+1 : e]) {
		if a[0] == '$' || a[0] == '@' {
			t.args = append(t.args, arg{path: compile(a)})
		} else {
			t.args = append(t.args, arg{json: a})
		}
	}
	c.i = e + 1
	c.add(t)
}

func splitArgs(s string) (out []string) {
	depth, quote, start := 0, false, 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' && depth == 0 && !quote {
			if a := jre.Trim(s[start:i]); a != "" {
				out = append(out, a)
			}
			start = i + 1
			continue
		}
		switch s[i] {
		case '"':
			quote = !quote
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
	}
	return
}

func (t *tok) definite(leaf bool) bool {
	switch t.kind {
	case kRoot, kFunction:
		return true
	case kProperty:
		return len(t.props) == 1 || leaf
	case kIndex:
		return len(t.indexes) == 1
	}
	return false
}

func (p *Path) definite(upto int) bool {
	for i := 0; i < upto; i++ {
		if !p.tokens[i].definite(i == len(p.tokens)-1) {
			return false
		}
	}
	return true
}

type run struct {
	p        *Path
	root     any
	require  bool // REQUIRE_PROPERTIES, used by "exists" tests in filters
	out      []any
	upstream map[int]int // token -> index of the array member it is applied to in a scan
}

func notFound(format string, a ...any) {
	panic(pathError{fmt.Errorf("%w："+format, append([]any{ErrNotFound}, a...)...)})
}

func (p *Path) eval(doc, root any, require bool) (any, bool) {
	r := &run{p: p, root: root, require: require, upstream: map[int]int{}}
	if len(p.tokens) == 1 {
		return doc, true
	}
	r.eval(1, doc)
	if p.definite(len(p.tokens)) {
		if len(r.out) == 0 {
			return nil, false
		}
		return r.out[len(r.out)-1], true
	}
	if r.out == nil {
		r.out = []any{}
	}
	return r.out, true
}

// step hands v, found by token i, to the next token or to the result.
func (r *run) step(i int, v any) {
	if i == len(r.p.tokens)-1 {
		r.out = append(r.out, v)
	} else {
		r.eval(i+1, v)
	}
}

func (r *run) eval(i int, m any) {
	t := r.p.tokens[i]
	leaf := i == len(r.p.tokens)-1
	obj, isMap := m.(*jre.Object)
	list, isList := m.([]any)
	switch t.kind {
	case kProperty:
		if !isMap {
			if r.p.definite(i) {
				notFound("%s 处不是对象", t.text)
			}
			return
		}
		if len(t.props) > 1 && leaf {
			o := jre.NewObject()
			for _, k := range t.props {
				if v, ok := obj.Get(k); ok {
					o.Set(k, v)
				} else if r.require {
					notFound("缺少属性 %s", t.text)
				}
			}
			r.out = append(r.out, o)
			return
		}
		for _, k := range t.props {
			r.property(i, obj, k)
		}
	case kIndex, kSlice:
		if !isList {
			if r.p.definite(i) {
				notFound("%s 处不是数组", t.text)
			}
			return
		}
		if t.kind == kIndex {
			for _, x := range t.indexes {
				r.index(i, list, x)
			}
			return
		}
		from, to := 0, len(list)
		switch {
		case t.to == nil:
			if from = *t.from; from < 0 {
				from = max(0, from+len(list))
			}
		case t.from == nil:
			if to = *t.to; to < 0 {
				to += len(list)
			}
			to = min(to, len(list))
		default:
			from, to = *t.from, min(*t.to, len(list))
		}
		for x := from; x < to; x++ {
			r.index(i, list, x)
		}
	case kWildcard:
		if isMap {
			for _, k := range obj.Keys() {
				r.property(i, obj, k)
			}
		}
		for x := range list {
			r.tolerant(func() { r.index(i, list, x) })
		}
	case kFilter:
		switch {
		case isMap:
			if accept(t.filter, m, r.root) {
				r.step(i, m)
			}
		case isList:
			for x, v := range list {
				if accept(t.filter, v, r.root) {
					r.index(i, list, x)
				}
			}
		case r.p.definite(i):
			fail("Filter can not be applied to primitives")
		}
	case kScan:
		r.walk(i+1, m)
	case kFunction:
		v := r.call(t, m)
		r.out = append(r.out, v)
		if !leaf {
			r.eval(i+1, v)
		}
	}
}

func (r *run) tolerant(f func()) {
	defer func() {
		if e := recover(); e != nil {
			if p, ok := e.(pathError); !ok || r.require || !errors.Is(p.error, ErrNotFound) {
				panic(e)
			}
		}
	}()
	f()
}

func (r *run) index(i int, list []any, x int) {
	if x < 0 {
		x += len(list)
	}
	if x >= 0 && x < len(list) {
		r.step(i, list[x])
	}
}

func (r *run) property(i int, o *jre.Object, k string) {
	t := r.p.tokens[i]
	leaf := i == len(r.p.tokens)-1
	v, ok := o.Get(k)
	if !ok {
		if leaf && r.require || !leaf && (r.require || r.p.definite(i) && t.definite(leaf)) {
			notFound("缺少属性 %s", k)
		}
		return
	}
	if leaf {
		if x, set := r.upstream[i]; set && r.p.tokens[i-1].text != "["+strconv.Itoa(x)+"]" {
			return
		}
	}
	r.step(i, v)
}

// walk applies token i to m and to everything below it.
func (r *run) walk(i int, m any) {
	t := r.p.tokens[i]
	switch x := m.(type) {
	case *jre.Object:
		ok := false
		switch t.kind {
		case kProperty:
			ok = true
			if t.definite(i == len(r.p.tokens)-1) {
				for _, k := range t.props {
					if _, has := x.Get(k); !has {
						ok = false
					}
				}
			}
		case kWildcard:
			ok = true
		case kFilter:
			ok = accept(t.filter, m, r.root)
		}
		if ok {
			r.eval(i, m)
		}
		for _, k := range x.Keys() {
			v, _ := x.Get(k)
			r.walk(i, v)
		}
	case []any:
		if t.kind == kWildcard || t.kind == kIndex || t.kind == kSlice || t.kind == kFilter && accept(t.filter, m, r.root) {
			if i == len(r.p.tokens)-1 {
				r.eval(i, m)
			} else {
				for n, v := range x {
					r.upstream[i+1] = n
					r.eval(i+1, v)
				}
			}
		}
		for _, v := range x {
			r.walk(i, v)
		}
	}
}

func (r *run) params(t *tok) (out []any) {
	for _, a := range t.args {
		if a.path != nil {
			v, ok := a.path.eval(r.root, r.root, false)
			if !ok {
				notFound("函数参数")
			}
			out = append(out, v)
			continue
		}
		v, err := jre.ParseJSON(a.json)
		if err != nil {
			fail("%v", err)
		}
		out = append(out, v)
	}
	return
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case jre.BigNumber:
		f, err := strconv.ParseFloat(string(x), 64)
		return f, err == nil
	}
	return 0, false
}

func (r *run) call(t *tok, m any) any {
	size := func(v any) any {
		switch x := v.(type) {
		case []any:
			return int64(len(x))
		case *jre.Object:
			return int64(x.Len())
		}
		return nil
	}
	list, _ := m.([]any)
	switch t.fn {
	case "length", "size":
		if len(t.args) > 0 && t.args[0].path != nil {
			p := t.args[0].path
			if p.last().kind != kFunction {
				p = &Path{src: p.src, tokens: append(p.tokens[:len(p.tokens):len(p.tokens)], &tok{kind: kWildcard, text: "[*]"})}
			}
			if v, ok := p.eval(r.root, r.root, false); ok {
				if l, ok := v.([]any); ok {
					return int64(len(l))
				}
			}
		}
		return size(m)
	case "keys":
		if o, ok := m.(*jre.Object); ok {
			return "[" + strings.Join(o.Keys(), ", ") + "]" // a Java Set, not a list
		}
		return nil
	case "first", "last", "index":
		if len(t.args) > 0 && t.args[0].path != nil {
			list, _ = r.params(t)[0].([]any)
		}
		x := 0
		if t.fn == "last" {
			x = -1
		} else if t.fn == "index" {
			ps := r.params(t)
			if len(ps) == 0 {
				fail("index() 缺少参数")
			}
			f, _ := toFloat(ps[len(ps)-1])
			x = int(f)
		}
		if x < 0 {
			x += len(list)
		}
		if x < 0 || x >= len(list) {
			fail("Aggregation function attempted to calculate value using empty array")
		}
		return list[x]
	case "concat":
		var b strings.Builder
		for _, v := range append(append([]any(nil), list...), flatten(r.params(t))...) {
			if s, ok := v.(string); ok || len(t.args) > 0 {
				if !ok {
					s = jre.ToString(v)
				}
				b.WriteString(s)
			}
		}
		return b.String()
	case "append":
		return append(append([]any(nil), list...), r.params(t)...)
	case "min", "max", "sum", "avg", "stddev":
		var xs []float64
		for _, v := range append(append([]any(nil), list...), flatten(r.params(t))...) {
			if f, ok := toFloat(v); ok {
				xs = append(xs, f)
			}
		}
		if len(xs) == 0 {
			fail("Aggregation function attempted to calculate value using empty array")
		}
		return aggregate(t.fn, xs)
	}
	fail("Function with name: %s does not exist.", t.fn)
	return nil
}

func flatten(in []any) (out []any) {
	for _, v := range in {
		if l, ok := v.([]any); ok {
			out = append(out, l...)
		} else {
			out = append(out, v)
		}
	}
	return
}

func aggregate(fn string, xs []float64) float64 {
	lo, hi, sum, sq := xs[0], xs[0], 0.0, 0.0
	for _, x := range xs {
		lo, hi = min(lo, x), max(hi, x)
		sum += x
		sq += x * x
	}
	n := float64(len(xs))
	switch fn {
	case "min":
		return lo
	case "max":
		return hi
	case "sum":
		return sum
	case "avg":
		return sum / n
	}
	return math.Sqrt(sq/n - sum*sum/n/n)
}
