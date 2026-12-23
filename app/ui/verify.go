package ui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

const defaultVerifyWait = 10 * time.Minute

// BrowserPageOptions describe a page that a source wants the user to open.
type BrowserPageOptions struct {
	SourceURL    string
	SourceName   string
	URL          string
	UserAgent    string
	Cookies      string
	AllowBadCert bool
}

// BrowserPage is a visible web page that can also return its current HTML.
type BrowserPage interface {
	LoginPage
	HTML(context.Context) (string, error)
}

type verifyKind int

const (
	verifyOpen verifyKind = iota
	verifyAwait
	verifyCode
	verifyExternal
)

type verifyResult struct {
	body string
	code string
	err  error
}

type verifyRequest struct {
	kind     verifyKind
	src      *model.BookSource
	pageOpts BrowserPageOptions
	url      string
	title    string
	mime     string
	key      string

	origin context.Context // carries the search prompt scope
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	shown  chan struct{}

	waiters    int
	awaits     int // blocking page callers that need a result, not only the visible page
	finished   bool
	canceled   bool
	shownClose bool
	page       BrowserPage
	closed     bool
	result     verifyResult
	prompt     *verifyPrompt
}

// verifyManager serializes all source prompts and implements host.Browser.
type verifyManager struct {
	app    *App
	prompt *myui.Signal[*verifyPrompt]

	mu      sync.Mutex
	limit   time.Duration
	active  *verifyRequest
	queue   []*verifyRequest
	shared  map[string]*verifyRequest
	pending int // page opening or closing work that the next prompt must wait for
}

type verifyPrompt struct {
	req     *verifyRequest
	page    *myui.Signal[BrowserPage]
	image   *myui.Signal[myui.ImageSource]
	loading *myui.Signal[bool]
	err     *myui.Signal[string]
	url     *myui.Signal[string]
	code    *myui.Signal[string]
	busy    *myui.Signal[bool]
	finish  *myui.Signal[bool]
	imageAt uint64
}

func newVerifyManager(app *App) *verifyManager {
	return &verifyManager{
		app:    app,
		prompt: myui.NewSignal[*verifyPrompt](nil),
		limit:  defaultVerifyWait,
		shared: map[string]*verifyRequest{},
	}
}

// Open shows a page and returns after it is visible. Its close button belongs
// to the user rather than to the script that asked for it.
func (v *verifyManager) Open(ctx context.Context, sourceKey, rawURL, title string) error {
	if err := v.canPrompt(ctx, sourceKey); err != nil {
		return err
	}
	if !text.IsAbsURL(rawURL) {
		return fmt.Errorf("%s", locales.VerifyNotWebURL(rawURL))
	}
	src, pageOpts, err := v.prepare(ctx, sourceKey, rawURL)
	if err != nil {
		return err
	}
	waitCtx, endWait := host.BeginUserWait(ctx, v.waitLimit())
	defer endWait()

	key := fmt.Sprintf("page\x00%s\x00%s", sourceKey, rawURL)
	req := v.join(key, false, func() *verifyRequest {
		reqCtx, cancel := context.WithCancel(context.Background())
		return &verifyRequest{
			kind: verifyOpen, src: src, pageOpts: pageOpts, url: rawURL, title: title,
			key: key, origin: ctx, ctx: reqCtx, cancel: cancel, done: make(chan struct{}),
			shown: make(chan struct{}), waiters: 1,
		}
	})
	select {
	case <-req.shown:
		v.openShown(req)
		return nil
	case <-req.done:
		return req.result.err
	case <-waitCtx.Done():
		cause := waitCause(ctx, waitCtx)
		select {
		case <-req.shown:
			v.openShown(req)
			return nil
		default:
		}
		v.leave(req, cause, false)
		select {
		case <-req.shown:
			v.openShown(req)
			return nil
		case <-req.done:
			return req.result.err
		default:
			return cause
		}
	}
}

// OpenAwait shows a verification page and waits for the user's result.
func (v *verifyManager) OpenAwait(ctx context.Context, sourceKey, rawURL, title string, refetch bool) (string, error) {
	if err := v.canPrompt(ctx, sourceKey); err != nil {
		return "", err
	}
	if !text.IsAbsURL(rawURL) {
		return "", fmt.Errorf("%s", locales.VerifyNotWebURL(rawURL))
	}
	src, pageOpts, err := v.prepare(ctx, sourceKey, rawURL)
	if err != nil {
		return "", err
	}
	waitCtx, endWait := host.BeginUserWait(ctx, v.waitLimit())
	defer endWait()

	key := fmt.Sprintf("page\x00%s\x00%s", sourceKey, rawURL)
	req := v.join(key, true, func() *verifyRequest {
		reqCtx, cancel := context.WithCancel(context.Background())
		return &verifyRequest{
			kind: verifyAwait, src: src, pageOpts: pageOpts, url: rawURL, title: title,
			key: key, origin: ctx, ctx: reqCtx, cancel: cancel, done: make(chan struct{}), shown: make(chan struct{}), waiters: 1,
		}
	})
	res, err := v.wait(ctx, waitCtx, req)
	if errors.Is(err, host.ErrPromptCanceled) {
		host.SuppressPrompts(ctx, sourceKey)
	}
	if err != nil {
		return "", err
	}
	return res.body, nil
}

// Code asks the user to read a verification image.
func (v *verifyManager) Code(ctx context.Context, sourceKey, imageURL string) (string, error) {
	if err := v.canPrompt(ctx, sourceKey); err != nil {
		return "", err
	}
	src, err := v.source(ctx, sourceKey)
	if err != nil {
		return "", err
	}
	if _, ok := text.DataURI(imageURL); !ok && !text.IsAbsURL(imageURL) {
		return "", fmt.Errorf("%s", locales.VerifyCodeURLInvalid(imageURL))
	}
	waitCtx, endWait := host.BeginUserWait(ctx, v.waitLimit())
	defer endWait()

	key := fmt.Sprintf("code\x00%s\x00%s", sourceKey, imageURL)
	req := v.join(key, false, func() *verifyRequest {
		reqCtx, cancel := context.WithCancel(context.Background())
		return &verifyRequest{
			kind: verifyCode, src: src, url: imageURL, key: key, ctx: reqCtx, cancel: cancel,
			origin: ctx, done: make(chan struct{}), waiters: 1,
		}
	})
	res, err := v.wait(ctx, waitCtx, req)
	if errors.Is(err, host.ErrPromptCanceled) {
		host.SuppressPrompts(ctx, sourceKey)
	}
	if err != nil {
		return "", err
	}
	return res.code, nil
}

// External asks before handing an address to another program.
func (v *verifyManager) External(ctx context.Context, sourceKey, rawURL, mime string) error {
	if err := v.canPrompt(ctx, sourceKey); err != nil {
		return err
	}
	u, err := allowedExternalURL(rawURL)
	if err != nil {
		return err
	}
	src, err := v.source(ctx, sourceKey)
	if err != nil {
		return err
	}
	waitCtx, endWait := host.BeginUserWait(ctx, v.waitLimit())
	defer endWait()

	key := fmt.Sprintf("external\x00%s\x00%s", sourceKey, u)
	req := v.join(key, false, func() *verifyRequest {
		reqCtx, cancel := context.WithCancel(context.Background())
		return &verifyRequest{
			kind: verifyExternal, src: src, url: u, mime: strings.TrimSpace(mime), key: key,
			origin: ctx, ctx: reqCtx, cancel: cancel, done: make(chan struct{}), waiters: 1,
		}
	})
	res, err := v.wait(ctx, waitCtx, req)
	if errors.Is(err, host.ErrPromptCanceled) {
		host.SuppressPrompts(ctx, sourceKey)
	}
	if err != nil {
		return err
	}
	return res.err
}

func (v *verifyManager) canPrompt(ctx context.Context, sourceKey string) error {
	if host.IsSilent(ctx) {
		return host.ErrPromptSilent
	}
	if host.PromptsSuppressed(ctx, sourceKey) {
		return host.ErrPromptSuppressed
	}
	return nil
}

func (v *verifyManager) source(ctx context.Context, sourceKey string) (*model.BookSource, error) {
	if v.app.cfg.Store == nil || v.app.cfg.Engine == nil {
		return nil, fmt.Errorf("%s%w", locales.VerifyEnvUnavailablePrefix(), host.ErrUnavailable)
	}
	src, err := v.app.cfg.Store.Source(sourceKey)
	if err != nil {
		return nil, fmt.Errorf("%s%w", locales.VerifyReadSourceFailedPrefix(), err)
	}
	if src == nil {
		return nil, fmt.Errorf("%s", locales.VerifySourceNotFound(sourceKey))
	}
	return src, nil
}

func (v *verifyManager) prepare(ctx context.Context, sourceKey, rawURL string) (*model.BookSource, BrowserPageOptions, error) {
	src, err := v.source(ctx, sourceKey)
	if err != nil {
		return nil, BrowserPageOptions{}, err
	}
	info := v.app.cfg.Engine.VerificationPage(ctx, src)
	if text.SubDomain(rawURL) != text.SubDomain(src.URL) {
		info.Cookies = "" // another site's page must not get them
	}
	return src, BrowserPageOptions{
		SourceURL: info.SourceURL, SourceName: info.SourceName, URL: rawURL,
		UserAgent: info.UserAgent, Cookies: info.Cookies, AllowBadCert: info.AllowBadCert,
	}, nil
}

func (v *verifyManager) waitLimit() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.limit <= 0 {
		return defaultVerifyWait
	}
	return v.limit
}

func (v *verifyManager) setWaitLimit(d time.Duration) {
	v.mu.Lock()
	v.limit = d
	v.mu.Unlock()
}

func (v *verifyManager) join(key string, await bool, makeReq func() *verifyRequest) *verifyRequest {
	v.mu.Lock()
	if req := v.shared[key]; req != nil && !req.finished && !req.canceled {
		req.waiters++
		var prompt *verifyPrompt
		if await {
			req.awaits++
			prompt = req.prompt
		}
		v.mu.Unlock()
		if prompt != nil {
			v.app.post(func() { prompt.finish.Set(true) })
		}
		return req
	}
	req := makeReq()
	if await {
		req.awaits = 1
	}
	v.shared[key] = req
	v.queue = append(v.queue, req)
	v.mu.Unlock()
	v.postPump()
	return req
}

func (v *verifyManager) openShown(req *verifyRequest) {
	v.mu.Lock()
	if req.waiters > 0 {
		req.waiters--
	}
	v.mu.Unlock()
}

func (v *verifyManager) wait(ctx context.Context, waitCtx context.Context, req *verifyRequest) (verifyResult, error) {
	select {
	case <-req.done:
		return req.result, req.result.err
	case <-waitCtx.Done():
		cause := waitCause(ctx, waitCtx)
		v.leave(req, cause, req.kind == verifyAwait)
		select {
		case <-req.done:
			return req.result, req.result.err
		default:
		}
		return verifyResult{}, cause
	}
}

func waitCause(ctx, waitCtx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		return host.ErrPromptTimeout
	}
	return waitCtx.Err()
}

func (v *verifyManager) leave(req *verifyRequest, cause error, await bool) {
	v.mu.Lock()
	if req.finished || req.canceled {
		v.mu.Unlock()
		return
	}
	var prompt *verifyPrompt
	if await && req.awaits > 0 {
		req.awaits--
		if req.awaits == 0 {
			prompt = req.prompt
		}
	}
	if req.waiters > 0 {
		req.waiters--
	}
	if req.kind == verifyOpen && req.shownClose {
		v.mu.Unlock()
		if prompt != nil {
			v.app.post(func() { prompt.finish.Set(false) })
		}
		return
	}
	if req.waiters > 0 {
		v.mu.Unlock()
		if prompt != nil {
			v.app.post(func() { prompt.finish.Set(false) })
		}
		return
	}
	req.canceled = true
	if req.key != "" && v.shared[req.key] == req {
		delete(v.shared, req.key)
	}
	if v.active != req {
		v.removeQueuedLocked(req)
	}
	v.mu.Unlock()
	v.finish(req, verifyResult{err: cause})
}

func (v *verifyManager) removeQueuedLocked(req *verifyRequest) {
	for i, q := range v.queue {
		if q == req {
			v.queue = append(v.queue[:i], v.queue[i+1:]...)
			return
		}
	}
}

func (v *verifyManager) postPump() { v.app.post(v.pumpUI) }

// pumpUI runs on the UI goroutine and activates the next waiting prompt.
func (v *verifyManager) pumpUI() {
	v.mu.Lock()
	if v.active == nil && v.pending > 0 {
		v.mu.Unlock()
		v.prompt.Set(nil)
		return
	}
	if v.active == nil && v.pending == 0 {
		for len(v.queue) > 0 {
			req := v.queue[0]
			v.queue = v.queue[1:]
			if req.finished || req.canceled {
				continue
			}
			v.active = req
			break
		}
	}
	req := v.active
	if req == nil {
		v.mu.Unlock()
		v.prompt.Set(nil)
		return
	}
	if req.prompt != nil {
		p := req.prompt
		v.mu.Unlock()
		v.prompt.Set(p)
		return
	}
	p := newVerifyPrompt(req)
	v.mu.Unlock()

	v.mu.Lock()
	if v.active != req || req.finished || req.canceled {
		v.mu.Unlock()
		v.postPump()
		return
	}
	req.prompt = p
	v.mu.Unlock()
	v.prompt.Set(p)

	switch req.kind {
	case verifyOpen, verifyAwait:
		v.startPage(req, p)
	case verifyCode:
		v.loadImage(p, p.imageAt)
	}
}

func newVerifyPrompt(req *verifyRequest) *verifyPrompt {
	return &verifyPrompt{
		req:     req,
		page:    myui.NewSignal[BrowserPage](nil),
		image:   myui.NewSignal[myui.ImageSource](nil),
		loading: myui.NewSignal(req.kind == verifyCode),
		err:     myui.NewSignal(""),
		url:     myui.NewSignal(req.url),
		code:    myui.NewSignal(""),
		busy:    myui.NewSignal(false),
		finish:  myui.NewSignal(req.awaits > 0),
	}
}

func (v *verifyManager) startPage(req *verifyRequest, p *verifyPrompt) {
	if v.app.cfg.OpenBrowserPage == nil {
		v.finish(req, verifyResult{err: fmt.Errorf("%s%w", locales.VerifyPageEnvUnavailablePrefix(), host.ErrUnavailable)})
		return
	}
	v.mu.Lock()
	v.pending++
	v.mu.Unlock()
	go func() {
		defer v.postPump()
		page, err := v.app.cfg.OpenBrowserPage(req.ctx, req.pageOpts, LoginPageEvents{
			OnURL: func(url string) {
				v.app.post(func() {
					if v.prompt.Peek() == p {
						p.url.Set(url)
						p.err.Set("")
					}
				})
			},
			OnFail: func(msg string) {
				v.app.post(func() {
					if v.prompt.Peek() == p {
						p.err.Set(msg)
					}
				})
			},
		})

		v.mu.Lock()
		v.pending--
		attach := err == nil && page != nil && !req.finished
		if attach {
			req.page = page
			if !req.shownClose {
				req.shownClose = true
				close(req.shown)
			}
		} else if page != nil && !req.closed {
			req.closed = true
			v.pending++
		}
		v.mu.Unlock()

		if attach {
			v.app.post(func() {
				if v.prompt.Peek() == p {
					p.page.Set(page)
				}
			})
		}
		if page != nil && !attach {
			v.closePage(page)
		}
		if err != nil {
			v.finish(req, verifyResult{err: fmt.Errorf("%s%w", locales.VerifyOpenPageFailedPrefix(), err)})
			return
		}
		if page == nil {
			v.finish(req, verifyResult{err: errors.New(locales.VerifyNoPageReturned())})
			return
		}
	}()
}

func (v *verifyManager) closePage(page BrowserPage) {
	go func() {
		page.Close()
		v.mu.Lock()
		v.pending--
		v.mu.Unlock()
		v.postPump()
	}()
}

func (v *verifyManager) loadImage(p *verifyPrompt, at uint64) {
	p.loading.Set(true)
	p.err.Set("")
	req := p.req
	go func() {
		ctx, cancel := context.WithTimeout(req.ctx, 20*time.Second)
		defer cancel()
		src, err := v.image(ctx, req)
		v.app.post(func() {
			if v.prompt.Peek() != p || p.imageAt != at {
				return
			}
			p.loading.Set(false)
			if err != nil {
				p.image.Set(nil)
				p.err.Set(formatError(err))
				return
			}
			p.image.Set(src)
		})
	}()
}

func (v *verifyManager) image(ctx context.Context, req *verifyRequest) (myui.ImageSource, error) {
	var data []byte
	if encoded, ok := text.DataURI(req.url); ok {
		var err error
		data, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(encoded)
		}
		if err != nil {
			return nil, fmt.Errorf("%s%w", locales.VerifyImageDataInvalidPrefix(), err)
		}
	} else {
		var err error
		data, err = v.app.cfg.Engine.VerificationImage(ctx, req.src, req.url)
		if err != nil {
			return nil, err
		}
	}
	img, err := myui.DecodeImage(data)
	if err != nil {
		return nil, fmt.Errorf("%s%w", locales.VerifyImageDecodeFailedPrefix(), err)
	}
	return img, nil
}

func (v *verifyManager) finish(req *verifyRequest, res verifyResult) {
	v.mu.Lock()
	if req.finished {
		v.mu.Unlock()
		return
	}
	req.finished = true
	req.result = res
	if errors.Is(res.err, host.ErrPromptCanceled) && req.origin != nil && req.src != nil {
		host.SuppressPrompts(req.origin, req.src.URL)
	}
	close(req.done)
	if req.key != "" && v.shared[req.key] == req {
		delete(v.shared, req.key)
	}
	if v.active == req {
		v.active = nil
	}
	var page BrowserPage
	if req.page != nil && !req.closed {
		req.closed = true
		page = req.page
		v.pending++
	}
	req.cancel()
	v.mu.Unlock()

	if page != nil {
		v.closePage(page)
	}
	v.postPump()
}

func (v *verifyManager) cancelActive(req *verifyRequest) {
	v.finish(req, verifyResult{err: host.ErrPromptCanceled})
}

func (a *App) verifyDialog() {
	myui.Watch(a.verify.prompt.Get, func(p, was *verifyPrompt) {
		if was != nil && p != was { // closed by the dialog itself; no effect once finished
			a.verify.cancelActive(was.req)
		}
	})
	c := myui.Current()
	myui.DialogFor(a.verify.prompt, func(p *verifyPrompt, panel myui.Element) {
		commitTextOnTap(c, panel)
		switch p.req.kind {
		case verifyCode:
			a.verifyCodePanel(p, panel)
		case verifyExternal:
			a.verifyExternalPanel(p, panel)
		default:
			a.verifyPagePanel(p, panel)
		}
	})
}

func (a *App) verifyPagePanel(p *verifyPrompt, panel myui.Element) {
	req := p.req
	panel.OverlayShortcut(0, myui.KeyBack, func() { a.verifyBack(p) })
	panel.Label(locales.VerifyPageDialogLabel()).Style(
		s.Width(s.Percent(96)), s.MaxWidth(s.Percent(96)), s.Height(s.Percent(94)),
		s.Padding(0), s.Gap(0), s.Radius(kit.RadiusSheet),
	)
	title := strings.TrimSpace(req.title)
	if title == "" {
		title = locales.VerifyDefaultTitle()
	}
	myui.Row().Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 12), s.Gap(8),
		s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
	).Children(func() {
		kit.PlainButton(locales.SourceClose()).Label(locales.VerifyClosePage()).Disabled(p.busy).OnClick(func() { a.verify.cancelActive(req) })
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			myui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
			myui.Text(func() string {
				name := req.pageOpts.SourceName
				if name == "" {
					name = req.src.Name
				}
				u := p.url.Get()
				if u == "" {
					return name
				}
				return name + " · " + text.BaseURL(u)
			}).Label(locales.VerifyCurrentSite()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		kit.PlainButton(locales.VerifyRefresh()).Label(locales.VerifyRefreshLabel()).Disabled(func() bool { return p.page.Get() == nil || p.busy.Get() }).OnClick(func() {
			if page := p.page.Peek(); page != nil {
				p.err.Set("")
				go page.Reload()
			}
		})
	})
	myui.Show(func() bool { return p.err.Get() != "" }, func() {
		myui.Text(p.err).Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.FontSize(12), s.TextColor(s.Palette.Danger), s.Background(s.Palette.Surface))
	})
	myui.Dynamic(func() {
		page := p.page.Get()
		if page == nil {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				myui.Show(func() bool { return p.err.Get() == "" }, func() { myui.Spinner().Label(locales.VerifyOpeningPage()) })
			})
			return
		}
		myui.WebView(page.View()).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	})
	myui.Show(p.finish, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 12), s.Gap(8),
			s.Justify(s.End), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border),
		).Children(func() {
			kit.PlainButton(locales.KitCancel()).Label(locales.VerifyCancel()).Disabled(p.busy).OnClick(func() { a.verify.cancelActive(req) })
			kit.PlainPrimaryButton(func() string {
				if p.busy.Get() {
					return locales.VerifyFinishing()
				}
				return locales.VerifyDone()
			}).Label(locales.VerifyComplete()).Disabled(func() bool { return p.page.Get() == nil || p.busy.Get() }).OnClick(func() { a.finishVerifyPage(p) })
		})
	})
}

func (a *App) verifyBack(p *verifyPrompt) {
	if p.req.kind != verifyOpen && p.req.kind != verifyAwait {
		a.verify.cancelActive(p.req)
		return
	}
	page := p.page.Peek()
	if page == nil {
		a.verify.cancelActive(p.req)
		return
	}
	go func() {
		if !page.Back() {
			a.post(func() { a.verify.cancelActive(p.req) })
		}
	}()
}

func (a *App) finishVerifyPage(p *verifyPrompt) {
	if p.busy.Peek() || p.page.Peek() == nil {
		return
	}
	p.busy.Set(true)
	p.err.Set("")
	req, page := p.req, p.page.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(req.ctx, 20*time.Second)
		defer cancel()
		html, err := page.HTML(ctx)
		if err == nil {
			var cookies string
			cookies, err = page.Cookies(ctx)
			if err == nil {
				err = a.cfg.Engine.StoreVerificationCookies(req.src, cookies)
			}
		}
		a.post(func() {
			if a.verify.prompt.Peek() != p {
				return
			}
			if err != nil {
				p.busy.Set(false)
				p.err.Set(formatError(err))
				return
			}
			a.verify.finish(req, verifyResult{body: html})
		})
	}()
}

func (a *App) verifyCodePanel(p *verifyPrompt, panel myui.Element) {
	req := p.req
	panel.OverlayShortcut(0, myui.KeyBack, func() { a.verify.cancelActive(req) })
	panel.Label(locales.VerifyCodeTitle()).Style(s.Width(360), s.MaxWidth(s.Percent(92)), s.Gap(12))
	myui.Text(locales.VerifyCodeTitlePrefix()+req.src.Name).Style(s.FontSize(17), s.FontWeight(s.Bold))
	myui.Dynamic(func() {
		img := p.image.Get()
		if img == nil {
			myui.Row().Style(s.Width(s.Fill), s.Height(120), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				if p.loading.Get() {
					myui.Spinner().Label(locales.VerifyLoadingImage())
				} else {
					kit.PlainButton(locales.VerifyReload()).Label(locales.VerifyReloadLabel()).OnClick(func() {
						p.imageAt++
						a.verify.loadImage(p, p.imageAt)
					})
				}
			})
			return
		}
		myui.Image(func() myui.ImageSource { return p.image.Get() }).Label(locales.VerifyImageLabel()).OnClick(func() {
			if !p.loading.Peek() {
				p.imageAt++
				a.verify.loadImage(p, p.imageAt)
			}
		}).Style(s.Width(s.Fill), s.Height(120), s.Radius(kit.RadiusXL), s.Background(s.Palette.Surface))
	})
	myui.Show(func() bool { return p.err.Get() != "" }, func() {
		myui.Text(p.err).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
	})
	textInput(p.code).Placeholder(locales.VerifyCodePlaceholder()).Capitalize(myui.CapitalizeNone).Autocorrect(false).
		ReturnKey(myui.ReturnDone).OnSubmit(func() { a.confirmVerifyCode(p) }).Label(locales.VerifyCodeInputLabel()).Style(s.Width(s.Fill))
	myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
		kit.PlainButton(locales.KitCancel()).OnClick(func() { a.verify.cancelActive(req) })
		kit.PlainPrimaryButton(locales.VerifyConfirm()).Label(locales.VerifyConfirmCodeLabel()).OnClick(func() { a.confirmVerifyCode(p) })
	})
}

func (a *App) confirmVerifyCode(p *verifyPrompt) {
	code := strings.TrimSpace(p.code.Peek())
	if code == "" {
		p.err.Set(locales.VerifyCodeRequired())
		return
	}
	a.verify.finish(p.req, verifyResult{code: code})
}

func (a *App) verifyExternalPanel(p *verifyPrompt, panel myui.Element) {
	req := p.req
	panel.OverlayShortcut(0, myui.KeyBack, func() { a.verify.cancelActive(req) })
	panel.Label(locales.VerifyExternalTitle()).Style(s.Width(460), s.MaxWidth(s.Percent(92)), s.Gap(12))
	name := req.src.Name
	if name == "" {
		name = req.src.URL
	}
	myui.Text(locales.VerifyExternalDesc(name, req.url)).Style(s.FontSize(15), s.FontWeight(s.Semibold))
	kind := req.mime
	if kind == "" {
		kind = locales.VerifyMimeAuto()
	}
	myui.Text(locales.VerifyMimeLabel(kind)).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
		kit.PlainButton(locales.KitCancel()).OnClick(func() { a.verify.cancelActive(req) })
		kit.PlainPrimaryButton(func() string {
			if p.busy.Get() {
				return locales.VerifyOpeningExternal()
			}
			return locales.VerifyOpenExternal()
		}).Disabled(p.busy).OnClick(func() {
			if p.busy.Peek() {
				return
			}
			p.busy.Set(true)
			go func() {
				var err error
				if a.cfg.OpenURL == nil {
					err = fmt.Errorf("%s%w", locales.VerifyExternalEnvUnavailablePrefix(), host.ErrUnavailable)
				} else {
					err = a.cfg.OpenURL(req.url)
				}
				a.post(func() {
					if a.verify.prompt.Peek() != p {
						return
					}
					p.busy.Set(false)
					if err != nil {
						a.verify.finish(req, verifyResult{err: err})
						return
					}
					a.verify.finish(req, verifyResult{})
				})
			}()
		})
	})
}

func allowedExternalURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := neturl.Parse(raw)
	if err != nil || u.Scheme == "" {
		return "", errors.New(locales.VerifyUnsupportedURL())
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
		if u.Host == "" {
			return "", errors.New(locales.VerifyURLMissingHost(scheme))
		}
	case "mailto", "tel":
		if strings.TrimSpace(strings.TrimPrefix(raw, u.Scheme+":")) == "" {
			return "", errors.New(locales.VerifyURLEmpty(scheme))
		}
	default:
		return "", errors.New(locales.VerifyUnsupportedScheme(scheme))
	}
	return raw, nil
}
