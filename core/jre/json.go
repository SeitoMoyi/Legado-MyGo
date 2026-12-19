package jre

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// JSON values are *Object, []any, string, bool, nil, int64, float64 or BigNumber.

// Object keeps its keys in the order they were added, as a LinkedHashMap does.
type Object struct {
	keys []string
	vals map[string]any
}

func NewObject() *Object { return &Object{vals: map[string]any{}} }

func (o *Object) Len() int { return len(o.keys) }

// Keys must not be changed by the caller.
func (o *Object) Keys() []string { return o.keys }

func (o *Object) Get(k string) (any, bool) { v, ok := o.vals[k]; return v, ok }

func (o *Object) Set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *Object) Delete(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}

// BigNumber is a number that fits neither int64 nor a double exactly.
type BigNumber string

// ToString is Java's String.valueOf for a JSON value: {k=v} for maps, JSON text
// for lists.
func ToString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case *Object:
		var b strings.Builder
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(k + "=" + ToString(x.vals[k]))
		}
		b.WriteByte('}')
		return b.String()
	case []any:
		var b strings.Builder
		writeJSON(&b, x, true)
		return b.String()
	case float64:
		return DoubleString(x)
	case BigNumber:
		return string(x)
	}
	return fmt.Sprint(v)
}

// JSON writes v as compact JSON. Integral floats are written without a point.
func JSON(v any) string {
	var b strings.Builder
	writeJSON(&b, v, false)
	return b.String()
}

// writeJSON with smart set writes as json-smart does: "/" escaped, doubles as Java's.
func writeJSON(b *strings.Builder, v any, smart bool) {
	switch x := v.(type) {
	case string:
		QuoteJSON(b, x, smart)
	case *Object:
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			QuoteJSON(b, k, smart)
			b.WriteByte(':')
			writeJSON(b, x.vals[k], smart)
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e, smart)
		}
		b.WriteByte(']')
	case float64:
		s := DoubleString(x)
		if !smart {
			s = strings.TrimSuffix(s, ".0")
		}
		b.WriteString(s)
	default:
		b.WriteString(ToString(v))
	}
}

// QuoteJSON writes s as a JSON string.
func QuoteJSON(b *strings.Builder, s string, slash bool) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\' || r == '/' && slash:
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || r == 0x2028 || r == 0x2029 || smart(slash, r):
			fmt.Fprintf(b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

func smart(on bool, r rune) bool { return on && (r >= 0x7f && r <= 0x9f || r >= 0x2000 && r <= 0x20ff) }

type jsonParser struct {
	s      string
	i      int
	strict bool
	depth  int
}

// ParseJSON reads JSON as leniently as json-smart does: single or no quotes,
// stray commas and text after the value are accepted.
func ParseJSON(s string) (any, error) { return parseJSON(s, false) }

// ParseStrictJSON accepts only standard JSON.
func ParseStrictJSON(s string) (any, error) { return parseJSON(s, true) }

func parseJSON(s string, strict bool) (any, error) {
	p := &jsonParser{s: strings.TrimPrefix(s, "\uFEFF"), strict: strict}
	p.space()
	if p.i == len(p.s) {
		return nil, errors.New("JSON 为空")
	}
	v, err := p.value("")
	if err != nil {
		return nil, fmt.Errorf("JSON 第 %d 字节处有误：%w", p.i, err)
	}
	if p.space(); strict && p.i < len(p.s) {
		return nil, fmt.Errorf("JSON 第 %d 字节后有多余内容", p.i)
	}
	return v, nil
}

func (p *jsonParser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] >= 9 && p.s[p.i] <= 13) {
		p.i++
	}
}

func (p *jsonParser) value(stop string) (any, error) {
	if p.depth++; p.depth > 2000 {
		return nil, errors.New("嵌套过深")
	}
	defer func() { p.depth-- }()
	if p.i >= len(p.s) {
		return nil, errors.New("内容不完整")
	}
	switch c := p.s[p.i]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"' || c == '\'' && !p.strict:
		return p.quoted()
	}
	b := p.i
	for p.i < len(p.s) && strings.IndexByte(stop, p.s[p.i]) < 0 {
		if p.strict && (p.s[p.i] <= ' ') {
			break
		}
		p.i++
	}
	w := Trim(p.s[b:p.i])
	switch w {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	if v, ok := number(w); ok && !(p.strict && badNumber(w)) {
		return v, nil
	}
	if p.strict || w == "" {
		return nil, fmt.Errorf("无法识别 %q", w[:min(len(w), 20)])
	}
	return w, nil
}

func badNumber(w string) bool {
	w = strings.TrimPrefix(w, "-")
	return w[0] < '0' || w[0] > '9' || w[0] == '0' && len(w) > 1 && w[1] >= '0' && w[1] <= '9' || strings.HasSuffix(w, ".")
}

func number(w string) (any, bool) {
	float := false
	for i := 0; i < len(w); i++ {
		switch c := w[i]; {
		case c >= '0' && c <= '9' || c == '-' || c == '+' && i > 0:
		case c == '.' || (c == 'e' || c == 'E') && i > 0:
			float = true
		default:
			return nil, false
		}
	}
	if w == "" {
		return nil, false
	}
	if !float {
		if n, err := strconv.ParseInt(w, 10, 64); err == nil {
			return n, true
		}
		if b, ok := new(big.Int).SetString(w, 10); ok {
			return BigNumber(b.String()), true
		}
		return nil, false
	}
	f, err := strconv.ParseFloat(w, 64)
	if err != nil {
		return nil, false
	}
	if len(w) > 18 && !strings.ContainsAny(w, "eE") {
		return BigNumber(w), true
	}
	return f, true
}

func (p *jsonParser) object() (any, error) {
	o := NewObject()
	p.i++
	for first := true; ; first = false {
		p.space()
		if p.i >= len(p.s) {
			return nil, errors.New("对象没有结束")
		}
		c := p.s[p.i]
		if c == '}' {
			if p.strict && !first {
				return nil, errors.New("多余的逗号")
			}
			p.i++
			return o, nil
		}
		if c == ',' && !p.strict {
			p.i++
			continue
		}
		var k string
		if c == '"' || c == '\'' && !p.strict {
			v, err := p.quoted()
			if err != nil {
				return nil, err
			}
			k = v.(string)
		} else {
			if p.strict || c == ':' || c == ']' || c == '[' || c == '{' {
				return nil, errors.New("此处应为键名")
			}
			b := p.i
			for p.i < len(p.s) && strings.IndexByte(":,}", p.s[p.i]) < 0 {
				p.i++
			}
			k = Trim(p.s[b:p.i])
		}
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return nil, errors.New("键名后应为冒号")
		}
		p.i++
		p.space()
		v, err := p.value(",}")
		if err != nil {
			return nil, err
		}
		o.Set(k, v)
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		} else if p.i < len(p.s) && p.s[p.i] != '}' {
			return nil, errors.New("此处应为逗号或 }")
		} else if p.i < len(p.s) {
			p.i++
			return o, nil
		}
	}
}

func (p *jsonParser) array() (any, error) {
	out := []any{}
	p.i++
	for first := true; ; first = false {
		p.space()
		if p.i >= len(p.s) {
			return nil, errors.New("数组没有结束")
		}
		if c := p.s[p.i]; c == ']' {
			if p.strict && !first {
				return nil, errors.New("多余的逗号")
			}
			p.i++
			return out, nil
		} else if c == ',' && !p.strict {
			p.i++
			continue
		}
		v, err := p.value(",]")
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		} else if p.i < len(p.s) && p.s[p.i] != ']' {
			return nil, errors.New("此处应为逗号或 ]")
		} else if p.i < len(p.s) {
			p.i++
			return out, nil
		}
	}
}

func (p *jsonParser) quoted() (any, error) {
	q := p.s[p.i]
	p.i++
	b := p.i
	for p.i < len(p.s) && p.s[p.i] != q && p.s[p.i] != '\\' {
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == q {
		p.i++
		return p.s[b : p.i-1], nil
	}
	var sb strings.Builder
	sb.WriteString(p.s[b:p.i])
	for p.i < len(p.s) {
		c := p.s[p.i]
		p.i++
		switch {
		case c == q:
			return sb.String(), nil
		case c == '\\':
			if p.i >= len(p.s) {
				return nil, errors.New("字符串没有结束")
			}
			e := p.s[p.i]
			p.i++
			switch e {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case 'b':
				sb.WriteByte('\b')
			case 'f':
				sb.WriteByte('\f')
			case 'u':
				r, err := p.hex()
				if err != nil {
					return nil, err
				}
				if utf16.IsSurrogate(r) && strings.HasPrefix(p.s[p.i:], `\u`) {
					save := p.i
					p.i += 2
					if lo, err := p.hex(); err == nil && utf16.DecodeRune(r, lo) != utf8.RuneError {
						r = utf16.DecodeRune(r, lo)
					} else {
						p.i = save
					}
				}
				sb.WriteRune(r)
			case '"', '\\', '/', '\'':
				sb.WriteByte(e)
			default:
				if p.strict {
					return nil, fmt.Errorf("非法转义 \\%c", e)
				}
				// json-smart drops an unknown escape altogether
			}
		default:
			sb.WriteByte(c)
		}
	}
	return nil, errors.New("字符串没有结束")
}

func (p *jsonParser) hex() (rune, error) {
	if p.i+4 > len(p.s) {
		return 0, errors.New("\\u 转义不完整")
	}
	n, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32)
	p.i += 4
	return rune(n), err
}
