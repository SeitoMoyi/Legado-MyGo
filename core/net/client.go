package net

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// DefaultUserAgent is sent when a source sets none.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

const (
	connectTimeout = 15 * time.Second
	callTimeout    = 60 * time.Second
	maxRedirects   = 20
	maxBody        = 128 << 20
)

// Client is safe for use by several goroutines.
type Client struct {
	Cookies   *Cookies
	Limiter   *Limiter
	UserAgent string
	// Dial replaces the dialer, so that tests can keep the program off the
	// internet.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)

	mu         sync.Mutex
	transports map[transportKey]*http.Transport
}

type transportKey struct {
	proxy   string
	badCert bool
}

// New makes a client that keeps lasting cookies in store, which may be nil.
func New(store CookieStore) *Client {
	return &Client{Cookies: NewCookies(store), Limiter: NewLimiter(), UserAgent: DefaultUserAgent, transports: map[transportKey]*http.Transport{}}
}

// Request is one request with everything that decides how it is sent.
type Request struct {
	Method      string // "" is GET
	URL         string
	Header      *model.Strings
	Body        []byte
	ContentType string // goes before a Content-Type in Header
	Proxy       string // "http://host:port@user@password"
	Retry       int    // how often to ask again after a status that is not 2xx
	// MaxBytes caps the body after unpacking when positive. Zero keeps the
	// client's ordinary page limit.
	MaxBytes int64
	// UseCookies sends the stored cookies and saves the ones that come back.
	UseCookies bool
	// CookieDomain, when non-empty, confines CookieJar reads and writes (including
	// across redirects) to addresses sharing its registered domain.
	CookieDomain string
	NoRedirect   bool
	AllowBadCert bool
	Timeout      time.Duration
}

// Response is a reply that has been read to its end.
type Response struct {
	URL        string // after redirects
	Status     int
	Message    string
	Header     http.Header
	Body       []byte
	Redirected int // status of the last redirect, 0 for none
}

// OK says whether the status is 2xx.
func (r *Response) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Charset is the one the server declared, or "".
func (r *Response) Charset() string {
	_, p, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	c := strings.Trim(p["charset"], `"' `)
	if _, err := text.LookupCharset(c); c == "" || err != nil {
		return ""
	}
	return c
}

// Text decodes the body as a page.
func (r *Response) Text() string { return text.DecodePage(r.Body, r.Charset()) }

// Do sends a request and follows redirects. A status such as 404 is not an
// error.
func (c *Client) Do(ctx context.Context, q *Request) (*Response, error) {
	t := q.Timeout
	if t <= 0 {
		t = callTimeout
	}
	for i := 0; ; i++ {
		res, err := c.call(ctx, q, t)
		if err != nil || res.OK() || i >= q.Retry {
			return res, err
		}
	}
}

func (c *Client) call(ctx context.Context, q *Request, timeout time.Duration) (*Response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr, err := c.transport(q.Proxy, q.AllowBadCert)
	if err != nil {
		return nil, err
	}
	at, err := parseAddress(q.URL)
	if err != nil {
		return nil, err
	}
	method := strings.ToUpper(q.Method)
	if method == "" {
		method = http.MethodGet
	}
	head := c.header(q)
	body := q.Body
	redirected := 0
	for hop := 0; ; hop++ {
		useJar := q.UseCookies && cookieDomainAllowed(q.CookieDomain, at.String())
		res, err := c.once(ctx, tr, method, at, head, body, useJar, q.MaxBytes)
		if err != nil {
			return nil, explain(err, at, timeout)
		}
		res.Redirected = redirected
		loc := res.Header.Get("Location")
		if q.NoRedirect || loc == "" || !isRedirect(res.Status) {
			return res, nil
		}
		next, err := at.resolve(loc)
		if err != nil { // a link into an app, say: the reply itself is the answer
			return res, nil
		}
		if hop >= maxRedirects {
			return nil, &TooManyRedirectsError{URL: at.String()}
		}
		if method != http.MethodGet && method != http.MethodHead && res.Status != 307 && res.Status != 308 {
			method, body = http.MethodGet, nil
			head.Del("Content-Type")
		}
		if next.host != at.host || next.scheme != at.scheme {
			head.Del("Authorization")
		}
		if text.SubDomain(next.String()) != text.SubDomain(at.String()) {
			// Android sends them on; another site has no business with them.
			head.Del("Cookie")
		}
		at, redirected = next, res.Status
	}
}

func cookieDomainAllowed(cookieDomain, targetURL string) bool {
	if strings.TrimSpace(cookieDomain) == "" {
		return true
	}
	srcDom := text.SubDomain(cookieDomain)
	dstDom := text.SubDomain(targetURL)
	return srcDom != "" && strings.EqualFold(srcDom, dstDom)
}

func isRedirect(status int) bool {
	switch status {
	case 300, 301, 302, 303, 307, 308:
		return true
	}
	return false
}

func (c *Client) header(q *Request) http.Header {
	h := http.Header{}
	for _, k := range q.Header.Keys() {
		v, _ := q.Header.Get(k)
		h.Add(strings.TrimSpace(k), strings.Map(func(r rune) rune {
			if r < 0x20 && r != '\t' || r == 0x7f {
				return -1
			}
			return r
		}, v))
	}
	switch h.Get("User-Agent") {
	case "":
		if _, set := h["User-Agent"]; !set {
			h.Set("User-Agent", c.UserAgent)
		}
	case "null":
		h["User-Agent"] = nil
	}
	if q.ContentType != "" {
		h.Set("Content-Type", q.ContentType)
	}
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-cache")
	}
	return h
}

func (c *Client) once(ctx context.Context, tr *http.Transport, method string, at *address, head http.Header, body []byte, jar bool, maxBytes int64) (*Response, error) {
	h := head.Clone()
	host := h.Get("Host")
	h.Del("Host")
	if ua, set := h["User-Agent"]; set && len(ua) == 0 {
		h["User-Agent"] = []string{""} // net/http reads this as "send none"
	}
	if jar {
		if v := MergeCookies(h.Get("Cookie"), c.Cookies.Get(at.String())); v != "" {
			h.Set("Cookie", v)
		}
	}
	unpack := h.Get("Accept-Encoding") == "" && h.Get("Range") == ""
	if unpack {
		h.Set("Accept-Encoding", "gzip, deflate")
	}
	var r io.Reader
	if body != nil || method == http.MethodPost || method == http.MethodPut {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://x/", r)
	if err != nil {
		return nil, err
	}
	req.URL, req.Header = at.url(false), h
	if at.scheme == "http" && tr.Proxy != nil {
		if p, err := tr.Proxy(req); err == nil && p != nil && p.Scheme != "socks5" {
			req.URL = at.url(true)
		}
	}
	req.Host = at.host
	if host != "" {
		req.Host = host
	}
	if at.user != "" && h.Get("Authorization") == "" {
		u, p, _ := strings.Cut(at.user, ":")
		req.SetBasicAuth(u, p)
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	out := &Response{URL: at.String(), Status: res.StatusCode, Header: res.Header,
		Message: strings.TrimSpace(strings.TrimPrefix(res.Status, fmt.Sprint(res.StatusCode)))}
	if jar {
		c.Cookies.receive(at, res.Header)
	}
	if out.Body, err = readBody(res, unpack, maxBytes); err != nil {
		return nil, err
	}
	return out, nil
}

func readBody(res *http.Response, unpack bool, maxBytes int64) ([]byte, error) {
	limit := int64(maxBody)
	if maxBytes > 0 && maxBytes < limit {
		limit = maxBytes
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if unpack && len(raw) > 0 {
		var z io.Reader
		switch strings.ToLower(res.Header.Get("Content-Encoding")) {
		case "gzip", "x-gzip":
			if z, err = gzip.NewReader(bytes.NewReader(raw)); err != nil {
				return nil, fmt.Errorf("解压网页失败：%w", err)
			}
		case "deflate":
			if z, err = zlib.NewReader(bytes.NewReader(raw)); err != nil {
				z = flate.NewReader(bytes.NewReader(raw))
			}
		}
		if z != nil {
			if raw, err = io.ReadAll(io.LimitReader(z, limit+1)); err != nil && len(raw) == 0 {
				return nil, fmt.Errorf("解压网页失败：%w", err)
			}
			res.Header.Del("Content-Encoding")
			res.Header.Del("Content-Length")
		}
	}
	if int64(len(raw)) > limit {
		return nil, &BodyTooLargeError{Limit: limit, Page: limit >= maxBody}
	}
	return raw, nil
}

// ErrCertificate is wrapped by errors about a certificate that does not check
// out; the user may then allow it for that source.
var ErrCertificate = errors.New("服务器证书不可信")

func explain(err error, at *address, timeout time.Duration) error {
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	if errors.As(err, &unknown) || errors.As(err, &host) || errors.As(err, &invalid) || errors.As(err, &verify) {
		return fmt.Errorf("%w（%s）：%w", ErrCertificate, at.host, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("访问 %s 超时（%v）：%w", at.host, timeout, err)
	}
	return fmt.Errorf("访问 %s 失败：%w", at.host, err)
}

// BodyTooLargeError says a response body went over Limit bytes.
type BodyTooLargeError struct {
	Limit int64
	Page  bool // the ordinary page limit rather than a custom MaxBytes
}

func (e *BodyTooLargeError) Error() string {
	if e.Page {
		return fmt.Sprintf("网页超过 %d MB", e.Limit>>20)
	}
	if e.Limit < 1<<20 {
		return fmt.Sprintf("响应超过 %d 字节", e.Limit)
	}
	return fmt.Sprintf("响应超过 %d MB", e.Limit>>20)
}

var proxyPattern = regexp.MustCompile(`(http|socks4|socks5)://(.*):(\d{2,5})(@.*@.*)?`)

var (
	// ErrBadProxy is returned for a proxy address that cannot be parsed.
	ErrBadProxy = errors.New("代理写法有误，应为 http://地址:端口 或 socks5://地址:端口")
	// ErrProxySocks4 is returned for a socks4:// proxy address.
	ErrProxySocks4 = errors.New("不支持 socks4 代理，请用 socks5")
)

func parseProxy(s string) (*url.URL, error) {
	m := proxyPattern.FindStringSubmatch(s)
	if m == nil {
		return nil, ErrBadProxy
	}
	if m[1] == "socks4" {
		return nil, ErrProxySocks4
	}
	u := &url.URL{Scheme: m[1], Host: net.JoinHostPort(strings.Trim(m[2], "[]"), m[3])}
	if l := strings.Split(m[4], "@"); len(l) >= 3 {
		u.User = url.UserPassword(l[1], l[2])
	}
	return u, nil
}

func (c *Client) transport(proxy string, badCert bool) (*http.Transport, error) {
	key := transportKey{proxy, badCert}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.transports[key]; t != nil {
		return t, nil
	}
	dial := c.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	}
	t := &http.Transport{
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: callTimeout,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: badCert}, // only when the user allowed it for this source
	}
	if proxy != "" {
		u, err := parseProxy(proxy)
		if err != nil {
			return nil, err
		}
		t.Proxy = http.ProxyURL(u)
	} else if c.Dial == nil {
		t.Proxy = http.ProxyFromEnvironment
	}
	c.transports[key] = t
	return t, nil
}
