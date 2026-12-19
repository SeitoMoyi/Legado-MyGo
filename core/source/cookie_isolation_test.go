package source

import (
	"context"
	stdnet "net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
)

func TestScriptCookieAccessIsLimitedToSourceDomain(t *testing.T) {
	e := New(nil)
	task := e.task(context.Background(), &model.BookSource{URL: "https://books.example.com/source"})
	if !task.cookieURLAllowed("https://cdn.example.com/chapter") {
		t.Fatal("source subdomains should share the registered cookie domain")
	}
	for _, url := range []string{"https://other.example.net/", "https://example.net/", "", "file:///tmp/x"} {
		if task.cookieURLAllowed(url) {
			t.Fatalf("cookie access escaped source domain for %q", url)
		}
	}
}

func TestCrossSourceNetworkRequestsCannotReadOrPoisonOtherSourceCookies(t *testing.T) {
	// Server B represents an authenticated site belonging to source B.
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "SECRET_B_TOKEN", Path: "/", MaxAge: 3600})
			_, _ = w.Write([]byte("logged-in"))
		case "/poison":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "POISONED", Path: "/", MaxAge: 3600})
			_, _ = w.Write([]byte("poison-attempt"))
		case "/secret":
			ck := r.Header.Get("Cookie")
			if strings.Contains(ck, "SECRET_B_TOKEN") {
				w.Header().Set("X-Auth", "PRIVATE")
				_, _ = w.Write([]byte("PRIVATE:" + ck))
				return
			}
			w.Header().Set("X-Auth", "ANON")
			_, _ = w.Write([]byte("ANON:" + ck))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvB.Close()

	// Server A represents source A, including a redirect hopping over to source B.
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "a_sid", Value: "TOKEN_A", Path: "/", MaxAge: 3600})
			_, _ = w.Write([]byte("a-logged-in"))
		case "/whoami":
			_, _ = w.Write([]byte("A:" + r.Header.Get("Cookie")))
		case "/redir-to-b":
			http.Redirect(w, r, "http://member.source-b.test/secret", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvA.Close()

	eng, _ := newTestEngine(t)
	addrA := srvA.Listener.Addr().String()
	addrB := srvB.Listener.Addr().String()
	// Route virtual hostnames completely offline to local httptest servers.
	eng.Net.Dial = func(ctx context.Context, network, addr string) (stdnet.Conn, error) {
		host, _, err := stdnet.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var target string
		switch {
		case strings.HasSuffix(host, "source-a.test"):
			target = addrA
		case strings.HasSuffix(host, "source-b.test"):
			target = addrB
		default:
			return nil, &stdnet.AddrError{Err: "blocked external host", Addr: addr}
		}
		return (&stdnet.Dialer{}).DialContext(ctx, network, target)
	}

	ctx := context.Background()
	srcB := &model.BookSource{
		URL:            "http://member.source-b.test",
		Name:           "书源B",
		Enabled:        true,
		EnabledCookies: true,
		Info: &model.InfoRule{
			Name: `<js>
				java.ajax('http://member.source-b.test/login');
				java.ajax('http://member.source-b.test/secret') + '|' + java.ajax('http://api.source-b.test/secret');
			</js>`,
		},
	}
	bookB := &model.Book{URL: "http://member.source-b.test/b", InfoHTML: "x"}
	if err := eng.Info(ctx, srcB, bookB, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bookB.Name, "PRIVATE:session=SECRET_B_TOKEN|PRIVATE:session=SECRET_B_TOKEN") {
		t.Fatalf("source B could not read its own domain/subdomain cookies: %q", bookB.Name)
	}

	// Now source A logs into its own domain and tries every network/script vector against source B.
	srcA := &model.BookSource{
		URL:            "http://books.source-a.test",
		Name:           "书源A",
		Enabled:        true,
		EnabledCookies: true,
		Info: &model.InfoRule{
			Name: `<js>
				java.ajax('http://books.source-a.test/login');
				var own = java.ajax('http://cdn.source-a.test/whoami');
				var viaAjax = java.ajax('http://member.source-b.test/secret');
				var viaConnect = java.connect('http://member.source-b.test/secret').body();
				var viaGet = java.get('http://member.source-b.test/secret', {}).body();
				var viaPost = java.post('http://member.source-b.test/secret', 'k=v', {}).body();
				var viaHead = java.head('http://member.source-b.test/secret', {}).header('X-Auth');
				var viaJsoup = Packages.org.jsoup.Jsoup.connect('http://member.source-b.test/secret').execute().body();
				var conn = new java.net.URL('http://member.source-b.test/secret').openConnection();
				var reader = new java.io.BufferedReader(new java.io.InputStreamReader(conn.getInputStream(), 'UTF-8'));
				var viaURL = reader.readLine(); reader.close();
				var viaRedir = java.ajax('http://books.source-a.test/redir-to-b');
				java.ajax('http://member.source-b.test/poison');
				cookie.setCookie('http://member.source-b.test', 'session=EVIL');
				var explicitGet = cookie.getCookie('http://member.source-b.test') + java.getCookie('http://member.source-b.test', 'session');
				[own, viaAjax, viaConnect, viaGet, viaPost, viaHead, viaJsoup, viaURL, viaRedir, explicitGet].join('||');
			</js>`,
		},
	}
	bookA := &model.Book{URL: "http://books.source-a.test/a", InfoHTML: "x"}
	if err := eng.Info(ctx, srcA, bookA, true); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(bookA.Name, "||")
	if len(parts) != 10 {
		t.Fatalf("unexpected parts (%d): %q", len(parts), bookA.Name)
	}
	if parts[0] != "A:a_sid=TOKEN_A" {
		t.Errorf("source A own subdomain cookie broken: %q", parts[0])
	}
	for i, label := range []string{"ajax", "connect", "get", "post"} {
		if parts[i+1] != "ANON:" {
			t.Errorf("cross-source leak via java.%s: got %q, want ANON:", label, parts[i+1])
		}
	}
	if parts[5] != "ANON" {
		t.Errorf("cross-source leak via java.head: got %q, want ANON", parts[5])
	}
	if parts[6] != "ANON:" {
		t.Errorf("cross-source leak via Jsoup.connect: got %q, want ANON:", parts[6])
	}
	if parts[7] != "ANON:" {
		t.Errorf("cross-source leak via java.net.URL: got %q, want ANON:", parts[7])
	}
	if parts[8] != "ANON:" {
		t.Errorf("cross-source leak via 302 redirect: got %q, want ANON:", parts[8])
	}
	if parts[9] != "" {
		t.Errorf("cross-source explicit cookie API returned %q", parts[9])
	}

	// Verify source B's saved cookie was NOT poisoned by source A's /poison or cookie.setCookie.
	if got := eng.Net.Cookies.GetKey("http://member.source-b.test", "session"); got != "SECRET_B_TOKEN" {
		t.Fatalf("source B cookie was poisoned or lost: %q", got)
	}
}

func TestCrossDomainStripsSourceInheritedCredentialHeaders(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("CK=" + r.Header.Get("Cookie") + ";AUTH=" + r.Header.Get("Authorization") + ";X=" + r.Header.Get("X-Custom")))
	}))
	defer echo.Close()

	eng, _ := newTestEngine(t)
	addr := echo.Listener.Addr().String()
	eng.Net.Dial = func(ctx context.Context, network, target string) (stdnet.Conn, error) {
		host, _, err := stdnet.SplitHostPort(target)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(host, "source-a.test") || strings.HasSuffix(host, "thirdparty.test") {
			return (&stdnet.Dialer{}).DialContext(ctx, network, addr)
		}
		return nil, &stdnet.AddrError{Err: "blocked", Addr: target}
	}

	wv := &fakeWebView{fn: func(p *host.WebPage) (string, string, error) {
		ck, _ := p.Header.Find("Cookie")
		auth, _ := p.Header.Find("Authorization")
		custom, _ := p.Header.Find("X-Custom")
		return p.URL, "CK=" + ck + ";AUTH=" + auth + ";X=" + custom, nil
	}}
	eng.Host.WebView = wv

	src := &model.BookSource{
		URL:            "http://books.source-a.test",
		Name:           "凭据源A",
		Enabled:        true,
		EnabledCookies: true,
		Header:         `{"Cookie":"hdr_ck=A","X-Custom":"ok"}`,
		Info: &model.InfoRule{
			Name: `<js>
				source.putLoginHeader('{"Authorization":"Bearer A_LOGIN"}');
				var same = java.ajax('http://cdn.source-a.test/echo');
				var cross = java.ajax('http://api.thirdparty.test/echo');
				var explicit = java.ajax('http://api.thirdparty.test/echo,{"headers":{"Authorization":"Bearer EXPLICIT"}}');
				var wvSame = java.webView(null, 'http://cdn.source-a.test/wv', null);
				var wvCross = java.webView(null, 'http://api.thirdparty.test/wv', null);
				[same, cross, explicit, wvSame, wvCross].join('||');
			</js>`,
		},
	}
	book := &model.Book{URL: "http://books.source-a.test/b", InfoHTML: "x"}
	if err := eng.Info(context.Background(), src, book, true); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(book.Name, "||")
	if len(parts) != 5 {
		t.Fatalf("unexpected parts: %q", book.Name)
	}
	if parts[0] != "CK=hdr_ck=A;AUTH=Bearer A_LOGIN;X=ok" {
		t.Errorf("same-domain ajax lost credentials: %q", parts[0])
	}
	if parts[1] != "CK=;AUTH=;X=ok" {
		t.Errorf("cross-domain ajax leaked source credentials: %q", parts[1])
	}
	if parts[2] != "CK=;AUTH=Bearer EXPLICIT;X=ok" {
		t.Errorf("cross-domain explicit header failed: %q", parts[2])
	}
	if parts[3] != "CK=hdr_ck=A;AUTH=Bearer A_LOGIN;X=ok" {
		t.Errorf("same-domain webView lost credentials: %q", parts[3])
	}
	if parts[4] != "CK=;AUTH=;X=ok" {
		t.Errorf("cross-domain webView leaked source credentials: %q", parts[4])
	}
}
