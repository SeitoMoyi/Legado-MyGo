package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

type fakeBrowserPage struct {
	view  myui.TestWebView
	mu    sync.Mutex
	jar   string
	html  string
	page  int
	close atomic.Int32

	htmlErr    error
	cookiesErr error
}

func (p *fakeBrowserPage) View() myui.NativeWebView { return &p.view }
func (p *fakeBrowserPage) Reload()                  {}
func (p *fakeBrowserPage) Close()                   { p.close.Add(1) }

func (p *fakeBrowserPage) Cookies(context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.jar, p.cookiesErr
}

func (p *fakeBrowserPage) HTML(context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.html, p.htmlErr
}

func (p *fakeBrowserPage) Back() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.page--
	return p.page >= 0
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 220, G: 30, B: 40, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func saveVerifySource(t *testing.T, app *App, header string) *model.BookSource {
	t.Helper()
	src := &model.BookSource{
		URL: "https://verify.example.test", Name: "验证站", Enabled: true,
		EnabledCookies: true, Header: header,
	}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	return src
}

func waitVerifyAnswer[T any](t *testing.T, tt *myui.Tester, ch <-chan T, desc string) T {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		select {
		case v := <-ch:
			return v
		default:
			time.Sleep(15 * time.Millisecond)
		}
	}
	t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
	var zero T
	return zero
}

func TestVerifyPageStoresCookiesAndReturnsHTML(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "verify.db"), nil)
	src := saveVerifySource(t, app, `{"User-Agent":"VerifyUA/1.0"}`)
	app.cfg.Engine.Net.Cookies.Set(src.URL, "sid=OLD")

	page := &fakeBrowserPage{html: "<html><body>checked</body></html>", jar: "sid=GOOD; cf_clearance=cf123"}
	opts := make(chan BrowserPageOptions, 1)
	app.cfg.OpenBrowserPage = func(_ context.Context, o BrowserPageOptions, _ LoginPageEvents) (BrowserPage, error) {
		opts <- o
		return page, nil
	}

	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	type answer struct {
		body string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		body, err := app.verify.OpenAwait(context.Background(), src.URL, src.URL+"/verify", "完成验证", false)
		done <- answer{body, err}
	}()
	waitUntil(t, tt, 3*time.Second, "verification page", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.page.Peek() != nil && tt.HasText("完成验证")
	})
	got := <-opts
	if got.SourceURL != src.URL || got.URL != src.URL+"/verify" || got.UserAgent != "VerifyUA/1.0" || got.Cookies != "sid=OLD" {
		t.Fatalf("page options = %+v", got)
	}
	click(t, tt, "完成验证")
	out := waitVerifyAnswer(t, tt, done, "OpenAwait after done")
	if out.err != nil || out.body != page.html {
		t.Fatalf("OpenAwait = %q, %v", out.body, out.err)
	}
	waitUntil(t, tt, 3*time.Second, "prompt to close", func() bool { return app.verify.prompt.Peek() == nil })
	if got := app.cfg.Engine.Net.Cookies.Get(src.URL); !strings.Contains(got, "sid=GOOD") || !strings.Contains(got, "cf_clearance=cf123") {
		t.Fatalf("cookies kept in engine = %q", got)
	}
	if got := db.Cookie(text.SubDomain(src.URL)); !strings.Contains(got, "cf_clearance=cf123") {
		t.Fatalf("cookies persisted in database = %q", got)
	}
	if app.screen.Peek() != ScreenMain {
		t.Fatalf("verification changed the screen to %v", app.screen.Peek())
	}
	// The page closes in the background, after the prompt.
	waitUntil(t, tt, 3*time.Second, "page to close once", func() bool { return page.close.Load() == 1 })
	assertCleanTester(t, tt)
}

func TestVerifyOpenShowsPageAndReturnsUntilClosed(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "open.db"), nil)
	src := saveVerifySource(t, app, "")
	page := &fakeBrowserPage{html: "<html>open</html>", jar: "sid=GOOD"}
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) { return page, nil }
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	done := make(chan error, 1)
	go func() {
		done <- app.verify.Open(context.Background(), src.URL, src.URL+"/open", "手动验证")
	}()
	waitUntil(t, tt, 3*time.Second, "open page", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.page.Peek() != nil && tt.HasText("手动验证") && tt.HasText("关闭验证页面")
	})
	if err := waitVerifyAnswer(t, tt, done, "non-blocking Open"); err != nil {
		t.Fatalf("Open returned %v after showing the page", err)
	}
	if page.close.Load() != 0 || app.verify.prompt.Peek() == nil {
		t.Fatal("Open waited for the page to be closed instead of returning once shown")
	}
	click(t, tt, "关闭验证页面")
	waitUntil(t, tt, 3*time.Second, "open page closed", func() bool {
		return app.verify.prompt.Peek() == nil && page.close.Load() == 1
	})
	if got := app.cfg.Engine.Net.Cookies.Get(src.URL); got != "" {
		t.Fatalf("closing an Open page saved cookies %q", got)
	}
	assertCleanTester(t, tt)
}

func TestVerifyOpenAndAwaitShareOnePage(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "open-await.db"), nil)
	src := saveVerifySource(t, app, "")
	page := &fakeBrowserPage{html: "<html>shared page</html>", jar: "cf_clearance=ok"}
	var opened atomic.Int32
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		opened.Add(1)
		return page, nil
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()

	if err := func() error {
		done := make(chan error, 1)
		go func() { done <- app.verify.Open(context.Background(), src.URL, src.URL+"/shared", "共享验证") }()
		return waitVerifyAnswer(t, tt, done, "first Open")
	}(); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() { second <- app.verify.Open(context.Background(), src.URL, src.URL+"/shared", "共享验证") }()
	if err := waitVerifyAnswer(t, tt, second, "second Open"); err != nil {
		t.Fatal(err)
	}
	await := make(chan verifyResult, 1)
	go func() {
		body, err := app.verify.OpenAwait(context.Background(), src.URL, src.URL+"/shared", "共享验证", false)
		await <- verifyResult{body: body, err: err}
	}()
	waitUntil(t, tt, 3*time.Second, "complete action on open page", func() bool { return tt.HasText("完成验证") })
	if opened.Load() != 1 {
		t.Fatalf("shared Open/OpenAwait opened %d pages", opened.Load())
	}
	click(t, tt, "完成验证")
	got := waitVerifyAnswer(t, tt, await, "shared OpenAwait")
	if got.err != nil || got.body != page.html {
		t.Fatalf("shared OpenAwait = %q, %v", got.body, got.err)
	}
	waitUntil(t, tt, 3*time.Second, "shared page closed", func() bool {
		return app.verify.prompt.Peek() == nil && page.close.Load() == 1
	})
	if !strings.Contains(app.cfg.Engine.Net.Cookies.Get(src.URL), "cf_clearance=ok") {
		t.Fatal("shared page cookies were not stored")
	}
	assertCleanTester(t, tt)
}

func TestVerifyCancelCloseBackAndContext(t *testing.T) {
	tests := []struct {
		name string
		act  func(t *testing.T, app *App, tt *myui.Tester, cancel context.CancelFunc)
		want error
	}{
		{
			name: "cancel",
			act: func(t *testing.T, _ *App, tt *myui.Tester, _ context.CancelFunc) {
				click(t, tt, "取消验证")
			},
			want: host.ErrPromptCanceled,
		},
		{
			name: "close",
			act: func(t *testing.T, _ *App, tt *myui.Tester, _ context.CancelFunc) {
				click(t, tt, "关闭验证页面")
			},
			want: host.ErrPromptCanceled,
		},
		{
			name: "back",
			act: func(t *testing.T, _ *App, tt *myui.Tester, _ context.CancelFunc) {
				tt.Key(0, myui.KeyBack)
			},
			want: host.ErrPromptCanceled,
		},
		{
			name: "context",
			act: func(_ *testing.T, _ *App, _ *myui.Tester, cancel context.CancelFunc) {
				cancel()
			},
			want: context.Canceled,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := newTestApp(t, filepath.Join(t.TempDir(), "cancel.db"), nil)
			src := saveVerifySource(t, app, "")
			page := &fakeBrowserPage{html: "<html>ok</html>", jar: "sid=GOOD"}
			app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) { return page, nil }
			tt := myui.NewTester(app.View, 400, 760)
			defer tt.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := app.verify.OpenAwait(ctx, src.URL, src.URL+"/verify", "验证", false)
				done <- err
			}()
			waitUntil(t, tt, 3*time.Second, "prompt", func() bool {
				p := app.verify.prompt.Peek()
				return p != nil && p.page.Peek() != nil && tt.HasText("验证")
			})
			tc.act(t, app, tt, cancel)
			err := waitVerifyAnswer(t, tt, done, "prompt cancellation")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			waitUntil(t, tt, 3*time.Second, "prompt closed", func() bool { return app.verify.prompt.Peek() == nil })
			if got := app.cfg.Engine.Net.Cookies.Get(src.URL); got != "" {
				t.Fatalf("canceled page saved cookies %q", got)
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestVerifyCancelWhilePageIsStillOpening(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "opening.db"), nil)
	src := saveVerifySource(t, app, "")
	started := make(chan struct{})
	release := make(chan struct{})
	page := &fakeBrowserPage{html: "<html>late</html>", jar: "sid=LATE"}
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		close(started)
		<-release
		return page, nil
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := app.verify.OpenAwait(ctx, src.URL, src.URL+"/slow", "慢页面", false)
		done <- err
	}()
	waitUntil(t, tt, 3*time.Second, "page bridge call", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	cancel()
	if err := waitVerifyAnswer(t, tt, done, "cancel during page open"); !errors.Is(err, context.Canceled) {
		t.Fatalf("open cancellation = %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "opening prompt closed", func() bool { return app.verify.prompt.Peek() == nil })
	close(release)
	waitUntil(t, tt, 3*time.Second, "late page closed", func() bool { return page.close.Load() == 1 })
	if got := app.cfg.Engine.Net.Cookies.Get(src.URL); got != "" {
		t.Fatalf("late page saved cookies %q", got)
	}
	assertCleanTester(t, tt)
}

func TestVerificationCodeImageReloadsWithSourceRequest(t *testing.T) {
	imgData := tinyPNG(t)
	var hits atomic.Int32
	var bad sync.Once
	var badMsg string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("X-Verify") != "yes" || r.Header.Get("User-Agent") != "VerifyUA/1.0" || !strings.Contains(r.Header.Get("Cookie"), "sid=pre") {
			bad.Do(func() { badMsg = fmt.Sprintf("headers=%v", r.Header) })
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imgData)
	}))
	defer srv.Close()

	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "code.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "验证码站", Enabled: true, EnabledCookies: true,
		Header: `{"User-Agent":"VerifyUA/1.0","X-Verify":"yes"}`,
	}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.cfg.Engine.Net.Cookies.Set(src.URL, "sid=pre")
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	type codeAnswer struct {
		code string
		err  error
	}
	done := make(chan codeAnswer, 1)
	go func() {
		code, err := app.verify.Code(context.Background(), src.URL, srv.URL+"/captcha.png")
		done <- codeAnswer{code, err}
	}()
	waitUntil(t, tt, 3*time.Second, "image loaded", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.image.Peek() != nil && !p.loading.Peek()
	})
	click(t, tt, "验证码图片，点击刷新")
	waitUntil(t, tt, 3*time.Second, "image reloaded", func() bool { return hits.Load() >= 2 })
	waitUntil(t, tt, 3*time.Second, "second image shown", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.image.Peek() != nil && !p.loading.Peek()
	})
	fill(t, tt, "验证码", "ab12")
	click(t, tt, "确定验证码")
	answer := waitVerifyAnswer(t, tt, done, "code dialog")
	if answer.err != nil || answer.code != "ab12" {
		t.Fatalf("code = %q, %v", answer.code, answer.err)
	}
	waitUntil(t, tt, 3*time.Second, "code prompt closed", func() bool { return app.verify.prompt.Peek() == nil })
	bad.Do(func() {})
	if badMsg != "" {
		t.Fatal(badMsg)
	}
	if hits.Load() != 2 {
		t.Fatalf("image requests = %d, want 2", hits.Load())
	}
	assertCleanTester(t, tt)
}

func TestExternalConfirmationAndSchemeAllowlist(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "external.db"), nil)
	src := saveVerifySource(t, app, "")
	src.Name = "外跳站"
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	opened := make(chan string, 1)
	app.cfg.OpenURL = func(url string) error { opened <- url; return nil }
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()

	done := make(chan error, 1)
	go func() {
		done <- app.verify.External(context.Background(), src.URL, "https://example.test/open?x=1", "text/html")
	}()
	waitUntil(t, tt, 3*time.Second, "external prompt", func() bool {
		return tt.HasText("书源 外跳站 想打开：https://example.test/open?x=1") && tt.HasText("应用类型：text/html")
	})
	click(t, tt, "打开")
	if err := waitVerifyAnswer(t, tt, done, "external prompt"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-opened:
		if got != "https://example.test/open?x=1" {
			t.Fatalf("opened %q", got)
		}
	default:
		t.Fatal("OpenURL was not called")
	}

	for _, raw := range []string{"file:///etc/passwd", "content://private/doc", "javascript:alert(1)", "intent://scan/#Intent;scheme=zxing;end"} {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		err := app.verify.External(ctx, src.URL, raw, "")
		cancel()
		if err == nil || !strings.Contains(err.Error(), "不支持打开此地址") {
			t.Errorf("External(%q) = %v", raw, err)
		}
	}
	if app.verify.prompt.Peek() != nil {
		t.Fatal("a refused scheme opened a prompt")
	}

	go func() {
		done <- app.verify.External(context.Background(), src.URL, "mailto:reader@example.test", "")
	}()
	waitUntil(t, tt, 3*time.Second, "mailto prompt", func() bool { return tt.HasText("mailto:reader@example.test") })
	click(t, tt, "取消")
	if err := waitVerifyAnswer(t, tt, done, "external cancel"); !errors.Is(err, host.ErrPromptCanceled) {
		t.Fatalf("canceled external = %v", err)
	}
	assertCleanTester(t, tt)
}

func TestVerifySharesAndSerializesPrompts(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "queue.db"), nil)
	src := saveVerifySource(t, app, "")
	var opened atomic.Int32
	pages := make(chan *fakeBrowserPage, 4)
	app.cfg.OpenBrowserPage = func(_ context.Context, o BrowserPageOptions, _ LoginPageEvents) (BrowserPage, error) {
		opened.Add(1)
		p := &fakeBrowserPage{html: "<html>" + o.URL + "</html>", jar: "sid=GOOD"}
		pages <- p
		return p, nil
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()

	type answer struct {
		body string
		err  error
	}
	first := make(chan answer, 1)
	second := make(chan answer, 1)
	third := make(chan answer, 1)
	go func() {
		body, err := app.verify.OpenAwait(context.Background(), src.URL, src.URL+"/shared", "第一次", false)
		first <- answer{body, err}
	}()
	go func() {
		body, err := app.verify.OpenAwait(context.Background(), src.URL, src.URL+"/shared", "第一次", false)
		second <- answer{body, err}
	}()
	waitUntil(t, tt, 3*time.Second, "first prompt", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.page.Peek() != nil && tt.HasText("第一次")
	})
	time.Sleep(80 * time.Millisecond)
	if opened.Load() != 1 {
		t.Fatalf("same source and URL opened %d pages, want 1", opened.Load())
	}
	go func() {
		body, err := app.verify.OpenAwait(context.Background(), src.URL, src.URL+"/other", "第二次", false)
		third <- answer{body, err}
	}()
	time.Sleep(80 * time.Millisecond)
	if opened.Load() != 1 || tt.HasText("第二次") {
		t.Fatal("a second prompt opened before the first ended")
	}

	click(t, tt, "完成验证")
	for i, ch := range []chan answer{first, second} {
		out := waitVerifyAnswer(t, tt, ch, fmt.Sprintf("shared waiter %d", i+1))
		if out.err != nil || out.body != "<html>"+src.URL+"/shared</html>" {
			t.Fatalf("shared result %d = %q, %v", i+1, out.body, out.err)
		}
	}
	waitUntil(t, tt, 3*time.Second, "second prompt", func() bool {
		p := app.verify.prompt.Peek()
		return opened.Load() == 2 && p != nil && p.page.Peek() != nil && tt.HasText("第二次")
	})
	click(t, tt, "取消验证")
	if out := waitVerifyAnswer(t, tt, third, "queued waiter"); !errors.Is(out.err, host.ErrPromptCanceled) {
		t.Fatalf("third = %v", out.err)
	}
	waitUntil(t, tt, 3*time.Second, "queue empty", func() bool { return app.verify.prompt.Peek() == nil })
	assertCleanTester(t, tt)
}

func TestVerifySharesCodeAndExternalPrompts(t *testing.T) {
	imgData := tinyPNG(t)
	var imageHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		imageHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imgData)
	}))
	defer srv.Close()
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "share-prompts.db"), nil)
	src := &model.BookSource{URL: srv.URL, Name: "共享站", Enabled: true, EnabledCookies: true}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	openedURL := make(chan string, 2)
	app.cfg.OpenURL = func(url string) error {
		openedURL <- url
		return nil
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()

	first := make(chan string, 1)
	second := make(chan string, 1)
	errs := make(chan error, 2)
	for _, out := range []chan string{first, second} {
		go func(ch chan string) {
			code, err := app.verify.Code(context.Background(), src.URL, srv.URL+"/cap.png")
			if err != nil {
				errs <- err
				return
			}
			ch <- code
		}(out)
	}
	waitUntil(t, tt, 3*time.Second, "shared code prompt", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.image.Peek() != nil
	})
	time.Sleep(80 * time.Millisecond)
	if imageHits.Load() != 1 {
		t.Fatalf("shared CAPTCHA fetched %d images", imageHits.Load())
	}
	fill(t, tt, "验证码", "2468")
	click(t, tt, "确定验证码")
	for i, ch := range []chan string{first, second} {
		if code := waitVerifyAnswer(t, tt, ch, fmt.Sprintf("shared code %d", i+1)); code != "2468" {
			t.Fatalf("shared code %d = %q", i+1, code)
		}
	}
	waitUntil(t, tt, 3*time.Second, "code prompt closed", func() bool { return app.verify.prompt.Peek() == nil })

	url := "https://example.test/shared"
	for i := 0; i < 2; i++ {
		go func() {
			errs <- app.verify.External(context.Background(), src.URL, url, "text/plain")
		}()
	}
	waitUntil(t, tt, 3*time.Second, "shared external prompt", func() bool { return tt.HasText(url) })
	time.Sleep(80 * time.Millisecond)
	click(t, tt, "打开")
	for i := 0; i < 2; i++ {
		if err := waitVerifyAnswer(t, tt, errs, fmt.Sprintf("shared external %d", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case got := <-openedURL:
		if got != url {
			t.Fatalf("opened %q", got)
		}
	default:
		t.Fatal("shared external prompt did not open the URL")
	}
	select {
	case second := <-openedURL:
		t.Fatalf("shared external prompt opened a second time: %q", second)
	default:
	}
	assertCleanTester(t, tt)
}

func TestVerifyPausesOperationTimeoutAndHasWaitLimit(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "timeout.db"), nil)
	src := saveVerifySource(t, app, "")
	page := &fakeBrowserPage{html: "<html>done</html>", jar: "sid=GOOD"}
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) { return page, nil }
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()

	app.verify.setWaitLimit(time.Second)
	op, cancel := host.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := app.verify.OpenAwait(op, src.URL, src.URL+"/pause", "暂停计时", false)
		done <- err
	}()
	waitUntil(t, tt, 3*time.Second, "paused prompt", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.page.Peek() != nil
	})
	time.Sleep(100 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("operation timeout expired during verification: %v", err)
	default:
	}
	click(t, tt, "完成验证")
	if err := waitVerifyAnswer(t, tt, done, "completed verification"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "first prompt closed", func() bool { return app.verify.prompt.Peek() == nil })

	app.verify.setWaitLimit(40 * time.Millisecond)
	doneLimit := make(chan error, 1)
	go func() {
		_, err := app.verify.OpenAwait(context.Background(), src.URL, src.URL+"/limit", "等待上限", false)
		doneLimit <- err
	}()
	if err := waitVerifyAnswer(t, tt, doneLimit, "user-wait limit"); !errors.Is(err, host.ErrPromptTimeout) {
		t.Fatalf("wait limit error = %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "timed-out prompt closed", func() bool { return app.verify.prompt.Peek() == nil })
	assertCleanTester(t, tt)
}

func TestSilentVerificationNeverPrompts(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "silent.db"), nil)
	src := saveVerifySource(t, app, "")
	var opened atomic.Int32
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		opened.Add(1)
		return &fakeBrowserPage{html: "bad", jar: "sid=BAD"}, nil
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	ctx := host.WithSilent(context.Background())
	if _, err := app.verify.OpenAwait(ctx, src.URL, src.URL+"/prefetch", "预取", false); !errors.Is(err, host.ErrPromptSilent) {
		t.Fatalf("silent OpenAwait = %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if opened.Load() != 0 || app.verify.prompt.Peek() != nil || app.cfg.Engine.Net.Cookies.Get(src.URL) != "" {
		t.Fatal("silent work opened or completed a user prompt")
	}
	assertCleanTester(t, tt)
}

func TestEngineVerificationMethodsPauseScriptBudget(t *testing.T) {
	imgData := tinyPNG(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if p := r.URL.Query().Get("page"); p != "" && p != "1" {
			fmt.Fprint(w, `<html><body></body></html>`)
			return
		}
		fmt.Fprint(w, `<div class="item"><a href="/book">测试书</a></div>`)
	})
	mux.HandleFunc("/cap.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imgData)
	})
	mux.HandleFunc("/verify", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "verify page")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "engine-verify.db"), nil)
	app.cfg.Engine.ScriptBudget = 80 * time.Millisecond
	page := &fakeBrowserPage{html: "<html>checked</html>", jar: "sid=GOOD"}
	var opened atomic.Int32
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		opened.Add(1)
		return page, nil
	}
	openedExternal := make(chan string, 1)
	app.cfg.OpenURL = func(url string) error {
		openedExternal <- url
		return nil
	}
	script := fmt.Sprintf(`<js>
var body = java.startBrowserAwait(%q, "人机验证", false).body();
var code = java.getVerificationCode(%q);
java.openUrl("mailto:verify@example.test", "message/rfc822");
body + "|" + code
</js>`, srv.URL+"/verify", srv.URL+"/cap.png")
	src := &model.BookSource{
		URL: srv.URL, Name: "测试源", Enabled: true, EnabledCookies: true,
		SearchURL: srv.URL + "/search?q={{key}}&page={{page}}",
		Search: &model.ListRule{
			BookList: "div.item", Name: script, BookURL: "a@href",
		},
	}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	click(t, tt, "底部:搜索")
	fill(t, tt, "搜索关键词", "验证")
	click(t, tt, "搜索")

	waitUntil(t, tt, 3*time.Second, "browser helper prompt", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.page.Peek() != nil && tt.HasText("人机验证")
	})
	time.Sleep(120 * time.Millisecond)
	click(t, tt, "完成验证")

	waitUntil(t, tt, 3*time.Second, "code helper prompt", func() bool {
		p := app.verify.prompt.Peek()
		return p != nil && p.image.Peek() != nil && tt.HasText("输入验证码")
	})
	time.Sleep(120 * time.Millisecond)
	fill(t, tt, "验证码", "9x7")
	click(t, tt, "确定验证码")

	waitUntil(t, tt, 3*time.Second, "openUrl helper prompt", func() bool {
		return tt.HasText("书源 测试源 想打开：mailto:verify@example.test") && tt.HasText("应用类型：message/rfc822")
	})
	time.Sleep(120 * time.Millisecond)
	click(t, tt, "打开")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool {
		return !app.searchBusy.Peek() && len(app.searchResults.Peek()) == 1
	})
	if got := app.searchResults.Peek()[0].Name; got != "<html>checked</html>|9x7" {
		t.Fatalf("result name = %q", got)
	}
	select {
	case url := <-openedExternal:
		if url != "mailto:verify@example.test" {
			t.Fatalf("opened external URL %q", url)
		}
	default:
		t.Fatal("openUrl did not reach the platform")
	}
	if opened.Load() != 1 {
		t.Fatalf("browser page opened %d times", opened.Load())
	}
	if errs := app.searchErrors.Peek(); len(errs) != 0 {
		t.Fatalf("search errors: %v", errs)
	}
	assertCleanTester(t, tt)
}

func TestSearchCancelSuppressesSourcePrompts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<div class="item"><a href="/book">测试书</a></div>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "search-verify.db"), nil)
	var opened atomic.Int32
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		opened.Add(1)
		return &fakeBrowserPage{html: "<html>ok</html>", jar: "sid=GOOD"}, nil
	}
	script := fmt.Sprintf(`<js>
try { java.startBrowserAwait(%q, "第一次", false); } catch (e) {}
java.startBrowserAwait(%q, "第二次", false).body();
</js>`, srv.URL+"/verify", srv.URL+"/verify")
	src := &model.BookSource{
		URL: srv.URL, Name: "抑制源", Enabled: true, EnabledCookies: true,
		SearchURL: srv.URL + "/search?q={{key}}",
		Search:    &model.ListRule{BookList: "div.item", Name: script, BookURL: "a@href"},
	}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	click(t, tt, "底部:搜索")
	fill(t, tt, "搜索关键词", "验证")
	click(t, tt, "搜索")
	waitUntil(t, tt, 3*time.Second, "first search prompt", func() bool { return tt.HasText("第一次") })
	click(t, tt, "取消验证")
	waitUntil(t, tt, 3*time.Second, "suppressed search error", func() bool {
		return !app.searchBusy.Peek() && len(app.searchErrors.Peek()) > 0 && tt.HasText("本次搜索不再询问")
	})
	time.Sleep(80 * time.Millisecond)
	tt.Frame()
	if opened.Load() != 1 || app.verify.prompt.Peek() != nil {
		t.Fatalf("the canceled source prompted again in the same search: opened=%d", opened.Load())
	}

	click(t, tt, "搜索")
	waitUntil(t, tt, 3*time.Second, "new search prompt", func() bool {
		return opened.Load() == 2 && tt.HasText("第一次") && app.verify.prompt.Peek() != nil
	})
	click(t, tt, "取消验证")
	waitUntil(t, tt, 3*time.Second, "second search finished", func() bool { return !app.searchBusy.Peek() })
	assertCleanTester(t, tt)
}

func TestPrefetchUsesSilentVerificationContext(t *testing.T) {
	fetched := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/content", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<div id="c">正文</div>`)
		select {
		case <-fetched:
		default:
			close(fetched)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "prefetch-verify.db"), nil)
	var opened atomic.Int32
	app.cfg.OpenBrowserPage = func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error) {
		opened.Add(1)
		return &fakeBrowserPage{html: "<html>bad</html>", jar: "sid=BAD"}, nil
	}
	script := fmt.Sprintf(`<js>java.startBrowserAwait(%q, "预取验证", false).body()</js>`, srv.URL+"/verify")
	src := &model.BookSource{
		URL: srv.URL, Name: "预取源", Enabled: true, EnabledCookies: true,
		Content: &model.ContentRule{Content: script},
	}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	book := &model.Book{URL: srv.URL + "/book", Origin: srv.URL, OriginName: src.Name, Name: "测试书", Type: model.BookText}
	chs := []*model.Chapter{
		{URL: srv.URL + "/current", BaseURL: srv.URL, Title: "第一章"},
		{URL: srv.URL + "/content", BaseURL: srv.URL, Title: "第二章", Index: 1},
	}
	if err := app.cfg.Store.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	if err := app.cfg.Store.ReplaceChapters(book.URL, chs); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	app.reader.prefetchAhead(book, chs, 0)
	select {
	case <-fetched:
	case <-time.After(3 * time.Second):
		t.Fatal("prefetch did not request the next chapter")
	}
	time.Sleep(120 * time.Millisecond)
	tt.Frame()
	if opened.Load() != 0 || app.verify.prompt.Peek() != nil {
		t.Fatal("background prefetch popped a verification prompt")
	}
	if got := app.cfg.Engine.Net.Cookies.Get(src.URL); got != "" {
		t.Fatalf("silent browser attempt changed cookies to %q", got)
	}
	assertCleanTester(t, tt)
}

func TestVerifyKeepsCookiesFromOtherSites(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "verify-site.db"), nil)
	src := &model.BookSource{URL: "https://www.source.com", Name: "源", Enabled: true, EnabledCookies: true}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.cfg.Engine.Net.Cookies.Assign(src.URL, "sid=SECRET")
	for url, want := range map[string]string{
		"https://check.source.com/a": "sid=SECRET",
		"https://other.com/a":        "",
	} {
		_, o, err := app.verify.prepare(context.Background(), src.URL, url)
		if err != nil || o.Cookies != want {
			t.Errorf("%s: cookies %q, %v; want %q", url, o.Cookies, err, want)
		}
	}
}

func TestSearchKeepsCanceledPromptsOnLaterPages(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "verify-pages.db"), nil)
	src := &model.BookSource{URL: "https://www.source.com", Name: "源", Enabled: true, SearchURL: "/s?q={{key}}"}
	if err := app.cfg.Store.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.StartSearch("书")
	host.SuppressPrompts(app.searchCtx, src.URL)
	app.cancelSearch()
	app.searchCtx = nil
	app.loadMoreSearch()
	if app.searchCtx == nil || !host.PromptsSuppressed(app.searchCtx, src.URL) {
		t.Error("the next page asks again")
	}
	app.cancelSearch()
}
