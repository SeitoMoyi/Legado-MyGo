package source

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// formLogin is written like the sources in use: it never looks at whether the
// site took the password.
const formLogin = `var login = () => {
	var i = source.getLoginInfoMap();
	var res = java.post(baseUrl + "/auth", JSON.stringify({u: i.get("账号"), p: i.get("密码")}), {"Content-Type": "application/json"});
	source.putLoginHeader(JSON.stringify({Authorization: "Bearer " + res.body()}));
}`

const formUI = `[{"name":"账号","type":"text"},{"name":"密码","type":"password"},{"name":"发送验证码","type":"button","action":"source.put('sent', result.get('账号'))"}]`

func loginSite(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"p":"right"`) {
				http.Error(w, "wrong", http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "TOKEN")
		case "/scripted":
			if !strings.Contains(r.Header.Get("Cookie"), "sid=GOOD") {
				_, _ = io.WriteString(w, "<script>window.location.href='/my/login';</script>")
			}
		case "/profile":
			if !strings.Contains(r.Header.Get("Cookie"), "sid=GOOD") {
				http.Redirect(w, r, "/my/login", http.StatusFound)
				return
			}
			_, _ = io.WriteString(w, "profile")
		default:
			_, _ = io.WriteString(w, "page")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func data(kv ...string) *model.Strings {
	m := &model.Strings{}
	for i := 0; i < len(kv); i += 2 {
		m.Set(kv[i], kv[i+1])
	}
	return m
}

func TestLoginKindOf(t *testing.T) {
	for _, c := range []struct {
		url, ui string
		want    LoginKind
	}{
		{"", "", LoginNone},
		{"  ", " ", LoginNone},
		{"https://a.test/login", "", LoginWeb},
		{"https://a.test/login?x=(1)", "", LoginWeb},
		{"/login", "", LoginWeb},
		{"https://a.test/login", formUI, LoginForm},
		{formLogin, formUI, LoginForm},
		{formLogin, "", LoginForm},
		{"@js:login()", "", LoginForm},
		{"<js>login()</js>", "", LoginForm},
	} {
		if got := LoginKindOf(&model.BookSource{LoginURL: c.url, LoginUI: c.ui}); got != c.want {
			t.Errorf("%q, %q: got %v, want %v", c.url, c.ui, got, c.want)
		}
	}
}

func TestFormLogin(t *testing.T) {
	srv := loginSite(t)
	e, _ := newTestEngine(t)
	src := &model.BookSource{URL: srv.URL, Name: "站", LoginURL: formLogin, LoginUI: formUI, EnabledCookies: true}
	ctx := context.Background()
	header := func() string { h, _ := sourceOf(e.task(ctx, src)).loginHeader(); return h }

	fields, saved, err := e.LoginFields(src)
	if err != nil || len(fields) != 3 || fields[1].Type != "password" || saved.Len() != 0 {
		t.Fatalf("fields %+v, saved %v, err %v", fields, saved, err)
	}

	// A refused login is told, and leaves nothing behind.
	if err := e.Login(ctx, src, data("账号", "me", "密码", "bad")); !errors.Is(err, ErrLoginRejected) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, ok := e.Host.Secrets.Secret("userInfo_" + src.URL); ok || header() != "" || e.LoginSaved(src) {
		t.Fatal("a refused login was kept")
	}

	if err := e.Login(ctx, src, data("账号", "me", "密码", "right")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(header(), "Bearer TOKEN") || !e.LoginSaved(src) {
		t.Fatalf("header %q, saved %v", header(), e.LoginSaved(src))
	}

	// Nor does it spoil a login that works.
	if err := e.Login(ctx, src, data("账号", "me", "密码", "bad")); !errors.Is(err, ErrLoginRejected) {
		t.Fatalf("wrong password: %v", err)
	}
	_, saved, _ = e.LoginFields(src)
	if p, _ := saved.Get("密码"); p != "right" || !strings.Contains(header(), "TOKEN") || !e.LoginSaved(src) {
		t.Fatal("a refused login replaced the one that works")
	}

	// The password is in the key store only.
	if v, ok := e.Store.CacheGet("userInfo_" + src.URL); ok {
		t.Fatalf("login in the database: %q", v)
	}

	if err := e.LoginAction(ctx, src, fields[2].Action, data("账号", "me")); err != nil {
		t.Fatal(err)
	}
	if v := (sourceOf(e.task(ctx, src))).get("sent"); v != "me" {
		t.Fatalf("button got %q", v)
	}

	e.Net.Cookies.Set(src.URL, "a=1")
	if err := e.Logout(src); err != nil {
		t.Fatal(err)
	}
	_, saved, _ = e.LoginFields(src)
	if header() != "" || saved.Len() != 0 || e.LoginSaved(src) || e.Net.Cookies.Get(src.URL) != "" {
		t.Fatal("log-out left something behind")
	}
}

// java.connect, unlike java.post, gives the refusal to the script.
func TestRefusalThatTheScriptMissed(t *testing.T) {
	srv := loginSite(t)
	e, _ := newTestEngine(t)
	src := &model.BookSource{URL: srv.URL, LoginURL: `function login() {
		var r = java.connect(baseUrl + '/auth,{"method":"POST","body":"{}"}');
		source.putLoginHeader(JSON.stringify({Authorization: r.body()}));
	}`}
	err := e.Login(context.Background(), src, data("账号", "me"))
	if !errors.Is(err, ErrLoginRejected) || e.LoginSaved(src) {
		t.Fatalf("got %v", err)
	}
	if _, ok := e.Host.Secrets.Secret("loginHeader_" + src.URL); ok {
		t.Fatal("the refusal was kept as a token")
	}
}

func TestLoginScriptErrors(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	src := &model.BookSource{URL: "https://a.test", LoginUI: "[oops", LoginURL: "function login() { throw '账号被封' }"}
	if _, _, err := e.LoginFields(src); err == nil {
		t.Error("a broken loginUi was accepted")
	}
	if err := e.Login(ctx, src, data("a", "b")); err == nil || !strings.Contains(err.Error(), "账号被封") {
		t.Errorf("the script's own message was lost: %v", err)
	}
	src.LoginURL = "var x = 1"
	if err := e.Login(ctx, src, data("a", "b")); err == nil || e.LoginSaved(src) {
		t.Errorf("a source without login(): %v", err)
	}
}

func TestWebLoginCookies(t *testing.T) {
	srv := loginSite(t)
	path := filepath.Join(t.TempDir(), "a.db")
	open := func() (*Engine, *store.Store) {
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return New(db), db
	}
	ctx := context.Background()
	src := &model.BookSource{URL: srv.URL + "/", Name: "站", LoginURL: "/profile", EnabledCookies: true, Header: `{"User-Agent":"UA"}`}

	e, db := open()
	w, err := e.WebLogin(ctx, src)
	if err != nil || w.URL != srv.URL+"/profile" || w.UserAgent != "UA" {
		t.Fatalf("%+v, %v", w, err)
	}
	if _, err := e.SaveWebLogin(ctx, src, " ; x=", true); err == nil || e.LoginSaved(src) {
		t.Fatal("a page without cookies counted as a login")
	}
	if _, err := e.SaveWebLogin(ctx, src, "sid=ANON", false); !errors.Is(err, ErrNotLoggedIn) || e.LoginSaved(src) || e.Net.Cookies.Get(src.URL) != "" {
		t.Fatalf("cookies of a visitor counted as a login: %v", err)
	}
	if ok, err := e.SaveWebLogin(ctx, src, "sid=GOOD; theme=dark", false); err != nil || !ok {
		t.Fatalf("%v, %v", ok, err)
	}
	scripted := *src
	scripted.LoginURL = "/scripted"
	if _, err := e.SaveWebLogin(ctx, &scripted, "sid=ANON", false); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("a redirect by script went unseen: %v", err)
	}
	if _, err := e.SaveWebLogin(ctx, &scripted, "sid=GOOD; theme=dark", false); err != nil {
		t.Fatal(err)
	}
	// A second try that comes to nothing leaves the login as it was.
	if _, err := e.SaveWebLogin(ctx, src, "sid=ANON", false); !errors.Is(err, ErrNotLoggedIn) || !strings.Contains(e.Net.Cookies.Get(src.URL), "sid=GOOD") {
		t.Fatalf("a failed login replaced the one that works: %v", err)
	}
	if !e.LoginSaved(src) {
		t.Fatal("not marked")
	}
	_ = db.Close()

	// The program starts again.
	e, db = open()
	defer db.Close()
	if !e.LoginSaved(src) || !strings.Contains(e.Net.Cookies.Get(src.URL), "sid=GOOD") {
		t.Fatal("the login did not outlive the program")
	}
	if err := e.Logout(src); err != nil || e.LoginSaved(src) || e.Net.Cookies.Get(src.URL) != "" {
		t.Fatal("log-out left something behind")
	}

	// The user knows better, or the site is out of reach.
	if ok, err := e.SaveWebLogin(ctx, src, "sid=ODD", true); err != nil || ok || !e.LoginSaved(src) {
		t.Fatalf("forced: %v, %v", ok, err)
	}
	srv.Close()
	if ok, err := e.SaveWebLogin(ctx, src, "sid=GOOD", false); err != nil || ok || !strings.Contains(e.Net.Cookies.Get(src.URL), "GOOD") {
		t.Fatalf("offline: %v, %v", ok, err)
	}
}

func TestScriptedRedirect(t *testing.T) {
	for body, want := range map[string]string{
		"<meta http-equiv=\"Content-Type\" content=\"text/html\" />\n<script>\nwindow.location.href='/my/login';\n</script>": "/my/login",
		`<script>location.replace("https://a.test/signin")</script>`:                                                         "https://a.test/signin",
		`<script>top.location = '/login'</script>`:                                                                           "/login",
		`<META HTTP-EQUIV="refresh" CONTENT="0; URL=/login">`:                                                                "/login",
		`<h1>profile</h1>`: "",
		`<script>location.href='/login'</script>` + strings.Repeat("real page ", 300): "",
	} {
		if got := scriptedRedirect(body); got != want {
			t.Errorf("%.60q: got %q, want %q", body, got, want)
		}
	}
}

type forgetful struct{ host.MemorySecrets }

func (*forgetful) MemoryOnly() bool { return true }

// Where secrets do not outlive the program, the mark must not either.
func TestLoginMarkFollowsSecrets(t *testing.T) {
	srv := loginSite(t)
	e, _ := newTestEngine(t)
	e.Host.Secrets = &forgetful{}
	src := &model.BookSource{URL: srv.URL, LoginURL: formLogin, LoginUI: formUI}
	if err := e.Login(context.Background(), src, data("账号", "me", "密码", "right")); err != nil {
		t.Fatal(err)
	}
	if !e.LoginSaved(src) {
		t.Error("not marked")
	}
	if New(e.Store).LoginSaved(src) {
		t.Error("the mark outlived the secrets")
	}
}

func TestSaveWebLoginAntiBotAndSlowCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cf-header":
			w.Header().Set("cf-mitigated", "challenge")
			http.Error(w, "challenge", http.StatusForbidden)
		case "/cf-body":
			w.Header().Set("Server", "cloudflare")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html><title>Just a moment...</title></html>"))
		case "/plain-403":
			http.Error(w, "forbidden", http.StatusForbidden)
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
			_, _ = w.Write([]byte("<h1>profile</h1>"))
		}
	}))
	defer srv.Close()

	e, _ := newTestEngine(t)
	ctx := context.Background()

	for _, p := range []string{"/cf-header", "/cf-body"} {
		src := &model.BookSource{URL: srv.URL + "/", Name: "CF", LoginURL: p}
		ok, err := e.SaveWebLogin(ctx, src, "ews_key=abc; e_key=xyz", false)
		if err != nil || ok {
			t.Fatalf("%s: got checked=%v err=%v; want checked=false err=nil", p, ok, err)
		}
		if !e.LoginSaved(src) || !strings.Contains(e.Net.Cookies.Get(src.URL), "e_key=xyz") {
			t.Fatalf("%s: cookies were not kept", p)
		}
		_ = e.Logout(src)
	}

	plain := &model.BookSource{URL: srv.URL + "/", Name: "Plain", LoginURL: "/plain-403"}
	if _, err := e.SaveWebLogin(ctx, plain, "sid=bad", false); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("plain 403: got %v, want ErrNotLoggedIn", err)
	}

	prev := webLoginCheckTimeout
	webLoginCheckTimeout = 80 * time.Millisecond
	defer func() { webLoginCheckTimeout = prev }()

	slow := &model.BookSource{URL: srv.URL + "/", Name: "Slow", LoginURL: "/slow"}
	ok, err := e.SaveWebLogin(ctx, slow, "ews_key=abc", false)
	if err != nil || ok {
		t.Fatalf("slow check: got checked=%v err=%v; want checked=false err=nil", ok, err)
	}
	if !e.LoginSaved(slow) || !strings.Contains(e.Net.Cookies.Get(slow.URL), "ews_key=abc") {
		t.Fatal("slow check: cookies were not kept")
	}

	// Cross-domain loginUrl (e.g. mirror domain): cannot send source cookies
	// across domains during verification, so save as unverified instead of ErrNotLoggedIn.
	mirror := &model.BookSource{URL: "https://www.esjzone.cc/", Name: "Mirror", LoginURL: srv.URL + "/plain-403"}
	ok, err = e.SaveWebLogin(ctx, mirror, "e_key=mirror123", false)
	if err != nil || ok {
		t.Fatalf("cross-domain loginUrl: got checked=%v err=%v; want checked=false err=nil", ok, err)
	}
	if !e.LoginSaved(mirror) || !strings.Contains(e.Net.Cookies.Get(mirror.URL), "e_key=mirror123") {
		t.Fatal("cross-domain loginUrl: cookies were not kept")
	}
}
