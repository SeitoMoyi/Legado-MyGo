package script

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dop251/goja"
)

var classes = map[string]*Class{}

// Register makes a class available under its Java name. Inner classes are
// written "outer$Inner".
func Register(list ...*Class) {
	for _, c := range list {
		classes[c.Name] = c
	}
}

// Classes lists the names of all stand-ins.
func Classes() []string {
	var out []string
	for n := range classes {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// pkgObject is a Java package.
type pkgObject struct {
	rt   *Runtime
	path string
}

func (rt *Runtime) pkg(path string) goja.Value { return rt.vm.NewDynamicObject(&pkgObject{rt, path}) }

func (p *pkgObject) Get(key string) goja.Value {
	if key == "toString" || key == "valueOf" {
		return p.rt.vm.ToValue(func() string { return "[JavaPackage " + p.path + "]" })
	}
	if key == "" || key == "toJSON" || key == "then" {
		return nil
	}
	name := key
	if p.path != "" {
		name = p.path + "." + key
	}
	if c := key[0]; c >= 'A' && c <= 'Z' {
		return p.rt.class(name)
	}
	return p.rt.pkg(name)
}
func (p *pkgObject) Set(string, goja.Value) bool { return false }
func (p *pkgObject) Has(string) bool             { return true }
func (p *pkgObject) Delete(string) bool          { return false }
func (p *pkgObject) Keys() []string              { return nil }

// class returns the constructor of a class, with its static members.
func (rt *Runtime) class(name string) goja.Value {
	if o := rt.classes[name]; o != nil {
		return o
	}
	c := classes[name]
	if c == nil {
		return rt.unknown(name)
	}
	o := rt.vm.ToValue(func(call goja.ConstructorCall) *goja.Object {
		if c.New == nil {
			rt.throw(fmt.Errorf("Java 类 %s 不能用 new 创建", c.Name))
		}
		v := rt.call(c.New, nil, call.Arguments)
		return v.ToObject(rt.vm)
	}).ToObject(rt.vm)
	rt.classes[name] = o
	_ = o.DefineDataProperty("prototype", rt.proto(c), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
	for k := c; k != nil; k = k.Parent {
		for n, m := range k.Static {
			_ = o.Set(n, func(call goja.FunctionCall) goja.Value { return rt.call(m, nil, call.Arguments) })
		}
		for n, v := range k.Const {
			_ = o.Set(n, rt.ToJS(v))
		}
	}
	for n := range classes {
		if inner, ok := strings.CutPrefix(n, name+"$"); ok && !strings.Contains(inner, "$") {
			_ = o.Set(inner, rt.class(n))
		}
	}
	_ = o.Set("toString", func() string { return "[JavaClass " + name + "]" })
	return o
}

// unknown stands for a class that has no stand-in. Naming it is harmless, as
// some scripts only test for it; using it fails with the name, and the name is
// always logged so that the gap can be found.
func (rt *Runtime) unknown(name string) goja.Value {
	rt.log("未支持的 Java 类：%s", name)
	fail := func() {
		rt.throw(Named("java.lang.ClassNotFoundException", fmt.Errorf("未支持的 Java 类 %s", name)))
	}
	target := rt.vm.ToValue(func(goja.ConstructorCall) *goja.Object { fail(); return nil }).ToObject(rt.vm)
	return rt.vm.ToValue(rt.vm.NewProxy(target, &goja.ProxyTrapConfig{
		Construct: func(*goja.Object, []goja.Value, *goja.Object) *goja.Object { fail(); return nil },
		Apply:     func(*goja.Object, goja.Value, []goja.Value) goja.Value { fail(); return nil },
		Get: func(_ *goja.Object, key string, _ goja.Value) goja.Value {
			switch {
			case key == "toString":
				return rt.vm.ToValue(func() string { return "[JavaPackage " + name + "]" })
			case key == "prototype" || key == "constructor":
				return goja.Undefined()
			case key != "" && key[0] >= 'A' && key[0] <= 'Z':
				return rt.class(name + "$" + key)
			}
			fail()
			return nil
		},
	}))
}

// importer is JavaImporter, used as "with (new JavaImporter(pkg)) {…}".
func (rt *Runtime) importer(call goja.ConstructorCall) *goja.Object {
	im := &importerObject{rt: rt}
	for _, a := range call.Arguments {
		if o, ok := a.(*goja.Object); ok {
			if p, ok := o.Export().(*pkgObject); ok {
				im.pkgs = append(im.pkgs, p.path)
				continue
			}
			for n, c := range rt.classes {
				if o.SameAs(c) {
					im.classes = append(im.classes, n)
				}
			}
		}
	}
	return rt.vm.NewDynamicObject(im)
}

type importerObject struct {
	rt      *Runtime
	pkgs    []string
	classes []string
}

func (p *importerObject) find(key string) string {
	for _, n := range p.classes {
		if strings.HasSuffix(n, "."+key) {
			return n
		}
	}
	for _, k := range p.pkgs {
		if classes[k+"."+key] != nil {
			return k + "." + key
		}
	}
	return ""
}

func (p *importerObject) Get(key string) goja.Value {
	switch key {
	case "importPackage", "importClass":
		return p.rt.vm.ToValue(func(call goja.FunctionCall) goja.Value {
			more := p.rt.importer(goja.ConstructorCall{Arguments: call.Arguments}).Export().(*importerObject)
			p.pkgs = append(p.pkgs, more.pkgs...)
			p.classes = append(p.classes, more.classes...)
			return goja.Undefined()
		})
	}
	if n := p.find(key); n != "" {
		return p.rt.class(n)
	}
	return nil
}
func (p *importerObject) Set(string, goja.Value) bool { return false }
func (p *importerObject) Has(key string) bool {
	return key == "importPackage" || key == "importClass" || p.find(key) != ""
}
func (p *importerObject) Delete(string) bool { return false }
func (p *importerObject) Keys() []string     { return nil }
