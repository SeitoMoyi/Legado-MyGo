package net

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/internal/testserver"
)

func newOfflineClient() *Client {
	c := New(nil)
	c.Dial = testserver.LocalOnlyDialer
	return c
}

func TestLocalOnlyDialerBlocksExternalHosts(t *testing.T) {
	c := newOfflineClient()
	_, err := c.Do(context.Background(), &Request{URL: "http://example.com/"})
	if err == nil || !strings.Contains(err.Error(), "测试禁止访问外部地址") {
		t.Fatalf("expected external host block, got: %v", err)
	}
}

func TestHTTPFeaturesGzipRedirectRetryAndBadCert(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	c := newOfflineClient()
	ctx := context.Background()

	// Gzip decompression.
	res, err := c.Do(ctx, &Request{URL: srv.URL + "/gzip/page"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text(), "压缩页面") {
		t.Errorf("gzip body = %q", res.Text())
	}

	// Redirect followed and recorded; NoRedirect stops at 302.
	res, err = c.Do(ctx, &Request{URL: srv.URL + "/redirect/to-book"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Redirected != 302 || !strings.HasSuffix(res.URL, "/book/1") {
		t.Errorf("redirect = status %d, url %s", res.Redirected, res.URL)
	}
	noRedir, err := c.Do(ctx, &Request{URL: srv.URL + "/redirect/to-book", NoRedirect: true})
	if err != nil || noRedir.Status != 302 {
		t.Fatalf("NoRedirect = %v, %v", noRedir, err)
	}

	// Retry recovers on flaky 503 endpoint.
	flaky, err := c.Do(ctx, &Request{URL: srv.URL + "/flaky", Retry: 3})
	if err != nil || !flaky.OK() || flaky.Text() != "ok-after-retry" {
		t.Fatalf("flaky retry = %+v, %v", flaky, err)
	}
	if srv.Count("/flaky") != 3 {
		t.Errorf("flaky hits = %d, want 3", srv.Count("/flaky"))
	}

	// Self-signed TLS certificate is rejected by default, allowed with AllowBadCert.
	tlsSrv := testserver.StartTLS()
	defer tlsSrv.Close()
	_, err = c.Do(ctx, &Request{URL: tlsSrv.URL + "/echo"})
	if !errors.Is(err, ErrCertificate) {
		t.Fatalf("expected ErrCertificate, got %v", err)
	}
	okRes, err := c.Do(ctx, &Request{URL: tlsSrv.URL + "/echo", AllowBadCert: true})
	if err != nil || !okRes.OK() {
		t.Fatalf("AllowBadCert failed: %v, %v", okRes, err)
	}
}

func TestCookieJarSwitchAndOperations(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	c := newOfflineClient()
	ctx := context.Background()

	// UseCookies=false neither stores nor sends jar cookies.
	if _, err := c.Do(ctx, &Request{URL: srv.URL + "/cookies/set", UseCookies: false}); err != nil {
		t.Fatal(err)
	}
	if got := c.Cookies.Get(srv.URL); got != "" {
		t.Fatalf("cookie jar populated when disabled: %q", got)
	}

	// UseCookies=true stores both session and persistent cookies and sends them back.
	if _, err := c.Do(ctx, &Request{URL: srv.URL + "/cookies/set", UseCookies: true}); err != nil {
		t.Fatal(err)
	}
	if c.Cookies.GetKey(srv.URL, "sid") != "sess123" || c.Cookies.GetKey(srv.URL, "pref") != "dark" {
		t.Fatalf("stored cookies = %q", c.Cookies.Get(srv.URL))
	}
	checkOff, _ := c.Do(ctx, &Request{URL: srv.URL + "/cookies/check", UseCookies: false})
	if checkOff.Text() != "" {
		t.Errorf("jar cookies sent when UseCookies=false: %q", checkOff.Text())
	}
	checkOn, _ := c.Do(ctx, &Request{URL: srv.URL + "/cookies/check", UseCookies: true})
	if !strings.Contains(checkOn.Text(), "sid=sess123") || !strings.Contains(checkOn.Text(), "pref=dark") {
		t.Errorf("jar cookies not sent when UseCookies=true: %q", checkOn.Text())
	}

	// Direct cookie APIs (ported from ScriptBridgeTests).
	c.Cookies.Set("https://www.sub.example.com/a", "a=1; b=2; empty=")
	if c.Cookies.GetKey("https://api.sub.example.com/b", "b") != "2" {
		t.Errorf("subdomain cookie sharing failed: %q", c.Cookies.Get("https://api.sub.example.com/b"))
	}
	c.Cookies.Replace("https://www.sub.example.com/a", "b=3; d=4")
	if c.Cookies.GetKey("https://www.sub.example.com/a", "b") != "3" || c.Cookies.GetKey("https://www.sub.example.com/a", "d") != "4" {
		t.Errorf("replace failed: %q", c.Cookies.Get("https://www.sub.example.com/a"))
	}
	c.Cookies.Remove("https://www.sub.example.com/a")
	if c.Cookies.Get("https://www.sub.example.com/a") != "" {
		t.Errorf("remove failed")
	}

	// CookieDomain confines CookieJar reads and Set-Cookie writes to matching registered domain.
	c.Cookies.Remove(srv.URL)
	c.Cookies.Set(srv.URL, "sid=secret")
	crossCheck, err := c.Do(ctx, &Request{URL: srv.URL + "/cookies/check", UseCookies: true, CookieDomain: "https://other.example.net"})
	if err != nil {
		t.Fatal(err)
	}
	if crossCheck.Text() != "" {
		t.Errorf("CookieDomain failed to block jar read: %q", crossCheck.Text())
	}
	if _, err := c.Do(ctx, &Request{URL: srv.URL + "/cookies/set", UseCookies: true, CookieDomain: "https://other.example.net"}); err != nil {
		t.Fatal(err)
	}
	if c.Cookies.GetKey(srv.URL, "sid") != "secret" || c.Cookies.GetKey(srv.URL, "pref") != "" {
		t.Errorf("CookieDomain failed to block jar write: %q", c.Cookies.Get(srv.URL))
	}
}

func TestLimiterConcurrentRate(t *testing.T) {
	l := NewLimiter()
	ctx := context.Background()

	// Serial interval: "80" ms between starts.
	t0 := time.Now()
	r1, err := l.Acquire(ctx, "serial", "80")
	if err != nil {
		t.Fatal(err)
	}
	r1()
	r2, err := l.Acquire(ctx, "serial", "80")
	if err != nil {
		t.Fatal(err)
	}
	r2()
	if d := time.Since(t0); d < 70*time.Millisecond {
		t.Errorf("serial rate did not wait: %v", d)
	}

	// Windowed rate: "1/100" (note: Android allows count <= n before waiting).
	t1 := time.Now()
	for i := 0; i < 3; i++ {
		rel, err := l.Acquire(ctx, "win", "1/100")
		if err != nil {
			t.Fatal(err)
		}
		rel()
	}
	if d := time.Since(t1); d < 85*time.Millisecond {
		t.Errorf("windowed rate did not wait: %v", d)
	}

	// Cancellation while waiting returns promptly.
	cctx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	rHold, _ := l.Acquire(ctx, "cancel-key", "5000")
	defer rHold()
	if _, err := l.Acquire(cctx, "cancel-key", "5000"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected DeadlineExceeded, got %v", err)
	}
}

func TestProxyParsingAndHeaderDefaults(t *testing.T) {
	u, err := parseProxy("http://127.0.0.1:7890@user@pass")
	if err != nil || u.Scheme != "http" || u.Host != "127.0.0.1:7890" || u.User.Username() != "user" {
		t.Fatalf("http proxy = %v, %v", u, err)
	}
	if _, err := parseProxy("socks5://127.0.0.1:1080"); err != nil {
		t.Fatalf("socks5 proxy failed: %v", err)
	}
	if _, err := parseProxy("socks4://127.0.0.1:1080"); err == nil {
		t.Error("expected error for socks4 proxy")
	}

	c := newOfflineClient()
	h := &model.Strings{}
	h.Set("User-Agent", "null")
	hdr := c.header(&Request{Header: h})
	if ua, set := hdr["User-Agent"]; !set || len(ua) != 0 {
		t.Errorf("User-Agent=null should suppress header, got %v", hdr["User-Agent"])
	}
}
