package source

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

// field is a property of a Java bean: getName, isName and setName.
type field struct {
	name string
	get  func(v any) any
	set  func(v any, c *script.Call)
}

// nullable texts are shown to scripts as null when they are empty.
func str(name string, nullable bool, p func(v any) *string) field {
	return field{name, func(v any) any {
		if s := *p(v); s != "" || !nullable {
			return s
		}
		return nil
	}, func(v any, c *script.Call) { *p(v) = c.Opt(0, "") }}
}

func num[T int | int64](name string, p func(v any) *T) field {
	return field{name, func(v any) any { return int64(*p(v)) }, func(v any, c *script.Call) { *p(v) = T(c.Int(0)) }}
}

func flag(name string, p func(v any) *bool) field {
	return field{name, func(v any) any { return *p(v) }, func(v any, c *script.Call) { *p(v) = c.Bool(0, false) }}
}

func bean(name string, fields []field, methods map[string]script.Method) *script.Class {
	m := map[string]script.Method{}
	for _, f := range fields {
		cap := strings.ToUpper(f.name[:1]) + f.name[1:]
		getter, setter := "get"+cap, "set"+cap
		if strings.HasPrefix(f.name, "is") {
			getter, setter = f.name, "set"+f.name[2:]
		}
		m[getter] = func(c *script.Call) any { return f.get(c.This) }
		if f.set != nil {
			m[setter] = func(c *script.Call) any { f.set(c.This, c); return nil }
		}
	}
	for k, v := range methods {
		m[k] = v
	}
	return &script.Class{Name: name, Methods: m}
}

func variables(of func(v any) *model.Variables) map[string]script.Method {
	put := func(c *script.Call) any {
		if c.Null(1) {
			of(c.This).PutVariable(c.Str(0), nil)
		} else {
			s := c.Str(1)
			of(c.This).PutVariable(c.Str(0), &s)
		}
		return true
	}
	return map[string]script.Method{
		"getVariable": func(c *script.Call) any {
			if c.Len() == 0 {
				return nilIfEmpty(of(c.This).VariableJSON())
			}
			return of(c.This).Variable(c.Str(0))
		},
		"setVariable": func(c *script.Call) any { of(c.This).SetVariableJSON(c.Opt(0, "")); return nil },
		"putVariable": put,
		"getVariableMap": func(c *script.Call) any {
			v, err := jre.ParseJSON(of(c.This).VariableJSON())
			if err != nil {
				return jre.NewObject()
			}
			return v
		},
		"getCustomVariable": func(c *script.Call) any { return of(c.This).Variable("custom") },
		"putCustomVariable": func(c *script.Call) any {
			s := c.Opt(0, "")
			of(c.This).PutVariable("custom", &s)
			return nil
		},
	}
}

type bookBean struct {
	t *task
	*model.Book
}

type searchBean struct {
	t *task
	*model.SearchBook
}

func (bookBean) JavaClass() *script.Class   { return bookClass }
func (searchBean) JavaClass() *script.Class { return searchClass }

func bookOf(t *task, d model.RuleData) any {
	switch b := d.(type) {
	case *model.Book:
		if b != nil {
			return bookBean{t, b}
		}
	case *model.SearchBook:
		return searchBean{t, b}
	}
	return nil
}

func bk(v any) *model.Book       { return v.(bookBean).Book }
func sb(v any) *model.SearchBook { return v.(searchBean).SearchBook }

var bookClass = func() *script.Class {
	m := variables(func(v any) *model.Variables { return &bk(v).Variables })
	m["getKindList"] = func(c *script.Call) any { return kindList(bk(c.This).WordCount, bk(c.This).Kind) }
	m["getRealAuthor"] = func(c *script.Call) any { return text.BookAuthor(bk(c.This).Author) }
	m["getDisplayCover"] = func(c *script.Call) any { return nilIfEmpty(or(bk(c.This).CustomCoverURL, bk(c.This).CoverURL)) }
	m["getDisplayIntro"] = func(c *script.Call) any { return nilIfEmpty(or(bk(c.This).CustomIntro, bk(c.This).Intro)) }
	m["getUnreadChapterNum"] = func(c *script.Call) any {
		return max(bk(c.This).TotalChapterNum-bk(c.This).DurChapterIndex-1, 0)
	}
	m["getLastChapterIndex"] = func(c *script.Call) any { return bk(c.This).TotalChapterNum - 1 }
	m["getReverseToc"] = func(c *script.Call) any { return bk(c.This).ReverseToc() }
	m["setReverseToc"] = func(c *script.Call) any {
		b := bk(c.This)
		if b.ReadConfig == nil {
			b.ReadConfig = &model.ReadConfig{SplitLongChapter: true}
		}
		b.ReadConfig.ReverseToc = c.Bool(0, false)
		return nil
	}
	m["save"] = func(c *script.Call) any {
		b := c.This.(bookBean)
		old, err := b.t.e.Store.Book(b.URL)
		c.Check(err)
		if old != nil { // a book that is not on the shelf is not put there
			c.Check(b.t.e.Store.SaveBook(b.Book))
		}
		return nil
	}
	return bean("io.legado.app.data.entities.Book", []field{
		str("bookUrl", false, func(v any) *string { return &bk(v).URL }),
		str("tocUrl", false, func(v any) *string { return &bk(v).TocURL }),
		str("origin", false, func(v any) *string { return &bk(v).Origin }),
		str("originName", false, func(v any) *string { return &bk(v).OriginName }),
		str("name", false, func(v any) *string { return &bk(v).Name }),
		str("author", false, func(v any) *string { return &bk(v).Author }),
		str("kind", true, func(v any) *string { return &bk(v).Kind }),
		str("customTag", true, func(v any) *string { return &bk(v).CustomTag }),
		str("coverUrl", true, func(v any) *string { return &bk(v).CoverURL }),
		str("customCoverUrl", true, func(v any) *string { return &bk(v).CustomCoverURL }),
		str("intro", false, func(v any) *string { return &bk(v).Intro }),
		str("customIntro", true, func(v any) *string { return &bk(v).CustomIntro }),
		str("charset", true, func(v any) *string { return &bk(v).Charset }),
		str("latestChapterTitle", false, func(v any) *string { return &bk(v).LatestChapterTitle }),
		str("durChapterTitle", true, func(v any) *string { return &bk(v).DurChapterTitle }),
		str("wordCount", false, func(v any) *string { return &bk(v).WordCount }),
		str("infoHtml", true, func(v any) *string { return &bk(v).InfoHTML }),
		str("tocHtml", true, func(v any) *string { return &bk(v).TocHTML }),
		num("type", func(v any) *int { return &bk(v).Type }),
		num("group", func(v any) *int64 { return &bk(v).Group }),
		num("latestChapterTime", func(v any) *int64 { return &bk(v).LatestChapterTime }),
		num("lastCheckTime", func(v any) *int64 { return &bk(v).LastCheckTime }),
		num("lastCheckCount", func(v any) *int { return &bk(v).LastCheckCount }),
		num("totalChapterNum", func(v any) *int { return &bk(v).TotalChapterNum }),
		num("durChapterIndex", func(v any) *int { return &bk(v).DurChapterIndex }),
		num("durChapterPos", func(v any) *int { return &bk(v).DurChapterPos }),
		num("durChapterTime", func(v any) *int64 { return &bk(v).DurChapterTime }),
		num("order", func(v any) *int { return &bk(v).Order }),
		num("originOrder", func(v any) *int { return &bk(v).OriginOrder }),
		num("syncTime", func(v any) *int64 { return &bk(v).SyncTime }),
		flag("canUpdate", func(v any) *bool { return &bk(v).CanUpdate }),
	}, m)
}()

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func kindList(words, kind string) []string {
	out := []string{}
	if !jre.IsBlank(words) {
		out = append(out, words)
	}
	for _, k := range strings.FieldsFunc(kind, func(r rune) bool { return r == ',' || r == '\n' }) {
		if k = jre.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

var searchClass = func() *script.Class {
	m := variables(func(v any) *model.Variables { return &sb(v).Variables })
	m["getKindList"] = func(c *script.Call) any { return kindList(sb(c.This).WordCount, sb(c.This).Kind) }
	return bean("io.legado.app.data.entities.SearchBook", []field{
		str("bookUrl", false, func(v any) *string { return &sb(v).URL }),
		str("tocUrl", false, func(v any) *string { return &sb(v).TocURL }),
		str("origin", false, func(v any) *string { return &sb(v).Origin }),
		str("originName", false, func(v any) *string { return &sb(v).OriginName }),
		str("name", false, func(v any) *string { return &sb(v).Name }),
		str("author", false, func(v any) *string { return &sb(v).Author }),
		str("kind", true, func(v any) *string { return &sb(v).Kind }),
		str("coverUrl", true, func(v any) *string { return &sb(v).CoverURL }),
		str("intro", true, func(v any) *string { return &sb(v).Intro }),
		str("wordCount", true, func(v any) *string { return &sb(v).WordCount }),
		str("latestChapterTitle", true, func(v any) *string { return &sb(v).LatestChapterTitle }),
		str("infoHtml", true, func(v any) *string { return &sb(v).InfoHTML }),
		str("tocHtml", true, func(v any) *string { return &sb(v).TocHTML }),
		num("type", func(v any) *int { return &sb(v).Type }),
		num("originOrder", func(v any) *int { return &sb(v).OriginOrder }),
		num("time", func(v any) *int64 { return &sb(v).Time }),
	}, m)
}()

type chapterBean struct {
	t *task
	*model.Chapter
}

func (chapterBean) JavaClass() *script.Class { return chapterClass }

func ch(v any) *model.Chapter { return v.(chapterBean).Chapter }

// chapterURL is BookChapter.getAbsoluteURL.
func chapterURL(c *model.Chapter) string {
	if c.IsVolume && strings.HasPrefix(c.URL, c.Title) {
		return c.BaseURL
	}
	link, option := text.SplitOption(c.URL)
	link = text.AbsURL(c.BaseURL, link)
	if option == "" {
		return link
	}
	return link + "," + option
}

var chapterClass = func() *script.Class {
	m := variables(func(v any) *model.Variables { return &ch(v).Variables })
	m["getAbsoluteURL"] = func(c *script.Call) any { return chapterURL(ch(c.This)) }
	m["update"] = func(c *script.Call) any {
		b := c.This.(chapterBean)
		c.Check(b.t.e.Store.UpdateChapter(b.Chapter))
		return nil
	}
	return bean("io.legado.app.data.entities.BookChapter", []field{
		str("url", false, func(v any) *string { return &ch(v).URL }),
		str("title", false, func(v any) *string { return &ch(v).Title }),
		str("baseUrl", false, func(v any) *string { return &ch(v).BaseURL }),
		str("bookUrl", false, func(v any) *string { return &ch(v).BookURL }),
		str("resourceUrl", true, func(v any) *string { return &ch(v).ResourceURL }),
		str("tag", true, func(v any) *string { return &ch(v).Tag }),
		str("wordCount", true, func(v any) *string { return &ch(v).WordCount }),
		str("startFragmentId", true, func(v any) *string { return &ch(v).StartFragmentID }),
		str("endFragmentId", true, func(v any) *string { return &ch(v).EndFragmentID }),
		num("index", func(v any) *int { return &ch(v).Index }),
		num("start", func(v any) *int64 { return &ch(v).Start }),
		num("end", func(v any) *int64 { return &ch(v).End }),
		flag("isVolume", func(v any) *bool { return &ch(v).IsVolume }),
		flag("isVip", func(v any) *bool { return &ch(v).IsVip }),
		flag("isPay", func(v any) *bool { return &ch(v).IsPay }),
	}, m)
}()

func (*response) JavaClass() *script.Class { return responseClass }

func (r *response) headerValues() http.Header {
	if r.res == nil {
		return http.Header{}
	}
	return r.res.Header
}

func (r *response) status() (int, string) {
	if r.res == nil {
		return 200, "OK"
	}
	return r.res.Status, r.res.Message
}

func rs(c *script.Call) *response { return c.This.(*response) }

var responseClass = &script.Class{Name: "io.legado.app.help.http.StrResponse", Methods: map[string]script.Method{
	"body":    func(c *script.Call) any { return rs(c).body },
	"getBody": func(c *script.Call) any { return rs(c).body },
	"url":     func(c *script.Call) any { return rs(c).url },
	"getUrl":  func(c *script.Call) any { return rs(c).url },
	"code":    func(c *script.Call) any { n, _ := rs(c).status(); return n },
	"message": func(c *script.Call) any { _, s := rs(c).status(); return s },
	"isSuccessful": func(c *script.Call) any {
		n, _ := rs(c).status()
		return n >= 200 && n < 300
	},
	"headers":   func(c *script.Call) any { return headers{rs(c).headerValues()} },
	"errorBody": func(c *script.Call) any { return nil },
	"raw":       func(c *script.Call) any { return rawResponse{rs(c)} },
	"getRaw":    func(c *script.Call) any { return rawResponse{rs(c)} },
}, Text: func(v any) string { return rawText(v.(*response)) }}

func rawText(r *response) string {
	n, s := r.status()
	return fmt.Sprintf("Response{protocol=http/1.1, code=%d, message=%s, url=%s}", n, s, r.url)
}

// rawResponse and rawRequest are okhttp3.Response and Request.
type rawResponse struct{ r *response }

func (rawResponse) JavaClass() *script.Class { return rawClass }

var rawClass = &script.Class{Name: "okhttp3.Response", Methods: map[string]script.Method{
	"code":    func(c *script.Call) any { n, _ := c.This.(rawResponse).r.status(); return n },
	"message": func(c *script.Call) any { _, s := c.This.(rawResponse).r.status(); return s },
	"isSuccessful": func(c *script.Call) any {
		n, _ := c.This.(rawResponse).r.status()
		return n >= 200 && n < 300
	},
	"headers": func(c *script.Call) any { return headers{c.This.(rawResponse).r.headerValues()} },
	"header": func(c *script.Call) any {
		if v := last(c.This.(rawResponse).r.headerValues(), c.Str(0)); v != nil {
			return v
		}
		return c.RT.JSString(c.Opt(1, ""))
	},
	"request": func(c *script.Call) any { return rawRequest{c.This.(rawResponse).r.url} },
	"priorResponse": func(c *script.Call) any {
		if n := c.This.(rawResponse).r.redirected(); n != 0 {
			return rawResponse{&response{res: &net.Response{Status: n}}}
		}
		return nil
	},
}, Text: func(v any) string { return rawText(v.(rawResponse).r) }}

type rawRequest struct{ url string }

func (rawRequest) JavaClass() *script.Class { return requestClass }

var requestClass = &script.Class{Name: "okhttp3.Request", Methods: map[string]script.Method{
	"url": func(c *script.Call) any { return c.This.(rawRequest).url },
}}

// headers is okhttp3.Headers. Names are in alphabetical order.
type headers struct{ h http.Header }

func (headers) JavaClass() *script.Class { return headersClass }

func (h headers) names() []string {
	var l []string
	for k := range h.h {
		l = append(l, k)
	}
	sort.Strings(l)
	return l
}

func last(h http.Header, k string) any {
	if v := h.Values(k); len(v) > 0 {
		return v[len(v)-1]
	}
	return nil
}

func hd(c *script.Call) headers { return c.This.(headers) }

var headersClass = &script.Class{Name: "okhttp3.Headers", Methods: map[string]script.Method{
	"get":    func(c *script.Call) any { return last(hd(c).h, c.Str(0)) },
	"values": func(c *script.Call) any { return hd(c).h.Values(c.Str(0)) },
	"names":  func(c *script.Call) any { return hd(c).names() },
	"size":   func(c *script.Call) any { return len(hd(c).h) },
	"toMultimap": func(c *script.Call) any {
		m := jre.NewObject()
		for _, k := range hd(c).names() {
			l := script.List{}
			for _, v := range hd(c).h[k] {
				l = append(l, v)
			}
			m.Set(strings.ToLower(k), l)
		}
		return m
	},
}, Text: func(v any) string {
	var b strings.Builder
	h := v.(headers)
	for _, k := range h.names() {
		for _, x := range h.h[k] {
			b.WriteString(k + ": " + x + "\n")
		}
	}
	return b.String()
}}

type cookies struct{ t *task }

func (cookies) JavaClass() *script.Class { return cookieClass }

func ck(c *script.Call) *net.Cookies { return c.This.(cookies).t.e.Net.Cookies }

var cookieClass = &script.Class{Name: "io.legado.app.help.http.CookieStore", Methods: map[string]script.Method{
	"getCookie": func(c *script.Call) any {
		url := c.Str(0)
		if !c.This.(cookies).t.cookieURLAllowed(url) {
			return ""
		}
		return ck(c).Get(url)
	},
	"getKey": func(c *script.Call) any {
		url := c.Str(0)
		if !c.This.(cookies).t.cookieURLAllowed(url) {
			return ""
		}
		return ck(c).GetKey(url, c.Str(1))
	},
	"setCookie": func(c *script.Call) any {
		url := c.Str(0)
		if c.This.(cookies).t.cookieURLAllowed(url) {
			ck(c).Set(url, c.Opt(1, ""))
		}
		return nil
	},
	"replaceCookie": func(c *script.Call) any {
		url := c.Str(0)
		if c.This.(cookies).t.cookieURLAllowed(url) {
			ck(c).Replace(url, c.Str(1))
		}
		return nil
	},
	"removeCookie": func(c *script.Call) any {
		url := c.Str(0)
		if c.This.(cookies).t.cookieURLAllowed(url) {
			ck(c).Remove(url)
		}
		return nil
	},
	"cookieToMap": func(c *script.Call) any { return net.ParseCookies(c.Str(0)) },
	"mapToCookie": func(c *script.Call) any { return nilIfEmpty(net.FormatCookies(c.Strings(0))) },
}}

type cache struct{ t *task }

func (cache) JavaClass() *script.Class { return cacheClass }

const filePrefix = "file_" // values that Android keeps in files

func (c cache) get(k string) (string, bool) { return c.t.e.Store.CacheGet(k) }

func parsed(f func(s string) (any, error)) script.Method {
	return func(c *script.Call) any {
		s, ok := c.This.(cache).get(c.Str(0))
		if !ok {
			return nil
		}
		v, err := f(s)
		if err != nil {
			return nil
		}
		return v
	}
}

func putCache(prefix string) script.Method {
	return func(c *script.Call) any {
		k, seconds := c.Str(0), int(c.OptInt(2, 0))
		if b, ok := c.Any(1).([]byte); ok {
			c.Check(c.This.(cache).t.e.Store.CachePut(filePrefix+k, string(b), seconds))
		} else {
			c.Check(c.This.(cache).t.e.Store.CachePut(prefix+k, c.Opt(1, "null"), seconds))
		}
		return goja.Undefined()
	}
}

var cacheClass = &script.Class{Name: "io.legado.app.help.CacheManager", Methods: map[string]script.Method{
	"put":     putCache(""),
	"putFile": putCache(filePrefix),
	"get":     parsed(func(s string) (any, error) { return s, nil }),
	"getFile": func(c *script.Call) any {
		if s, ok := c.This.(cache).get(filePrefix + c.Str(0)); ok {
			return s
		}
		return nil
	},
	"getByteArray": func(c *script.Call) any {
		if s, ok := c.This.(cache).get(filePrefix + c.Str(0)); ok {
			return []byte(s)
		}
		return nil
	},
	"getInt":    parsed(func(s string) (any, error) { return must(strconv.ParseInt(s, 10, 32)) }),
	"getLong":   parsed(func(s string) (any, error) { return must(strconv.ParseInt(s, 10, 64)) }),
	"getDouble": parsed(func(s string) (any, error) { return must(strconv.ParseFloat(strings.TrimSpace(s), 64)) }),
	"getFloat":  parsed(func(s string) (any, error) { return must(strconv.ParseFloat(strings.TrimSpace(s), 32)) }),
	"delete": func(c *script.Call) any {
		e, k := c.This.(cache).t.e, c.Str(0)
		c.Check(e.Store.CacheDelete(k))
		c.Check(e.Store.CacheDelete(filePrefix + k))
		e.memory.remove(k)
		return nil
	},
	// Scripts run in separate worlds here, so objects are copied.
	"putMemory": func(c *script.Call) any {
		c.This.(cache).t.e.memory.put(c.Str(0), c.RT.Plain(c.Args[1]))
		return nil
	},
	"getFromMemory": func(c *script.Call) any { return c.This.(cache).t.e.memory.get(c.Str(0)) },
	"deleteMemory":  func(c *script.Call) any { c.This.(cache).t.e.memory.remove(c.Str(0)); return nil },
}}

// jsURL is what java.toURL returns.
type jsURL struct{ u *jre.URL }

func (jsURL) JavaClass() *script.Class { return jsURLClass }

var jsURLClass = &script.Class{Name: "io.legado.app.utils.JsURL", Methods: map[string]script.Method{
	"getHost":     func(c *script.Call) any { return c.This.(jsURL).u.Host },
	"getPathname": func(c *script.Call) any { return c.This.(jsURL).u.Path },
	"getOrigin": func(c *script.Call) any {
		u := c.This.(jsURL).u
		if u.Port > 0 {
			return fmt.Sprintf("%s://%s:%d", u.Protocol, u.Host, u.Port)
		}
		return u.Protocol + "://" + u.Host
	},
	"getSearchParams": func(c *script.Call) any {
		u := c.This.(jsURL).u
		if u.Query == "" {
			return nil
		}
		m := jre.NewObject()
		for _, p := range strings.Split(u.Query, "&") {
			if k, v, ok := strings.Cut(p, "="); ok {
				s, err := text.URLDecode(v, text.UTF8)
				c.Check(err)
				m.Set(k, s)
			}
		}
		return m
	},
}}

// timeUTC is the zone of SimpleTimeZone(offset in milliseconds).
func timeUTC(ms int64) *time.Location { return time.FixedZone("UTC", int(ms/1000)) }
