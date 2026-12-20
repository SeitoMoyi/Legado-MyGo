package webfetch

import (
	"context"
	"fmt"
	netstd "net"
	neturl "net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

// PageOptions tell which page to show and which source it belongs to.
type PageOptions struct {
	// SourceURL names the site whose cookies are wanted.
	SourceURL string
	URL       string
	UserAgent string
	// Cookies seeds the page for verification. Login pages leave it empty and
	// stay private, as before.
	Cookies      string
	AllowBadCert bool
	// OnURL hears where the page is, OnFinish when a load completes, and OnFail
	// why it did not load. All run on the main thread.
	OnURL    func(url string)
	OnFinish func()
	OnFail   func(msg string)
}

// LoginOptions is kept for callers of OpenLogin.
type LoginOptions = PageOptions

// LoginPage is a page shown in the window. OpenLogin makes it private; OpenPage
// may seed it with the cookies of one source.
type LoginPage struct {
	o     LoginOptions
	view  *mygo.WebView
	jar   loginJar
	close sync.Once

	mu   sync.Mutex
	seen []string // addresses of the wanted site that were shown, oldest first
}

// loginJar is where the page keeps its cookies.
type loginJar interface {
	// list returns "a=1; b=2" for the addresses. A later address wins.
	list(ctx context.Context, domain string, urls []string) (string, error)
	end()
}

// popupsInPlace shows in the page itself what the user opens in a new window,
// since there is no other window to show it in. Pop-ups that scripts open on
// their own are dropped.
const popupsInPlace = `(()=>{
const asked=()=>!navigator.userActivation||navigator.userActivation.isActive;
window.open=u=>{if(u&&asked())location.href=new URL(u,location.href).href;return null};
const own=t=>!t||typeof t!=='string'||['_self','_top','_parent'].includes(t)||document.getElementsByName(t).length>0;
const here=e=>{for(const n of e.composedPath())if('target' in n&&!own(n.target))n.target='_self'};
addEventListener('click',here,true);addEventListener('submit',here,true);
})()`

// OpenLogin makes a private login page in win, whose view shows LoginPage.View.
// Not for the main thread.
func OpenLogin(ctx context.Context, win *mygo.Window, o LoginOptions) (*LoginPage, error) {
	o.Cookies = ""
	return OpenPage(ctx, win, o)
}

// OpenPage makes the page in win, whose view shows LoginPage.View. Not for the
// main thread.
func OpenPage(ctx context.Context, win *mygo.Window, o PageOptions) (*LoginPage, error) {
	if !isWeb(o.URL) {
		return nil, fmt.Errorf("地址不是网页：%s", o.URL)
	}
	l := &LoginPage{o: o}
	page := mygo.PageOptions{
		Untrusted:     true,
		UserAgent:     o.UserAgent,
		PreloadScript: popupsInPlace,
		PinchZoom:     true,
	}
	var err error
	if l.jar, err = beginPage(ctx, &page, o.URL, o.Cookies); err != nil {
		return nil, err
	}
	if l.view, err = win.NewWebView(mygo.WebViewOptions{Page: page}); err != nil {
		l.jar.end()
		return nil, err
	}
	p := l.view.Page()
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !isWeb(e.URL) && !strings.HasPrefix(e.URL, "about:") {
			e.PreventDefault()
		}
	})
	p.SetWindowOpenHandler(func(r mygo.WindowOpenRequest) *mygo.WindowOptions {
		if r.UserInitiated && isWeb(r.URL) {
			_ = p.LoadURL(r.URL)
		}
		return nil
	})
	p.OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
	p.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	p.SetCertificateErrorHandler(func(mygo.CertificateError) bool { return o.AllowBadCert })
	p.OnDidNavigate(func(url string) {
		l.visit(url)
		if o.OnURL != nil && isWeb(url) {
			o.OnURL(url)
		}
	})
	p.OnDidFinishLoad(func() {
		if o.OnFinish != nil {
			o.OnFinish()
		}
	})
	p.OnDidFailLoad(func(e *mygo.LoadError) {
		if o.OnFail != nil {
			o.OnFail(fmt.Sprintf("网页加载失败：%s", e.Description))
		}
	})
	if err := p.LoadURL(o.URL); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func isWeb(url string) bool { return text.IsAbsURL(url) }

func cookieSeedDomain(rawURL string) (string, error) {
	u, err := neturl.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("网页地址无效：%s", rawURL)
	}
	host := u.Hostname()
	if netstd.ParseIP(strings.Trim(host, "[]")) != nil {
		return host, nil
	}
	if domain := strings.TrimPrefix(text.SubDomain(rawURL), "."); domain != "" &&
		!strings.EqualFold(domain, host) && strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(domain)) {
		return "." + domain, nil
	}
	return host, nil
}

const maxSeen = 16

func (l *LoginPage) visit(url string) {
	if !isWeb(url) || (!sameCookieDomain(l.o.SourceURL, url) && !sameCookieDomain(l.o.URL, url)) {
		return
	}
	url, _, _ = strings.Cut(url, "#")
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, u := range l.seen {
		if u == url {
			l.seen = append(l.seen[:i], l.seen[i+1:]...)
			break
		}
	}
	if l.seen = append(l.seen, url); len(l.seen) > maxSeen {
		l.seen = l.seen[1:]
	}
}

// View is what the window shows.
func (l *LoginPage) View() myui.NativeWebView { return l.view }

// Cookies returns the cookies that the site of the source has left so far, and
// "" if there are none. If the source's configured loginUrl is on a different
// registered domain (e.g. a mirror domain) and the source domain itself has no
// cookies, falls back to cookies from the loginUrl's domain. Not for the main thread.
func (l *LoginPage) Cookies(ctx context.Context) (string, error) {
	if !isWeb(l.o.SourceURL) {
		return "", nil
	}
	l.mu.Lock()
	seen := append([]string(nil), l.seen...)
	l.mu.Unlock()
	cur := ""
	if l.view != nil {
		cur = l.view.Page().URL()
	}
	collect := func(target string) (string, error) {
		var urls []string
		for _, u := range seen {
			if sameCookieDomain(target, u) {
				urls = append(urls, u)
			}
		}
		if isWeb(l.o.URL) && sameCookieDomain(target, l.o.URL) {
			urls = append([]string{l.o.URL}, urls...)
		}
		if isWeb(cur) && sameCookieDomain(target, cur) {
			urls = append(urls, cur)
		}
		s, _, _ := strings.Cut(target, "#")
		c, err := l.jar.list(ctx, text.SubDomain(s), append(urls, s))
		if err != nil {
			return "", fmt.Errorf("读取网页 Cookie 失败：%w", err)
		}
		merged := net.MergeCookies(c)
		// Fallback/supplement with document.cookie from the live page if on the
		// target domain (covers OEM Android WebViews where CookieManager misses
		// host-only or recently-set non-HttpOnly cookies).
		if l.view != nil && (cur == "" || sameCookieDomain(target, cur)) {
			if v, evalErr := l.view.Page().EvalContext(ctx, "document.cookie"); evalErr == nil {
				if dc, ok := v.(string); ok && strings.TrimSpace(dc) != "" {
					merged = net.MergeCookies(dc, merged)
				}
			}
		}
		return merged, nil
	}
	merged, err := collect(l.o.SourceURL)
	if err != nil || merged != "" {
		return merged, err
	}
	if isWeb(l.o.URL) && !sameCookieDomain(l.o.SourceURL, l.o.URL) {
		return collect(l.o.URL)
	}
	return "", nil
}

// Back goes to the page before, if there is one.
func (l *LoginPage) Back() bool {
	if !l.view.Page().CanGoBack() {
		return false
	}
	l.view.Page().GoBack()
	return true
}

func (l *LoginPage) Reload() { l.view.Page().Reload() }

// HTML returns the page as it currently is. Not for the main thread.
func (l *LoginPage) HTML(ctx context.Context) (string, error) {
	v, err := l.view.Page().EvalContext(ctx, "document.documentElement.outerHTML")
	if err != nil {
		return "", fmt.Errorf("读取网页内容失败：%w", err)
	}
	s, ok := v.(string)
	if !ok {
		if v == nil {
			return "", fmt.Errorf("读取网页内容失败：页面没有返回内容")
		}
		s = fmt.Sprint(v)
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("读取网页内容失败：页面内容为空")
	}
	return s, nil
}

// Page is for tests that act as the user would.
func (l *LoginPage) Page() *mygo.Page { return l.view.Page() }

// Close drops the page and everything it stored. It may be called twice, and
// not on the main thread.
func (l *LoginPage) Close() {
	l.close.Do(func() {
		if l.view != nil {
			l.view.Destroy()
		}
		l.jar.end()
	})
}
