//go:build !android

package webfetch

import (
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"legado-mygo/core/host"
	"legado-mygo/core/net"
)

const resourceRecorderJS = `(()=>{window.__res=[];try{new PerformanceObserver(l=>{for(const e of l.getEntries())__res.push(e.name)}).observe({type:'resource',buffered:true})}catch(e){}})()`

func (f *Fetcher) UserAgent() string {
	if f.Client != nil && f.Client.UserAgent != "" {
		return f.Client.UserAgent
	}
	return net.DefaultUserAgent
}

func (f *Fetcher) Load(ctx context.Context, p *host.WebPage) (string, string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}

	ua, _, hasCustom := headerMap(p.Header)
	if ua == "" {
		ua = f.UserAgent()
	}

	htmlBody := p.HTML
	targetURL := p.URL

	// Desktop WebKitGTK cannot set arbitrary headers on navigation and MyGo does not
	// expose a per-session TLS error bypass; pre-fetch via Go HTTP client and pass
	// HTML + base URL to the hidden webview (matching the plan).
	if htmlBody == "" && (hasCustom || p.AllowBadCert) && f.Client != nil && p.OverrideURLRegex == "" {
		res, err := f.Client.Do(ctx, &net.Request{
			URL:          targetURL,
			Header:       p.Header,
			UseCookies:   true,
			CookieDomain: p.SourceKey,
			AllowBadCert: p.AllowBadCert,
		})
		if err != nil {
			return "", "", err
		}
		targetURL = res.URL
		htmlBody = res.Text()
	}

	ses := mygo.NewEphemeralSession()
	jar := ses.Cookies

	// Push existing engine cookies into the ephemeral WebView session only for
	// the source's own registered domain.
	if f.Client != nil && f.Client.Cookies != nil && targetURL != "" && sameCookieDomain(p.SourceKey, targetURL) {
		if u, err := neturl.Parse(targetURL); err == nil && u.Hostname() != "" {
			if raw := f.Client.Cookies.Get(targetURL); raw != "" {
				parsed := net.ParseCookies(raw)
				for _, k := range parsed.Keys() {
					v, _ := parsed.Get(k)
					_ = jar.Set(mygo.Cookie{Name: k, Value: v, Domain: u.Hostname(), Path: "/"})
				}
			}
		}
	}

	var overRe *regexp.Regexp
	if p.OverrideURLRegex != "" {
		var err error
		if overRe, err = regexp.Compile(p.OverrideURLRegex); err != nil {
			return "", "", fmt.Errorf("无效的拦截正则：%w", err)
		}
	}

	w := mygo.NewWindow(mygo.WindowOptions{
		Hidden:      true,
		Width:       420,
		Height:      800,
		SkipTaskbar: true,
		URL:         "about:blank",
		Page: mygo.PageOptions{
			Untrusted:            true,
			UserAgent:            ua,
			Session:              ses,
			PreloadScript:        resourceRecorderJS,
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	defer w.Destroy()
	pg := w.Page()

	loaded := make(chan struct{}, 8)
	overCh := make(chan string, 1)
	failCh := make(chan error, 1)

	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if overRe != nil && overRe.MatchString(e.URL) {
			e.PreventDefault()
			select {
			case overCh <- e.URL:
			default:
			}
		}
	})
	pg.OnDidFailLoad(func(e *mygo.LoadError) {
		msg := fmt.Sprintf("网页加载失败：%s (%d)", e.Description, e.Code)
		var err error = errors.New(msg)
		lower := strings.ToLower(e.Description)
		if strings.Contains(lower, "tls") || strings.Contains(lower, "ssl") || strings.Contains(lower, "certificate") {
			err = fmt.Errorf("%w：%s", net.ErrCertificate, e.Description)
		}
		select {
		case failCh <- err:
		default:
		}
	})
	pg.OnDidFinishLoad(func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})

	if htmlBody != "" {
		pg.LoadHTML(htmlBody, targetURL)
	} else if err := pg.LoadURL(targetURL); err != nil {
		return "", "", err
	}

	js := p.JS
	if js == "" {
		js = "document.documentElement.outerHTML"
	}
	if p.SourceRegex != "" {
		js = "(window.__res||[]).find(u=>new RegExp(" + fmt.Sprintf("%q", p.SourceRegex) + ").test(u))||null"
	}

	// With an address to wait for, the script only starts it, such as playback.
	var start string
	if p.SourceRegex != "" || overRe != nil {
		start = p.JS
	}

	delay := settle + time.Duration(p.DelayMS)*time.Millisecond
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	syncCookies := func(u string) {
		if f.Client == nil || f.Client.Cookies == nil || u == "" || u == "about:blank" || !sameCookieDomain(p.SourceKey, u) {
			return
		}
		cs, err := jar.List(mygo.CookieFilter{URL: u})
		if err != nil || len(cs) == 0 {
			return
		}
		parts := make([]string, 0, len(cs))
		for _, c := range cs {
			parts = append(parts, c.Name+"="+c.Value)
		}
		f.Client.Cookies.Replace(u, strings.Join(parts, "; "))
	}

	var ready time.Time
	for {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case err := <-failCh:
			return "", "", err
		case u := <-overCh:
			syncCookies(pg.URL())
			return u, u, nil
		case <-loaded:
			if u := pg.URL(); u != "about:blank" || htmlBody != "" {
				ready = time.Now().Add(delay)
			}
		case <-tick.C:
			if ready.IsZero() || (p.SourceRegex == "" || start != "") && time.Now().Before(ready) {
				continue
			}
			ec, cancel := context.WithTimeout(ctx, 2*time.Second)
			if start != "" {
				_, _ = pg.EvalContext(ec, start)
				start = ""
			}
			if overRe != nil {
				cancel()
				continue
			}
			v, err := pg.EvalContext(ec, js)
			cancel()
			if err != nil && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
				return "", "", err
			}
			if v != nil && fmt.Sprint(v) != "" {
				finalURL := pg.URL()
				if finalURL == "" || finalURL == "about:blank" {
					finalURL = targetURL
				}
				syncCookies(finalURL)
				return finalURL, fmt.Sprint(v), nil
			}
		}
	}
}
