package source

import (
	"fmt"
	"strings"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/script"
)

// sourceBean is the source as scripts see it, and what the engine stores for a
// source.
type sourceBean struct{ t *task }

func sourceOf(t *task) sourceBean { return sourceBean{t} }

func (sourceBean) JavaClass() *script.Class { return sourceClass }
func (s sourceBean) task() *task            { return s.t }

// put and get keep variables of the source. They are in the cache table under
// the names the Android version uses.
func (s sourceBean) put(key, value string) {
	if err := s.t.e.Store.CachePut("v_"+s.t.src.URL+"_"+key, value, 0); err != nil {
		s.t.log("保存变量 %s 失败：%v", key, err)
	}
}

func (s sourceBean) get(key string) string {
	v, _ := s.t.e.Store.CacheGet("v_" + s.t.src.URL + "_" + key)
	return v
}

// Logins are secrets: they go to the host's safe storage, not the database.
func (s sourceBean) headerKey() string { return "loginHeader_" + s.t.src.URL }
func (s sourceBean) infoKey() string   { return "userInfo_" + s.t.src.URL }

func (s sourceBean) loginHeader() (string, bool) { return s.t.e.Host.Secrets.Secret(s.headerKey()) }

func (s sourceBean) loginHeaders() *model.Strings {
	if v, ok := s.loginHeader(); ok {
		if m, err := model.StringMap(v); err == nil {
			return m
		}
	}
	return nil
}

// headers runs the header rule. A broken rule is logged, not fatal.
func (s sourceBean) headers(login bool) *model.Strings {
	out := &model.Strings{}
	if h := s.t.src.Header; h != "" {
		if err := s.headerRule(h, out); err != nil {
			s.t.log("执行请求头规则出错：%v", err)
		}
	}
	if _, ok := out.Find("User-Agent"); !ok {
		out.Set("User-Agent", s.t.e.Net.UserAgent)
	}
	if login {
		if m := s.loginHeaders(); m != nil {
			out.PutAll(m)
		}
	}
	return out
}

// scriptIn returns the code of a field that may be "@js:…" or "<js>…</js>".
func scriptIn(s string) (string, bool) {
	if c, ok := cutFold(s, "@js:"); ok {
		return c, true
	}
	if c, ok := cutFold(s, "<js>"); ok {
		if i := strings.LastIndexByte(c, '<'); i >= 0 {
			c = c[:i]
		}
		return c, true
	}
	return s, false
}

func (s sourceBean) headerRule(h string, out *model.Strings) error {
	if code, ok := scriptIn(h); ok {
		v, err := s.evalJS(code, nil)
		if err != nil {
			return err
		}
		h = toText(orNull(v))
	}
	m, err := model.StrictStringMap(h)
	if err != nil {
		if m, err = model.StringMap(h); err != nil {
			return fmt.Errorf("不是 JSON 对象：%w", err)
		}
		s.t.log("请求头规则 JSON 格式不规范，请改为规范格式")
	}
	out.PutAll(m)
	return nil
}

func (s sourceBean) evalJS(code string, more map[string]any) (any, error) {
	vars := map[string]any{"java": s, "source": s, "baseUrl": s.t.src.URL, "cookie": cookies{s.t}, "cache": cache{s.t}}
	for k, v := range more {
		vars[k] = v
	}
	return s.t.eval(code, vars)
}

// login calls the function login of the login script.
func (s sourceBean) login() error {
	code := s.t.src.LoginURL
	if c, ok := strings.CutPrefix(code, "@js:"); ok {
		code = c
	} else if strings.HasPrefix(code, "<js>") {
		code, _ = scriptIn(code)
	}
	if jre.IsBlank(code) {
		return nil
	}
	_, err := s.evalJS(code+"\nif (typeof login == 'function') { login.apply(this) } else { throw '书源没有 login 函数' }", nil)
	return err
}

func src(c *script.Call) sourceBean { return c.This.(sourceBean) }

// JavaGet shows the fields of the source: source.bookSourceName and so on.
func (s sourceBean) JavaGet(rt *script.Runtime, key string) goja.Value {
	if v := javaPackage(rt, key); v != nil {
		return v
	}
	if sourceClass.Methods[key] != nil || extensions.Methods[key] != nil {
		return nil
	}
	if v, ok := s.t.src.Object().Get(key); ok {
		return rt.ToJS(v)
	}
	for _, k := range sourceFields {
		if k == key {
			return goja.Null()
		}
	}
	return nil
}

var sourceFields = strings.Fields(`bookSourceUrl bookSourceName bookSourceGroup bookSourceType bookUrlPattern customOrder
	enabled enabledExplore jsLib enabledCookieJar concurrentRate header loginUrl loginUi loginCheckJs coverDecodeJs
	bookSourceComment variableComment lastUpdateTime respondTime weight exploreUrl exploreScreen ruleExplore searchUrl
	ruleSearch ruleBookInfo ruleToc ruleContent ruleReview`)

var sourceClass = &script.Class{Name: "io.legado.app.data.entities.BookSource", Parent: extensions, Methods: map[string]script.Method{
	"getKey":            func(c *script.Call) any { return src(c).t.src.URL },
	"getTag":            func(c *script.Call) any { return src(c).t.src.Name },
	"getBookSourceUrl":  func(c *script.Call) any { return src(c).t.src.URL },
	"getBookSourceName": func(c *script.Call) any { return src(c).t.src.Name },
	"getLoginUrl":       func(c *script.Call) any { return nilIfEmpty(src(c).t.src.LoginURL) },
	"getHeader":         func(c *script.Call) any { return nilIfEmpty(src(c).t.src.Header) },
	"getConcurrentRate": func(c *script.Call) any { return nilIfEmpty(src(c).t.src.ConcurrentRate) },
	// As on Android this can be changed for the work at hand only.
	"setConcurrentRate": func(c *script.Call) any {
		t := src(c).t
		changed := *t.src
		changed.ConcurrentRate = c.Opt(0, "")
		t.src = &changed
		return nil
	},
	"getVariable": func(c *script.Call) any {
		v, _ := src(c).t.e.Store.CacheGet("sourceVariable_" + src(c).t.src.URL)
		return v
	},
	"setVariable": func(c *script.Call) any {
		k := "sourceVariable_" + src(c).t.src.URL
		if c.Null(0) {
			c.Check(src(c).t.e.Store.CacheDelete(k))
		} else {
			c.Check(src(c).t.e.Store.CachePut(k, c.Str(0), 0))
		}
		return goja.Undefined()
	},
	"put": func(c *script.Call) any { src(c).put(c.Str(0), c.Str(1)); return c.Str(1) },
	"get": func(c *script.Call) any {
		if c.Len() > 1 {
			return extensions.Methods["get"](c)
		}
		return src(c).get(c.Str(0))
	},
	"getHeaderMap": func(c *script.Call) any { return src(c).headers(c.Bool(0, false)) },
	"getLoginHeader": func(c *script.Call) any {
		if v, ok := src(c).loginHeader(); ok {
			return v
		}
		return nil
	},
	"getLoginHeaderMap": func(c *script.Call) any {
		if m := src(c).loginHeaders(); m != nil {
			return m
		}
		return nil
	},
	"putLoginHeader": func(c *script.Call) any {
		s, h := src(c), c.Str(0)
		if m, err := model.StringMap(h); err == nil {
			if v, ok := m.Find("Cookie"); ok {
				s.t.e.Net.Cookies.Replace(s.t.src.URL, v)
			}
		}
		c.Check(s.t.e.Host.Secrets.SetSecret(s.headerKey(), h))
		return goja.Undefined()
	},
	"removeLoginHeader": func(c *script.Call) any {
		s := src(c)
		c.Check(s.t.e.Host.Secrets.DeleteSecret(s.headerKey()))
		s.t.e.Net.Cookies.Remove(s.t.src.URL)
		return goja.Undefined()
	},
	"getLoginInfo": func(c *script.Call) any {
		if v, ok := src(c).t.e.Host.Secrets.Secret(src(c).infoKey()); ok {
			return v
		}
		return nil
	},
	"getLoginInfoMap": func(c *script.Call) any {
		v, _ := src(c).t.e.Host.Secrets.Secret(src(c).infoKey())
		if m, err := model.StringMap(v); err == nil {
			return m
		}
		return nil
	},
	"putLoginInfo": func(c *script.Call) any {
		return src(c).t.e.Host.Secrets.SetSecret(src(c).infoKey(), c.Str(0)) == nil
	},
	"removeLoginInfo": func(c *script.Call) any {
		c.Check(src(c).t.e.Host.Secrets.DeleteSecret(src(c).infoKey()))
		return goja.Undefined()
	},
	"login": func(c *script.Call) any { c.Check(src(c).login()); return goja.Undefined() },
	"evalJS": func(c *script.Call) any {
		v, err := src(c).evalJS(c.Str(0), nil)
		c.Check(err)
		return v
	},
}}
