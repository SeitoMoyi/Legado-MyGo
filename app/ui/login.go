package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

// LoginPage is a page that the user logs in on, shown inside the window. Only
// View may be called on the UI thread.
type LoginPage interface {
	View() myui.NativeWebView
	Cookies(ctx context.Context) (string, error)
	Back() bool
	Reload()
	Close()
}

// LoginPageEvents may be called on any thread.
type LoginPageEvents struct {
	OnURL    func(url string)
	OnFinish func()
	OnFail   func(msg string)
}

// loginForm is the dialog for the fields of one source.
type loginForm struct {
	src    *model.BookSource
	fields []source.LoginField
	values []*myui.Signal[string]
	busy   *myui.Signal[bool]
	err    *myui.Signal[string]
	broken bool // loginUi cannot be read
	ctx    context.Context
	cancel context.CancelFunc
	done   func()
}

// webLogin is the screen that shows the login page of one source.
type webLogin struct {
	src     *model.BookSource
	page    *myui.Signal[LoginPage]
	url     *myui.Signal[string]
	loading *myui.Signal[bool]
	err     *myui.Signal[string]
	doubt   *myui.Signal[bool] // the site still asks for a login
	busy    *myui.Signal[bool]
	ctx     context.Context
	cancel  context.CancelFunc
	back    Screen
	done    func()
}

func canLogin(src *model.BookSource) bool {
	return src != nil && src.Unsupported() == "" && source.LoginKindOf(src) != source.LoginNone
}

// startLogin shows the way to log in that the source asks for. done runs after
// a login was kept.
func (a *App) startLogin(src *model.BookSource, done func()) {
	if a.cfg.Engine == nil || a.login.Peek() != nil || a.web.Peek() != nil {
		return
	}
	switch source.LoginKindOf(src) {
	case source.LoginForm:
		a.openLoginForm(src, done)
	case source.LoginWeb:
		a.openWebLogin(src, done)
	}
}

func (a *App) openLoginForm(src *model.BookSource, done func()) {
	go func() { // the key store may be slow, or ask the user something
		fields, saved, err := a.cfg.Engine.LoginFields(src)
		f := &loginForm{src: src, fields: fields, busy: myui.NewSignal(false), err: myui.NewSignal(""), done: done}
		f.ctx, f.cancel = context.WithCancel(context.Background())
		if err != nil {
			f.broken = true
			f.err.Set(formatError(err))
		}
		for _, x := range fields {
			v, _ := saved.Get(x.Name)
			f.values = append(f.values, myui.NewSignal(v))
		}
		a.post(func() {
			if a.login.Peek() == nil && a.web.Peek() == nil {
				a.login.Set(f)
			}
		})
	}()
}

func (f *loginForm) data() *model.Strings {
	m := &model.Strings{}
	for i, x := range f.fields {
		if x.Type != "button" {
			m.Set(x.Name, f.values[i].Peek())
		}
	}
	return m
}

func (f *loginForm) blank() bool {
	inputs := 0
	for i, x := range f.fields {
		if x.Type != "button" {
			inputs++
			if strings.TrimSpace(f.values[i].Peek()) != "" {
				return false
			}
		}
	}
	return inputs > 0
}

// run does the work of a button of the form, one at a time.
func (a *App) runLoginForm(f *loginForm, work func(context.Context) error, done func()) {
	if f.busy.Peek() || f.broken {
		return
	}
	f.busy.Set(true)
	f.err.Set("")
	go func() {
		ctx, cancel := host.WithTimeout(f.ctx, 60*time.Second)
		defer cancel()
		err := work(ctx)
		a.post(func() {
			if a.login.Peek() != f {
				return
			}
			f.busy.Set(false)
			if err != nil {
				f.err.Set(formatError(err))
				return
			}
			done()
		})
	}()
}

func (a *App) submitLogin(f *loginForm) {
	if f.blank() {
		f.err.Set(locales.LoginRequired())
		return
	}
	data := f.data()
	a.runLoginForm(f, func(ctx context.Context) error { return a.cfg.Engine.Login(ctx, f.src, data) }, func() {
		a.login.Set(nil)
		a.loginKept(f.done, locales.LoginSavedPrefix()+f.src.Name)
	})
}

func (a *App) loginKept(done func(), msg string) {
	a.reloadSources()
	a.Toast(msg, false)
	if done != nil {
		done()
	}
}

func (a *App) logout(src *model.BookSource) {
	if a.cfg.Engine == nil {
		return
	}
	go func() {
		err := a.cfg.Engine.Logout(src)
		a.post(func() {
			a.reloadSources()
			if err != nil {
				a.Toast(locales.LoginLogoutFailedPrefix()+formatError(err), true)
				return
			}
			a.Toast(locales.LoginLoggedOutPrefix()+src.Name, false)
		})
	}()
}

func (a *App) loginDialog() {
	c := myui.Current()
	myui.DialogFor(a.login, func(f *loginForm, panel myui.Element) {
		commitTextOnTap(c, panel)
		myui.OnCleanup(f.cancel)
		panel.Label(locales.LoginDialogTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.LoginTitlePrefix()+f.src.Name).Style(s.FontSize(17), s.FontWeight(s.Bold))
		if len(f.fields) == 0 && !f.broken {
			myui.Text(locales.LoginScriptNoInput()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		}
		// The return key goes through the inputs, and submits from the last.
		inputs := make([]myui.Element, 0, len(f.fields))
		last := 0
		for _, x := range f.fields {
			if x.Type != "button" {
				last++
			}
		}
		next := func(at int) {
			if at+1 < last {
				inputs[at+1].Focus()
				return
			}
			a.submitLogin(f)
		}
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			for i, x := range f.fields {
				if x.Type == "button" {
					kit.PlainButton(x.Name).Disabled(f.busy).OnClick(func() { a.loginButton(f, x) })
					continue
				}
				myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					myui.Text(x.Name).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					at, key := len(inputs), myui.ReturnNext
					if at+1 == last {
						key = myui.ReturnGo
					}
					inputs = append(inputs, textInput(f.values[i]).Password(x.Type == "password").
						Capitalize(myui.CapitalizeNone).Autocorrect(false).ReturnKey(key).
						OnSubmit(func() { next(at) }).
						Label(locales.LoginInputLabelPrefix(x.Name)).Style(s.Width(s.Fill)))
				})
			}
		})
		myui.Show(func() bool { return f.err.Get() != "" }, func() {
			myui.Text(f.err).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
		})
		if a.cfg.SecretsNote != nil && !f.broken {
			myui.Text(locales.LoginInfoPrefix()+a.cfg.SecretsNote()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { a.login.Set(nil) })
			if !f.broken {
				kit.PlainPrimaryButton(func() string {
					if f.busy.Get() {
						return locales.LoginBusy()
					}
					return locales.LoginAction()
				}).Label(locales.LoginSubmitLabel()).Disabled(f.busy).OnClick(func() { a.submitLogin(f) })
			}
		})
	})
}

// loginButton does what a button of the source's own form says.
func (a *App) loginButton(f *loginForm, x source.LoginField) {
	action := strings.TrimSpace(x.Action)
	switch {
	case action == "":
	case text.IsAbsURL(action):
		if a.cfg.OpenURL != nil {
			go func() {
				if err := a.cfg.OpenURL(action); err != nil {
					a.Toast(locales.LoginOpenWebFailedPrefix()+formatError(err), true)
				}
			}()
		}
	default:
		data := f.data()
		a.runLoginForm(f, func(ctx context.Context) error { return a.cfg.Engine.LoginAction(ctx, f.src, action, data) }, func() {})
	}
}

func (a *App) openWebLogin(src *model.BookSource, done func()) {
	if a.cfg.OpenLoginPage == nil {
		a.Toast(locales.LoginUnavailable(), true)
		return
	}
	w := &webLogin{
		src:     src,
		page:    myui.NewSignalFunc[LoginPage](nil, nil),
		url:     myui.NewSignal(""),
		loading: myui.NewSignal(true),
		err:     myui.NewSignal(""),
		doubt:   myui.NewSignal(false),
		busy:    myui.NewSignal(false),
		back:    a.screen.Peek(),
		done:    done,
	}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	a.web.Set(w)
	a.screen.Set(ScreenWebLogin)
	go func() {
		p, err := a.newLoginPage(w)
		a.post(func() {
			switch {
			case a.web.Peek() != w:
				if p != nil {
					go p.Close()
				}
			case err != nil:
				w.err.Set(locales.LoginOpenPageFailedPrefix() + formatError(err))
			default:
				w.page.Set(p)
			}
		})
	}()
}

func (a *App) newLoginPage(w *webLogin) (LoginPage, error) {
	o, err := a.cfg.Engine.WebLogin(w.ctx, w.src)
	if err != nil {
		return nil, err
	}
	return a.cfg.OpenLoginPage(w.ctx, o, LoginPageEvents{
		OnURL: func(url string) {
			a.post(func() {
				w.url.Set(url)
				w.err.Set("")
				w.doubt.Set(false)
			})
		},
		OnFinish: func() { a.post(func() { w.loading.Set(false) }) },
		OnFail:   func(msg string) { a.post(func() { w.loading.Set(false); w.err.Set(msg) }) },
	})
}

// closeWebLogin goes back to where the login was started.
func (a *App) closeWebLogin(w *webLogin) {
	if a.web.Peek() != w {
		return
	}
	w.cancel()
	a.web.Set(nil)
	a.screen.Set(w.back)
	if p := w.page.Peek(); p != nil {
		go p.Close()
	}
}

// webLoginBack is the phone's back button: first through the pages.
func (a *App) webLoginBack(w *webLogin) {
	p := w.page.Peek()
	if p == nil {
		a.closeWebLogin(w)
		return
	}
	go func() {
		if !p.Back() {
			a.post(func() { a.closeWebLogin(w) })
		}
	}()
}

// finishWebLogin keeps the cookies of the page. force skips asking the site.
func (a *App) finishWebLogin(w *webLogin, force bool) {
	p := w.page.Peek()
	if p == nil || w.busy.Peek() {
		return
	}
	w.busy.Set(true)
	w.err.Set("")
	w.doubt.Set(false)
	go func() {
		ctx, cancel := host.WithTimeout(w.ctx, 25*time.Second)
		defer cancel()
		checked := false
		cookies, err := p.Cookies(ctx)
		if err == nil && cookies == "" {
			err = errors.New(locales.LoginNoCookies())
		}
		if err == nil {
			checked, err = a.cfg.Engine.SaveWebLogin(ctx, w.src, cookies, force)
		}
		a.post(func() {
			if a.web.Peek() != w {
				return
			}
			w.busy.Set(false)
			switch {
			case errors.Is(err, source.ErrNotLoggedIn):
				w.doubt.Set(true)
				w.err.Set(locales.LoginStillRequired())
			case err != nil:
				w.err.Set(formatError(err))
			default:
				a.closeWebLogin(w)
				msg := locales.LoginSavedPrefix() + w.src.Name
				if !checked {
					msg += locales.LoginUnverifiedSuffix()
				}
				a.loginKept(w.done, msg)
			}
		})
	}()
}

func (a *App) webLoginView() {
	w := a.web.Peek()
	if w == nil {
		return
	}
	// Escape is left to the page, whose own pop-ups use it.
	myui.Shortcut(0, myui.KeyBack, func() { a.webLoginBack(w) })
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(10, 12),
			s.Gap(8),
		).Children(func() {
			kit.PlainButton(locales.KitCancel()).Label(locales.LoginCancelLabel()).OnClick(func() { a.closeWebLogin(w) })
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					myui.Text(locales.LoginTitlePrefix()+w.src.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					myui.Show(func() bool { return w.page.Get() != nil && w.loading.Get() && w.err.Get() == "" }, func() {
						myui.Spinner().Label(locales.LoginLoadingPage()).Style(s.Width(14), s.Height(14))
					})
				})
				// Where a password is about to go must be plain to see.
				myui.Text(func() string {
					if u := w.url.Get(); u != "" {
						return text.BaseURL(u)
					}
					return locales.LoginOpeningURL()
				}).Label(locales.LoginCurrentSite()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
			kit.PlainButton(locales.LoginRefresh()).Label(locales.LoginRefreshLabel()).Disabled(func() bool { return w.page.Get() == nil }).OnClick(func() {
				if p := w.page.Peek(); p != nil {
					w.err.Set("")
					w.loading.Set(true)
					go p.Reload()
				}
			})
			kit.PlainPrimaryButton(func() string {
				if w.busy.Get() {
					return locales.LoginConfirming()
				}
				return locales.LoginFinish()
			}).Label(locales.LoginFinish()).Disabled(func() bool { return w.page.Get() == nil || w.busy.Get() }).OnClick(func() {
				a.finishWebLogin(w, false)
			})
		})
		myui.Show(func() bool { return w.err.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Gap(8), s.Background(s.Palette.Surface)).Children(func() {
				myui.Text(w.err).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.Danger))
				myui.Show(w.doubt, func() {
					kit.PlainButton(locales.LoginForceSave()).OnClick(func() { a.finishWebLogin(w, true) })
				})
			})
		})
		myui.Dynamic(func() {
			p := w.page.Get()
			if p == nil {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					myui.Show(func() bool { return w.err.Get() == "" }, func() { myui.Spinner().Label(locales.LoginOpeningPage()) })
				})
				return
			}
			myui.WebView(p.View()).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		})
	})
}

// loginButtons are the controls of a source that can be logged in to.
func (a *App) loginButtons(src *model.BookSource, saved bool) {
	if !canLogin(src) {
		return
	}
	label := locales.LoginAction()
	if saved {
		label = locales.LoginRelogin()
	}
	kit.PlainButton(label).Label(locales.LoginSourceLabelPrefix() + src.Name).OnClick(func() { a.startLogin(src, nil) })
	if saved {
		kit.PlainButton(locales.LoginLogout()).Label(locales.LoginLogoutLabelPrefix() + src.Name).OnClick(func() { a.logout(src) })
	}
}
