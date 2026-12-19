package script

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/text"
)

func init() {
	Register(stringClass, listClass, mapClass, builderClass, threadClass, systemClass, integerClass, longClass,
		doubleClass, booleanClass, characterClass, mathClass, uuidClass, dateClass, formatClass, timeZoneClass,
		localeClass, patternClass, arraysClass, throwableClass, exceptionClass,
		&Class{Name: "java.util.List", Parent: listClass, New: listClass.New},
		&Class{Name: "java.util.LinkedList", Parent: listClass, New: listClass.New},
		&Class{Name: "java.util.HashSet", Parent: listClass, New: newSet},
		&Class{Name: "java.util.LinkedHashSet", Parent: listClass, New: newSet},
		&Class{Name: "java.util.Map", Parent: mapClass, New: mapClass.New},
		&Class{Name: "java.util.LinkedHashMap", Parent: mapClass, New: mapClass.New},
		&Class{Name: "java.util.TreeMap", Parent: mapClass, New: mapClass.New},
		&Class{Name: "java.util.concurrent.ConcurrentHashMap", Parent: mapClass, New: mapClass.New},
		&Class{Name: "java.lang.StringBuffer", Parent: builderClass, New: builderClass.New},
		&Class{Name: "java.lang.RuntimeException", Parent: exceptionClass, New: exceptionClass.New},
		&Class{Name: "java.util.regex.Matcher", Parent: matcherClass})
}

func str(c *Call) string { return c.This.(string) }

func regex(c *Call, i int) *jre.Regex {
	re, err := jre.CompileRegex(c.Str(i))
	c.Check(err)
	return re
}

func replaced(c *Call) func(string, error) any {
	return func(s string, err error) any { c.Check(err); return s }
}

func index(s string, n int) int { // byte offset to UTF-16 offset
	if n < 0 {
		return -1
	}
	return jre.Len(s[:n])
}

func clampSlice(c *Call, s string, from, to int) string {
	if n := jre.Len(s); from < 0 || to > n || from > to {
		c.Fail(Named("java.lang.StringIndexOutOfBoundsException", fmt.Errorf("begin %d, end %d, length %d", from, to, n)))
	}
	return jre.Slice(s, from, to)
}

func one(v uint16) string { return string(utf16.Decode([]uint16{v})) }

func charset(c *Call, i int) text.Charset {
	if c.Null(i) {
		return text.UTF8
	}
	cs, err := text.LookupCharset(c.Str(i))
	if err != nil {
		c.Fail(Named("java.io.UnsupportedEncodingException", err))
	}
	return cs
}

var stringClass = &Class{Name: "java.lang.String", isString: true,
	New: func(c *Call) any {
		if c.Len() == 0 {
			return ""
		}
		if b, ok := c.Any(0).([]byte); ok {
			if c.Len() >= 3 {
				from, n := int(c.Int(1)), int(c.Int(2))
				if from < 0 || n < 0 || from+n > len(b) {
					c.Failf("字节范围越界")
				}
				return charset(c, 3).Decode(b[from : from+n])
			}
			return charset(c, 1).Decode(b)
		}
		if l, ok := c.RT.List(c.Any(0)); ok { // char[]
			var b strings.Builder
			for _, x := range l {
				b.WriteString(javaText(x))
			}
			return b.String()
		}
		return c.Str(0)
	},
	Static: map[string]Method{
		"valueOf": func(c *Call) any { return c.Opt(0, "null") },
		"format":  func(c *Call) any { return format(c, 0) },
		"join": func(c *Call) any {
			var l []string
			for i := 1; i < c.Len(); i++ {
				if items, ok := c.RT.List(c.Any(i)); ok {
					for _, x := range items {
						l = append(l, javaText(x))
					}
				} else {
					l = append(l, c.Str(i))
				}
			}
			return strings.Join(l, c.Str(0))
		},
	},
	Methods: map[string]Method{
		"toString": func(c *Call) any { return c.RT.JSString(str(c)) },
		"valueOf":  func(c *Call) any { return c.RT.JSString(str(c)) },
		"toJSON":   func(c *Call) any { return c.RT.JSString(str(c)) },
		"length":   func(c *Call) any { return jre.Len(str(c)) },
		"isEmpty":  func(c *Call) any { return str(c) == "" },
		"isBlank":  func(c *Call) any { return jre.IsBlank(str(c)) },
		"charAt": func(c *Call) any {
			u, i := utf16.Encode([]rune(str(c))), int(c.Int(0))
			if i < 0 || i >= len(u) {
				c.Fail(Named("java.lang.StringIndexOutOfBoundsException", fmt.Errorf("index %d, length %d", i, len(u))))
			}
			return one(u[i])
		},
		"codePointAt": func(c *Call) any {
			r := []rune(jre.Slice(str(c), int(c.Int(0)), jre.Len(str(c))))
			if len(r) == 0 {
				c.Failf("序号越界")
			}
			return int64(r[0])
		},
		"substring": func(c *Call) any {
			s := str(c)
			return clampSlice(c, s, int(c.Int(0)), int(c.OptInt(1, int64(jre.Len(s)))))
		},
		"indexOf": func(c *Call) any {
			s, from := str(c), int(c.OptInt(1, 0))
			from = min(max(from, 0), jre.Len(s))
			rest := jre.Slice(s, from, jre.Len(s))
			if i := index(rest, strings.Index(rest, c.Str(0))); i >= 0 {
				return i + from
			}
			return -1
		},
		"lastIndexOf":      func(c *Call) any { return index(str(c), strings.LastIndex(str(c), c.Str(0))) },
		"contains":         func(c *Call) any { return strings.Contains(str(c), c.Str(0)) },
		"startsWith":       func(c *Call) any { return strings.HasPrefix(str(c), c.Str(0)) },
		"endsWith":         func(c *Call) any { return strings.HasSuffix(str(c), c.Str(0)) },
		"equals":           func(c *Call) any { s, ok := c.Any(0).(string); return ok && s == str(c) },
		"equalsIgnoreCase": func(c *Call) any { return strings.EqualFold(str(c), c.Str(0)) },
		"compareTo":        func(c *Call) any { return strings.Compare(str(c), c.Str(0)) },
		"hashCode":         func(c *Call) any { return int64(jre.HashCode(str(c))) },
		"concat":           func(c *Call) any { return str(c) + c.Str(0) },
		"trim":             func(c *Call) any { return jre.Trim(str(c)) },
		"strip":            func(c *Call) any { return jre.TrimSpace(str(c)) },
		"toLowerCase":      func(c *Call) any { return strings.ToLower(str(c)) },
		"toUpperCase":      func(c *Call) any { return strings.ToUpper(str(c)) },
		"repeat":           func(c *Call) any { return strings.Repeat(str(c), int(max(c.Int(0), 0))) },
		"matches":          func(c *Call) any { return regex(c, 0).Matches(str(c)) },
		"getBytes":         func(c *Call) any { return charset(c, 0).Encode(str(c)) },
		"toCharArray": func(c *Call) any {
			var l List
			for _, u := range utf16.Encode([]rune(str(c))) {
				l = append(l, one(u))
			}
			return l
		},
		"replace": func(c *Call) any {
			if isRegExp(c.arg(0)) || isFunction(c, 1) { // Rhino refuses these; JavaScript's own method is what was meant
				return viaJS(c, "replace")
			}
			return strings.ReplaceAll(str(c), c.Str(0), c.Str(1))
		},
		"replaceAll": func(c *Call) any {
			if isRegExp(c.arg(0)) || isFunction(c, 1) {
				return viaJS(c, "replaceAll")
			}
			return replaced(c)(regex(c, 0).ReplaceAll(str(c), c.Str(1)))
		},
		"replaceFirst": func(c *Call) any { return replaced(c)(regex(c, 0).ReplaceFirst(str(c), c.Str(1))) },
		"split": func(c *Call) any {
			if c.Len() == 0 || isRegExp(c.arg(0)) {
				return viaJS(c, "split")
			}
			l := regex(c, 0).Split(str(c))
			if n := int(c.OptInt(1, 0)); n > 0 && len(l) > n {
				l = splitN(regex(c, 0), str(c), n)
			}
			return l
		},
		"getClass": func(c *Call) any { return &classInfo{"java.lang.String"} },
	},
}

func splitN(re *jre.Regex, s string, n int) []string {
	var out []string
	at := 0
	_ = re.Each(s, func(m *jre.Match) bool {
		if len(out) == n-1 {
			return false
		}
		if m.End > 0 {
			out = append(out, s[at:m.Start])
			at = m.End
		}
		return true
	})
	return append(out, s[at:])
}

func isRegExp(v goja.Value) bool {
	o, ok := v.(*goja.Object)
	return ok && o.ClassName() == "RegExp"
}

func isFunction(c *Call, i int) bool {
	if c.Null(i) {
		return false
	}
	_, ok := goja.AssertFunction(c.Args[i])
	return ok
}

// viaJS calls the JavaScript method of the same name on a Java string.
func viaJS(c *Call, name string) any {
	f, _ := goja.AssertFunction(c.RT.vm.Get("String").ToObject(c.RT.vm).Get("prototype").ToObject(c.RT.vm).Get(name))
	v, err := f(c.RT.JSString(str(c)), c.Args...)
	if err != nil {
		panic(err)
	}
	return v
}

// format is String.format for the conversions that sources use.
func format(c *Call, at int) string {
	f := c.Str(at)
	args := c.Args[at+1:]
	if len(args) == 1 {
		if l, ok := c.RT.List(c.RT.Export(args[0])); ok {
			args = nil
			for _, x := range l {
				args = append(args, c.RT.ToJS(x))
			}
		}
	}
	re := jre.MustRegex(`%(\d+\$)?([-#+ 0,(]*)(\d+)?(\.\d+)?([a-zA-Z%])`)
	next := 0
	return re.ReplaceFunc(f, func(m *jre.Match) string {
		conv := m.Group(5)
		if conv == "%" {
			return "%"
		}
		if conv == "n" {
			return "\n"
		}
		i := next
		if p := m.Group(1); p != "" {
			i, _ = strconv.Atoi(strings.TrimSuffix(p, "$"))
			i--
		} else {
			next++
		}
		if i < 0 || i >= len(args) {
			c.Failf("格式 %q 缺少参数", f)
		}
		flags := strings.Map(func(r rune) rune {
			if strings.ContainsRune("-#+ 0", r) {
				return r
			}
			return -1
		}, m.Group(2))
		spec := "%" + flags + m.Group(3) + m.Group(4)
		v := args[i]
		switch conv {
		case "d":
			return fmt.Sprintf(spec+"d", v.ToInteger())
		case "x", "X", "o":
			return fmt.Sprintf(spec+conv, v.ToInteger())
		case "f", "e", "E", "g":
			if conv == "f" && m.Group(4) == "" {
				spec += ".6"
			}
			return fmt.Sprintf(spec+conv, v.ToFloat())
		case "c":
			if n, ok := v.Export().(int64); ok {
				return string(rune(n))
			}
		}
		return fmt.Sprintf(spec+"s", c.RT.Str(v))
	})
}

func lst(c *Call) *list {
	l, ok := c.This.(*list)
	if !ok {
		c.Failf("不是列表")
	}
	return l
}

func sameItem(a, b any) bool {
	if x, ok := a.(float64); ok {
		if y, ok := b.(int64); ok {
			return x == float64(y)
		}
	}
	if a == nil || b == nil {
		return a == b
	}
	switch a.(type) {
	case string, bool, int64, float64:
		return a == b
	}
	return javaText(a) == javaText(b)
}

func find(l []any, v any) int { return slices.IndexFunc(l, func(x any) bool { return sameItem(x, v) }) }

var listClass = &Class{Name: "java.util.ArrayList", isList: true,
	New: func(c *Call) any {
		if c.Len() > 0 {
			if l, ok := c.RT.List(c.Any(0)); ok {
				return List(slices.Clone(l))
			}
		}
		return List{}
	},
	Methods: map[string]Method{
		"toString": func(c *Call) any { return c.RT.JSString(javaText(c.This)) },
		"size":     func(c *Call) any { return len(lst(c).items) },
		"isEmpty":  func(c *Call) any { return len(lst(c).items) == 0 },
		"get": func(c *Call) any {
			l, i := lst(c), int(c.Int(0))
			if i < 0 || i >= len(l.items) {
				c.Fail(Named("java.lang.IndexOutOfBoundsException", fmt.Errorf("Index: %d, Size: %d", i, len(l.items))))
			}
			return l.Get(i)
		},
		"set": func(c *Call) any {
			l, i := lst(c), int(c.Int(0))
			if i < 0 || i >= len(l.items) {
				c.Failf("序号越界：%d", i)
			}
			old := l.items[i]
			l.items[i] = c.RT.Plain(c.arg(1))
			return old
		},
		"add": func(c *Call) any {
			l := lst(c)
			if c.Len() > 1 {
				i := int(c.Int(0))
				if i < 0 || i > len(l.items) {
					c.Failf("序号越界：%d", i)
				}
				l.set(slices.Insert(l.items, i, c.RT.Plain(c.arg(1))))
				return nil
			}
			l.set(append(l.items, c.RT.Plain(c.arg(0))))
			return true
		},
		"addAll": func(c *Call) any {
			more, ok := c.RT.List(c.Any(0))
			if !ok {
				c.Failf("addAll 的参数应为列表")
			}
			l := lst(c)
			l.set(append(l.items, more...))
			return len(more) > 0
		},
		"remove": func(c *Call) any {
			l := lst(c)
			if i, ok := c.Any(0).(int64); ok {
				if i < 0 || int(i) >= len(l.items) {
					c.Failf("序号越界：%d", i)
				}
				old := l.items[i]
				l.set(slices.Delete(l.items, int(i), int(i)+1))
				return old
			}
			i := find(l.items, c.Any(0))
			if i >= 0 {
				l.set(slices.Delete(l.items, i, i+1))
			}
			return i >= 0
		},
		"clear":    func(c *Call) any { lst(c).set([]any{}); return nil },
		"contains": func(c *Call) any { return find(lst(c).items, c.Any(0)) >= 0 },
		"indexOf":  func(c *Call) any { return find(lst(c).items, c.Any(0)) },
		"toArray":  func(c *Call) any { return List(slices.Clone(lst(c).items)) },
		"subList": func(c *Call) any {
			l, a, b := lst(c), int(c.Int(0)), int(c.Int(1))
			if a < 0 || b > len(l.items) || a > b {
				c.Failf("范围越界")
			}
			return List(slices.Clone(l.items[a:b]))
		},
		"iterator": func(c *Call) any { return &iterator{items: lst(c).items} },
	},
}

func newSet(c *Call) any {
	out := []any{}
	if c.Len() > 0 {
		l, _ := c.RT.List(c.Any(0))
		for _, x := range l {
			if find(out, x) < 0 {
				out = append(out, x)
			}
		}
	}
	return List(out)
}

var bytesClass = &Class{Name: "[B", isList: true, Methods: map[string]Method{
	"toString": func(c *Call) any { return c.RT.JSString(javaText(c.This)) },
}}

type iterator struct {
	items []any
	i     int
}

var iteratorClass = &Class{Name: "java.util.Iterator", Methods: map[string]Method{
	"hasNext": func(c *Call) any { it := c.This.(*iterator); return it.i < len(it.items) },
	"next": func(c *Call) any {
		it := c.This.(*iterator)
		if it.i >= len(it.items) {
			c.Fail(Named("java.util.NoSuchElementException", errors.New("没有更多元素")))
		}
		it.i++
		return it.items[it.i-1]
	},
}}

func (*iterator) JavaClass() *Class { return iteratorClass }

func mp(c *Call) *jre.Object { return c.This.(*jre.Object) }

var mapClass = &Class{Name: "java.util.HashMap",
	New: func(c *Call) any {
		m := jre.NewObject()
		if c.Len() > 0 {
			putAll(m, c.Any(0), c.RT)
		}
		return m
	},
	Methods: map[string]Method{
		"toString": func(c *Call) any { return c.RT.JSString(javaText(c.This)) },
		"get":      func(c *Call) any { v, _ := mp(c).Get(c.Str(0)); return v },
		"getOrDefault": func(c *Call) any {
			if v, ok := mp(c).Get(c.Str(0)); ok {
				return v
			}
			return c.arg(1)
		},
		"put": func(c *Call) any {
			m, k := mp(c), c.Str(0)
			old, _ := m.Get(k)
			m.Set(k, c.RT.Plain(c.arg(1)))
			return old
		},
		"putAll":        func(c *Call) any { putAll(mp(c), c.Any(0), c.RT); return nil },
		"remove":        func(c *Call) any { m, k := mp(c), c.Str(0); old, _ := m.Get(k); m.Delete(k); return old },
		"containsKey":   func(c *Call) any { _, ok := mp(c).Get(c.Str(0)); return ok },
		"containsValue": func(c *Call) any { return find(mapValues(mp(c)), c.Any(0)) >= 0 },
		"size":          func(c *Call) any { return mp(c).Len() },
		"isEmpty":       func(c *Call) any { return mp(c).Len() == 0 },
		"clear": func(c *Call) any {
			for _, k := range slices.Clone(mp(c).Keys()) {
				mp(c).Delete(k)
			}
			return nil
		},
		"keySet": func(c *Call) any { return slices.Clone(mp(c).Keys()) },
		"values": func(c *Call) any { return List(mapValues(mp(c))) },
		"entrySet": func(c *Call) any {
			l := List{}
			for _, k := range mp(c).Keys() {
				v, _ := mp(c).Get(k)
				l = append(l, &mapEntry{k, v})
			}
			return l
		},
		"forEach": func(c *Call) any {
			f := c.Callback(0)
			for _, k := range slices.Clone(mp(c).Keys()) {
				v, _ := mp(c).Get(k)
				f(k, v)
			}
			return nil
		},
	},
}

type mapEntry struct {
	k string
	v any
}

var entryClass = &Class{Name: "java.util.Map$Entry", Text: func(v any) string {
	e := v.(*mapEntry)
	return e.k + "=" + javaText(e.v)
}, Methods: map[string]Method{
	"getKey":   func(c *Call) any { return c.This.(*mapEntry).k },
	"getValue": func(c *Call) any { return c.This.(*mapEntry).v },
}}

func (*mapEntry) JavaClass() *Class { return entryClass }

func mapValues(m *jre.Object) []any {
	l := []any{}
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		l = append(l, v)
	}
	return l
}

func putAll(m *jre.Object, from any, rt *Runtime) {
	if o, ok := from.(*goja.Object); ok {
		from = rt.Plain(o)
	}
	if o, ok := from.(*jre.Object); ok {
		for _, k := range o.Keys() {
			v, _ := o.Get(k)
			m.Set(k, v)
		}
	}
}

type builder struct{ s string }

func (*builder) JavaClass() *Class { return builderClass }

var builderClass = &Class{Name: "java.lang.StringBuilder",
	Text: func(v any) string { return v.(*builder).s },
	New: func(c *Call) any {
		if c.Len() > 0 {
			if _, ok := c.Any(0).(int64); !ok {
				return &builder{c.Str(0)}
			}
		}
		return &builder{}
	},
	Methods: map[string]Method{
		"append": func(c *Call) any { b := c.This.(*builder); b.s += c.Opt(0, "null"); return b },
		"insert": func(c *Call) any {
			b, i := c.This.(*builder), int(c.Int(0))
			b.s = clampSlice(c, b.s, 0, i) + c.Str(1) + jre.Slice(b.s, i, jre.Len(b.s))
			return b
		},
		"reverse": func(c *Call) any {
			b := c.This.(*builder)
			r := []rune(b.s)
			slices.Reverse(r)
			b.s = string(r)
			return b
		},
		"deleteCharAt": func(c *Call) any {
			b, i := c.This.(*builder), int(c.Int(0))
			b.s = clampSlice(c, b.s, 0, i) + clampSlice(c, b.s, i+1, jre.Len(b.s))
			return b
		},
		"setLength": func(c *Call) any {
			b := c.This.(*builder)
			b.s = jre.Slice(b.s, 0, min(int(c.Int(0)), jre.Len(b.s)))
			return nil
		},
		"length":    func(c *Call) any { return jre.Len(c.This.(*builder).s) },
		"indexOf":   func(c *Call) any { s := c.This.(*builder).s; return index(s, strings.Index(s, c.Str(0))) },
		"charAt":    func(c *Call) any { c.This = c.This.(*builder).s; return stringClass.Methods["charAt"](c) },
		"substring": func(c *Call) any { c.This = c.This.(*builder).s; return stringClass.Methods["substring"](c) },
	},
}

func sleep(c *Call, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-c.RT.ctx.Done():
		c.Fail(c.RT.ctx.Err())
	}
}

var threadClass = &Class{Name: "java.lang.Thread", Static: map[string]Method{
	"sleep": func(c *Call) any { sleep(c, time.Duration(max(c.Int(0), 0))*time.Millisecond); return nil },
}}

var systemClass = &Class{Name: "java.lang.System", Static: map[string]Method{
	"currentTimeMillis": func(c *Call) any { return time.Now().UnixMilli() },
	"nanoTime":          func(c *Call) any { return time.Now().UnixNano() },
	"lineSeparator":     func(c *Call) any { return "\n" },
}}

func parseInt(c *Call, bits int) int64 {
	n, err := strconv.ParseInt(c.Str(0), int(c.OptInt(1, 10)), bits)
	if err != nil {
		c.Fail(Named("java.lang.NumberFormatException", fmt.Errorf("For input string: %q", c.Str(0))))
	}
	return n
}

var integerClass = &Class{Name: "java.lang.Integer", Static: map[string]Method{
	"parseInt":    func(c *Call) any { return parseInt(c, 32) },
	"valueOf":     func(c *Call) any { return parseInt(c, 32) },
	"toString":    func(c *Call) any { return strconv.FormatInt(c.Int(0), int(c.OptInt(1, 10))) },
	"toHexString": func(c *Call) any { return strconv.FormatUint(uint64(uint32(c.Int(0))), 16) },
}, Const: map[string]any{"MAX_VALUE": int64(math.MaxInt32), "MIN_VALUE": int64(math.MinInt32)}}

var longClass = &Class{Name: "java.lang.Long", Static: map[string]Method{
	"parseLong":   func(c *Call) any { return parseInt(c, 64) },
	"valueOf":     func(c *Call) any { return parseInt(c, 64) },
	"toString":    func(c *Call) any { return strconv.FormatInt(c.Int(0), int(c.OptInt(1, 10))) },
	"toHexString": func(c *Call) any { return strconv.FormatUint(uint64(c.Int(0)), 16) },
}}

func parseDouble(c *Call) any {
	f, err := strconv.ParseFloat(strings.TrimSpace(c.Str(0)), 64)
	if err != nil {
		c.Fail(Named("java.lang.NumberFormatException", fmt.Errorf("For input string: %q", c.Str(0))))
	}
	return f
}

var doubleClass = &Class{Name: "java.lang.Double", Static: map[string]Method{"parseDouble": parseDouble, "valueOf": parseDouble}}

var booleanClass = &Class{Name: "java.lang.Boolean", Static: map[string]Method{
	"parseBoolean": func(c *Call) any { return strings.EqualFold(c.Str(0), "true") },
}}

var characterClass = &Class{Name: "java.lang.Character", Static: map[string]Method{
	"toString": func(c *Call) any {
		if n, ok := c.Any(0).(int64); ok {
			return string(rune(n))
		}
		return c.Str(0)
	},
	"isDigit": func(c *Call) any { s := c.Str(0); return len(s) == 1 && s[0] >= '0' && s[0] <= '9' },
}}

func math1(f func(float64) float64) Method {
	return func(c *Call) any { return f(c.arg(0).ToFloat()) }
}

var mathClass = &Class{Name: "java.lang.Math", Static: map[string]Method{
	"abs": math1(math.Abs), "floor": math1(math.Floor), "ceil": math1(math.Ceil), "sqrt": math1(math.Sqrt),
	"round":  func(c *Call) any { return int64(math.Floor(c.arg(0).ToFloat() + 0.5)) },
	"max":    func(c *Call) any { return math.Max(c.arg(0).ToFloat(), c.arg(1).ToFloat()) },
	"min":    func(c *Call) any { return math.Min(c.arg(0).ToFloat(), c.arg(1).ToFloat()) },
	"pow":    func(c *Call) any { return math.Pow(c.arg(0).ToFloat(), c.arg(1).ToFloat()) },
	"random": func(c *Call) any { return randomFloat() },
}}

func randomFloat() float64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return float64(binary.LittleEndian.Uint64(b[:])>>11) / (1 << 53)
}

// NewUUID is UUID.randomUUID.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var uuidClass = &Class{Name: "java.util.UUID", Static: map[string]Method{
	"randomUUID": func(c *Call) any { return NewUUID() },
}}

type date struct{ t time.Time }

func (*date) JavaClass() *Class { return dateClass }

var dateClass = &Class{Name: "java.util.Date",
	Text: func(v any) string {
		s, _ := jre.FormatDate("EEE MMM dd HH:mm:ss zzz yyyy", v.(*date).t)
		return s
	},
	New: func(c *Call) any {
		if c.Len() > 0 {
			return &date{time.UnixMilli(c.Int(0))}
		}
		return &date{time.Now()}
	},
	Methods: map[string]Method{
		"getTime":    func(c *Call) any { return c.This.(*date).t.UnixMilli() },
		"getYear":    func(c *Call) any { return c.This.(*date).t.Year() - 1900 },
		"getMonth":   func(c *Call) any { return int(c.This.(*date).t.Month()) - 1 },
		"getDate":    func(c *Call) any { return c.This.(*date).t.Day() },
		"getHours":   func(c *Call) any { return c.This.(*date).t.Hour() },
		"getMinutes": func(c *Call) any { return c.This.(*date).t.Minute() },
		"getSeconds": func(c *Call) any { return c.This.(*date).t.Second() },
	},
}

type timeZone struct{ loc *time.Location }

func (*timeZone) JavaClass() *Class { return timeZoneClass }

func zone(id string) *time.Location {
	if s, ok := strings.CutPrefix(id, "GMT"); ok && s != "" {
		sign := 1
		if s[0] == '-' {
			sign = -1
		}
		h, m, _ := strings.Cut(strings.TrimLeft(s, "+-"), ":")
		hh, _ := strconv.Atoi(h)
		mm, _ := strconv.Atoi(m)
		return time.FixedZone(id, sign*(hh*3600+mm*60))
	}
	if l, err := time.LoadLocation(id); err == nil {
		return l
	}
	return time.UTC
}

var timeZoneClass = &Class{Name: "java.util.TimeZone", Static: map[string]Method{
	"getTimeZone": func(c *Call) any { return &timeZone{zone(c.Str(0))} },
	"getDefault":  func(c *Call) any { return &timeZone{time.Local} },
}, Methods: map[string]Method{"getID": func(c *Call) any { return c.This.(*timeZone).loc.String() }}}

var localeClass = &Class{Name: "java.util.Locale", New: func(c *Call) any { return "" }, Static: map[string]Method{
	"getDefault": func(c *Call) any { return "zh_CN" },
}, Const: map[string]any{"CHINA": "zh_CN", "CHINESE": "zh", "US": "en_US", "ENGLISH": "en", "ROOT": ""}}

type dateFormat struct {
	pattern string
	loc     *time.Location
}

func (*dateFormat) JavaClass() *Class { return formatClass }

var formatClass = &Class{Name: "java.text.SimpleDateFormat",
	New: func(c *Call) any { return &dateFormat{c.Str(0), time.Local} },
	Methods: map[string]Method{
		"setTimeZone": func(c *Call) any {
			if z, ok := c.Any(0).(*timeZone); ok {
				c.This.(*dateFormat).loc = z.loc
			}
			return nil
		},
		"format": func(c *Call) any {
			f, t := c.This.(*dateFormat), time.Time{}
			switch x := c.Any(0).(type) {
			case *date:
				t = x.t
			case *goja.Object: // a JavaScript Date
				if d, ok := x.Export().(time.Time); ok {
					t = d
					break
				}
				c.Failf("format 的参数应为日期")
			default:
				t = time.UnixMilli(c.Int(0))
			}
			s, err := jre.FormatDate(f.pattern, t.In(f.loc))
			c.Check(err)
			return s
		},
		"parse": func(c *Call) any {
			f := c.This.(*dateFormat)
			t, err := jre.ParseDate(f.pattern, c.Str(0), f.loc)
			if err != nil {
				c.Fail(Named("java.text.ParseException", err))
			}
			return &date{t}
		},
	},
}

type pattern struct {
	re  *jre.Regex
	src string
}

func (*pattern) JavaClass() *Class { return patternClass }

var patternClass = &Class{Name: "java.util.regex.Pattern",
	Text: func(v any) string { return v.(*pattern).src },
	Static: map[string]Method{
		"compile": func(c *Call) any {
			src, prefix := c.Str(0), ""
			for bit, f := range map[int64]string{2: "i", 8: "m", 32: "s", 64: "u", 4: "x"} {
				if c.OptInt(1, 0)&bit != 0 {
					prefix += f
				}
			}
			if prefix != "" {
				prefix = "(?" + prefix + ")"
			}
			re, err := jre.CompileRegex(prefix + src)
			c.Check(err)
			return &pattern{re, src}
		},
		"matches": func(c *Call) any { return regex(c, 0).Matches(c.Str(1)) },
		"quote":   func(c *Call) any { return `\Q` + c.Str(0) + `\E` },
	},
	Const: map[string]any{"CASE_INSENSITIVE": int64(2), "MULTILINE": int64(8), "DOTALL": int64(32), "UNICODE_CASE": int64(64)},
	Methods: map[string]Method{
		"matcher": func(c *Call) any { return &matcher{re: c.This.(*pattern).re, s: c.Str(0)} },
		"split":   func(c *Call) any { return c.This.(*pattern).re.Split(c.Str(0)) },
		"pattern": func(c *Call) any { return c.This.(*pattern).src },
	},
}

type matcher struct {
	re   *jre.Regex
	s    string
	all  []*jre.Match
	i    int // matches handed out
	done bool
}

func (*matcher) JavaClass() *Class { return matcherClass }

func (m *matcher) next(c *Call) bool {
	if !m.done {
		l, err := m.re.FindAll(m.s)
		c.Check(err)
		m.all, m.done = l, true
	}
	m.i++
	return m.i <= len(m.all)
}

func (m *matcher) cur(c *Call) *jre.Match {
	if m.i < 1 || m.i > len(m.all) {
		c.Fail(Named("java.lang.IllegalStateException", errors.New("No match found")))
	}
	return m.all[m.i-1]
}

var matcherClass = &Class{Name: "java.util.regex.Matcher", Methods: map[string]Method{
	"find": func(c *Call) any { return c.This.(*matcher).next(c) },
	"matches": func(c *Call) any {
		m := c.This.(*matcher)
		return m.re.Matches(m.s) && m.next(c)
	},
	"group": func(c *Call) any {
		g, i := c.This.(*matcher).cur(c), int(c.OptInt(0, 0))
		if i < 0 || i >= len(g.Groups) {
			c.Failf("No group %d", i)
		}
		if !g.Groups[i].OK {
			return nil
		}
		return g.Groups[i].Text
	},
	"groupCount":   func(c *Call) any { return c.This.(*matcher).re.GroupCount() },
	"start":        func(c *Call) any { m := c.This.(*matcher); return index(m.s, m.cur(c).Start) },
	"end":          func(c *Call) any { m := c.This.(*matcher); return index(m.s, m.cur(c).End) },
	"reset":        func(c *Call) any { m := c.This.(*matcher); m.i = 0; return m },
	"replaceAll":   func(c *Call) any { m := c.This.(*matcher); return replaced(c)(m.re.ReplaceAll(m.s, c.Str(0))) },
	"replaceFirst": func(c *Call) any { m := c.This.(*matcher); return replaced(c)(m.re.ReplaceFirst(m.s, c.Str(0))) },
}}

var arraysClass = &Class{Name: "java.util.Arrays", Static: map[string]Method{
	"asList": func(c *Call) any {
		if c.Len() == 1 {
			if l, ok := c.RT.List(c.Any(0)); ok {
				return List(slices.Clone(l))
			}
		}
		l := List{}
		for i := range c.Args {
			l = append(l, c.Any(i))
		}
		return l
	},
	"toString": func(c *Call) any {
		if b, ok := c.Any(0).([]byte); ok {
			l := make([]string, len(b))
			for i, x := range b {
				l[i] = strconv.Itoa(int(int8(x)))
			}
			return "[" + strings.Join(l, ", ") + "]"
		}
		return javaText(c.Any(0))
	},
	"copyOfRange": func(c *Call) any {
		b, from, to := c.Bytes(0), int(c.Int(1)), int(c.Int(2))
		if from < 0 || from > len(b) || to < from {
			c.Failf("范围越界")
		}
		out := make([]byte, to-from)
		copy(out, b[from:])
		return out
	},
	"copyOf": func(c *Call) any { out := make([]byte, max(c.Int(1), 0)); copy(out, c.Bytes(0)); return out },
}}

var exceptionClass = &Class{Name: "java.lang.Exception", Parent: throwableClass, New: func(c *Call) any {
	return &javaError{class: "java.lang.Exception", err: errors.New(c.Opt(0, ""))}
}}
