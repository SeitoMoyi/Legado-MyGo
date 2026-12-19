package script

import (
	"errors"
	"strings"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
)

// lexical says whether a program declares let, const or class at its top.
func lexical(p *ast.Program) bool {
	for _, s := range p.Body {
		switch s.(type) {
		case *ast.LexicalDeclaration, *ast.ClassDeclaration:
			return true
		}
	}
	return false
}

const eachName = "__forEach"

// each lists the values that Rhino's "for each" visits.
func (rt *Runtime) each(c goja.FunctionCall) goja.Value {
	v := c.Argument(0)
	if IsNull(v) {
		return rt.vm.NewArray()
	}
	if l, ok := rt.List(rt.Export(v)); ok {
		out := make([]any, len(l))
		for i, x := range l {
			out[i] = rt.ToJS(x)
			if s, ok := x.(string); ok && !isListObject(v) {
				out[i] = s
			}
		}
		return rt.vm.NewArray(out...)
	}
	o := v.ToObject(rt.vm)
	var out []any
	for _, k := range o.Keys() {
		out = append(out, o.Get(k))
	}
	return rt.vm.NewArray(out...)
}

func isListObject(v goja.Value) bool {
	o, ok := v.(*goja.Object)
	return ok && unwrap(o) != nil
}

type token struct {
	kind     byte // 'w' word, 'p' punctuation, 's' string, number, regex or template
	text     string
	from, to int
	nl       bool // a line break comes before it
}

// scan splits JavaScript into tokens, enough to find the few Rhino forms that
// rewrite handles. Comments are dropped.
func scan(s string) (out []token) {
	nl := false
	add := func(kind byte, from, to int) {
		out = append(out, token{kind, s[from:to], from, to, nl})
		nl = false
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\n':
			nl = true
			i++
		case c <= ' ':
			i++
		case strings.HasPrefix(s[i:], "//"):
			if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
				i += j
			} else {
				i = len(s)
			}
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return
			}
			nl = nl || strings.Contains(s[i:i+j+4], "\n")
			i += j + 4
		case c == '"' || c == '\'' || c == '`':
			j := endOfString(s, i)
			add('s', i, j)
			i = j
		case c == '/' && regexAllowed(out):
			j := endOfRegex(s, i)
			add('s', i, j)
			i = j
		case wordByte(c):
			j := i
			for j < len(s) && wordByte(s[j]) {
				j++
			}
			if c >= '0' && c <= '9' {
				add('s', i, j)
			} else {
				add('w', i, j)
			}
			i = j
		default:
			n := 1
			if strings.HasPrefix(s[i:], "=>") {
				n = 2
			}
			add('p', i, i+n)
			i += n
		}
	}
	return
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 0x80
}

func endOfString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch {
		case s[j] == '\\':
			j++
		case s[j] == q:
			return j + 1
		case q == '`' && strings.HasPrefix(s[j:], "${"):
			depth := 0
			for j += 1; j < len(s); j++ {
				if c := s[j]; c == '{' {
					depth++
				} else if c == '}' {
					if depth--; depth == 0 {
						break
					}
				} else if c == '"' || c == '\'' || c == '`' {
					j = endOfString(s, j) - 1
				}
			}
		}
	}
	return len(s)
}

func endOfRegex(s string, i int) int {
	class := false
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			class = true
		case ']':
			class = false
		case '\n':
			return i + 1
		case '/':
			if !class {
				for j++; j < len(s) && wordByte(s[j]); j++ {
				}
				return j
			}
		}
	}
	return i + 1
}

func regexAllowed(out []token) bool {
	if len(out) == 0 {
		return true
	}
	t := out[len(out)-1]
	switch t.kind {
	case 's':
		return false
	case 'w':
		switch t.text {
		case "return", "typeof", "case", "in", "of", "delete", "void", "throw", "new", "else", "do", "instanceof":
			return true
		}
		return false
	}
	return t.text != ")" && t.text != "]" && t.text != "}"
}

// closing returns the index of the bracket that matches the one at i.
func closing(t []token, i int) int {
	depth := 0
	for j := i; j < len(t); j++ {
		if t[j].kind != 'p' {
			continue
		}
		switch t[j].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth--; depth == 0 {
				return j
			}
		}
	}
	return -1
}

var errE4X = errors.New("书源用了 E4X（JS 里直接写 XML），此语法不支持")

type edit struct {
	at, end int
	text    string
}

// rewrite turns Rhino-only syntax into standard JavaScript:
//
//	for each (var x in y)      for (var x of __forEach(y))
//	catch (e if cond) {…}      catch (e) { if (cond) {…} else … throw e }
//	function (x) x * 2         function (x) { return x * 2 }
func rewrite(s string) (out string, changed bool, err error) {
	for range 200 { // nested forms: one change at a time, innermost text stays valid
		t := scan(s)
		e := oneEdit(s, t)
		if e == nil {
			break
		}
		// Apply from the end so that positions stay right.
		for i := len(e) - 1; i >= 0; i-- {
			s = s[:e[i].at] + e[i].text + s[e[i].end:]
		}
		changed = true
	}
	if !changed && hasE4X(scan(s)) {
		return s, false, errE4X
	}
	return s, changed, nil
}

func hasE4X(t []token) bool {
	for i := 1; i+2 < len(t); i++ {
		if t[i].text == "<" && t[i+1].kind == 'w' && t[i-1].kind == 'p' && strings.Contains("=(,:?[", t[i-1].text) {
			for _, x := range t[i+2 : min(i+40, len(t))] {
				if x.text == ">" {
					return true
				}
			}
		}
	}
	return false
}

func oneEdit(s string, t []token) []edit {
	for i := range t {
		if t[i].kind != 'w' || i > 0 && t[i-1].text == "." {
			continue
		}
		switch t[i].text {
		case "for":
			if i+2 < len(t) && t[i+1].text == "each" && t[i+2].text == "(" {
				end := closing(t, i+2)
				if end < 0 {
					continue
				}
				for j := i + 3; j < end; j++ {
					if t[j].text == "in" {
						return []edit{
							{t[i+1].from, t[i+1].to, ""},
							{t[j].from, t[j].to, "of " + eachName + "("},
							{t[end].from, t[end].from, ")"},
						}
					}
				}
			}
		case "catch":
			if e := catchEdit(s, t, i); e != nil {
				return e
			}
		case "function":
			j := i + 1
			if j < len(t) && t[j].kind == 'w' {
				j++
			}
			if j >= len(t) || t[j].text != "(" {
				continue
			}
			end := closing(t, j)
			if end < 0 || end+1 >= len(t) || t[end+1].text == "{" {
				continue
			}
			last := endOfExpression(t, end+1)
			return []edit{{t[end+1].from, t[end+1].from, "{return "}, {t[last].to, t[last].to, "}"}}
		}
	}
	return nil
}

// endOfExpression is the index of the last token of the expression at i.
func endOfExpression(t []token, i int) int {
	for j := i; j < len(t); j++ {
		switch t[j].text {
		case "(", "[", "{":
			if t[j].kind == 'p' {
				if j = closing(t, j); j < 0 {
					return len(t) - 1
				}
			}
		case ")", "]", "}", ",", ";", ":":
			if t[j].kind == 'p' {
				return max(j-1, i)
			}
		}
		if j+1 < len(t) && t[j+1].nl && t[j].kind != 'p' && t[j+1].kind != 'p' {
			return j
		}
	}
	return len(t) - 1
}

// catchEdit rewrites a run of catch clauses in which some have a condition.
func catchEdit(s string, t []token, i int) []edit {
	type clause struct{ name, cond, body string }
	var list []clause
	conditional := false
	end := i
	for j := i; j+1 < len(t) && t[j].text == "catch" && t[j+1].text == "("; {
		close := closing(t, j+1)
		if close < 0 || close+1 >= len(t) || t[close+1].text != "{" {
			return nil
		}
		stop := closing(t, close+1)
		if stop < 0 {
			return nil
		}
		c := clause{name: t[j+2].text, body: s[t[close+1].from:t[stop].to]}
		if j+3 < close && t[j+3].text == "if" {
			c.cond = s[t[j+3].to:t[close].from]
			conditional = true
		}
		list = append(list, c)
		end = stop
		j = stop + 1
	}
	if !conditional {
		return nil
	}
	const v = "__error"
	var b strings.Builder
	b.WriteString("catch (" + v + ") {")
	open := 0
	for _, c := range list {
		b.WriteString("let " + c.name + " = " + v + ";")
		if c.cond == "" {
			b.WriteString(c.body)
			break
		}
		b.WriteString("if (" + c.cond + ") " + c.body + " else {")
		open++
	}
	if list[len(list)-1].cond != "" {
		b.WriteString("throw " + v + ";")
	}
	b.WriteString(strings.Repeat("}", open) + "}")
	return []edit{{t[i].from, t[end].to, b.String()}}
}
