package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/source"
)

// newLoginServer is a site whose only chapter is for members.
func newLoginServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		member := strings.Contains(r.Header.Get("Cookie"), "sid=GOOD") || r.Header.Get("Authorization") == "Bearer TOKEN"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/auth":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"p":"right"`) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, "TOKEN")
		case "/profile":
			if !member {
				http.Redirect(w, r, "/my/login", http.StatusFound)
				return
			}
			fmt.Fprint(w, "profile")
		case "/search":
			fmt.Fprint(w, `<div class="item"><a href="/book">会员书</a></div>`)
		case "/book":
			fmt.Fprint(w, `<h1>会员书</h1><ul><li><a href="/ch">第一章</a></li></ul>`)
		case "/ch":
			if member {
				fmt.Fprint(w, `<div id="c">这是会员才能看到的正文</div>`)
			} else {
				fmt.Fprint(w, `<div id="c">请先登录再阅读</div>`)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func loginSourceJSON(base, loginURL, loginUI string) string {
	b, _ := json.Marshal(map[string]any{
		"bookSourceName": "会员站", "bookSourceUrl": base, "bookSourceType": 0, "enabled": true, "enabledCookieJar": true,
		"searchUrl": base + "/search?q={{key}}", "loginUrl": loginURL, "loginUi": loginUI,
		"ruleSearch":   map[string]any{"bookList": ".item", "name": "a@text", "bookUrl": "a@href"},
		"ruleBookInfo": map[string]any{"name": "h1@text"},
		"ruleToc":      map[string]any{"chapterList": "li a", "chapterName": "text", "chapterUrl": "href"},
		"ruleContent":  map[string]any{"content": "#c@html"},
	})
	return string(b)
}

const testLoginScript = `function login() {
	var i = source.getLoginInfoMap();
	var r = java.post(baseUrl + "/auth", JSON.stringify({u: i.get("账号"), p: i.get("密码")}), {});
	source.putLoginHeader(JSON.stringify({Authorization: "Bearer " + r.body()}));
}`

func click(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
	}
}

// clickMenu opens the menu button named opener and chooses item. It settles
// first: a row still to be rebuilt would close the menu it opened.
func clickMenu(t *testing.T, tt *myui.Tester, opener, item string) {
	t.Helper()
	settle(tt)
	click(t, tt, opener)
	tt.Frame()
	if err := tt.Click(item); err != nil {
		// A late rebuild closed the menu: open it once more.
		settle(tt)
		click(t, tt, opener)
		tt.Frame()
		click(t, tt, item)
	}
}

func fill(t *testing.T, tt *myui.Tester, label, text string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	tt.Type(text)
}

func TestFormLoginFromSources(t *testing.T) {
	srv := newLoginServer(t)
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "a.db"), nil)
	ui := `[{"name":"账号","type":"text"},{"name":"密码","type":"password"},{"name":"注册","type":"button","action":"https://a.test/reg"}]`
	if _, _, err := app.ImportSourcesJSON(loginSourceJSON(srv.URL, testLoginScript, ui)); err != nil {
		t.Fatal(err)
	}
	opened := make(chan string, 1)
	app.cfg.OpenURL = func(u string) error { opened <- u; return nil }

	for _, width := range []float32{960, 400} {
		tt := myui.NewTester(app.View, width, 760)
		nav := "导航:书源"
		if width < 720 {
			nav = "底部:书源"
		}
		click(t, tt, nav)
		has := func(s string) func() bool { return func() bool { return tt.HasText(s) } }
		if tt.HasText("已保存登录信息") || tt.HasText("退出登录") {
			t.Fatalf("logged in before a login: %q", tt.Texts())
		}

		sourceMore(t, tt, "会员站", "登录")
		waitUntil(t, tt, 3*time.Second, "form", has("登录 · 会员站"))
		click(t, tt, "注册")
		select {
		case u := <-opened:
			if u != "https://a.test/reg" {
				t.Fatalf("opened %q", u)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the button did not open its address")
		}
		click(t, tt, "提交登录")
		waitUntil(t, tt, 3*time.Second, "a word on the empty form", has("请先填写登录信息"))

		fill(t, tt, "输入账号", "me")
		tt.Key(0, myui.KeyEnter) // on to the password
		tt.Type("bad")
		if f := app.login.Peek(); f.busy.Peek() || f.values[0].Peek() != "me" || f.values[1].Peek() != "bad" {
			t.Fatalf("the return key of the first input did not go to the second")
		}
		for _, s := range tt.Texts() {
			if strings.Contains(s, "bad") {
				t.Fatalf("the password shows: %q", s)
			}
		}
		click(t, tt, "提交登录")
		waitUntil(t, tt, 3*time.Second, "the refusal", has("账号或密码可能不正确"))

		app.login.Peek().values[1].Set("right")
		click(t, tt, "提交登录")
		waitUntil(t, tt, 3*time.Second, "the badge", has("已保存登录信息"))
		if tt.HasText("登录 · 会员站") {
			t.Fatal("the form stayed open")
		}

		sourceMore(t, tt, "会员站", "退出登录")
		waitUntil(t, tt, 3*time.Second, "log-out", func() bool { return !tt.HasText("已保存登录信息") })
		assertCleanTester(t, tt)
		tt.Close()
	}
}

// fakeLoginPage stands for the web view.
type fakeLoginPage struct {
	view   myui.TestWebView
	mu     sync.Mutex
	jar    string
	pages  int
	closed atomic.Int32
}

func (p *fakeLoginPage) View() myui.NativeWebView { return &p.view }
func (p *fakeLoginPage) Reload()                  {}
func (p *fakeLoginPage) Close()                   { p.closed.Add(1) }
func (p *fakeLoginPage) Cookies(context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.jar, nil
}
func (p *fakeLoginPage) Back() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pages--
	return p.pages >= 0
}
func (p *fakeLoginPage) set(jar string) {
	p.mu.Lock()
	p.jar = jar
	p.mu.Unlock()
}

// A chapter read before the login is kept as the site gave it then; the login
// and a refresh bring the real one.
func TestWebLoginFromDetailThenRefreshChapter(t *testing.T) {
	srv := newLoginServer(t)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "a.db"), nil)
	if _, _, err := app.ImportSourcesJSON(loginSourceJSON(srv.URL, "/profile", "")); err != nil {
		t.Fatal(err)
	}
	var page *fakeLoginPage
	app.cfg.OpenLoginPage = func(_ context.Context, w *source.WebLogin, ev LoginPageEvents) (LoginPage, error) {
		if w.URL != srv.URL+"/profile" || w.UserAgent == "" {
			t.Errorf("asked for %+v", w)
		}
		ev.OnURL(srv.URL + "/my/login")
		return page, nil
	}

	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	has := func(s string) func() bool { return func() bool { return tt.HasText(s) } }
	body := func(s string) func() bool {
		return func() bool { return !app.reader.loading.Peek() && strings.Contains(app.reader.chapterBody.Peek(), s) }
	}
	openBook := func() {
		app.searchQuery.Set("书")
		app.tab.Set(TabSearch)
		tt.Frame()
		click(t, tt, "搜索")
		waitUntil(t, tt, 5*time.Second, "result", func() bool { return !app.searchBusy.Peek() && len(app.searchResults.Peek()) > 0 })
		click(t, tt, "搜索结果:会员书")
		waitUntil(t, tt, 5*time.Second, "detail", has("共 1 章"))
	}
	openBook()
	click(t, tt, "加入书架")
	click(t, tt, "开始阅读")
	waitUntil(t, tt, 5*time.Second, "the visitor's chapter", body("请先登录"))
	app.reader.closeReader()
	tt.Frame()
	openBook()

	// Giving up changes nothing.
	page = &fakeLoginPage{pages: 1, jar: "sid=GOOD"}
	first := page
	click(t, tt, "详情更多选项")
	click(t, tt, "登录书源")
	waitUntil(t, tt, 3*time.Second, "page", func() bool { return tt.HasText(srv.URL) && app.web.Peek().page.Peek() != nil })
	w := app.web.Peek()
	app.webLoginBack(w)
	time.Sleep(50 * time.Millisecond)
	tt.Frame()
	if app.screen.Peek() != ScreenWebLogin {
		t.Fatal("the back button left a page that could go back")
	}
	app.webLoginBack(w)
	waitUntil(t, tt, 3*time.Second, "detail again", func() bool { return app.screen.Peek() == ScreenDetail && first.closed.Load() == 1 })
	src, _ := db.Source(srv.URL)
	if app.cfg.Engine.LoginSaved(src) || app.cfg.Engine.Net.Cookies.Get(srv.URL) != "" {
		t.Fatal("a login that was given up was kept")
	}

	page = &fakeLoginPage{}
	second := page
	click(t, tt, "详情更多选项")
	click(t, tt, "登录书源")
	waitUntil(t, tt, 3*time.Second, "page", func() bool { return app.web.Peek().page.Peek() != nil })
	click(t, tt, "完成登录")
	waitUntil(t, tt, 3*time.Second, "a word on no cookies", has("还没有留下登录信息"))
	page.set("sid=ANON")
	click(t, tt, "完成登录")
	waitUntil(t, tt, 3*time.Second, "doubt", has("仍然保存"))
	page.set("sid=GOOD")
	click(t, tt, "完成登录")
	waitUntil(t, tt, 5*time.Second, "detail after login", func() bool {
		return app.screen.Peek() == ScreenDetail && second.closed.Load() == 1 && !app.detailBusy.Peek()
	})
	if !app.cfg.Engine.LoginSaved(src) {
		t.Fatal("not kept")
	}

	click(t, tt, "开始阅读")
	waitUntil(t, tt, 5*time.Second, "the kept chapter", body("请先登录"))
	app.reader.showMenu.Set(true)
	tt.Frame()
	click(t, tt, "刷新本章")
	waitUntil(t, tt, 5*time.Second, "the member's chapter", body("会员才能看到"))
	assertCleanTester(t, tt)
}

func TestWebLoginForced(t *testing.T) {
	srv := newLoginServer(t)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "a.db"), nil)
	if _, _, err := app.ImportSourcesJSON(loginSourceJSON(srv.URL, srv.URL+"/profile", "")); err != nil {
		t.Fatal(err)
	}
	page := &fakeLoginPage{jar: "sid=ODD"}
	app.cfg.OpenLoginPage = func(context.Context, *source.WebLogin, LoginPageEvents) (LoginPage, error) { return page, nil }
	tt := myui.NewTester(app.View, 960, 700)
	defer tt.Close()
	click(t, tt, "导航:书源")
	sourceMore(t, tt, "会员站", "登录")
	waitUntil(t, tt, 3*time.Second, "page", func() bool { return app.web.Peek().page.Peek() != nil })
	click(t, tt, "完成登录")
	waitUntil(t, tt, 3*time.Second, "doubt", func() bool { return tt.HasText("仍然保存") })
	click(t, tt, "仍然保存")
	waitUntil(t, tt, 3*time.Second, "badge", func() bool { return tt.HasText("已保存登录信息") })

	// Deleting the source needs confirmation and drops its login too.
	src, _ := db.Source(srv.URL)
	sourceMore(t, tt, "会员站", "删除书源")
	waitUntil(t, tt, 3*time.Second, "delete confirmation", func() bool {
		return tt.HasText("确定删除书源“会员站”")
	})
	click(t, tt, "确认删除")
	waitUntil(t, tt, 3*time.Second, "log-out", func() bool {
		got, _ := db.Source(srv.URL)
		return got == nil && !app.cfg.Engine.LoginSaved(src) && app.cfg.Engine.Net.Cookies.Get(srv.URL) == ""
	})
	assertCleanTester(t, tt)
}

func TestLoginPageThatDoesNotOpen(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "a.db"), nil)
	if _, _, err := app.ImportSourcesJSON(loginSourceJSON("http://127.0.0.1:1", "/profile", "")); err != nil {
		t.Fatal(err)
	}
	app.cfg.OpenLoginPage = func(context.Context, *source.WebLogin, LoginPageEvents) (LoginPage, error) {
		return nil, fmt.Errorf("坏了")
	}
	tt := myui.NewTester(app.View, 400, 700)
	defer tt.Close()
	click(t, tt, "底部:书源")
	sourceMore(t, tt, "会员站", "登录")
	waitUntil(t, tt, 3*time.Second, "the fault", func() bool { return tt.HasText("坏了") })
	click(t, tt, "取消登录")
	waitUntil(t, tt, 3*time.Second, "sources", func() bool {
		return tt.HasText("书源更多选项") && tt.HasText("书源操作:会员站")
	})
	assertCleanTester(t, tt)
}

func TestWebLoginLoadingIndicator(t *testing.T) {
	srv := newLoginServer(t)
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "a.db"), nil)
	if _, _, err := app.ImportSourcesJSON(loginSourceJSON(srv.URL, "/profile", "")); err != nil {
		t.Fatal(err)
	}
	var finish func()
	app.cfg.OpenLoginPage = func(_ context.Context, _ *source.WebLogin, ev LoginPageEvents) (LoginPage, error) {
		finish = ev.OnFinish
		ev.OnURL(srv.URL + "/my/login")
		return &fakeLoginPage{}, nil
	}
	tt := myui.NewTester(app.View, 400, 760)
	defer tt.Close()
	click(t, tt, "底部:书源")
	sourceMore(t, tt, "会员站", "登录")
	waitUntil(t, tt, 3*time.Second, "loading spinner", func() bool {
		return app.web.Peek() != nil && app.web.Peek().page.Peek() != nil && tt.HasText("正在加载网页")
	})
	finish()
	waitUntil(t, tt, 3*time.Second, "loading finished", func() bool {
		return !tt.HasText("正在加载网页")
	})
	click(t, tt, "取消登录")
	waitUntil(t, tt, 3*time.Second, "closed", func() bool { return app.web.Peek() == nil })
	assertCleanTester(t, tt)
}
