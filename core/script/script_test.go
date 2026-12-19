package script

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// What sources write, for Rhino 1.8.1 in ES6 mode. want is String(result).
// 书源里常见的写法。
var syntax = []struct{ name, js, want string }{
	{"最后表达式为返回值", "var a=1; a+1", "2"},
	{"if 块的完成值", "if(true){'x'}else{'y'}", "x"},
	{"隐式全局变量", "zz=5; zz+1", "6"},
	{"箭头/模板/解构", "var [a,b]=[1,2]; var {c:d}={c:3}; ((x)=>`${x}${b}${d}`)(a)", "123"},
	{"let/const", "let q=1; const w=2; q+w", "3"},
	{"let 重复求值", "let q=1; q", "1"},
	{"flatMap/includes", "[1,2].flatMap(x=>[x,x]).includes(2)", "true"},
	{"可选链/空值合并", "var o=null; (o?.a) ?? 'n'", "n"},
	{"展开/默认参数", "((a,b=2,...r)=>a+b+r.length)(...[1,undefined,3,4])", "5"},
	{"class", "class A{constructor(x){this.x=x} get y(){return this.x*2}}; new A(4).y", "8"},
	{"generator", "function* g(){yield 1; yield 2}; [...g()].join()", "1,2"},
	{"Map/Set/Symbol", "new Map([[1,2]]).get(1)+new Set([1,1]).size", "3"},
	{"Promise 存在", "typeof Promise", "function"},
	{"正则后顾", "'a1b2'.replace(/(?<=a)1/,'X')", "aXb2"},
	{"正则命名组", "'2024-01'.match(/(?<y>\\d+)-/).groups.y", "2024"},
	{"正则 s/u 标志", "/a.b/s.test('a\\nb') && /\\p{Script=Han}/u.test('中')", "true"},
	{"replaceAll/matchAll", "'aab'.replaceAll('a','c')+[...'a1a2'.matchAll(/a(\\d)/g)].map(m=>m[1]).join('')", "ccb12"},
	{"with 语句", "var o={k:7}; with(o){k}", "7"},
	{"eval", "eval('var ev=3'); ev", "3"},
	{"八进制/转义", "unescape('%u4e2d')+escape('中')", "中%u4E2D"},
	{"Date 解析", "new Date('2024/01/02 03:04:05').getFullYear()", "2024"},
	{"Date 中文短横", "new Date('2024-1-2').getDate()", "2"},
	{"JSON 中文", "JSON.stringify({a:'中\\u2028'})", "{\"a\":\"中\u2028\"}"},
	{"BigInt", "(2n**64n).toString()", "18446744073709551616"},
	{"padStart/at", "'5'.padStart(3,'0')+[1,2,3].at(-1)", "0053"},
	{"try 无参 catch", "try{throw 1}catch{'c'}", "c"},
	{"标签循环", "o:for(var i=0;i<3;i++){for(;;){continue o}} i", "3"},
	{"函数 toString", "(function(a){return a}).toString()", "function(a){return a}"},
	{"Function 构造", "new Function('a','return a+1')(1)", "2"},
	{"HTML 注释 <!--", "<!-- x\n1", "1"},
	{"逗号/数字浮点", "0.1+0.2", "0.30000000000000004"},
	{"CryptoJS 式位运算", "var h=0;for(var i=0;i<100;i++){h=((h<<5)-h+i)|0};h>>>0", "58926130"},
	// Rhino 专有扩展
	{"[Rhino] for each", "var s=0; for each (var x in [1,2,3]) s+=x; s", "6"},
	{"[Rhino] 条件 catch", "try{throw 5}catch(e if e==5){'ok'}", "ok"},
	{"[Rhino] 表达式闭包", "var f=function(x) x*2; f(3)", "6"},
	{"[Rhino] E4X 明确报错", "var x=<a><b>1</b></a>; x.b.toString()", "!"},
	{"[Rhino] __proto__/__defineGetter__", "var o={};o.__defineGetter__('a',function(){return 3});o.a", "3"},
	{"[Rhino] toSource", "typeof ({}).toSource", "function"},
}

func TestSyntax(t *testing.T) {
	for _, c := range syntax {
		t.Run(c.name, func(t *testing.T) {
			rt := New(context.Background())
			v, err := rt.Eval(c.js, nil)
			if c.want == "!" {
				if err == nil {
					t.Fatalf("got %s, want an error", Text(v))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := Text(v); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	rt := New(context.Background())
	rt.SetBudget(200 * time.Millisecond)
	start := time.Now()
	if _, err := rt.Eval("for(;;){}", nil); !errors.Is(err, ErrBudget) {
		t.Errorf("endless loop: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("stopped after %v", d)
	}
	// The runtime is usable again, and time asleep does not count.
	if v, err := rt.Eval("java.lang.Thread.sleep(400); 1+1", nil); err != nil || Text(v) != "2" {
		t.Errorf("after the limit: %v %v", v, err)
	}
	if _, err := rt.Eval("function f(){return f()}; f()", nil); err == nil {
		t.Error("endless recursion must fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt = New(ctx)
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := rt.Eval("java.lang.Thread.sleep(60000)", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled sleep: %v", err)
	}
	if _, err := rt.Eval("1", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled runtime: %v", err)
	}
}

func TestScopes(t *testing.T) {
	rt := New(context.Background())
	if err := rt.Load("var lib = 1; function add(x) { return x + lib }; const K = 5"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"add(n)", "3"}, {"K", "5"}, {"lib = 9; add(0)", "9"},
		{"var mine = 1; mine", "1"}, {"typeof mine", "undefined"},
		{"let a = 1; a", "1"}, {"let a = 2; a", "2"},
		{"this.y = 4; y", "4"}, {"typeof y", "undefined"},
	} {
		v, err := rt.Eval(c[0], map[string]any{"n": 2})
		if err != nil || Text(v) != c[1] {
			t.Errorf("%s = %v, %v; want %s", c[0], v, err, c[1])
		}
	}
}

func TestUnknownClass(t *testing.T) {
	rt := New(context.Background())
	var log []string
	rt.Log = func(s string) { log = append(log, s) }
	_, err := rt.Eval("new Packages.okhttp3.OkHttpClient()", nil)
	if err == nil || !strings.Contains(err.Error(), "okhttp3.OkHttpClient") {
		t.Errorf("error %v does not name the class", err)
	}
	if len(log) == 0 || !strings.Contains(log[0], "okhttp3.OkHttpClient") {
		t.Errorf("log %q does not name the class", log)
	}
	for _, bad := range []string{"java.lang.Runtime.getRuntime()", "new java.io.File('/etc/passwd')", "java.lang.System.exit(0)", "java.lang.Class.forName('x')"} {
		if v, err := rt.Eval(bad, nil); err == nil {
			t.Errorf("%s gave %v", bad, v)
		}
	}
}
