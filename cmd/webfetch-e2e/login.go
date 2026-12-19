package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/platform/webfetch"
)

// runLoginE2E logs in to a site through a real web view in the window, as the
// login screen does, and checks what is kept.
func runLoginE2E(win *mygo.Window, show func(myui.NativeWebView)) (string, bool) {
	var mu sync.Mutex
	first := map[string]string{} // the cookies that the first request of a path came with
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck := r.Header.Get("Cookie")
		mu.Lock()
		if _, ok := first[r.URL.Path]; !ok {
			first[r.URL.Path] = ck + "|" + r.UserAgent()
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/login", "/login2":
			fmt.Fprint(w, `<form method="post" action="/do"><input name="u"><input name="p" type="password"><button id="go">go</button></form>`)
		case "/do":
			if r.FormValue("u") == "me" && r.FormValue("p") == "right" {
				http.SetCookie(w, &http.Cookie{Name: "session", Value: "LOGIN_TOKEN", Path: "/", HttpOnly: true})
			}
			http.Redirect(w, r, "/home", http.StatusSeeOther)
		case "/home":
			fmt.Fprint(w, `<a id="pop" target="_blank" href="/popup">popup</a><a id="app" href="weixinx://x">app</a>`)
		case "/popup":
			http.SetCookie(w, &http.Cookie{Name: "pop", Value: "1", Path: "/", MaxAge: 3600})
			fmt.Fprint(w, `popup`)
		case "/secret":
			fmt.Fprintf(w, "%v:%s", strings.Contains(ck, "LOGIN_TOKEN"), ck)
		}
	}))
	defer site.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "foreign", Value: "1", Path: "/", MaxAge: 3600})
		fmt.Fprint(w, "other")
	}))
	defer other.Close()
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	db, err := store.Open(":memory:")
	if err != nil {
		return err.Error(), false
	}
	defer db.Close()
	eng := source.New(db)
	view := webfetch.New(eng.Net)
	eng.Net.Cookies.Set(site.URL, "session=STALE")
	src := &model.BookSource{URL: site.URL, Name: "site", LoginURL: "/login", EnabledCookies: true}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var report []string
	allOK := true
	check := func(name string, got, want any) {
		mark := "OK"
		if got != want {
			mark, allOK = "FAIL", false
		}
		report = append(report, fmt.Sprintf("[%s] %s: got=%q want=%q", mark, name, fmt.Sprint(got), fmt.Sprint(want)))
	}

	var urlMu sync.Mutex
	at := ""
	open := func(u string) (*webfetch.LoginPage, error) {
		p, err := webfetch.OpenLogin(ctx, win, webfetch.LoginOptions{SourceURL: src.URL, URL: u, UserAgent: "LoginE2E/1",
			OnURL: func(u string) { urlMu.Lock(); at = u; urlMu.Unlock() }})
		if err == nil {
			show(p.View())
		}
		return p, err
	}
	arrive := func(u string) bool {
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
			urlMu.Lock()
			ok := at == u
			urlMu.Unlock()
			if ok {
				time.Sleep(250 * time.Millisecond) // let its script world settle
				return true
			}
		}
		return false
	}

	w, err := eng.WebLogin(ctx, src)
	if err != nil {
		return err.Error(), false
	}
	p, err := open(w.URL)
	if err != nil {
		return "open: " + err.Error(), false
	}
	check("L1_login_page", arrive(site.URL+"/login"), true)
	mu.Lock()
	check("L1_starts_clean_with_agent", first["/login"], "|LoginE2E/1")
	mu.Unlock()
	none, err := p.Cookies(ctx)
	check("L1_no_cookies_yet", fmt.Sprint(none, err), "<nil>")

	// A hidden fetch asked for now must neither see nor spoil the login.
	hidden := make(chan string, 1)
	go func() {
		_, body, err := view.Load(ctx, &host.WebPage{URL: otherURL + "/x", SourceKey: otherURL, JS: "document.body.innerText"})
		hidden <- fmt.Sprint(strings.TrimSpace(body), err)
	}()

	_, err = p.Page().Eval(`document.forms[0].u.value='me';document.forms[0].p.value='right';document.getElementById('go').click();1`)
	check("L2_submit", err, nil)
	check("L2_home", arrive(site.URL+"/home"), true)
	got, err := p.Cookies(ctx)
	check("L2_httponly_cookie", fmt.Sprint(got, err), "session=LOGIN_TOKEN<nil>")

	_, _ = p.Page().Eval(`document.getElementById('app').click();1`)
	_, _ = p.Page().Eval(`document.getElementById('pop').click();1`)
	check("L3_new_window_in_place", arrive(site.URL+"/popup"), true)
	_ = p.Page().LoadURL(otherURL + "/y")
	check("L4_other_site", arrive(otherURL+"/y"), true)
	got, err = p.Cookies(ctx)
	ck := fmt.Sprint(got, err)
	check("L4_own_cookies_only", strings.Contains(ck, "session=LOGIN_TOKEN") && strings.Contains(ck, "pop=1") && !strings.Contains(ck, "foreign"), true)
	if _, err := eng.SaveWebLogin(ctx, src, got, false); err != nil {
		check("L5_save", err, nil)
	}
	show(nil)
	p.Close()
	p.Close()
	select {
	case h := <-hidden:
		check("L5_hidden_fetch_done", h, "other<nil>")
	case <-time.After(15 * time.Second):
		check("L5_hidden_fetch_done", "timeout", "other<nil>")
	}

	load := func(key string) string {
		_, body, err := view.Load(ctx, &host.WebPage{URL: site.URL + "/secret", SourceKey: key, JS: "document.body.innerText"})
		if err != nil {
			return err.Error()
		}
		return strings.TrimSpace(body)
	}
	check("L6_source_is_logged_in", strings.HasPrefix(load(src.URL), "true:"), true)
	check("L6_other_source_is_not", load(otherURL), "false:")

	if p, err = open(site.URL + "/login2"); err != nil {
		check("L7_open_again", err, nil)
		return strings.Join(report, "\n"), allOK
	}
	check("L7_open_again", arrive(site.URL+"/login2"), true)
	mu.Lock()
	check("L7_starts_clean_again", first["/login2"], "|LoginE2E/1")
	mu.Unlock()
	show(nil)
	p.Close()
	return strings.Join(report, "\n"), allOK
}
