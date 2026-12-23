package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

// LoginKind is how the user logs in to a source.
type LoginKind int

const (
	LoginNone LoginKind = iota
	// LoginForm asks for the fields of loginUi and runs the login script.
	LoginForm
	// LoginWeb shows the page of loginUrl, and keeps its cookies.
	LoginWeb
)

// LoginField is a row of loginUi.
type LoginField struct {
	Name   string
	Type   string // "text", "password" or "button"
	Action string // of a button: an address, or a script
}

// ErrLoginRejected is wrapped when the site refused the last request of the
// login script.
var ErrLoginRejected = errors.New("网站拒绝了登录请求，账号或密码可能不正确")

// LoginRejectedError wraps ErrLoginRejected with the HTTP status that the site
// refused the login with.
type LoginRejectedError struct{ Code int }

func (e *LoginRejectedError) Error() string {
	return fmt.Sprintf("网站拒绝了登录请求，账号或密码可能不正确（HTTP %d）", e.Code)
}
func (e *LoginRejectedError) Unwrap() error { return ErrLoginRejected }

// loginScript is the code of loginUrl, if it holds code and not an address.
func loginScript(src *model.BookSource) (string, bool) {
	u := strings.TrimSpace(src.LoginURL)
	if code, ok := scriptIn(u); ok {
		return code, true
	}
	if u == "" || text.IsAbsURL(u) || !strings.ContainsAny(u, "\n(){};") {
		return "", false
	}
	return u, true
}

// LoginKindOf tells how to log in to a source.
func LoginKindOf(src *model.BookSource) LoginKind {
	if src == nil {
		return LoginNone
	}
	if !jre.IsBlank(src.LoginUI) {
		return LoginForm
	}
	if jre.IsBlank(src.LoginURL) {
		return LoginNone
	}
	if _, ok := loginScript(src); ok {
		return LoginForm
	}
	return LoginWeb
}

// LoginFields returns the rows of the login form, and what the user entered
// before. It may wait for the system's key store.
func (e *Engine) LoginFields(src *model.BookSource) ([]LoginField, *model.Strings, error) {
	saved := &model.Strings{}
	if v, ok := e.Host.Secrets.Secret(sourceOf(e.task(context.Background(), src)).infoKey()); ok {
		if m, err := model.StringMap(v); err == nil {
			saved = m
		}
	}
	if jre.IsBlank(src.LoginUI) {
		return nil, saved, nil
	}
	rows, err := model.StringMaps(src.LoginUI)
	if err != nil {
		return nil, saved, fmt.Errorf("书源的登录表单（loginUi）有误：%w", err)
	}
	var out []LoginField
	for _, r := range rows {
		f := LoginField{Type: "text"}
		f.Name, _ = r.Get("name")
		f.Action, _ = r.Get("action")
		if t, ok := r.Get("type"); ok && t != "" {
			f.Type = t
		}
		switch f.Type {
		case "text", "password", "button":
			out = append(out, f)
		}
	}
	return out, saved, nil
}

// secretState is what is kept for a source, to put back if a login fails.
type secretState struct {
	key, value string
	ok         bool
}

func (e *Engine) snapshot(keys ...string) []secretState {
	out := make([]secretState, len(keys))
	for i, k := range keys {
		v, ok := e.Host.Secrets.Secret(k)
		out[i] = secretState{k, v, ok}
	}
	return out
}

func (e *Engine) restore(states []secretState) {
	for _, s := range states {
		if s.ok {
			_ = e.Host.Secrets.SetSecret(s.key, s.value)
		} else {
			_ = e.Host.Secrets.DeleteSecret(s.key)
		}
	}
}

// Login keeps what the user entered and runs the login script. If that fails,
// what was kept before is put back.
func (e *Engine) Login(ctx context.Context, src *model.BookSource, data *model.Strings) error {
	t := e.task(ctx, src)
	s := sourceOf(t)
	if data == nil {
		data = &model.Strings{}
	}
	before := e.snapshot(s.infoKey(), s.headerKey())
	if err := e.Host.Secrets.SetSecret(s.infoKey(), data.JSON()); err != nil {
		return fmt.Errorf("保存登录信息失败：%w", err)
	}
	err := s.login()
	// java.post throws on these, with words for programmers; other ways of
	// asking do not, and few scripts look.
	var httpStatus *script.HTTPStatusError
	if err == nil || errors.As(err, &httpStatus) {
		code := t.status
		if code == 0 && httpStatus != nil {
			code = httpStatus.Code
		}
		switch code {
		case 400, 401, 403, 422:
			err = &LoginRejectedError{Code: code}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		e.restore(before)
		return err
	}
	return e.markLogin(src, true)
}

// LoginAction runs the script of a button of the login form.
func (e *Engine) LoginAction(ctx context.Context, src *model.BookSource, action string, data *model.Strings) error {
	code, _ := loginScript(src)
	_, err := sourceOf(e.task(ctx, src)).evalJS(code+"\n"+action, map[string]any{"result": data})
	return err
}

// WebLogin is the page that a login needs.
type WebLogin struct {
	SourceURL    string
	SourceName   string
	URL          string
	UserAgent    string
	AllowBadCert bool
}

// WebLogin tells which page to show. The page gets the user agent of the
// source, since some sites tie a login to it.
func (e *Engine) WebLogin(ctx context.Context, src *model.BookSource) (*WebLogin, error) {
	u := text.AbsURL(src.URL, src.LoginURL)
	if !text.IsAbsURL(u) {
		return nil, fmt.Errorf("书源的登录地址无效：%s", src.LoginURL)
	}
	ua, _ := sourceOf(e.task(ctx, src)).headers(false).Find("User-Agent")
	return &WebLogin{SourceURL: src.URL, SourceName: src.Name, URL: u, UserAgent: ua, AllowBadCert: src.AllowBadCert}, nil
}

// ErrNotLoggedIn means that the site still asks for a login.
var ErrNotLoggedIn = errors.New("网站仍然要求登录")

// webLoginCheckTimeout caps how long SaveWebLogin waits to verify cookies
// against a slow site before saving them as unverified.
var webLoginCheckTimeout = 10 * time.Second

// SaveWebLogin keeps the cookies that a login page left, in place of the ones
// kept before. Unless it is forced it then asks the site whether they work, and
// puts the old ones back with ErrNotLoggedIn if they clearly do not. checked is
// false if the site could not be asked.
func (e *Engine) SaveWebLogin(ctx context.Context, src *model.BookSource, cookies string, force bool) (checked bool, err error) {
	if net.ParseCookies(cookies).Len() == 0 {
		return false, errors.New("网页没有留下 Cookie，未保存")
	}
	old := e.Net.Cookies.Get(src.URL)
	e.Net.Cookies.Assign(src.URL, cookies)
	if !force {
		checkCtx, cancel := context.WithTimeout(ctx, webLoginCheckTimeout)
		in, err := e.webLoggedIn(checkCtx, src)
		cancel()
		if err == nil && !in {
			err = ErrNotLoggedIn
		} else {
			checked, err = err == nil, ctx.Err()
		}
		if err != nil {
			e.Net.Cookies.Assign(src.URL, old)
			return false, err
		}
	}
	return checked, e.markLogin(src, true)
}

// webLoggedIn asks for the login page again with the cookies kept. It is false
// when the site refuses, or sends the visitor on to another page for logging
// in. Sites that answer otherwise get the benefit of the doubt.
func (e *Engine) webLoggedIn(ctx context.Context, src *model.BookSource) (bool, error) {
	w, err := e.WebLogin(ctx, src)
	if err != nil {
		return false, err
	}
	if !strings.EqualFold(text.SubDomain(w.URL), text.SubDomain(src.URL)) {
		return false, errors.New("登录地址与书源主域名不同，无法自动确认登录状态")
	}
	a, err := e.task(ctx, src).address(w.URL)
	if err != nil {
		return false, err
	}
	a.webView = false // Android's is taken by the login page
	r, err := a.load("", "")
	if err != nil {
		return false, err
	}
	if r.res != nil && (r.res.Status == 401 || r.res.Status == 403) {
		if r.res.Status == 403 && isAntiBotChallenge(r) {
			return false, errors.New("网站启用了人机验证，无法自动确认登录状态")
		}
		return false, nil
	}
	at := r.url
	if next := scriptedRedirect(r.body); next != "" {
		at = text.AbsURL(at, next)
	}
	return strings.EqualFold(at, w.URL) || !loginAddress.Contains(at), nil
}

// isAntiBotChallenge reports whether a 403 response is an anti-bot challenge
// (such as Cloudflare) rather than the site rejecting the user's login.
func isAntiBotChallenge(r *response) bool {
	if r == nil || r.res == nil {
		return false
	}
	if r.res.Header.Get("cf-mitigated") != "" {
		return true
	}
	if strings.Contains(strings.ToLower(r.res.Header.Get("Server")), "cloudflare") {
		lower := strings.ToLower(r.body)
		for _, mark := range []string{"challenge-platform", "cf-browser-verification", "just a moment", "attention required"} {
			if strings.Contains(lower, mark) {
				return true
			}
		}
	}
	return false
}

var (
	loginAddress = jre.MustRegex(`(?i)log[-_]?in|log[-_]?on|sign[-_]?in`)
	redirectCode = jre.MustRegex(`(?is)(?:\blocation(?:\.href)?\s*=\s*|\blocation\.(?:replace|assign)\s*\(\s*|<meta[^>]*http-equiv=["']?refresh[^>]*url=)["']?([^"'\s>)]+)`)
)

// scriptedRedirect is where a page sends a browser on to, having nothing else
// to it. A longer page may name addresses for its buttons, so it is not asked.
func scriptedRedirect(body string) string {
	if len(body) > 2048 {
		return ""
	}
	m, err := redirectCode.Find(body)
	if err != nil || m == nil {
		return ""
	}
	return m.Group(1)
}

// Logout drops everything kept for a login, cookies too.
func (e *Engine) Logout(src *model.BookSource) error {
	s := sourceOf(e.task(context.Background(), src))
	e.Net.Cookies.Remove(src.URL)
	return errors.Join(
		e.Host.Secrets.DeleteSecret(s.infoKey()),
		e.Host.Secrets.DeleteSecret(s.headerKey()),
		e.markLogin(src, false),
	)
}

func loginMark(src *model.BookSource) string { return "loginSaved_" + src.URL }

// markLogin remembers that a login is kept, so that lists can tell without
// asking the key store. Where the key store forgets, so does the mark.
func (e *Engine) markLogin(src *model.BookSource, on bool) error {
	key := loginMark(src)
	if !on {
		e.memory.remove(key)
		return e.Store.CacheDelete(key)
	}
	e.memory.put(key, "1")
	if m, ok := e.Host.Secrets.(interface{ MemoryOnly() bool }); ok && m.MemoryOnly() && LoginKindOf(src) == LoginForm {
		return nil
	}
	return e.Store.CachePut(key, "1", 0)
}

// LoginSaved says whether a login is kept. It may have run out since.
func (e *Engine) LoginSaved(src *model.BookSource) bool {
	if e.memory.get(loginMark(src)) != nil {
		return true
	}
	_, ok := e.Store.CacheGet(loginMark(src))
	return ok
}
