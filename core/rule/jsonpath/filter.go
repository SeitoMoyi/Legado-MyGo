package jsonpath

import (
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"legado-mygo/core/jre"
)

type expr interface{ ok(item, root any) bool }

type (
	logic struct {
		or   bool
		list []expr
	}
	not      struct{ x expr }
	relation struct {
		op   string
		l, r operand
	}
)

// operand is a path or a constant.
type operand struct {
	path   *Path
	want   bool // false for "!@.x"
	exists bool
	val    any
}

// The values filters compare. Plain JSON values stand for themselves.
type (
	num       struct{ r *big.Rat } // r is nil for "not a number"
	undefined struct{}
	regex     struct{ re *jre.Regex }
)

func (l logic) ok(item, root any) bool {
	for _, x := range l.list {
		if x.ok(item, root) == l.or {
			return l.or
		}
	}
	return !l.or
}

func (n not) ok(item, root any) bool { return !n.x.ok(item, root) }

// accept treats an invalid comparison as false, as PredicatePathToken does.
func accept(e expr, item, root any) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, is := r.(pathError); !is {
				panic(r)
			}
			ok = false
		}
	}()
	return e.ok(item, root)
}

func compileFilter(s string) expr {
	f := &filterParser{scanner{s: s}}
	e := f.or()
	f.blanks()
	if f.i < len(f.s) {
		fail("Expected end of filter expression instead of: %s", f.s[f.i:])
	}
	return e
}

type filterParser struct{ scanner }

func (f *filterParser) blanks() {
	for f.in(f.i) && f.s[f.i] == ' ' {
		f.i++
	}
}

func (f *filterParser) cur() byte {
	f.blanks()
	return f.at(f.i)
}

func (f *filterParser) take(s string) bool {
	save := f.i
	f.blanks()
	if strings.HasPrefix(f.s[f.i:], s) {
		f.i += len(s)
		return true
	}
	f.i = save
	return false
}

func (f *filterParser) or() expr {
	l := []expr{f.and()}
	for f.take("||") {
		l = append(l, f.and())
	}
	if len(l) == 1 {
		return l[0]
	}
	return logic{true, l}
}

func (f *filterParser) and() expr {
	l := []expr{f.operand()}
	for f.take("&&") {
		l = append(l, f.operand())
	}
	if len(l) == 1 {
		return l[0]
	}
	return logic{false, l}
}

func (f *filterParser) operand() expr {
	f.blanks()
	save := f.i
	if f.cur() == '!' {
		f.i++
		if c := f.cur(); c != '$' && c != '@' {
			return not{f.operand()}
		}
		f.i = save
	}
	if f.cur() == '(' {
		f.i++
		e := f.or()
		if !f.take(")") {
			fail("Expected character: )")
		}
		return e
	}
	return f.relation()
}

const relational = "<>=~!"

func (f *filterParser) relation() expr {
	l := f.value()
	save := f.i
	if r, ok := f.tail(l); ok {
		return r
	}
	f.i = save
	if l.path == nil {
		fail("Expected path node")
	}
	l.exists = true
	return relation{"EXISTS", l, operand{val: l.want}}
}

func (f *filterParser) tail(l operand) (e expr, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			p, is := r.(pathError)
			if _, hard := p.error.(hardError); !is || hard {
				panic(r)
			}
			ok = false
		}
	}()
	c := f.cur()
	b := f.i
	if strings.IndexByte(relational, c) >= 0 {
		for f.in(f.i) && strings.IndexByte(relational, f.s[f.i]) >= 0 {
			f.i++
		}
	} else {
		for f.in(f.i) && f.s[f.i] != ' ' {
			f.i++
		}
	}
	op := strings.ToUpper(f.s[b:f.i])
	switch op {
	case ">=", "<=", "==", "===", "!=", "!==", "<", ">", "=~", "NIN", "IN", "CONTAINS", "ALL", "SIZE", "EMPTY", "SUBSETOF", "ANYOF", "NONEOF":
	default:
		fail("Filter operator %s is not supported!", op)
	}
	return relation{op, l, f.value()}, true
}

// hardError is one that Jayway does not recover from while compiling.
type hardError struct{ error }

func (f *filterParser) value() operand {
	switch c := f.cur(); c {
	case '$', '@':
		return f.path(true)
	case '!':
		f.i++
		if c := f.cur(); c != '$' && c != '@' {
			fail("Unexpected character: !")
		}
		return f.path(false)
	case '\'', '"':
		e := f.quoteEnd(f.i, c)
		if e < 0 {
			fail("String literal does not have matching quotes. Expected %c in %s", c, f.s)
		}
		s := f.s[f.i+1 : e]
		f.i = e + 1
		return operand{val: unescape(s)}
	case 't', 'f', 'n':
		for w, v := range map[string]any{"true": true, "false": false, "null": nil} {
			if strings.HasPrefix(f.s[f.i:], w) {
				f.i += len(w)
				return operand{val: v}
			}
		}
		fail("Expected literal")
	case '{', '[':
		e := f.match(f.i, c, c+2, false)
		if e < 0 {
			fail("String not closed in %s", f.s)
		}
		v, err := jre.ParseJSON(f.s[f.i : e+1])
		if err != nil {
			fail("%v", err)
		}
		f.i = e + 1
		return operand{val: v}
	case '/':
		e := f.quoteEnd(f.i, '/')
		if e < 0 {
			fail("Pattern not closed. Expected / in %s", f.s)
		}
		p := f.s[f.i+1 : e]
		f.i = e + 1
		b := f.i
		for f.in(f.i) && strings.IndexByte("dixmsuU", f.s[f.i]) >= 0 {
			f.i++
		}
		if b < f.i {
			p = "(?" + f.s[b:f.i] + ")" + p
		}
		re, err := jre.CompileRegex(p)
		if err != nil {
			panic(pathError{hardError{err}})
		}
		return operand{val: regex{re}}
	}
	b := f.i
	for f.in(f.i) && (digit(f.s[f.i]) || strings.IndexByte("-.eE", f.s[f.i]) >= 0) {
		f.i++
	}
	r, ok := new(big.Rat).SetString(f.s[b:f.i])
	if !ok {
		panic(pathError{hardError{errors.New("Failed to parse filter: " + f.s)}})
	}
	return operand{val: num{r}}
}

func (f *filterParser) path(want bool) operand {
	b := f.i
	f.i++
	for f.in(f.i) {
		if f.s[f.i] == '[' {
			e := f.match(f.i, '[', ']', false)
			if e < 0 {
				fail("Square brackets does not match in filter %s", f.s)
			}
			f.i = e + 1
			if !f.in(f.i) {
				break
			}
		}
		c := f.s[f.i]
		if strings.IndexByte(relational, c) >= 0 || c == ' ' || c == ')' && !f.closesFunction(b) {
			break
		}
		f.i++
	}
	return operand{path: compile(f.s[b:f.i]), want: want}
}

func (f *filterParser) closesFunction(low int) bool {
	i := f.i - 1
	for f.in(i) && f.s[i] == ' ' {
		i--
	}
	return f.in(i) && f.s[i] == '(' && i > low && strings.Contains(f.s[low+1:i], ".")
}

func (o operand) value(item, root any) any {
	if o.path == nil {
		return o.val
	}
	doc := item
	if o.path.tokens[0].root {
		doc = root
	}
	v, ok := func() (v any, ok bool) {
		defer func() {
			if r := recover(); r != nil {
				if p, is := r.(pathError); !is || !errors.Is(p.error, ErrNotFound) {
					panic(r)
				}
				ok = false
			}
		}()
		return o.path.eval(doc, root, o.exists)
	}()
	if o.exists {
		return ok
	}
	if !ok {
		return undefined{}
	}
	return wrap(v)
}

func wrap(v any) any {
	switch v.(type) {
	case int64, float64, jre.BigNumber:
		if r, ok := new(big.Rat).SetString(jre.ToString(v)); ok {
			return num{r}
		}
	}
	return v
}

func (n num) String() string {
	if n.r.IsInt() {
		return n.r.Num().String()
	}
	return strings.TrimRight(n.r.FloatString(20), "0")
}

func (r relation) ok(item, root any) bool {
	return compareOp(r.op, r.l.value(item, root), r.r.value(item, root))
}

func same(l, r any) bool {
	switch x := l.(type) {
	case undefined, regex:
		return false
	case string:
		if n, ok := r.(num); ok {
			return x == n.String()
		}
	case num:
		if s, ok := r.(string); ok {
			b, ok := new(big.Rat).SetString(s)
			return ok && !strings.Contains(s, "/") && x.r.Cmp(b) == 0
		}
		if n, ok := r.(num); ok {
			return x.r.Cmp(n.r) == 0
		}
		return false
	}
	if _, ok := r.(num); ok {
		return false
	}
	return reflect.DeepEqual(l, r)
}

func items(v any, must bool) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = wrap(x[i])
		}
		return out, true
	case *jre.Object:
		return nil, false
	}
	if must {
		fail("Expected value list node")
	}
	return nil, false
}

func has(list []any, v any) bool {
	for _, x := range list {
		if same(v, x) {
			return true
		}
	}
	return false
}

func compareOp(op string, l, r any) bool {
	switch op {
	case "EXISTS", "==":
		return same(l, r)
	case "!=":
		return !same(l, r)
	case "===":
		return sameType(l, r) && same(l, r)
	case "!==":
		return !(sameType(l, r) && same(l, r))
	case "<", "<=", ">", ">=":
		c := 0
		if a, ok := l.(num); ok {
			b, ok := r.(num)
			if !ok {
				return false
			}
			c = a.r.Cmp(b.r)
		} else if a, ok := l.(string); ok {
			b, ok := r.(string)
			if !ok {
				return false
			}
			c = strings.Compare(a, b)
		} else {
			return false
		}
		return op == "<" && c < 0 || op == "<=" && c <= 0 || op == ">" && c > 0 || op == ">=" && c >= 0
	case "=~":
		lr, lok := l.(regex)
		rr, rok := r.(regex)
		if lok == rok {
			return false
		}
		if lok {
			l, rr = r, lr
		}
		if list, ok := items(l, false); ok {
			for _, v := range list {
				if rr.re.Matches(input(v)) {
					return true
				}
			}
			return false
		}
		return rr.re.Matches(input(l))
	case "IN", "NIN":
		list, _ := items(r, true)
		return has(list, l) == (op == "IN")
	case "CONTAINS":
		if a, ok := l.(string); ok {
			b, ok := r.(string)
			return ok && strings.Contains(a, b)
		}
		list, _ := items(l, false)
		return has(list, r)
	case "SIZE":
		n, ok := r.(num)
		if !ok {
			return false
		}
		f, _ := n.r.Float64()
		switch x := l.(type) {
		case string:
			return jre.Len(x) == int(f)
		case []any:
			return len(x) == int(f)
		}
		return false
	case "EMPTY":
		want, ok := r.(bool)
		if !ok {
			fail("Expected boolean node")
		}
		switch x := l.(type) {
		case string:
			return (x == "") == want
		case []any:
			return (len(x) == 0) == want
		case *jre.Object:
			return (x.Len() == 0) == want
		}
		return false
	case "ALL", "SUBSETOF", "ANYOF", "NONEOF":
		a, aok := items(l, op != "ALL")
		b, bok := items(r, true)
		if op == "SUBSETOF" {
			a, b = b, a
		}
		if !aok || !bok {
			return op == "NONEOF" || op == "ALL" && !aok
		}
		hits := 0
		for _, v := range b {
			if has(a, v) {
				hits++
			}
		}
		switch op {
		case "ANYOF":
			return hits > 0
		case "NONEOF":
			return hits == 0
		}
		return hits == len(b)
	}
	return false
}

func sameType(l, r any) bool { return fmt.Sprintf("%T", l) == fmt.Sprintf("%T", r) }

func input(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case num:
		return x.String()
	case bool:
		return fmt.Sprint(x)
	}
	return ""
}
