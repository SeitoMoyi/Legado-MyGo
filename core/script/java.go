package script

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/rule/jsoup"
)

// Class describes a Java class to scripts.
type Class struct {
	Name    string
	Parent  *Class
	Methods map[string]Method
	// New makes an object; nil means scripts cannot.
	New    Method
	Static map[string]Method
	Const  map[string]any
	// Text is toString; Methods may override it.
	Text func(v any) string
	// What a script can do with the object besides calling its methods.
	isString, isList bool
	nodes            bool // a list of elements
}

// Method is a Java method. It reports failure by panicking through Call.Fail
// or Check, which a script sees as a Java exception.
type Method func(c *Call) any

// Call is one call of a method.
type Call struct {
	RT   *Runtime
	This any
	Args []goja.Value
}

// Object is a Go value that says which class scripts should see.
type Object interface{ JavaClass() *Class }

// javaError is the exception object behind a failed call.
type javaError struct {
	class string
	err   error
}

var throwableClass = &Class{Name: "java.lang.Throwable", Text: func(v any) string {
	e := v.(*javaError)
	return e.class + ": " + e.err.Error()
}, Methods: map[string]Method{
	"getMessage":          func(c *Call) any { return c.This.(*javaError).err.Error() },
	"getLocalizedMessage": func(c *Call) any { return c.This.(*javaError).err.Error() },
	"printStackTrace":     func(c *Call) any { return nil },
}}

func (*javaError) JavaClass() *Class { return throwableClass }

// Named gives an error the Java class that scripts test for.
func Named(class string, err error) error { return &namedError{class, err} }

type namedError struct {
	class string
	error
}

func (e *namedError) Unwrap() error { return e.error }

// Fail throws err into the script.
func (c *Call) Fail(err error) { c.RT.throw(err) }

// Check throws err unless it is nil.
func (c *Call) Check(err error) {
	if err != nil {
		c.RT.throw(err)
	}
}

// Failf throws a new error.
func (c *Call) Failf(format string, a ...any) { c.RT.throw(fmt.Errorf(format, a...)) }

func (rt *Runtime) throw(err error) {
	je := &javaError{class: "java.lang.Exception", err: err}
	var n *namedError
	if errors.As(err, &n) {
		je.class = n.class
	}
	o, e := rt.vm.New(rt.vm.Get("Error"), rt.vm.ToValue(throwableClass.Text(je)))
	if e != nil {
		panic(e)
	}
	_ = o.DefineDataProperty("name", rt.vm.ToValue("JavaException"), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	_ = o.DefineDataProperty("javaException", rt.ToJS(je), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	panic(o)
}

// Len is the number of arguments.
func (c *Call) Len() int { return len(c.Args) }

func (c *Call) arg(i int) goja.Value {
	if i >= len(c.Args) {
		c.RT.throw(fmt.Errorf("缺少第 %d 个参数", i+1))
	}
	return c.Args[i]
}

// Null says whether argument i is missing or null.
func (c *Call) Null(i int) bool { return i >= len(c.Args) || IsNull(c.Args[i]) }

// Str converts argument i to a string as Rhino does; null gives "".
func (c *Call) Str(i int) string {
	v := c.arg(i)
	if goja.IsNull(v) {
		return ""
	}
	return c.RT.Str(v)
}

// Str is the Java string for a value passed to a method.
func (rt *Runtime) Str(v goja.Value) string {
	if o, ok := v.(*goja.Object); ok {
		if x := unwrap(o); x != nil {
			return javaText(x)
		}
	}
	return v.String()
}

// Opt is Str for an argument that may be left out.
func (c *Call) Opt(i int, def string) string {
	if c.Null(i) {
		return def
	}
	return c.Str(i)
}

// Int converts argument i; text that is not a number throws.
func (c *Call) Int(i int) int64 {
	v := c.arg(i)
	if s, ok := v.Export().(string); ok || isJavaString(v) {
		if !ok {
			s = c.Str(i)
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			c.Failf("%q 不是数字", s)
		}
		return int64(f)
	}
	f := v.ToFloat()
	if math.IsNaN(f) {
		c.Failf("%s 不是数字", v)
	}
	return int64(f)
}

// OptInt is Int for an argument that may be left out.
func (c *Call) OptInt(i int, def int64) int64 {
	if c.Null(i) {
		return def
	}
	return c.Int(i)
}

// Bool converts argument i by JavaScript's rules.
func (c *Call) Bool(i int, def bool) bool {
	if c.Null(i) {
		return def
	}
	return c.arg(i).ToBoolean()
}

// Any returns argument i as Export does.
func (c *Call) Any(i int) any { return c.RT.Export(c.arg(i)) }

// Bytes converts argument i to bytes. A string gives its UTF-8 bytes.
func (c *Call) Bytes(i int) []byte {
	if c.Null(i) {
		return nil
	}
	b, ok := c.RT.bytes(c.Args[i])
	if !ok {
		c.Failf("第 %d 个参数应为字节数组", i+1)
	}
	return b
}

func (rt *Runtime) bytes(v goja.Value) ([]byte, bool) {
	switch x := rt.Export(v).(type) {
	case []byte:
		return x, true
	case string:
		return []byte(x), true
	case goja.ArrayBuffer:
		return x.Bytes(), true
	case []any:
		return toBytes(x)
	case List:
		return toBytes(x)
	case *goja.Object:
		if b, ok := x.Export().([]byte); ok {
			return b, true
		}
		if l, ok := rt.List(x); ok {
			return toBytes(l)
		}
	}
	return nil, false
}

func toBytes(l []any) ([]byte, bool) {
	b := make([]byte, len(l))
	for i, e := range l {
		switch n := e.(type) {
		case int64:
			b[i] = byte(n)
		case float64:
			b[i] = byte(int64(n))
		default:
			return nil, false
		}
	}
	return b, true
}

// Strings converts argument i, a map or a JavaScript object, to headers and
// the like. null gives an empty map.
func (c *Call) Strings(i int) *model.Strings {
	m := &model.Strings{}
	if c.Null(i) {
		return m
	}
	switch x := c.Any(i).(type) {
	case *jre.Object:
		for _, k := range x.Keys() {
			if v, _ := x.Get(k); v != nil {
				m.Set(k, c.RT.javaText(v))
			}
		}
	case *goja.Object:
		for _, k := range x.Keys() {
			if v := x.Get(k); !IsNull(v) {
				m.Set(k, c.RT.Str(v))
			}
		}
	case string:
		if s, err := model.StringMap(x); err == nil {
			return s
		}
	}
	return m
}

// ---- Go values as JavaScript objects ----

// wrapped is a Java object. Methods live on the prototype of its class; here
// are only bean properties ("foo" for getFoo) and, for maps, the entries.
type wrapped struct {
	rt    *Runtime
	class *Class
	v     any
}

func (w *wrapped) method(key string) Method {
	for c := w.class; c != nil; c = c.Parent {
		if m := c.Methods[key]; m != nil {
			return m
		}
	}
	return nil
}

func (w *wrapped) getter(key string) Method {
	if key == "" || w.method(key) != nil {
		return nil
	}
	if m := w.method("get" + capital(key)); m != nil {
		return m
	}
	return w.method("is" + capital(key))
}

func (w *wrapped) entries() *jre.Object { m, _ := w.v.(*jre.Object); return m }

func (w *wrapped) Get(key string) goja.Value {
	if m := w.entries(); m != nil {
		if v, ok := m.Get(key); ok {
			return w.rt.child(v, func(x any) { m.Set(key, x) })
		}
	}
	if g, ok := w.v.(interface {
		JavaGet(rt *Runtime, key string) goja.Value
	}); ok {
		if v := g.JavaGet(w.rt, key); v != nil {
			return v
		}
	}
	if g := w.getter(key); g != nil {
		return w.rt.call(g, w.v, nil)
	}
	return nil
}

func (w *wrapped) Set(key string, val goja.Value) bool {
	if m := w.entries(); m != nil {
		m.Set(key, w.rt.Plain(val))
		return true
	}
	if key != "" {
		if s := w.method("set" + capital(key)); s != nil {
			w.rt.call(s, w.v, []goja.Value{val})
			return true
		}
	}
	return false
}

func (w *wrapped) Has(key string) bool {
	if m := w.entries(); m != nil {
		if _, ok := m.Get(key); ok {
			return true
		}
	}
	return w.getter(key) != nil
}

func (w *wrapped) Delete(key string) bool {
	if m := w.entries(); m != nil {
		m.Delete(key)
	}
	return true
}

func (w *wrapped) Keys() []string {
	if m := w.entries(); m != nil {
		return slices.Clone(m.Keys())
	}
	return nil
}

// List is a java.util.List. A plain []any is a JSON array, which prints as JSON.
type List []any

// list is a Java list or array: a JavaScript array in front of a Go slice.
type list struct {
	json  bool
	rt    *Runtime
	items []any
	grow  func([]any) // tells the owner when the slice moved
	class *Class
}

func (l *list) set(items []any) {
	l.items = items
	if l.grow != nil {
		l.grow(items)
	}
}

func (l *list) Len() int { return len(l.items) }

func (l *list) Get(i int) goja.Value {
	if i < 0 || i >= len(l.items) {
		return nil
	}
	return l.rt.child(l.items[i], func(x any) { l.items[i] = x })
}

func (l *list) Set(i int, v goja.Value) bool {
	if i < 0 {
		return false
	}
	for i >= len(l.items) {
		l.set(append(l.items, nil))
	}
	l.items[i] = l.rt.Plain(v)
	return true
}

func (l *list) SetLen(n int) bool {
	for n > len(l.items) {
		l.set(append(l.items, nil))
	}
	l.set(l.items[:n])
	return true
}

// byteArray shows bytes as Java does, from -128 to 127.
type byteArray struct {
	rt *Runtime
	b  []byte
}

func (a *byteArray) Len() int { return len(a.b) }
func (a *byteArray) Get(i int) goja.Value {
	if i < 0 || i >= len(a.b) {
		return nil
	}
	return a.rt.vm.ToValue(int64(int8(a.b[i])))
}
func (a *byteArray) Set(i int, v goja.Value) bool {
	if i < 0 || i >= len(a.b) {
		return false
	}
	a.b[i] = byte(v.ToInteger())
	return true
}
func (a *byteArray) SetLen(int) bool { return false }

// child wraps an element of a map or list. A list inside another must tell its
// owner when it grows.
func (rt *Runtime) child(v any, set func(any)) goja.Value {
	if items, ok := v.([]any); ok {
		return rt.ToJS(&list{items: items, json: true, grow: func(x []any) { set(x) }})
	}
	if items, ok := v.(List); ok {
		return rt.ToJS(&list{items: items, grow: func(x []any) { set(List(x)) }})
	}
	return rt.ToJS(v)
}

func (rt *Runtime) list(l *list) goja.Value {
	l.rt = rt
	o := rt.vm.NewDynamicArray(l)
	_ = o.SetPrototype(rt.proto(l.class))
	return o
}

// ToJS shows a Go value to scripts the way Rhino shows the Java one. A string
// becomes a java.lang.String object; use Runtime.JSString for a plain one.
func (rt *Runtime) ToJS(v any) goja.Value { return toJS(rt, v) }

// toJS is a variable because classes, their methods and the way values are
// shown refer to each other, which Go does not allow in initial values.
var toJS func(rt *Runtime, v any) goja.Value

func init() { toJS = (*Runtime).toJS }

func (rt *Runtime) toJS(v any) goja.Value {
	switch x := v.(type) {
	case nil:
		return goja.Null()
	case goja.Value:
		return x
	case string:
		return rt.object(stringClass, x)
	case bool, int, int32, int64, float64:
		return rt.vm.ToValue(x)
	case jre.BigNumber:
		f, _ := strconv.ParseFloat(string(x), 64)
		return rt.vm.ToValue(f)
	case []byte:
		if x == nil {
			return goja.Null()
		}
		o := rt.vm.NewDynamicArray(&byteArray{rt, x})
		_ = o.SetPrototype(rt.proto(bytesClass))
		return o
	case []string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		return rt.list(&list{items: l, class: listClass})
	case []any:
		return rt.list(&list{items: x, json: true, class: listClass})
	case List:
		return rt.list(&list{items: x, class: listClass})
	case *list:
		if x.class == nil {
			x.class = listClass
		}
		return rt.list(x)
	case *jre.Object:
		return rt.object(mapClass, x)
	case *model.Strings:
		return rt.object(mapClass, stringsObject(x))
	case Object:
		return rt.object(x.JavaClass(), x)
	}
	if w, ok := wrapNode(rt, v); ok {
		return w
	}
	return rt.vm.ToValue(v)
}

// JSString is a plain JavaScript string.
func (rt *Runtime) JSString(s string) goja.Value { return rt.vm.ToValue(s) }

func stringsObject(m *model.Strings) *jre.Object {
	o := jre.NewObject()
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		o.Set(k, v)
	}
	return o
}

func (rt *Runtime) object(c *Class, v any) *goja.Object {
	o := rt.vm.NewDynamicObject(&wrapped{rt, c, v})
	_ = o.SetPrototype(rt.proto(c))
	return o
}

// unwrap returns the Go value behind a Java object, or nil.
func unwrap(o *goja.Object) any {
	switch x := o.Export().(type) {
	case *wrapped:
		return x.v
	case *list:
		if x.class.nodes {
			return nodesOf(x.items)
		}
		if !x.json {
			return List(x.items)
		}
		return x.items
	case *byteArray:
		return x.b
	}
	return nil
}

func isJavaString(v goja.Value) bool {
	o, ok := v.(*goja.Object)
	if !ok {
		return false
	}
	_, ok = unwrap(o).(string)
	return ok
}

// Export is the opposite of ToJS. Plain JavaScript objects stay *goja.Object;
// null and undefined become nil.
func (rt *Runtime) Export(v goja.Value) any {
	if IsNull(v) {
		return nil
	}
	o, ok := v.(*goja.Object)
	if !ok {
		return v.Export()
	}
	if x := unwrap(o); x != nil {
		return x
	}
	switch o.ClassName() {
	case "String", "Number", "Boolean":
		return o.Export()
	case "ArrayBuffer":
		return o.Export()
	}
	return o
}

// Plain is Export that also copies JavaScript arrays and objects into []any
// and *jre.Object, for code that knows nothing of scripts.
func (rt *Runtime) Plain(v goja.Value) any { return rt.plain(v, 0) }

func (rt *Runtime) plain(v goja.Value, depth int) any {
	x := rt.Export(v)
	o, ok := x.(*goja.Object)
	if !ok || depth > 200 {
		return x
	}
	if l, ok := rt.arrayItems(o); ok {
		out := make([]any, len(l))
		for i, e := range l {
			out[i] = rt.plain(e, depth+1)
		}
		return out
	}
	if o.ClassName() != "Object" {
		return Text(o)
	}
	m := jre.NewObject()
	for _, k := range o.Keys() {
		m.Set(k, rt.plain(o.Get(k), depth+1))
	}
	return m
}

func (rt *Runtime) arrayItems(o *goja.Object) ([]goja.Value, bool) {
	if o.ClassName() != "Array" {
		return nil, false
	}
	n := int(o.Get("length").ToInteger())
	out := make([]goja.Value, n)
	for i := range out {
		if out[i] = o.Get(strconv.Itoa(i)); out[i] == nil {
			out[i] = goja.Undefined()
		}
	}
	return out, true
}

// List returns the items when v is a list or an array of either language.
func (rt *Runtime) List(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case List:
		return x, true
	case []*jsoup.Node:
		return anyNodes(x), true
	case []string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		return l, true
	case *goja.Object:
		switch l := unwrap(x).(type) {
		case []any, List, []*jsoup.Node:
			return rt.List(l)
		}
		items, ok := rt.arrayItems(x)
		if !ok {
			return nil, false
		}
		out := make([]any, len(items))
		for i, e := range items {
			out[i] = rt.Export(e)
		}
		return out, true
	}
	return nil, false
}

// JSONText is what JSON.stringify gives.
func (rt *Runtime) JSONText(v goja.Value) string {
	f, ok := goja.AssertFunction(rt.vm.Get("JSON").ToObject(rt.vm).Get("stringify"))
	if !ok {
		return ""
	}
	s, err := f(goja.Undefined(), v)
	if err != nil || IsNull(s) {
		return ""
	}
	return s.String()
}

// proto builds the prototype of a class once per runtime.
func (rt *Runtime) proto(c *Class) *goja.Object {
	if p := rt.protos[c]; p != nil {
		return p
	}
	var base *goja.Object
	builtin := func(name string) *goja.Object {
		return rt.vm.Get(name).ToObject(rt.vm).Get("prototype").ToObject(rt.vm)
	}
	switch {
	case c.Parent != nil:
		base = rt.proto(c.Parent)
	case c.isString:
		base = builtin("String")
	case c.isList:
		base = builtin("Array")
	default:
		base = builtin("Object")
	}
	p := rt.vm.CreateObject(base)
	rt.protos[c] = p
	add := func(name string, m Method) {
		_ = p.DefineDataProperty(name, rt.function(name, m), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	}
	for name, m := range c.Methods {
		add(name, m)
	}
	if c.Parent == nil || c.Text != nil {
		if c.Methods["toString"] == nil {
			// A JavaScript string, so that "" + object works.
			add("toString", func(c *Call) any { return c.RT.vm.ToValue(javaText(c.This)) })
		}
	}
	if c.Parent == nil {
		for name, m := range objectMethods {
			if c.Methods[name] == nil {
				add(name, m)
			}
		}
	}
	return p
}

var objectMethods map[string]Method

func init() {
	objectMethods = map[string]Method{
		"equals":   func(c *Call) any { return c.Len() > 0 && sameObject(c.This, c.Any(0)) },
		"hashCode": func(c *Call) any { return int64(jre.HashCode(javaText(c.This))) },
		"getClass": func(c *Call) any { return &classInfo{classOf(c.This)} },
	}
}

func sameObject(a, b any) bool {
	switch a.(type) {
	case []any, List, *list, []byte:
		return javaText(a) == javaText(b)
	}
	return a == b
}

type classInfo struct{ name string }

var classInfoClass = &Class{Name: "java.lang.Class", Text: func(v any) string { return "class " + v.(*classInfo).name }, Methods: map[string]Method{
	"getName":       func(c *Call) any { return c.This.(*classInfo).name },
	"getSimpleName": func(c *Call) any { n := c.This.(*classInfo).name; return n[strings.LastIndexByte(n, '.')+1:] },
}}

func (*classInfo) JavaClass() *Class { return classInfoClass }

func classOf(v any) string {
	switch x := v.(type) {
	case string:
		return "java.lang.String"
	case []any, List:
		return "java.util.ArrayList"
	case []byte:
		return "[B"
	case *jre.Object:
		return "java.util.LinkedHashMap"
	case bool:
		return "java.lang.Boolean"
	case int64:
		return "java.lang.Integer"
	case float64:
		return "java.lang.Double"
	case Object:
		return x.JavaClass().Name
	case *goja.Object:
		return "org.mozilla.javascript.Native" + x.ClassName()
	}
	if c := nodeClass(v); c != nil {
		return c.Name
	}
	return "java.lang.Object"
}

// ClassName names the Java class a script would see.
func ClassName(v any) string { return classOf(v) }

func (rt *Runtime) function(name string, m Method) goja.Value {
	return rt.vm.ToValue(func(c goja.FunctionCall) goja.Value {
		var this any
		if o, ok := c.This.(*goja.Object); ok {
			this = o.Export()
			switch x := this.(type) {
			case *wrapped:
				this = x.v
			case *byteArray:
				this = x.b
			case *list: // methods may need to grow it
			default:
				this = nil
			}
		}
		if this == nil {
			rt.throw(fmt.Errorf("Java 方法 %s 必须在它的对象上调用", name))
		}
		return rt.call(m, this, c.Arguments)
	})
}

func (rt *Runtime) call(m Method, this any, args []goja.Value) goja.Value {
	rt.pause()
	defer rt.resume()
	if err := rt.ctx.Err(); err != nil {
		rt.throw(err)
	}
	return rt.ToJS(m(&Call{rt, this, args}))
}

// Callback turns a JavaScript function argument into a Go one.
func (c *Call) Callback(i int) func(args ...any) goja.Value {
	f, ok := goja.AssertFunction(c.arg(i))
	if !ok {
		c.Failf("第 %d 个参数应为函数", i+1)
	}
	return func(args ...any) goja.Value {
		l := make([]goja.Value, len(args))
		for i, a := range args {
			l[i] = c.RT.ToJS(a)
		}
		c.RT.resume()
		defer c.RT.pause()
		v, err := f(goja.Undefined(), l...)
		if err != nil {
			panic(err)
		}
		return v
	}
}

// javaText is toString of a Go value that scripts see as a Java object.
func javaText(v any) string {
	switch x := v.(type) {
	case *list:
		if x.json {
			return jre.ToString(x.items)
		}
		return javaText(List(x.items))
	case []any:
		return jre.ToString(x)
	case List:
		l := make([]string, len(x))
		for i, e := range x {
			l[i] = javaText(e)
		}
		return "[" + strings.Join(l, ", ") + "]"
	case *jre.Object:
		l := make([]string, 0, x.Len())
		for _, k := range x.Keys() {
			e, _ := x.Get(k)
			l = append(l, k+"="+javaText(e))
		}
		return "{" + strings.Join(l, ", ") + "}"
	case []string:
		return "[" + strings.Join(x, ", ") + "]"
	case []byte:
		return fmt.Sprintf("[B@%x", len(x))
	case goja.Value:
		return Text(x)
	case Object:
		for c := x.JavaClass(); c != nil; c = c.Parent {
			if c.Text != nil {
				return c.Text(x)
			}
		}
		return x.JavaClass().Name
	case float64:
		return number(x)
	}
	if s, ok := nodeText(v); ok {
		return s
	}
	return jre.ToString(v)
}

func (rt *Runtime) javaText(v any) string { return javaText(v) }

// JavaText is toString for any value that Export returns.
func JavaText(v any) string { return javaText(v) }

// number writes a whole number without ".0". Rhino would write "3.0" for what
// is 3 in JavaScript, which no source wants.
func number(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return jre.DoubleString(f)
}
