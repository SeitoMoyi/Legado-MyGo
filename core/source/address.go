package source

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/rule"
	"legado-mygo/core/text"
)

var (
	pagePattern = jre.MustRegex(`<(.*?)>`)
	xmlType     = jre.MustRegex(`(application|text)/\w*\+?xml.*`)
)

// address is an address rule, "url,{options}", turned into a request.
type address struct {
	t       *task
	src     string // as written
	key     *string
	page    *int
	base    string
	data    model.RuleData
	chapter *model.Chapter

	rule            string // with scripts and page numbers filled in
	url             string
	plain           string // url without its query
	headers         *jre.Object
	explicitHeaders map[string]bool // lower-cased names set explicitly for this request
	kind            string          // "type" of the options; set means: give the bytes as hex
	post            bool
	body            string
	form            string
	query           string
	hasQuery        bool
	charset         string
	proxy           string
	retry           int
	webView         bool
	webJS           string
	delay           int64
}

type addressOption func(*address)

func withKey(key string) addressOption        { return func(a *address) { a.key = &key } }
func withPage(page int) addressOption         { return func(a *address) { a.page = &page } }
func withBase(s string) addressOption         { return func(a *address) { a.base = s } }
func withData(d model.RuleData) addressOption { return func(a *address) { a.data = d } }
func withChapter(c *model.Chapter) addressOption {
	return func(a *address) { a.chapter = c }
}

// withHeaders uses these instead of the headers of the source.
func withHeaders(h *model.Strings) addressOption {
	return func(a *address) {
		a.headers = object(h)
		a.explicitHeaders = map[string]bool{}
		for _, k := range h.Keys() {
			a.explicitHeaders[strings.ToLower(k)] = true
		}
	}
}

func object(h *model.Strings) *jre.Object {
	o := jre.NewObject()
	for _, k := range h.Keys() {
		v, _ := h.Get(k)
		o.Set(k, v)
	}
	return o
}

func (t *task) address(rule string, opts ...addressOption) (*address, error) {
	a := &address{t: t, src: rule}
	for _, o := range opts {
		o(a)
	}
	a.base, _ = text.SplitOption(a.base)
	if a.headers == nil {
		a.headers = object(sourceOf(t).headers(true))
	}
	if v, ok := a.headers.Get("proxy"); ok {
		a.proxy = toText(v)
		a.headers.Delete("proxy")
	}
	return a, a.build()
}

func (a *address) build() error {
	a.rule = a.src
	if err := a.runScripts(); err != nil {
		return err
	}
	if err := a.fill(); err != nil {
		return err
	}
	return a.parse()
}

// runScripts runs "@js:" and "<js>" parts; "@result" in the text between them
// is what came before.
func (a *address) runScripts() error {
	s, result, start := a.rule, a.rule, 0
	text := func(from, to int) {
		if x := jre.Trim(s[from:to]); x != "" {
			result = strings.ReplaceAll(x, "@result", result)
		}
	}
	var fail error
	_ = jsPattern.Each(s, func(m *jre.Match) bool {
		if m.Start > start {
			text(start, m.Start)
		}
		v, err := a.evalJS(jsOf(m), result)
		if err != nil {
			fail = err
			return false
		}
		result = toText(orNull(v))
		start = m.End
		return true
	})
	if fail != nil {
		return fail
	}
	if start < len(s) {
		text(start, len(s))
	}
	a.rule = result
	return nil
}

func orNull(v any) any {
	if v == nil {
		return "null"
	}
	return v
}

// fill replaces {{script}} and <first page,other pages>.
func (a *address) fill() error {
	if strings.Contains(a.rule, "{{") && strings.Contains(a.rule, "}}") {
		s, err := rule.ReplaceBetween(a.rule, "{{", "}}", func(code string) (string, error) {
			v, err := a.evalJS(code, nil)
			if err != nil || v == nil {
				return "", err
			}
			return evalText(v), nil
		})
		if err != nil {
			return err
		}
		if s != "" {
			a.rule = s
		}
	}
	if a.page == nil {
		return nil
	}
	ms, err := pagePattern.FindAll(a.rule)
	if err != nil {
		return err
	}
	for _, m := range ms {
		l := strings.Split(m.Group(1), ",")
		i := len(l) - 1
		if *a.page < len(l) {
			i = *a.page - 1
		}
		if i < 0 {
			return fmt.Errorf("页数 %d 有误", *a.page)
		}
		a.rule = strings.ReplaceAll(a.rule, m.Group(0), jre.Trim(l[i]))
	}
	return nil
}

func (a *address) parse() error {
	link, option := text.SplitOption(a.rule)
	a.url = text.AbsURL(a.base, link)
	if b := text.BaseURL(a.url); b != "" {
		a.base = b
	}
	if option != "" {
		if err := a.options(option); err != nil {
			return err
		}
	}
	a.plain, a.query, a.hasQuery, a.form = a.url, "", false, ""
	if !a.post {
		if u, q, ok := strings.Cut(a.url, "?"); ok {
			s, err := encodeParams(q, a.charset, true)
			if err != nil {
				return err
			}
			a.plain, a.query, a.hasQuery = u, s, true
		}
		return nil
	}
	if a.body != "" && !text.IsJSON(a.body) && !text.IsXML(a.body) && a.header("Content-Type") == "" {
		s, err := encodeParams(a.body, a.charset, false)
		if err != nil {
			return err
		}
		a.form = s
	}
	return nil
}

// options reads the JSON behind the address. A field of the wrong kind is
// skipped; text that is not JSON at all is ignored, as on Android.
func (a *address) options(s string) error {
	v, err := jre.ParseStrictJSON(s)
	if err != nil {
		if v, err = jre.ParseJSON(s); err == nil {
			a.t.log("链接参数 JSON 格式不规范，请改为规范格式")
		}
	}
	o, ok := v.(*jre.Object)
	if err != nil || !ok {
		return nil
	}
	str := func(k string) string {
		switch x, _ := o.Get(k); x.(type) {
		case nil, *jre.Object, []any:
			return ""
		default:
			return toText(x)
		}
	}
	if strings.EqualFold(str("method"), "POST") {
		a.post = true
	}
	h, _ := o.Get("headers")
	if s, ok := h.(string); ok {
		h, _ = jre.ParseJSON(s)
	}
	if m, ok := h.(*jre.Object); ok {
		if a.explicitHeaders == nil {
			a.explicitHeaders = map[string]bool{}
		}
		for _, k := range m.Keys() {
			v, _ := m.Get(k)
			a.headers.Set(k, toText(orNull(v)))
			a.explicitHeaders[strings.ToLower(k)] = true
		}
	}
	switch b, _ := o.Get("body"); b := b.(type) {
	case nil:
	case string:
		a.body = b
	default:
		a.body = jre.JSON(b)
	}
	a.kind, a.charset, a.webJS = str("type"), str("charset"), str("webJs")
	a.retry, _ = strconv.Atoi(str("retry"))
	a.delay, _ = strconv.ParseInt(str("webViewDelayTime"), 10, 64)
	a.delay = max(a.delay, 0)
	switch w, _ := o.Get("webView"); w {
	case nil, "", false, "false":
	default:
		a.webView = true
	}
	if js := str("js"); js != "" {
		v, err := a.evalJS(js, a.url)
		if err != nil {
			return err
		}
		if v != nil {
			a.url = toText(v)
		}
	}
	return nil
}

func (a *address) header(k string) string {
	v, _ := a.headers.Get(k)
	if v == nil {
		return ""
	}
	return toText(v)
}

// encodeParams escapes a query or a form that is not yet escaped.
func encodeParams(s, charset string, query bool) (string, error) {
	cs, escape := text.UTF8, charset == "escape"
	if charset != "" && !escape {
		var err error
		if cs, err = text.LookupCharset(charset); err != nil {
			return "", err
		}
	}
	if query && !escape {
		if text.QueryEncoded(s) {
			return s, nil
		}
		return text.QueryEncode(s, cs), nil
	}
	enc := func(v string) string {
		switch {
		case charset == "" && text.FormEncoded(v):
			return v
		case escape:
			return text.Escape(v)
		}
		return text.URLEncode(v, cs)
	}
	var b strings.Builder
	for _, p := range strings.Split(s, "&") {
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		k, v, ok := strings.Cut(p, "=")
		b.WriteString(enc(k))
		if ok {
			b.WriteByte('=')
			b.WriteString(enc(v))
		}
	}
	return b.String(), nil
}

func (a *address) evalJS(code string, result any) (any, error) {
	vars := map[string]any{
		"java": a, "cookie": cookies{a.t}, "cache": cache{a.t}, "source": sourceOf(a.t), "result": result,
		"baseUrl": a.base, "page": nil, "key": nil, "speakText": nil, "speakSpeed": nil, "book": nil,
	}
	if a.page != nil {
		vars["page"] = *a.page
	}
	if a.key != nil {
		vars["key"] = *a.key
	}
	if b, ok := a.data.(*model.Book); ok {
		vars["book"] = bookOf(a.t, b)
	}
	return a.t.eval(code, vars)
}

func (a *address) put(key, value string) {
	if a.chapter != nil {
		a.chapter.PutVariable(key, &value)
	} else if a.data != nil {
		a.data.PutVariable(key, &value)
	}
}

func (a *address) get(key string) string {
	if b, ok := a.data.(*model.Book); ok && key == "bookName" {
		return b.Name
	}
	if a.chapter != nil {
		if key == "title" {
			return a.chapter.Title
		}
		if v := a.chapter.Variable(key); v != "" {
			return v
		}
	}
	if a.data != nil {
		return a.data.Variable(key)
	}
	return ""
}

const (
	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json; charset=UTF-8"
)

func isCredentialHeader(k string) bool {
	return strings.EqualFold(k, "Cookie") ||
		strings.EqualFold(k, "Authorization") ||
		strings.EqualFold(k, "Proxy-Authorization")
}

func (a *address) request() (*net.Request, error) {
	q := &net.Request{Method: "GET", URL: a.plain, Proxy: a.proxy, Retry: a.retry, UseCookies: a.t.src.EnabledCookies}
	q.Header = &model.Strings{}
	sameDomain := a.t.cookieURLAllowed(a.plain)
	for _, k := range a.headers.Keys() {
		if !sameDomain && isCredentialHeader(k) && !a.explicitHeaders[strings.ToLower(k)] {
			continue
		}
		q.Header.Set(k, a.header(k))
	}
	// Cookies that the user or a script saved go with every request to the
	// source's own registered domain, whether or not the source keeps those
	// it receives. Cross-domain requests must not read another source's cookies
	// nor leak source-inherited credentials to third-party domains.
	if sameDomain {
		if c := net.MergeCookies(a.t.e.Net.Cookies.Get(a.domain()), a.header("Cookie")); c != "" {
			q.Header.Set("Cookie", c)
		}
	}
	if !a.post {
		if a.hasQuery {
			q.URL += "?" + strings.ReplaceAll(a.query, "#", "%23")
		}
		return q, nil
	}
	q.Method = "POST"
	ct := a.header("Content-Type")
	switch {
	case a.form != "" || jre.IsBlank(a.body):
		q.Body, q.ContentType = []byte(a.form), formType
	case !jre.IsBlank(ct):
		cs := text.UTF8
		if _, name, ok := strings.Cut(strings.ToLower(ct), "charset="); ok {
			name, _, _ = strings.Cut(name, ";")
			c, err := text.LookupCharset(strings.Trim(name, `"' `))
			if err != nil {
				return nil, err
			}
			cs = c
		} else {
			ct += "; charset=utf-8"
		}
		q.Body, q.ContentType = cs.Encode(a.body), ct
	default:
		q.Body, q.ContentType = []byte(a.body), jsonType
	}
	return q, nil
}

// domain decides whose cookies are sent: those of the source, not of the page.
func (a *address) domain() string {
	if a.t.src.URL != "" {
		return a.t.src.URL
	}
	return a.url
}

func (a *address) do() (*net.Response, error) {
	q, err := a.request()
	if err != nil {
		return nil, err
	}
	return a.t.fetch(q)
}

// bytes loads the address, which may be a data: address.
func (a *address) bytes() ([]byte, error) {
	if s, ok := text.DataURI(a.plain); ok {
		return text.Base64Decode(s)
	}
	r, err := a.do()
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

// response is StrResponse: a reply with its body as text.
type response struct {
	url  string
	body string
	res  *net.Response // nil when no request was made
}

// load gets the page. js and regex are for a web view, if the options ask for
// one.
func (a *address) load(js, regex string) (*response, error) {
	if a.kind != "" {
		b, err := a.bytes()
		if err != nil {
			return nil, err
		}
		return &response{url: a.url, body: fmt.Sprintf("%x", b)}, nil
	}
	if s, ok := text.DataURI(a.plain); ok {
		b, err := text.Base64Decode(s)
		if err != nil {
			return nil, err
		}
		return &response{url: a.url, body: text.DecodePage(b, "")}, nil
	}
	if a.webView {
		return a.loadWebView(js, regex)
	}
	r, err := a.do()
	if err != nil {
		return nil, err
	}
	body := r.Text()
	if xmlType.Matches(r.Header.Get("Content-Type")) {
		if _, ok := cutFold(jre.TrimSpace(body), "<?xml"); !ok {
			body = `<?xml version="1.0"?>` + body
		}
	}
	return &response{url: r.URL, body: body, res: r}, nil
}

func (a *address) loadWebView(js, regex string) (*response, error) {
	p := &host.WebPage{URL: a.url, JS: js, SourceRegex: regex, DelayMS: a.delay}
	if a.webJS != "" {
		p.JS = a.webJS
	}
	if a.post {
		r, err := a.do()
		if err != nil {
			return nil, err
		}
		p.URL, p.HTML = r.URL, r.Text()
	}
	return a.t.webPage(p, a.headers, a.explicitHeaders)
}

func (t *task) webPage(p *host.WebPage, headers *jre.Object, explicit map[string]bool) (*response, error) {
	v := t.e.Host.WebView
	if v == nil {
		return nil, fmt.Errorf("书源需要网页视图：%w", host.ErrUnavailable)
	}
	p.SourceKey = t.src.URL
	p.AllowBadCert = t.src.AllowBadCert
	p.Header = &model.Strings{}
	sameDomain := t.cookieURLAllowed(p.URL)
	for _, k := range headers.Keys() {
		if !sameDomain && isCredentialHeader(k) && !explicit[strings.ToLower(k)] {
			continue
		}
		x, _ := headers.Get(k)
		p.Header.Set(k, toText(orNull(x)))
	}
	var url, body string
	var err error
	t.idle(func() { url, body, err = v.Load(t.ctx, p) })
	if err != nil {
		return nil, err
	}
	return &response{url: url, body: body}, nil
}

// ErrLoginCheck marks a failure of loginCheckJs, which checks or refreshes a
// source's login before a page is read.
var ErrLoginCheck = errors.New("登录检查出错")

// LoginCheckError is a failure of loginCheckJs; a nil Err means the script did
// not return a response object.
type LoginCheckError struct{ Err error }

func (e *LoginCheckError) Error() string {
	if e.Err != nil {
		return "登录检查出错：" + e.Err.Error()
	}
	return "登录检查的 JS 应返回响应对象"
}
func (e *LoginCheckError) Unwrap() error {
	if e.Err != nil {
		return e.Err
	}
	return ErrLoginCheck
}
func (e *LoginCheckError) Is(target error) bool { return target == ErrLoginCheck }

// checked runs loginCheckJs, which may log in and ask again.
func (a *address) checked(r *response) (*response, error) {
	js := a.t.src.LoginCheckJS
	if jre.IsBlank(js) {
		return r, nil
	}
	v, err := a.evalJS(js, r)
	if err != nil {
		return nil, &LoginCheckError{Err: err}
	}
	out, ok := v.(*response)
	if !ok {
		return nil, &LoginCheckError{}
	}
	return out, nil
}

// open loads the first page of a step, with the login check.
func (a *address) open(js, regex string) (*response, error) {
	r, err := a.load(js, regex)
	if err != nil {
		return nil, err
	}
	if r, err = a.checked(r); err != nil {
		return nil, err
	}
	if r.redirected() != 0 {
		a.t.log("≡检测到重定向(%d)", r.redirected())
		a.t.log("┌重定向后地址")
		a.t.log("└%s", r.url)
	}
	return r, nil
}

func (r *response) redirected() int {
	if r.res == nil {
		return 0
	}
	return r.res.Redirected
}
