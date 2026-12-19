// Package script runs the JavaScript of book sources. Sources are written for
// Rhino on Android and use Java classes directly; this package gives them goja
// with stand-ins for the classes they use.
package script

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"

	"legado-mygo/core/net"
)

// DefaultBudget is how long one script may keep the processor busy. Time spent
// waiting for the network does not count.
const DefaultBudget = 15 * time.Second

// Runtime is one JavaScript world. It must not be used by two goroutines at
// the same time.
type Runtime struct {
	vm      *goja.Runtime
	root    *goja.Object
	protos  map[*Class]*goja.Object
	classes map[string]*goja.Object
	ctx     context.Context
	budget  time.Duration

	depth   int
	left    time.Duration
	started time.Time
	timer   *time.Timer

	// Fetch serves the Java classes that reach the network.
	Fetch func(ctx context.Context, q *net.Request) (*net.Response, error)
	// Log gets messages that explain why a script may fail.
	Log func(string)
}

// New makes a runtime. Scripts stop when ctx ends.
func New(ctx context.Context) *Runtime {
	vm := goja.New()
	vm.SetMaxCallStackSize(2000)
	rt := &Runtime{vm: vm, root: vm.GlobalObject(), protos: map[*Class]*goja.Object{},
		classes: map[string]*goja.Object{}, ctx: ctx, budget: DefaultBudget}
	_ = rt.root.Set("Packages", rt.pkg(""))
	for _, k := range []string{"java", "javax", "org", "android", "cn", "com", "okhttp3", "okio"} {
		_ = rt.root.Set(k, rt.pkg(k))
	}
	_ = rt.root.Set("JavaImporter", rt.importer)
	_ = rt.root.Set(eachName, rt.each)
	if _, err := vm.RunProgram(prelude()); err != nil {
		panic(err) // the text is part of this program
	}
	return rt
}

// Context is the one scripts run under.
func (rt *Runtime) Context() context.Context { return rt.ctx }

// SetBudget changes how long a script may run.
func (rt *Runtime) SetBudget(d time.Duration) { rt.budget = d }

var prelude = sync.OnceValue(func() *goja.Program {
	return goja.MustCompile("prelude", `(function () {
	var def = function (o, k, f) { Object.defineProperty(o, k, {value: f, configurable: true, writable: true}) };
	var src = function (v) {
		if (v === null || v === undefined) return String(v);
		if (typeof v == 'string') return JSON.stringify(v);
		if (typeof v == 'function' || typeof v != 'object') return String(v);
		if (Array.isArray(v)) return '[' + v.map(src).join(', ') + ']';
		return '({' + Object.keys(v).map(function (k) { return k + ':' + src(v[k]) }).join(', ') + '})';
	};
	def(Object.prototype, 'toSource', function () { return src(this) });
	def(String.prototype, 'quote', function () { return JSON.stringify(String(this)) });
})()`, false)
})

type compiled struct {
	prog *goja.Program
	err  error
}

var (
	programs   = map[string]compiled{}
	programsMu sync.Mutex
)

// cached keeps programs, since the same rule runs for every chapter.
func cached(key string, f func() (*goja.Program, error)) (*goja.Program, error) {
	programsMu.Lock()
	c, ok := programs[key]
	programsMu.Unlock()
	if ok {
		return c.prog, c.err
	}
	c.prog, c.err = f()
	programsMu.Lock()
	if len(programs) >= 1000 {
		clear(programs)
	}
	programs[key] = c
	programsMu.Unlock()
	return c.prog, c.err
}

// parse accepts the standard language and, where that fails, what Rhino adds.
func parse(code string) (*ast.Program, string, error) {
	a, err := goja.Parse("", code)
	if err == nil {
		return a, code, nil
	}
	fixed, changed, why := rewrite(code)
	if why != nil {
		return nil, code, why
	}
	if changed {
		if a, e := goja.Parse("", fixed); e == nil {
			return a, fixed, nil
		}
	}
	return nil, code, fmt.Errorf("JS 语法错误：%w", err)
}

func compile(code string) (*goja.Program, error) {
	return cached(code, func() (*goja.Program, error) {
		a, code, err := parse(code)
		if err != nil {
			return nil, err
		}
		if lexical(a) {
			// A second run in the same runtime must not find the name taken.
			if b, e := goja.Parse("", "{"+code+"\n}"); e == nil {
				a = b
			}
		}
		return goja.CompileAST(a, false)
	})
}

// Load runs a library; what it declares stays visible to every later script.
func (rt *Runtime) Load(code string) error {
	p, err := cached("lib:"+code, func() (*goja.Program, error) {
		ast, _, err := parse(code)
		if err != nil {
			return nil, err
		}
		return goja.CompileAST(ast, false)
	})
	if err != nil {
		return err
	}
	_, err = rt.run(func() (goja.Value, error) { return rt.vm.RunProgram(p) })
	return err
}

// Scope is what a script sees besides the libraries. Scripts run one after the
// other in the same scope see each other's variables.
type Scope struct{ o *goja.Object }

// NewScope makes a scope that holds vars.
func (rt *Runtime) NewScope(vars map[string]any) *Scope {
	s := &Scope{rt.vm.CreateObject(rt.root)}
	for k, v := range vars {
		rt.SetVar(s, k, v)
	}
	return s
}

// SetVar sets a variable. A string is a plain one, unlike a Java result.
func (rt *Runtime) SetVar(s *Scope, name string, v any) {
	if x, ok := v.(string); ok {
		v = rt.vm.ToValue(x)
	}
	_ = s.o.Set(name, rt.ToJS(v))
}

// Eval runs a script and returns the value of its last statement. vars are
// visible to this script only.
func (rt *Runtime) Eval(code string, vars map[string]any) (goja.Value, error) {
	return rt.EvalIn(rt.NewScope(vars), code)
}

// EvalIn runs a script in a scope.
func (rt *Runtime) EvalIn(s *Scope, code string) (goja.Value, error) {
	p, err := compile(code)
	if err != nil {
		return nil, err
	}
	return rt.run(func() (goja.Value, error) {
		outer := rt.vm.GlobalObject()
		rt.vm.SetGlobalObject(s.o)
		defer rt.vm.SetGlobalObject(outer)
		return rt.vm.RunProgram(p)
	})
}

// Package is the Java package of that name.
func (rt *Runtime) Package(name string) goja.Value { return rt.pkg(name) }

// ErrBudget means a script ran too long, most likely in an endless loop.
var ErrBudget = errors.New("JS 运行太久，已停止")

func (rt *Runtime) run(f func() (goja.Value, error)) (goja.Value, error) {
	if err := rt.ctx.Err(); err != nil {
		return nil, err
	}
	if rt.depth == 0 {
		rt.vm.ClearInterrupt()
		rt.left = rt.budget
		rt.timer = time.AfterFunc(rt.budget, func() { rt.vm.Interrupt(ErrBudget) })
		rt.started = time.Now()
		stop := context.AfterFunc(rt.ctx, func() { rt.vm.Interrupt(rt.ctx.Err()) })
		defer func() {
			stop()
			rt.timer.Stop()
		}()
	} else {
		rt.resume()
		defer rt.pause()
	}
	rt.depth++
	defer func() { rt.depth-- }()
	v, err := f()
	if err != nil {
		return nil, rt.explain(err)
	}
	return v, nil
}

// pause stops the clock while Go code works for the script.
func (rt *Runtime) pause() {
	if rt.depth > 0 {
		rt.timer.Stop()
		rt.left -= time.Since(rt.started)
	}
}

func (rt *Runtime) resume() {
	if rt.depth > 0 {
		rt.started = time.Now()
		rt.timer.Reset(max(rt.left, time.Millisecond))
	}
}

// Error is a script that failed. It wraps the Go error behind it, if any.
type Error struct {
	Msg   string
	Cause error
}

func (e *Error) Error() string { return "JS 执行出错：" + e.Msg }
func (e *Error) Unwrap() error { return e.Cause }

func (rt *Runtime) explain(err error) error {
	var stop *goja.InterruptedError
	if errors.As(err, &stop) {
		if why, ok := stop.Value().(error); ok {
			return why
		}
		return err
	}
	var ex *goja.Exception
	if !errors.As(err, &ex) {
		return err
	}
	out := &Error{Msg: ex.Error()}
	if o, ok := ex.Value().(*goja.Object); ok {
		if j, ok := o.Get("javaException").(*goja.Object); ok {
			if x, ok := unwrap(j).(*javaError); ok {
				out.Cause = x.err
				if errors.Is(x.err, context.Canceled) {
					return x.err
				}
			}
		}
	}
	return out
}

// Text is the string a script value turns into.
func Text(v goja.Value) string {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return "null"
	}
	return v.String()
}

// IsNull says whether v is null, undefined or missing.
func IsNull(v goja.Value) bool { return v == nil || goja.IsNull(v) || goja.IsUndefined(v) }

func (rt *Runtime) log(format string, a ...any) {
	if rt.Log != nil {
		rt.Log(fmt.Sprintf(format, a...))
	}
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
