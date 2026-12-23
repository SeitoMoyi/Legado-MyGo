package script

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

func init() {
	Register(inputClass, outputClass, readerClass, urlClass, connectionClass, jsoupConnectionClass, jsoupResponseClass,
		encoderClass, decoderClass, charsetClass,
		&Class{Name: "java.io.InputStream", Parent: inputClass},
		&Class{Name: "java.io.BufferedInputStream", Parent: inputClass, New: passStream},
		&Class{Name: "java.util.zip.GZIPInputStream", Parent: inputClass, New: unpacker(func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) })},
		&Class{Name: "java.util.zip.InflaterInputStream", Parent: inputClass, New: unpacker(inflate)},
		&Class{Name: "java.util.zip.GZIPOutputStream", Parent: outputClass, New: func(c *Call) any {
			o, ok := c.Any(0).(*output)
			if !ok {
				c.Failf("GZIPOutputStream 的参数应为 ByteArrayOutputStream")
			}
			return &output{w: gzip.NewWriter(o.b), b: o.b}
		}},
		&Class{Name: "java.util.zip.Inflater", Parent: inflaterClass, New: func(c *Call) any { return &inflater{raw: c.Bool(0, false)} }},
		&Class{Name: "java.io.BufferedReader", Parent: readerClass, New: newReader},
		&Class{Name: "java.io.StringReader", Parent: readerClass, New: func(c *Call) any { return &reader{s: c.Str(0)} }},
		&Class{Name: "java.net.HttpURLConnection", Parent: connectionClass},
		&Class{Name: "javax.net.ssl.HttpsURLConnection", Parent: connectionClass},
		&Class{Name: "java.nio.charset.StandardCharsets", Const: map[string]any{"UTF_8": "UTF-8", "ISO_8859_1": "ISO-8859-1", "US_ASCII": "US-ASCII"}},
	)
}

var charsetClass = &Class{Name: "java.nio.charset.Charset", Static: map[string]Method{
	"forName":        func(c *Call) any { charset(c, 0); return c.Str(0) },
	"defaultCharset": func(c *Call) any { return "UTF-8" },
}}

type input struct{ r *bytes.Reader }

// NewInput shows bytes as a java.io.InputStream.
func NewInput(b []byte) Object { return &input{bytes.NewReader(b)} }

func (*input) JavaClass() *Class { return inputClass }

func passStream(c *Call) any {
	if s, ok := c.Any(0).(*input); ok {
		return s
	}
	c.Failf("参数应为输入流")
	return nil
}

func (s *input) rest() []byte {
	b := make([]byte, s.r.Len())
	_, _ = io.ReadFull(s.r, b)
	return b
}

const unpackLimit = 64 << 20

func unpacker(open func(io.Reader) (io.Reader, error)) Method {
	return func(c *Call) any {
		s := passStream(c).(*input)
		r, err := open(s.r)
		if err != nil {
			c.Fail(Named("java.util.zip.ZipException", err))
		}
		b, err := io.ReadAll(io.LimitReader(r, unpackLimit+1))
		c.Check(err)
		if len(b) > unpackLimit {
			c.Failf("解压后超过 %d MB", unpackLimit>>20)
		}
		return NewInput(b)
	}
}

func inflate(r io.Reader) (io.Reader, error) { return zlib.NewReader(r) }

var inputClass = &Class{Name: "java.io.ByteArrayInputStream",
	New: func(c *Call) any { return NewInput(c.Bytes(0)) },
	Methods: map[string]Method{
		"read": func(c *Call) any {
			s := c.This.(*input)
			if c.Len() == 0 {
				b, err := s.r.ReadByte()
				if err != nil {
					return -1
				}
				return int(b)
			}
			b := c.Bytes(0)
			from, n := int(c.OptInt(1, 0)), int(c.OptInt(2, int64(len(b))))
			if from < 0 || n < 0 || from+n > len(b) {
				c.Failf("缓冲区范围越界")
			}
			got, err := s.r.Read(b[from : from+n])
			if err != nil {
				return -1
			}
			return got
		},
		"readAllBytes": func(c *Call) any { return c.This.(*input).rest() },
		"available":    func(c *Call) any { return c.This.(*input).r.Len() },
		"close":        func(c *Call) any { return nil },
	}}

type output struct {
	b *bytes.Buffer
	w io.Writer
}

func (*output) JavaClass() *Class { return outputClass }

var outputClass = &Class{Name: "java.io.ByteArrayOutputStream",
	New: func(c *Call) any { b := &bytes.Buffer{}; return &output{b, b} },
	Methods: map[string]Method{
		"write": func(c *Call) any {
			o := c.This.(*output)
			if n, ok := c.Any(0).(int64); ok {
				_, _ = o.w.Write([]byte{byte(n)})
				return nil
			}
			b := c.Bytes(0)
			from, n := int(c.OptInt(1, 0)), int(c.OptInt(2, int64(len(b))))
			if from < 0 || n < 0 || from+n > len(b) {
				c.Failf("缓冲区范围越界")
			}
			_, err := o.w.Write(b[from : from+n])
			c.Check(err)
			return nil
		},
		"toByteArray": func(c *Call) any { return bytes.Clone(c.This.(*output).b.Bytes()) },
		"toString":    func(c *Call) any { return charset(c, 0).Decode(c.This.(*output).b.Bytes()) },
		"size":        func(c *Call) any { return c.This.(*output).b.Len() },
		"flush":       func(c *Call) any { return nil },
		"finish":      finishOutput,
		"close":       finishOutput,
	}}

func finishOutput(c *Call) any {
	if z, ok := c.This.(*output).w.(io.Closer); ok {
		c.Check(z.Close())
	}
	return nil
}

type inflater struct {
	raw bool
	r   io.Reader
	end bool
}

func (*inflater) JavaClass() *Class { return inflaterClass }

var inflaterClass = &Class{Name: "java.util.zip.Inflater$Base", Methods: map[string]Method{
	"setInput": func(c *Call) any {
		i, b := c.This.(*inflater), bytes.NewReader(c.Bytes(0))
		if i.raw {
			i.r = flate.NewReader(b)
			return nil
		}
		r, err := zlib.NewReader(b)
		c.Check(err)
		i.r = r
		return nil
	},
	"inflate": func(c *Call) any {
		i := c.This.(*inflater)
		if i.r == nil {
			return 0
		}
		n, err := io.ReadFull(i.r, c.Bytes(0))
		if err != nil {
			i.end = true
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				c.Fail(err)
			}
		}
		return n
	},
	"finished": func(c *Call) any { return c.This.(*inflater).end },
	"end":      func(c *Call) any { return nil },
}}

type reader struct{ s string }

func (*reader) JavaClass() *Class { return readerClass }

func newReader(c *Call) any {
	switch s := c.Any(0).(type) {
	case *input:
		return &reader{charset(c, 1).Decode(s.rest())}
	case *reader:
		return s
	}
	c.Failf("参数应为输入流")
	return nil
}

var readerClass = &Class{Name: "java.io.InputStreamReader", New: newReader, Methods: map[string]Method{
	"readLine": func(c *Call) any {
		r := c.This.(*reader)
		if r.s == "" {
			return nil
		}
		i := strings.IndexAny(r.s, "\r\n")
		if i < 0 {
			line := r.s
			r.s = ""
			return line
		}
		line := r.s[:i]
		if strings.HasPrefix(r.s[i:], "\r\n") {
			i++
		}
		r.s = r.s[i+1:]
		return line
	},
	"read": func(c *Call) any {
		r := c.This.(*reader)
		if r.s == "" {
			return -1
		}
		for _, x := range r.s {
			r.s = r.s[len(string(x)):]
			return int(x)
		}
		return -1
	},
	"ready": func(c *Call) any { return c.This.(*reader).s != "" },
	"close": func(c *Call) any { return nil },
	"lines": func(c *Call) any { s := c.This.(*reader).s; return strings.Split(strings.TrimSuffix(s, "\n"), "\n") },
}}

var encoderClass = &Class{Name: "java.net.URLEncoder", Static: map[string]Method{
	"encode": func(c *Call) any { return text.URLEncode(c.Str(0), charset(c, 1)) },
}}

var decoderClass = &Class{Name: "java.net.URLDecoder", Static: map[string]Method{
	"decode": func(c *Call) any { s, err := text.URLDecode(c.Str(0), charset(c, 1)); c.Check(err); return s },
}}

// URL is java.net.URL for scripts.
type URL struct{ *jre.URL }

func (*URL) JavaClass() *Class { return urlClass }

var urlClass = &Class{Name: "java.net.URL",
	Text: func(v any) string { return v.(*URL).String() },
	New: func(c *Call) any {
		var base *jre.URL
		spec := c.Str(c.Len() - 1)
		if c.Len() > 1 {
			b, ok := c.Any(0).(*URL)
			if !ok {
				c.Failf("第 1 个参数应为 URL")
			}
			base = b.URL
		}
		u, err := jre.ParseURL(base, spec)
		if err != nil {
			c.Fail(Named("java.net.MalformedURLException", err))
		}
		return &URL{u}
	},
	Methods: map[string]Method{
		"getProtocol":    func(c *Call) any { return c.This.(*URL).Protocol },
		"getHost":        func(c *Call) any { return c.This.(*URL).Host },
		"getPort":        func(c *Call) any { return c.This.(*URL).Port },
		"getDefaultPort": func(c *Call) any { return c.This.(*URL).DefaultPort() },
		"getPath":        func(c *Call) any { return c.This.(*URL).Path },
		"getFile":        func(c *Call) any { return c.This.(*URL).File() },
		"getAuthority":   func(c *Call) any { return c.This.(*URL).Authority() },
		"toExternalForm": func(c *Call) any { return c.This.(*URL).String() },
		"openConnection": func(c *Call) any {
			return &urlConnection{q: net.Request{Method: "GET", URL: c.This.(*URL).String(), Header: &model.Strings{}}, url: c.This.(*URL)}
		},
		"openStream": func(c *Call) any {
			return NewInput(c.fetch(&net.Request{URL: c.This.(*URL).String()}).Body)
		},
		"getQuery": func(c *Call) any { return orNil(c.This.(*URL).Query) },
		"getRef":   func(c *Call) any { return orNil(c.This.(*URL).Ref) },
	}}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (c *Call) fetch(q *net.Request) *net.Response {
	if c.RT.Fetch == nil {
		c.Failf("这里不能访问网络")
	}
	r, err := c.RT.Fetch(c.RT.ctx, q)
	if err != nil {
		c.Fail(Named("java.io.IOException", err))
	}
	return r
}

type urlConnection struct {
	url *URL
	q   net.Request
	out bytes.Buffer
	res *net.Response
}

func (*urlConnection) JavaClass() *Class { return connectionClass }

func (u *urlConnection) get(c *Call) *net.Response {
	if u.res == nil {
		if u.out.Len() > 0 {
			u.q.Body = u.out.Bytes()
			if u.q.Method == "GET" {
				u.q.Method = "POST"
			}
			if _, ok := u.q.Header.Find("Content-Type"); !ok {
				u.q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
		}
		u.res = c.fetch(&u.q)
	}
	return u.res
}

func conn(c *Call) *urlConnection { return c.This.(*urlConnection) }

func nothing(c *Call) any { return nil }

var connectionClass = &Class{Name: "java.net.URLConnection", Methods: map[string]Method{
	"setRequestMethod":   func(c *Call) any { conn(c).q.Method = c.Str(0); return nil },
	"setRequestProperty": func(c *Call) any { conn(c).q.Header.Set(c.Str(0), c.Str(1)); return nil },
	"addRequestProperty": func(c *Call) any { conn(c).q.Header.Set(c.Str(0), c.Str(1)); return nil },
	"setInstanceFollowRedirects": func(c *Call) any {
		conn(c).q.NoRedirect = !c.Bool(0, true)
		return nil
	},
	"setDoOutput": nothing, "setDoInput": nothing, "setUseCaches": nothing, "setConnectTimeout": nothing,
	"setReadTimeout": nothing, "disconnect": nothing,
	"connect":            func(c *Call) any { return nil }, // the request goes out when its reply is asked for
	"getOutputStream":    func(c *Call) any { b := &conn(c).out; return &output{b, b} },
	"getResponseCode":    func(c *Call) any { return conn(c).get(c).Status },
	"getResponseMessage": func(c *Call) any { return conn(c).get(c).Message },
	"getInputStream": func(c *Call) any {
		r := conn(c).get(c)
		if r.Status >= 400 {
			c.Fail(Named("java.io.IOException", fmt.Errorf("Server returned HTTP response code: %d for URL: %s", r.Status, r.URL)))
		}
		return NewInput(r.Body)
	},
	"getErrorStream": func(c *Call) any {
		if r := conn(c).get(c); r.Status >= 400 {
			return NewInput(r.Body)
		}
		return nil
	},
	"getHeaderField":   func(c *Call) any { return header(conn(c).get(c).Header, c.Str(0)) },
	"getHeaderFields":  func(c *Call) any { return multiHeader(conn(c).get(c).Header) },
	"getContentType":   func(c *Call) any { return header(conn(c).get(c).Header, "Content-Type") },
	"getContentLength": func(c *Call) any { return len(conn(c).get(c).Body) },
	"getURL":           func(c *Call) any { return conn(c).url },
}}

func header(h http.Header, k string) any {
	if v := h.Values(k); len(v) > 0 {
		return v[len(v)-1]
	}
	return nil
}

func headerNames(h http.Header) []string {
	var l []string
	for k := range h {
		l = append(l, k)
	}
	sort.Strings(l)
	return l
}

func multiHeader(h http.Header) *jre.Object {
	m := jre.NewObject()
	for _, k := range headerNames(h) {
		l := []any{}
		for _, v := range h[k] {
			l = append(l, v)
		}
		m.Set(k, l)
	}
	return m
}

// connection is org.jsoup.Connection.
type connection struct {
	q             net.Request
	data          [][2]string
	body          *string
	cookies       model.Strings
	ignoreStatus  bool
	ignoreContent bool
	charset       string
	res           *Response
}

func newConnection(url string) *connection {
	return &connection{q: net.Request{Method: "GET", URL: url, Header: &model.Strings{}}}
}

func (*connection) JavaClass() *Class { return jsoupConnectionClass }

func jc(c *Call) *connection { return c.This.(*connection) }

const formType = "application/x-www-form-urlencoded"

func (j *connection) execute(c *Call) *Response {
	q := j.q
	q.Header = &model.Strings{}
	q.Header.PutAll(j.q.Header)
	cs := text.UTF8
	if j.charset != "" {
		if x, err := text.LookupCharset(j.charset); err == nil {
			cs = x
		}
	}
	var form []string
	for _, d := range j.data {
		form = append(form, text.URLEncode(d[0], cs)+"="+text.URLEncode(d[1], cs))
	}
	if q.Method == "GET" || q.Method == "HEAD" || q.Method == "DELETE" && j.body == nil {
		if len(form) > 0 {
			sep := "?"
			if strings.Contains(q.URL, "?") {
				sep = "&"
			}
			q.URL += sep + strings.Join(form, "&")
		}
	} else {
		if j.body != nil {
			q.Body = cs.Encode(*j.body)
		} else {
			q.Body = []byte(strings.Join(form, "&"))
		}
		if _, ok := q.Header.Find("Content-Type"); !ok {
			name := "UTF-8"
			if j.charset != "" {
				name = j.charset
			}
			q.Header.Set("Content-Type", formType+"; charset="+name)
		}
	}
	if j.cookies.Len() > 0 {
		old, _ := q.Header.Find("Cookie")
		q.Header.Delete("Cookie")
		q.Header.Set("Cookie", net.MergeCookies(old, net.FormatCookies(&j.cookies)))
	}
	j.res = &Response{Response: jsoupFetch(c, c.fetch, &q, j.ignoreStatus), Method: q.Method}
	return j.res
}

// jsoupUserAgent is what jsoup sends by default.
const jsoupUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"

// HTTPStatusError is a request refused with HTTP status 400 or more. It is
// thrown into scripts as org.jsoup.HttpStatusException and survives in the
// error chain of a failed script.
type HTTPStatusError struct {
	Code int
	URL  string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP error fetching URL. Status=%d, URL=[%s]", e.Code, e.URL)
}

func jsoupFetch(c *Call, fetch func(*net.Request) *net.Response, q *net.Request, anyStatus bool) *net.Response {
	if _, ok := q.Header.Find("User-Agent"); !ok {
		q.Header.Set("User-Agent", jsoupUserAgent)
	}
	if q.Method == "POST" {
		if _, ok := q.Header.Find("Content-Type"); !ok {
			q.Header.Set("Content-Type", formType+"; charset=UTF-8")
		}
	}
	r := fetch(q)
	if r.Status >= 400 && !anyStatus {
		c.Fail(Named("org.jsoup.HttpStatusException", &HTTPStatusError{Code: r.Status, URL: r.URL}))
	}
	return r
}

// JsoupFetch sends a request with jsoup's defaults. A status of 400 or more is
// thrown.
func JsoupFetch(c *Call, fetch func(*net.Request) (*net.Response, error), q *net.Request) *net.Response {
	return jsoupFetch(c, func(q *net.Request) *net.Response {
		r, err := fetch(q)
		if err != nil {
			c.Fail(Named("java.io.IOException", err))
		}
		return r
	}, q, false)
}

func method(name string) Method {
	return func(c *Call) any { jc(c).q.Method = name; return jc(c).execute(c).document() }
}

var jsoupConnectionClass = &Class{Name: "org.jsoup.Connection", Methods: map[string]Method{
	"url":       func(c *Call) any { jc(c).q.URL = c.Str(0); return jc(c) },
	"userAgent": func(c *Call) any { jc(c).q.Header.Set("User-Agent", c.Str(0)); return jc(c) },
	"referrer":  func(c *Call) any { jc(c).q.Header.Set("Referer", c.Str(0)); return jc(c) },
	"header":    func(c *Call) any { setHeader(jc(c).q.Header, c.Str(0), c.Str(1)); return jc(c) },
	"headers": func(c *Call) any {
		m := c.Strings(0)
		for _, k := range m.Keys() {
			v, _ := m.Get(k)
			setHeader(jc(c).q.Header, k, v)
		}
		return jc(c)
	},
	"cookie":  func(c *Call) any { jc(c).cookies.Set(c.Str(0), c.Str(1)); return jc(c) },
	"cookies": func(c *Call) any { jc(c).cookies.PutAll(c.Strings(0)); return jc(c) },
	"data": func(c *Call) any {
		if c.Len() == 1 {
			m := c.Strings(0)
			for _, k := range m.Keys() {
				v, _ := m.Get(k)
				jc(c).data = append(jc(c).data, [2]string{k, v})
			}
			return jc(c)
		}
		for i := 0; i+1 < c.Len(); i += 2 {
			jc(c).data = append(jc(c).data, [2]string{c.Str(i), c.Str(i + 1)})
		}
		return jc(c)
	},
	"requestBody":       func(c *Call) any { s := c.Str(0); jc(c).body = &s; return jc(c) },
	"postDataCharset":   func(c *Call) any { jc(c).charset = c.Str(0); return jc(c) },
	"method":            func(c *Call) any { jc(c).q.Method = c.Str(0); return jc(c) },
	"ignoreContentType": func(c *Call) any { jc(c).ignoreContent = c.Bool(0, true); return jc(c) },
	"ignoreHttpErrors":  func(c *Call) any { jc(c).ignoreStatus = c.Bool(0, true); return jc(c) },
	"followRedirects":   func(c *Call) any { jc(c).q.NoRedirect = !c.Bool(0, true); return jc(c) },
	"timeout":           func(c *Call) any { return jc(c) },
	"maxBodySize":       func(c *Call) any { return jc(c) },
	"sslSocketFactory": func(c *Call) any {
		return jc(c) // a bad certificate is the user's decision, not the source's
	},
	"proxy": func(c *Call) any {
		jc(c).q.Proxy = fmt.Sprintf("http://%s:%d", c.Str(0), c.Int(1))
		return jc(c)
	},
	"get":     method("GET"),
	"post":    method("POST"),
	"execute": func(c *Call) any { return jc(c).execute(c) },
	"response": func(c *Call) any {
		if jc(c).res == nil {
			c.Failf("还没有执行请求")
		}
		return jc(c).res
	},
}}

func setHeader(h *model.Strings, k, v string) {
	for _, old := range append([]string(nil), h.Keys()...) {
		if strings.EqualFold(old, k) {
			h.Delete(old)
		}
	}
	h.Set(k, v)
}

// Response is org.jsoup.Connection.Response.
type Response struct {
	*net.Response
	Method  string
	charset string
}

func (*Response) JavaClass() *Class { return jsoupResponseClass }

func (r *Response) text() string {
	if r.charset != "" {
		return text.DecodePage(r.Body, r.charset)
	}
	return r.Text()
}

func (r *Response) document() any {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	return parseDoc(r.text(), r.URL, strings.Contains(ct, "xml") && !strings.Contains(ct, "html"))
}

func jr(c *Call) *Response { return c.This.(*Response) }

var jsoupResponseClass = &Class{Name: "org.jsoup.Connection$Response", Methods: map[string]Method{
	"body":          func(c *Call) any { return jr(c).text() },
	"bodyAsBytes":   func(c *Call) any { return bytes.Clone(jr(c).Body) },
	"bodyStream":    func(c *Call) any { return NewInput(jr(c).Body) },
	"parse":         func(c *Call) any { return jr(c).document() },
	"statusCode":    func(c *Call) any { return jr(c).Status },
	"statusMessage": func(c *Call) any { return jr(c).Message },
	"contentType":   func(c *Call) any { return header(jr(c).Header, "Content-Type") },
	"charset": func(c *Call) any {
		if c.Len() > 0 {
			jr(c).charset = c.Str(0)
			return jr(c)
		}
		if s := jr(c).Charset(); s != "" {
			return s
		}
		return nil
	},
	"url":    func(c *Call) any { u, err := jre.ParseURL(nil, jr(c).URL); c.Check(err); return &URL{u} },
	"method": func(c *Call) any { return jr(c).Method },
	"header": func(c *Call) any {
		if v := jr(c).Header.Values(c.Str(0)); len(v) > 0 {
			return strings.Join(v, ", ")
		}
		return nil
	},
	"hasHeader":    func(c *Call) any { return len(jr(c).Header.Values(c.Str(0))) > 0 },
	"multiHeaders": func(c *Call) any { return multiHeader(jr(c).Header) },
	"headers": func(c *Call) any {
		m := jre.NewObject()
		for _, k := range headerNames(jr(c).Header) {
			m.Set(k, strings.Join(jr(c).Header[k], ", "))
		}
		return m
	},
	"cookies": func(c *Call) any {
		m := jre.NewObject()
		for _, v := range jr(c).Header.Values("Set-Cookie") {
			v, _, _ = strings.Cut(v, ";")
			if k, x, ok := strings.Cut(v, "="); ok && jre.Trim(k) != "" {
				m.Set(jre.Trim(k), jre.Trim(x))
			}
		}
		return m
	},
	"cookie": func(c *Call) any {
		for _, v := range jr(c).Header.Values("Set-Cookie") {
			v, _, _ = strings.Cut(v, ";")
			if k, x, ok := strings.Cut(v, "="); ok && jre.Trim(k) == c.Str(0) {
				return jre.Trim(x)
			}
		}
		return nil
	},
}}
