package webfetch

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

// LoginOptions tell which page to show for a login.
type LoginOptions struct {
	// SourceURL names the site whose cookies are wanted.
	SourceURL    string
	URL          string
	UserAgent    string
	AllowBadCert bool
	// OnURL hears where the page is, OnFail why it did not load. Both run on
	// the main thread.
	OnURL  func(url string)
	OnFail func(msg string)
}

// LoginPage is a page that the user logs in on. It starts without cookies, as
// a private window does, so that nothing of other sources reaches the site.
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

// OpenLogin makes the page in win, whose view shows LoginPage.View. Not for
// the main thread.
func OpenLogin(ctx context.Context, win *mygo.Window, o LoginOptions) (*LoginPage, error) {
	if !isWeb(o.URL) {
		return nil, fmt.Errorf("登录地址不是网页：%s", o.URL)
	}
	l := &LoginPage{o: o}
	page := mygo.PageOptions{
		Untrusted:     true,
		UserAgent:     o.UserAgent,
		PreloadScript: popupsInPlace,
		PinchZoom:     true,
	}
	var err error
	if l.jar, err = beginLogin(ctx, &page); err != nil {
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

const maxSeen = 16

func (l *LoginPage) visit(url string) {
	if !isWeb(url) || !sameCookieDomain(l.o.SourceURL, url) {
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
// "" if there are none. Not for the main thread.
func (l *LoginPage) Cookies(ctx context.Context) (string, error) {
	if !isWeb(l.o.SourceURL) {
		return "", nil
	}
	l.mu.Lock()
	urls := append([]string(nil), l.seen...)
	l.mu.Unlock()
	if sameCookieDomain(l.o.SourceURL, l.o.URL) {
		urls = append([]string{l.o.URL}, urls...)
	}
	// What the address of the source itself is sent counts most: that is where
	// the cookies are going to be used.
	s, _, _ := strings.Cut(l.o.SourceURL, "#")
	c, err := l.jar.list(ctx, text.SubDomain(s), append(urls, s))
	if err != nil {
		return "", fmt.Errorf("读取网页 Cookie 失败：%w", err)
	}
	return net.MergeCookies(c), nil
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
