package source

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"legado-mygo/core/crypto"
	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

// bridge is what "java" can stand for in a script: the rule, the address or
// the source it belongs to.
type bridge interface{ task() *task }

func (a *analyzer) task() *task { return a.t }
func (a *address) task() *task  { return a.t }

func env(c *script.Call) *task { return c.This.(bridge).task() }

// javaPackage lets scripts write java.net.URL although "java" is the bridge.
func javaPackage(rt *script.Runtime, key string) goja.Value {
	switch key {
	case "net", "lang", "io", "util", "text", "security", "math", "nio":
		return rt.Package("java." + key)
	}
	return nil
}

func (a *analyzer) JavaClass() *script.Class { return ruleClass }
func (a *address) JavaClass() *script.Class  { return addressClass }

func (a *analyzer) JavaGet(rt *script.Runtime, key string) goja.Value { return javaPackage(rt, key) }
func (a *address) JavaGet(rt *script.Runtime, key string) goja.Value  { return javaPackage(rt, key) }

func an(c *script.Call) *analyzer { return c.This.(*analyzer) }

// on runs f with the content argument i, if one is given.
func (a *analyzer) on(c *script.Call, i int) any {
	if c.Null(i) {
		return a.content
	}
	return c.Any(i)
}

var ruleClass = &script.Class{Name: "io.legado.app.model.analyzeRule.AnalyzeRule", Parent: extensions, Methods: map[string]script.Method{
	"getString": func(c *script.Call) any {
		a := an(c)
		if c.Null(0) || c.Str(0) == "" {
			return ""
		}
		content, url, unescape := a.content, false, true
		if c.Len() == 2 {
			if b, ok := c.Any(1).(bool); ok {
				unescape = b
			} else {
				content = a.on(c, 1)
			}
		} else if c.Len() > 2 {
			content, url = a.on(c, 1), c.Bool(2, false)
		}
		s, err := a.run(a.cached(c.Str(0)), content, url, unescape)
		c.Check(err)
		return s
	},
	"getStringList": func(c *script.Call) any {
		a := an(c)
		if c.Null(0) || c.Str(0) == "" {
			return nil
		}
		content := a.content
		if c.Len() > 1 {
			content = a.on(c, 1)
		}
		l, err := a.runList(a.cached(c.Str(0)), content, c.Bool(2, false))
		c.Check(err)
		if l == nil {
			return nil
		}
		return l
	},
	"getElement": func(c *script.Call) any { v, err := an(c).getElement(c.Str(0)); c.Check(err); return v },
	"getElements": func(c *script.Call) any {
		l, err := an(c).getElements(c.Str(0))
		c.Check(err)
		return script.List(l)
	},
	"setContent": func(c *script.Call) any {
		a := an(c)
		c.Check(a.setContent(c.Any(0)))
		if !c.Null(1) {
			a.base = c.Str(1)
		}
		return a
	},
	"setBaseUrl": func(c *script.Call) any {
		if !c.Null(0) {
			an(c).base = c.Str(0)
		}
		return an(c)
	},
	"setRedirectUrl": func(c *script.Call) any { an(c).setRedirect(c.Str(0)); return nil },
	"put":            func(c *script.Call) any { an(c).put(c.Str(0), c.Str(1)); return c.Str(1) },
	"get": func(c *script.Call) any {
		if c.Len() > 1 {
			return extensions.Methods["get"](c)
		}
		return an(c).get(c.Str(0))
	},
	"evalJS": func(c *script.Call) any {
		var r any
		if !c.Null(1) {
			r = c.Args[1]
		}
		v, err := an(c).evalJS(c.Str(0), r)
		c.Check(err)
		return v
	},
	"reGetBook":     func(c *script.Call) any { c.Check(an(c).updateBook(true)); return goja.Undefined() },
	"refreshTocUrl": func(c *script.Call) any { c.Check(an(c).updateBook(false)); return goja.Undefined() },
}}

// updateBook loads the page of the book again; search finds its address anew
// first. Only preUpdateJs may ask for it.
func (a *analyzer) updateBook(search bool) error {
	if !a.preUpdate {
		return errors.New("只能在 preUpdateJs 中调用")
	}
	b, ok := a.data.(*model.Book)
	if !ok {
		return nil
	}
	t := a.t.fork(a.t.ctx)
	if search {
		f, err := t.find(b.Name, b.Author)
		if err != nil {
			return err
		}
		b.URL = f.URL
		n := f.Book()
		if m, err := model.StringMap(n.VariableJSON()); err == nil {
			for _, k := range m.Keys() {
				v, _ := m.Get(k)
				b.PutVariable(k, &v)
			}
		}
	}
	return t.info(b, false)
}

func ad(c *script.Call) *address { return c.This.(*address) }

var addressClass = &script.Class{Name: "io.legado.app.model.analyzeRule.AnalyzeUrl", Parent: extensions, Methods: map[string]script.Method{
	"getUrl":       func(c *script.Call) any { return ad(c).url },
	"getRuleUrl":   func(c *script.Call) any { return ad(c).rule },
	"getType":      func(c *script.Call) any { return nilIfEmpty(ad(c).kind) },
	"getHeaderMap": func(c *script.Call) any { return ad(c).headers },
	"getUserAgent": func(c *script.Call) any {
		for _, k := range ad(c).headers.Keys() {
			if strings.EqualFold(k, "User-Agent") {
				return ad(c).header(k)
			}
		}
		return ad(c).t.e.Net.UserAgent
	},
	"isPost":  func(c *script.Call) any { return ad(c).post },
	"initUrl": func(c *script.Call) any { c.Check(ad(c).build()); return goja.Undefined() },
	"getStrResponse": func(c *script.Call) any {
		r, err := ad(c).load(c.Opt(0, ""), c.Opt(1, ""))
		c.Check(err)
		return r
	},
	"getResponse": func(c *script.Call) any {
		r, err := ad(c).do()
		c.Check(err)
		return rawResponse{&response{url: r.URL, body: r.Text(), res: r}}
	},
	"getByteArray": func(c *script.Call) any { b, err := ad(c).bytes(); c.Check(err); return b },
	"put":          func(c *script.Call) any { ad(c).put(c.Str(0), c.Str(1)); return c.Str(1) },
	"get": func(c *script.Call) any {
		if c.Len() > 1 {
			return extensions.Methods["get"](c)
		}
		return ad(c).get(c.Str(0))
	},
	"evalJS": func(c *script.Call) any {
		var r any
		if !c.Null(1) {
			r = c.Args[1]
		}
		v, err := ad(c).evalJS(c.Str(0), r)
		c.Check(err)
		return v
	},
}}

// get loads an address for a script.
func (t *task) get(c *script.Call, url string, opts ...addressOption) (*address, *response, error) {
	a, err := t.address(url, opts...)
	if err != nil {
		return a, nil, err
	}
	r, err := a.load("", "")
	if t.ctx.Err() != nil {
		c.Fail(t.ctx.Err())
	}
	return a, r, err
}

// failed is what a script gets instead of a page that did not load.
func (t *task) failed(url string, err error) string {
	t.log("访问 %s 出错：%v", url, err)
	return err.Error()
}

func firstText(c *script.Call) string {
	if l, ok := c.RT.List(c.Any(0)); ok {
		if len(l) == 0 {
			return "null"
		}
		return toText(orNull(l[0]))
	}
	return c.Str(0)
}

// direct sends a request as Jsoup.connect does for java.get and its like: no
// redirects, and a status of 400 or more is an error.
func direct(c *script.Call, method, body string, h *model.Strings) any {
	t := env(c)
	q := &net.Request{Method: method, URL: c.Str(0), Header: h, NoRedirect: true, UseCookies: t.src.EnabledCookies}
	if method == "POST" {
		q.Body = []byte(body)
	}
	return &script.Response{Response: script.JsoupFetch(c, t.fetch, q), Method: method}
}

const later = "当前版本暂不支持 java.%s"

func unsupported(name string) script.Method {
	return func(c *script.Call) any { c.Failf(later, name); return nil }
}

func (t *task) toast(c *script.Call, long bool) any {
	s := t.src.Name + ": " + c.Opt(0, "null")
	if n := t.e.Host.Notifier; n != nil {
		n.Toast(s, long)
	}
	t.log("%s", s)
	return nil
}

func (t *task) browser(c *script.Call) host.Browser {
	b := t.e.Host.Browser
	if b == nil {
		c.Fail(fmt.Errorf("书源需要打开浏览器或输入验证码：%w", host.ErrUnavailable))
	}
	return b
}

func (t *task) await(c *script.Call, refetch bool) *response {
	b, url := t.browser(c), c.Str(0)
	var body string
	var err error
	t.idle(func() { body, err = b.OpenAwait(t.ctx, t.src.URL, url, c.Opt(1, ""), refetch) })
	c.Check(err)
	if refetch {
		_, r, err := t.get(c, url)
		c.Check(err)
		body = r.body
	}
	if jre.IsBlank(body) {
		c.Failf("验证结果为空")
	}
	return &response{url: url, body: body}
}

func webPage(c *script.Call, p *host.WebPage) any {
	t := env(c)
	p.HTML, p.URL, p.JS = c.Opt(0, ""), c.Opt(1, ""), c.Opt(2, "")
	r, err := t.webPage(p, object(sourceOf(t).headers(true)), nil)
	c.Check(err)
	return r.body
}

// file turns a path given by a script into a real one inside CacheDir.
func (t *task) file(c *script.Call, p string) string {
	if t.e.CacheDir == "" {
		c.Fail(fmt.Errorf("没有缓存目录：%w", host.ErrUnavailable))
	}
	clean := filepath.FromSlash(path.Clean("/" + strings.ReplaceAll(p, "\\", "/")))
	if strings.Contains("/"+strings.ReplaceAll(p, "\\", "/")+"/", "/../") {
		c.Fail(script.Named("java.lang.SecurityException", errors.New("非法路径")))
	}
	full := filepath.Join(t.e.CacheDir, clean)
	// A link inside the folder must not lead out of it either.
	root, err := filepath.EvalSymlinks(t.e.CacheDir)
	if err == nil {
		for at := full; ; at = filepath.Dir(at) {
			real, err := filepath.EvalSymlinks(at)
			if err != nil {
				if at == filepath.Dir(at) {
					break
				}
				continue
			}
			if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
				c.Fail(script.Named("java.lang.SecurityException", errors.New("非法路径")))
			}
			break
		}
	}
	return full
}

func (t *task) read(c *script.Call, p string) ([]byte, bool) {
	f := t.file(c, p)
	st, err := os.Stat(f)
	if err != nil || st.IsDir() {
		return nil, false
	}
	if st.Size() > 64<<20 {
		c.Failf("文件太大：%s", p)
	}
	b, err := os.ReadFile(f)
	c.Check(err)
	return b, true
}

func (t *task) readText(c *script.Call, p, charset string) string {
	b, ok := t.read(c, p)
	if !ok {
		return ""
	}
	if charset == "" {
		charset = text.Detect(b)
	}
	cs, err := text.LookupCharset(charset)
	c.Check(err)
	return cs.Decode(text.TrimBOM(b))
}

func (t *task) write(c *script.Call, p string, b []byte) {
	f := t.file(c, p)
	c.Check(os.MkdirAll(filepath.Dir(f), 0o700))
	c.Check(os.WriteFile(f, b, 0o600))
}

var suffix = jre.MustRegex(`^[a-zA-Z0-9]{1,5}$`)

// suffixOf is the file name extension of an address, "ext" if it has none.
func suffixOf(url string) string {
	url, _ = text.SplitOption(url)
	url = url[strings.LastIndexByte(url, '/')+1:]
	url, _, _ = strings.Cut(url, "?")
	url, _, _ = strings.Cut(url, "#")
	i := strings.LastIndexByte(url, '.')
	if i < 0 || !suffix.Matches(url[i+1:]) {
		return "ext"
	}
	return url[i+1:]
}

func (t *task) download(c *script.Call, url string) string {
	a, err := t.address(url)
	c.Check(err)
	kind := a.kind
	if kind == "" {
		kind = suffixOf(url)
	}
	b, err := a.bytes()
	c.Check(err)
	p := "/" + crypto.MD5Short(url) + "." + strings.NewReplacer("/", "_", "\\", "_").Replace(kind)
	t.write(c, p, b)
	return p
}

func (t *task) cacheFile(c *script.Call, url string, seconds int) string {
	key := crypto.MD5Short(url)
	if p, ok := t.e.Store.CacheGet(key); ok && p != "" {
		if _, ok := t.read(c, p); ok {
			return t.readText(c, p, "")
		}
	}
	p := t.download(c, url)
	t.log("首次下载 %s >> %s", url, p)
	c.Check(t.e.Store.CachePut(key, p, seconds))
	return t.readText(c, p, "")
}

func jsonHeaders(s string) *model.Strings {
	m, err := model.StringMap(s)
	if err != nil {
		return &model.Strings{}
	}
	return m
}

func decode64(c *script.Call) []byte {
	b, err := text.Base64Decode(c.Opt(0, ""))
	c.Check(err)
	return b
}

func hexBytes(c *script.Call, i int) []byte {
	b, err := text.HexDecode(c.Str(i))
	c.Check(err)
	return b
}

func cs(c *script.Call, i int) text.Charset {
	if c.Null(i) {
		return text.UTF8
	}
	x, err := text.LookupCharset(c.Str(i))
	c.Check(err)
	return x
}

// extensions is JsExtensions: what every "java" can do.
var extensions = &script.Class{Name: "io.legado.app.help.JsExtensions", Methods: map[string]script.Method{
	"ajax": func(c *script.Call) any {
		t, url := env(c), firstText(c)
		var opts []addressOption
		if a, ok := c.This.(*analyzer); ok {
			if b, ok := a.data.(*model.Book); ok {
				opts = append(opts, withData(b))
			}
		}
		_, r, err := t.get(c, url, opts...)
		if err != nil {
			return t.failed(url, err)
		}
		return r.body
	},
	"ajaxAll": func(c *script.Call) any {
		l, ok := c.RT.List(c.Any(0))
		if !ok {
			c.Failf("ajaxAll 的参数应为网址数组")
		}
		t := env(c)
		out, errs := make(script.List, len(l)), make([]error, len(l))
		t.idle(func() {
			var wg sync.WaitGroup
			free := make(chan struct{}, max(t.e.Threads, 1))
			for i, u := range l {
				url := toText(orNull(u))
				wg.Add(1)
				free <- struct{}{}
				go func() {
					defer func() { <-free; wg.Done() }()
					a, err := t.fork(t.ctx).address(url)
					if err != nil {
						errs[i] = err
						return
					}
					r, err := a.load("", "")
					if err != nil {
						errs[i] = err
						return
					}
					out[i] = r
				}()
			}
			wg.Wait()
		})
		c.Check(errors.Join(errs...))
		return out
	},
	"connect": func(c *script.Call) any {
		t, url := env(c), c.Str(0)
		var opts []addressOption
		if c.Len() > 1 {
			opts = append(opts, withHeaders(jsonHeaders(c.Opt(1, ""))))
		}
		a, r, err := t.get(c, url, opts...)
		if err != nil {
			return &response{url: a.url, body: t.failed(url, err)}
		}
		return r
	},
	"get":  func(c *script.Call) any { return direct(c, "GET", "", c.Strings(1)) },
	"head": func(c *script.Call) any { return direct(c, "HEAD", "", c.Strings(1)) },
	"post": func(c *script.Call) any { return direct(c, "POST", c.Str(1), c.Strings(2)) },

	"webView":          func(c *script.Call) any { return webPage(c, &host.WebPage{}) },
	"webViewGetSource": func(c *script.Call) any { return webPage(c, &host.WebPage{SourceRegex: c.Str(3)}) },
	"webViewGetOverrideUrl": func(c *script.Call) any {
		return webPage(c, &host.WebPage{OverrideURLRegex: c.Str(3)})
	},
	"getWebViewUA": func(c *script.Call) any {
		if v := env(c).e.Host.WebView; v != nil {
			return v.UserAgent()
		}
		return env(c).e.Net.UserAgent
	},
	"startBrowser": func(c *script.Call) any {
		t := env(c)
		c.Check(t.browser(c).Open(t.ctx, t.src.URL, c.Str(0), c.Opt(1, "")))
		return nil
	},
	"startBrowserAwait": func(c *script.Call) any { return env(c).await(c, c.Bool(2, true)) },
	"getVerificationCode": func(c *script.Call) any {
		t := env(c)
		var code string
		var err error
		b := t.browser(c)
		t.idle(func() { code, err = b.Code(t.ctx, t.src.URL, c.Str(0)) })
		c.Check(err)
		if jre.IsBlank(code) {
			c.Failf("验证结果为空")
		}
		return code
	},
	"openUrl": func(c *script.Call) any {
		t := env(c)
		c.Check(t.browser(c).External(t.ctx, t.src.URL, c.Str(0), c.Opt(1, "")))
		return nil
	},

	"importScript": func(c *script.Call) any {
		t, p := env(c), c.Str(0)
		s := ""
		if strings.HasPrefix(p, "http") {
			s = t.cacheFile(c, p, 0)
		} else {
			s = t.readText(c, p, "")
		}
		if jre.IsBlank(s) {
			c.Failf("%s 内容获取失败或者为空", p)
		}
		return c.RT.JSString(s)
	},
	"cacheFile": func(c *script.Call) any { return env(c).cacheFile(c, c.Str(0), int(c.OptInt(1, 0))) },
	"downloadFile": func(c *script.Call) any {
		t := env(c)
		if c.Len() < 2 {
			return t.download(c, c.Str(0))
		}
		// An old form: the bytes are given as hex, the address says the type.
		a, err := t.address(c.Str(1))
		c.Check(err)
		if a.kind == "" {
			return ""
		}
		p := "/" + crypto.MD5Short(c.Str(1)) + "." + strings.NewReplacer("/", "_", "\\", "_").Replace(a.kind)
		t.write(c, p, hexBytes(c, 0))
		return p
	},
	"getFile": func(c *script.Call) any { return &file{env(c), c.Str(0), env(c).file(c, c.Str(0))} },
	"readFile": func(c *script.Call) any {
		b, ok := env(c).read(c, c.Str(0))
		if !ok {
			return nil
		}
		return b
	},
	"readTxtFile": func(c *script.Call) any { return env(c).readText(c, c.Str(0), c.Opt(1, "")) },
	"deleteFile": func(c *script.Call) any {
		f := env(c).file(c, c.Str(0))
		if f == filepath.Clean(env(c).e.CacheDir) {
			c.Fail(script.Named("java.lang.SecurityException", errors.New("不能删除整个缓存目录")))
		}
		if _, err := os.Lstat(f); err != nil {
			return false
		}
		return os.RemoveAll(f) == nil
	},

	"getCookie": func(c *script.Call) any {
		t := env(c)
		url := c.Str(0)
		if !t.cookieURLAllowed(url) {
			return ""
		}
		k := t.e.Net.Cookies
		if c.Null(1) {
			return k.Get(url)
		}
		return k.GetKey(url, c.Str(1))
	},
	"getSource": func(c *script.Call) any { return sourceOf(env(c)) },

	"strToBytes": func(c *script.Call) any { return cs(c, 1).Encode(c.Str(0)) },
	"bytesToStr": func(c *script.Call) any { return cs(c, 1).Decode(c.Bytes(0)) },
	"base64Decode": func(c *script.Call) any {
		if c.Null(0) {
			return nil
		}
		if c.Len() > 1 {
			if _, ok := c.Any(1).(string); ok {
				return cs(c, 1).Decode(decode64(c))
			}
		}
		return text.UTF8.Decode(decode64(c))
	},
	"base64DecodeToByteArray": func(c *script.Call) any {
		if jre.IsBlank(c.Opt(0, "")) {
			return nil
		}
		return decode64(c)
	},
	"base64Encode":         func(c *script.Call) any { return text.Base64Encode(c.Bytes(0), int(c.OptInt(1, 2))) },
	"hexDecodeToByteArray": func(c *script.Call) any { return hexBytes(c, 0) },
	"hexDecodeToString":    func(c *script.Call) any { return text.UTF8.Decode(hexBytes(c, 0)) },
	"hexEncodeToString":    func(c *script.Call) any { return hex.EncodeToString(c.Bytes(0)) },
	"encodeURI": func(c *script.Call) any {
		x := text.UTF8
		if !c.Null(1) {
			var err error
			if x, err = text.LookupCharset(c.Str(1)); err != nil {
				return ""
			}
		}
		return text.URLEncode(c.Str(0), x)
	},
	"timeFormat": func(c *script.Call) any { return date(c, "yyyy/MM/dd HH:mm", time.Local) },
	"timeFormatUTC": func(c *script.Call) any {
		return date(c, c.Str(1), timeUTC(c.Int(2)))
	},
	"htmlFormat": func(c *script.Call) any { return text.FormatKeepImages(c.Str(0), nil) },
	"t2s":        func(c *script.Call) any { return text.ToSimplified(c.Str(0)) },
	"s2t":        func(c *script.Call) any { return text.ToTraditional(c.Str(0)) },
	"toNumChapter": func(c *script.Call) any {
		if c.Null(0) {
			return nil
		}
		return text.NumberChapter(c.Str(0))
	},
	"toURL": func(c *script.Call) any {
		var base *jre.URL
		if s := c.Opt(1, ""); s != "" {
			b, err := jre.ParseURL(nil, s)
			c.Check(err)
			base = b
		}
		u, err := jre.ParseURL(base, c.Str(0))
		if err != nil {
			c.Fail(script.Named("java.net.MalformedURLException", err))
		}
		return jsURL{u}
	},
	"randomUUID": func(c *script.Call) any { return script.NewUUID() },
	"androidId":  func(c *script.Call) any { return env(c).e.DeviceID() },

	"log": func(c *script.Call) any { // the message is also the result
		env(c).log("%s", c.Opt(0, "null"))
		if c.Len() == 0 {
			return nil
		}
		return c.Args[0]
	},
	"logType": func(c *script.Call) any {
		if c.Null(0) {
			env(c).log("null")
		} else {
			env(c).log("%s", script.ClassName(c.Any(0)))
		}
		return nil
	},
	"toast":     func(c *script.Call) any { return env(c).toast(c, false) },
	"longToast": func(c *script.Call) any { return env(c).toast(c, true) },

	"md5Encode":   func(c *script.Call) any { return crypto.MD5(c.Str(0)) },
	"md5Encode16": func(c *script.Call) any { return crypto.MD5Short(c.Str(0)) },
	"digestHex":   func(c *script.Call) any { return hex.EncodeToString(digest(c)) },
	"digestBase64Str": func(c *script.Call) any {
		return text.Base64Encode(digest(c), text.Base64NoWrap)
	},
	"HMacHex":    func(c *script.Call) any { return hex.EncodeToString(hmac(c)) },
	"HMacBase64": func(c *script.Call) any { return text.Base64Encode(hmac(c), text.Base64NoWrap) },
}}

func date(c *script.Call, pattern string, loc *time.Location) any {
	s, err := jre.FormatDate(pattern, time.UnixMilli(c.Int(0)).In(loc))
	c.Check(err)
	return s
}

func digest(c *script.Call) []byte {
	b, err := crypto.Digest(c.Str(1), c.Bytes(0))
	c.Check(err)
	return b
}

func hmac(c *script.Call) []byte {
	h, err := crypto.NewHMAC(c.Str(1), []byte(c.Str(2)))
	c.Check(err)
	h.Write(c.Bytes(0))
	return h.Sum(nil)
}

// file is what java.getFile returns, for the little that scripts ask of it.
type file struct {
	t    *task
	name string
	path string
}

func (*file) JavaClass() *script.Class { return fileClass }

var fileClass = &script.Class{Name: "java.io.File", Text: func(v any) string { return v.(*file).name }, Methods: map[string]script.Method{
	"exists": func(c *script.Call) any { _, err := os.Stat(c.This.(*file).path); return err == nil },
	"length": func(c *script.Call) any {
		if st, err := os.Stat(c.This.(*file).path); err == nil {
			return st.Size()
		}
		return 0
	},
	"getName":         func(c *script.Call) any { return filepath.Base(c.This.(*file).name) },
	"getPath":         func(c *script.Call) any { return c.This.(*file).name },
	"getAbsolutePath": func(c *script.Call) any { return c.This.(*file).path },
	"getParent":       func(c *script.Call) any { return filepath.Dir(c.This.(*file).name) },
	"isFile": func(c *script.Call) any {
		st, err := os.Stat(c.This.(*file).path)
		return err == nil && st.Mode().IsRegular()
	},
	"isDirectory": func(c *script.Call) any {
		st, err := os.Stat(c.This.(*file).path)
		return err == nil && st.IsDir()
	},
	"list": func(c *script.Call) any {
		entries, err := os.ReadDir(c.This.(*file).path)
		if err != nil {
			return nil
		}
		out := make([]string, 0, len(entries))
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	},
	"listFiles": func(c *script.Call) any {
		f := c.This.(*file)
		entries, err := os.ReadDir(f.path)
		if err != nil {
			return nil
		}
		out := make(script.List, 0, len(entries))
		for _, e := range entries {
			out = append(out, &file{f.t, filepath.Join(f.name, e.Name()), filepath.Join(f.path, e.Name())})
		}
		return out
	},
}}
