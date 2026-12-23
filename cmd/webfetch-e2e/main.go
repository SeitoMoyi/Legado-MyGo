// Command webfetch-e2e verifies cross-source WebView cookie isolation end-to-end
// using the real platform/webfetch implementation (WebKitGTK on Linux, WebFetchPlugin
// + Android CookieManager on Android) completely offline against local loopback servers.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	_ "legado-mygo/platform/cleartext"
	"legado-mygo/platform/webfetch"
)

func main() {
	mygo.App.SetName("WebFetchE2E")
	mygo.App.WhenReady(func() {
		shown := myui.NewSignalFunc[myui.NativeWebView](nil, nil)
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:  "WebFetch E2E",
			Width:  420,
			Height: 640,
			Content: myui.View(func() {
				myui.Text("WebFetch Cookie Isolation E2E")
				myui.Dynamic(func() {
					if v := shown.Get(); v != nil {
						myui.WebView(v).Style(s.Width(s.Fill), s.Height(400))
					}
				})
			}),
		})
		go func() {
			time.Sleep(500 * time.Millisecond)
			out, ok := runE2E()
			out2, ok2 := runLoginE2E(win, func(v myui.NativeWebView) { mygo.RunOnMain(func() { shown.Set(v) }) })
			out, ok = out+"\n"+out2, ok && ok2
			for _, line := range strings.Split(out, "\n") {
				log.Printf("WEBFETCH_E2E %s", line)
			}
			if ok {
				log.Printf("WEBFETCH_E2E PASS")
			} else {
				log.Printf("WEBFETCH_E2E FAIL")
			}
			if os.Getenv("WEBFETCH_E2E_EXIT") == "1" {
				if ok {
					os.Exit(0)
				}
				os.Exit(1)
			}
		}()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func runE2E() (string, bool) {
	var (
		subMu       sync.Mutex
		subCookie   = "<not-hit>"
		subHitCount int
	)

	// Server B: bound on 127.0.0.1:<portB>, accessed as http://127.0.0.1:<portB>
	// Registered cookie domain: "127.0.0.1"
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "SECRET_B_TOKEN", Path: "/", MaxAge: 3600, HttpOnly: true})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body>B-LOGGED-IN</body></html>"))
		case "/secret":
			ck := r.Header.Get("Cookie")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if strings.Contains(ck, "SECRET_B_TOKEN") {
				_, _ = w.Write([]byte("<html><body>PRIVATE:" + ck + "</body></html>"))
				return
			}
			_, _ = w.Write([]byte("<html><body>ANON:" + ck + "</body></html>"))
		case "/poison":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "POISONED", Path: "/", MaxAge: 3600})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body>POISONED-PAGE</body></html>"))
		case "/subresource":
			subMu.Lock()
			subCookie = r.Header.Get("Cookie")
			subHitCount++
			subMu.Unlock()
			w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			_, _ = w.Write([]byte("sub-ok"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvB.Close()
	urlB := srvB.URL // http://127.0.0.1:<portB>

	// Server A: bound on 127.0.0.1:<portA>, accessed as http://localhost:<portA>
	// Registered cookie domain: "localhost" (distinct from "127.0.0.1" in both SubDomain and WebView CookieManager!)
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "a_sid", Value: "TOKEN_A", Path: "/", MaxAge: 3600})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body>A-LOGGED-IN</body></html>"))
		case "/redir-to-b":
			http.Redirect(w, r, urlB+"/secret", http.StatusFound)
		case "/sub-page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<html><body><div id="out"></div><script>
				fetch(%q, {credentials:'include'}).then(r=>r.text()).then(t=>{document.getElementById('out').textContent='SUB:'+t}).catch(e=>{document.getElementById('out').textContent='ERR:'+e});
			</script></body></html>`, urlB+"/subresource")
		case "/late":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><body><p id="x"></p><script>setTimeout(() => { document.getElementById('x').textContent = 'LATE' }, 500)</script></body></html>`))
		case "/player":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><body><script>function play() { fetch('/media/1.mp3') }</script></body></html>`))
		case "/media/1.mp3":
			_, _ = w.Write([]byte("sound"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvA.Close()
	urlA := strings.Replace(srvA.URL, "127.0.0.1", "localhost", 1)

	db, err := store.Open(":memory:")
	if err != nil {
		return fmt.Sprintf("store.Open failed: %v", err), false
	}
	defer db.Close()

	eng := source.New(db)
	eng.Host.WebView = webfetch.New(eng.Net)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	evalWV := func(srcURL, srcName, js string) (string, error) {
		src := &model.BookSource{
			URL:            srcURL,
			Name:           srcName,
			Enabled:        true,
			EnabledCookies: true,
			Info:           &model.InfoRule{Name: "<js>\n" + js + "\n</js>"},
		}
		b := &model.Book{URL: srcURL + "/book", InfoHTML: "x"}
		if err := eng.Info(ctx, src, b, true); err != nil {
			return "", err
		}
		return strings.TrimSpace(b.Name), nil
	}

	var report []string
	allOK := true
	check := func(name, got, want string) {
		ok := got == want
		if !ok {
			allOK = false
		}
		mark := "OK"
		if !ok {
			mark = "FAIL"
		}
		report = append(report, fmt.Sprintf("[%s] %s: got=%q want=%q", mark, name, got, want))
	}

	// 1. Source B logs in via WebView -> HttpOnly cookie saved to Go CookieJar.
	r1, err := evalWV(urlB, "SourceB", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlB+"/login"))
	if err != nil {
		return fmt.Sprintf("step1 err: %v", err), false
	}
	check("1_B_login", r1, "B-LOGGED-IN")
	check("1_B_jar_cookie", eng.Net.Cookies.GetKey(urlB, "session"), "SECRET_B_TOKEN")

	// 2. Source B fetches its own /secret via WebView -> authenticated!
	r2, err := evalWV(urlB, "SourceB", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlB+"/secret"))
	if err != nil {
		return fmt.Sprintf("step2 err: %v", err), false
	}
	check("2_B_own_secret", r2, "PRIVATE:session=SECRET_B_TOKEN")

	// 3. Source A directly loads Source B's /secret via WebView -> MUST be anonymous!
	r3, err := evalWV(urlA, "SourceA", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlB+"/secret"))
	if err != nil {
		return fmt.Sprintf("step3 err: %v", err), false
	}
	check("3_A_direct_B_secret", r3, "ANON:")

	// 4. Source A logs in on A, then navigates via 302 redirect A -> B/secret -> MUST be anonymous!
	r4a, err := evalWV(urlA, "SourceA", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlA+"/login"))
	if err != nil {
		return fmt.Sprintf("step4a err: %v", err), false
	}
	check("4a_A_login", r4a, "A-LOGGED-IN")
	r4b, err := evalWV(urlA, "SourceA", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlA+"/redir-to-b"))
	if err != nil {
		return fmt.Sprintf("step4b err: %v", err), false
	}
	check("4b_A_redirect_B_secret", r4b, "ANON:")

	// 5. Source A loads a page on A that issues a credentialed subresource fetch to B -> MUST send NO B cookie!
	r5, err := evalWV(urlA, "SourceA", fmt.Sprintf(`java.webView(null, %q, "document.getElementById('out').textContent")`, urlA+"/sub-page"))
	if err != nil {
		return fmt.Sprintf("step5 err: %v", err), false
	}
	subMu.Lock()
	gotSubCk, gotSubHits := subCookie, subHitCount
	subMu.Unlock()
	check("5_A_subresource_body", r5, "SUB:sub-ok")
	check("5_A_subresource_cookie", fmt.Sprintf("hits=%d;ck=%s", gotSubHits, gotSubCk), "hits=1;ck=")

	// 6. Source A hits B's /poison (Set-Cookie: session=POISONED) -> B's CookieJar MUST NOT be overwritten!
	r6, err := evalWV(urlA, "SourceA", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlB+"/poison"))
	if err != nil {
		return fmt.Sprintf("step6 err: %v", err), false
	}
	check("6_A_poison_page", r6, "POISONED-PAGE")
	check("6_B_jar_unpoisoned", eng.Net.Cookies.GetKey(urlB, "session"), "SECRET_B_TOKEN")

	// 7. Source B fetches /secret again -> STILL authenticated!
	r7, err := evalWV(urlB, "SourceB", fmt.Sprintf(`java.webView(null, %q, "document.body.innerText.trim()")`, urlB+"/secret"))
	if err != nil {
		return fmt.Sprintf("step7 err: %v", err), false
	}
	check("7_B_still_authenticated", r7, "PRIVATE:session=SECRET_B_TOKEN")

	// 8. A page that a script fills after it loaded is read once it is filled.
	r8, err := evalWV(urlA, "SourceA", fmt.Sprintf(`/LATE</.test(java.webView(null, %q, null)) ? "filled" : "empty"`, urlA+"/late"))
	if err != nil {
		return fmt.Sprintf("step8 err: %v", err), false
	}
	check("8_late_page", r8, "filled")

	// 9. A script starts the playback whose address is waited for.
	r9, err := evalWV(urlA, "SourceA", fmt.Sprintf(`java.webViewGetSource(null, %q, "play()", ".*[.]mp3")`, urlA+"/player"))
	if err != nil {
		return fmt.Sprintf("step9 err: %v", err), false
	}
	check("9_media_address", r9, urlA+"/media/1.mp3")

	return strings.Join(report, "\n"), allOK
}
