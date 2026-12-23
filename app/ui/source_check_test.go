package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
)

func makeCheckSourceJSON(base string) string {
	return fmt.Sprintf(`[
		{
			"bookSourceName": "好源",
			"bookSourceUrl": %q,
			"bookSourceType": 0,
			"enabled": true,
			"enabledExplore": true,
			"searchUrl": %q,
			"ruleSearch": {"checkKeyWord": "江南", "bookList": ".item", "name": ".title@text", "bookUrl": ".title@href"},
			"ruleBookInfo": {"name": "#name@text", "tocUrl": "#toc@href"},
			"ruleToc": {"chapterList": "#chapters li a", "chapterName": "text", "chapterUrl": "href"},
			"ruleContent": {"content": "#content@html"}
		},
		{
			"bookSourceName": "坏源",
			"bookSourceUrl": %q,
			"bookSourceType": 0,
			"enabled": true,
			"searchUrl": %q,
			"ruleSearch": {"bookList": ".item", "name": ".title@text", "bookUrl": ".title@href"},
			"bookSourceGroup": "用户自建分组",
			"bookSourceComment": "用户自己的备注"
		},
		{
			"bookSourceName": "音频跳过源",
			"bookSourceUrl": %q,
			"bookSourceType": 1,
			"enabled": true,
			"searchUrl": %q
		}
	]`, base, base+"/search?q={{key}}", base+"/bad", base+"/search?q={{key}}", base+"/audio", base+"/search?q={{key}}")
}

func TestSourceCheckFromManagementSettingsFilterAndBulkActions(t *testing.T) {
	srv := newLocalNovelServer(t, false)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "chk.db"), nil)
	if _, _, err := app.ImportSourcesJSON(makeCheckSourceJSON(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSourceEnabled(srv.URL+"/audio", true); err != nil {
		t.Fatal(err)
	}
	_ = app.cfg.Store.SetAllowBadCert(srv.URL, true)

	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	tt.Frame()

	sourceOverflow(t, tt, "校验当前显示书源")
	waitUntil(t, tt, 3*time.Second, "check keyword prompt", func() bool { return app.sourceCheck.promptOpen.Peek() })
	if !tt.HasText("本次校验 2 个书源（自动跳过不支持的书源类型）") {
		t.Fatalf("expected 2 checkable sources and 1 skipped, texts=%q", tt.Texts())
	}

	// Open settings from prompt and exercise validation and switch rules.
	click(t, tt, "校验设置")
	waitUntil(t, tt, 3*time.Second, "check settings dialog", func() bool { return app.sourceCheck.configOpen.Peek() })
	replaceText(t, tt, "超时时间（秒）", "0")
	click(t, tt, "确定")
	tt.Frame()
	if !tt.HasText("超时时间必须为大于 0 的整数秒") || !app.sourceCheck.configOpen.Peek() {
		t.Fatalf("timeout=0 must be rejected in dialog, texts=%q", tt.Texts())
	}
	replaceText(t, tt, "超时时间（秒）", "")

	click(t, tt, "校验搜索")
	tt.Frame()
	if app.sourceCheck.cfgSearch.Peek() || !app.sourceCheck.cfgDiscovery.Peek() {
		t.Fatal("turning search off should leave discovery on")
	}
	click(t, tt, "校验发现")
	tt.Frame()
	if !app.sourceCheck.cfgSearch.Peek() || app.sourceCheck.cfgDiscovery.Peek() {
		t.Fatalf("unchecking discovery while search off should force search on: search=%v disc=%v", app.sourceCheck.cfgSearch.Peek(), app.sourceCheck.cfgDiscovery.Peek())
	}
	click(t, tt, "校验发现")
	tt.Frame()
	if !app.sourceCheck.cfgSearch.Peek() || !app.sourceCheck.cfgDiscovery.Peek() {
		t.Fatal("expected both search and discovery back on")
	}
	click(t, tt, "校验详情")
	tt.Frame()
	if app.sourceCheck.cfgCategory.Peek() || app.sourceCheck.cfgContent.Peek() {
		t.Fatal("unchecking info must force category and content off")
	}
	click(t, tt, "校验详情")
	tt.Frame()
	if !app.sourceCheck.cfgInfo.Peek() || app.sourceCheck.cfgCategory.Peek() {
		t.Fatal("re-enabling info keeps category off until user enables it")
	}
	click(t, tt, "校验目录")
	click(t, tt, "校验正文")
	tt.Frame()

	replaceText(t, tt, "超时时间（秒）", "60")
	click(t, tt, "确定")
	waitUntil(t, tt, 3*time.Second, "back to prompt", func() bool { return app.sourceCheck.promptOpen.Peek() && !app.sourceCheck.configOpen.Peek() })

	// Start check; global keyword stays default 我的, good source uses checkKeyWord 江南.
	click(t, tt, "开始校验")
	waitUntil(t, tt, 20*time.Second, "check completes", func() bool { return !app.sourceCheck.running.Peek() })

	good := mustSource(t, app, srv.URL)
	bad := mustSource(t, app, srv.URL+"/bad")
	audio := mustSource(t, app, srv.URL+"/audio")
	if good.HasInvalidGroup() || good.Group != "" {
		t.Fatalf("good source got unexpected groups: %+v", good)
	}
	if bad.Group == "" || !strings.Contains(bad.Group, "搜索失效") {
		t.Fatalf("bad source missing 搜索失效: %q", bad.Group)
	}
	if !strings.Contains(bad.Group, "用户自建分组") {
		t.Fatalf("user group lost on bad source: %q", bad.Group)
	}
	if !strings.Contains(bad.Comment, "用户自己的备注") || !strings.Contains(bad.Comment, "// Error: ") {
		t.Fatalf("bad source comment wrong: %q", bad.Comment)
	}
	if bad.RespondTime < 60000 {
		t.Fatalf("expected error respond time >= timeout 60000, got %d", bad.RespondTime)
	}
	if audio.Group != "" || audio.HasInvalidGroup() {
		t.Fatalf("unsupported audio source should not be marked failed: %q", audio.Group)
	}
	if app.web.Peek() != nil || app.login.Peek() != nil {
		t.Fatal("source check must not open login or web verification windows")
	}
	// Settings persisted.
	waitUntil(t, tt, 3*time.Second, "check prefs persisted", func() bool {
		raw, ok, _ := db.Setting(sourceCheckPrefsKey)
		return ok && strings.Contains(raw, `"timeoutMs":60000`)
	})

	// Auto-filtered to failed sources: bad visible, good hidden.
	tt.Frame()
	if app.sourceManage.quick.Peek() != "failed" || !tt.HasText("坏源") || tt.HasText("好源") {
		t.Fatalf("failed filter not applied properly: quick=%q texts=%q", app.sourceManage.quick.Peek(), tt.Texts())
	}

	// Confirmed disable of failed sources via failed-filter bar.
	click(t, tt, "停用失效书源")
	waitUntil(t, tt, 3*time.Second, "disable failed confirm", func() bool { return app.sourceCheck.disableFailedOpen.Peek() })
	click(t, tt, "确定")
	waitUntil(t, tt, 5*time.Second, "bad source disabled", func() bool {
		s := mustSource(t, app, srv.URL+"/bad")
		return !s.Enabled && mustSource(t, app, srv.URL).Enabled
	})
	app.sourceManage.selection.Clear()
	app.sourceManage.selectMode.Set(false)
	tt.Frame()

	// Confirmed delete via existing batch delete dialog.
	click(t, tt, "删除所选…")
	waitUntil(t, tt, 3*time.Second, "delete failed confirm", func() bool { return app.sourceManage.deleteOpen.Peek() })
	click(t, tt, "确认删除")
	waitUntil(t, tt, 5*time.Second, "bad source deleted", func() bool {
		s, _ := db.Source(srv.URL + "/bad")
		return s == nil && mustSource(t, app, srv.URL) != nil
	})
	assertCleanTester(t, tt)
}

func TestSourceCheckSelectedAndCancelDoesNotMarkFailed(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/slow1/search", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, `<div class="item"><a class="title" href="/b1">书</a></div>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "chkcancel.db"), nil)
	s1 := &model.BookSource{
		URL: srv.URL + "/s1", Name: "慢源一", Enabled: true, Group: "我的组", Comment: "保留我",
		SearchURL: srv.URL + "/slow1/search?q={{key}}",
		Search:    &model.ListRule{BookList: ".item", Name: ".title@text"},
	}
	if err := db.SaveSources(s1); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()

	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	tt.Frame()

	sourceOverflow(t, tt, "多选管理")
	click(t, tt, "选择书源:慢源一")
	sourceBatch(t, tt, "校验所选书源")
	waitUntil(t, tt, 3*time.Second, "selected check prompt", func() bool { return app.sourceCheck.promptOpen.Peek() })
	click(t, tt, "开始校验")
	waitUntil(t, tt, 3*time.Second, "check running", func() bool { return app.sourceCheck.running.Peek() })

	click(t, tt, "取消校验")
	waitUntil(t, tt, 8*time.Second, "check cancelled", func() bool { return !app.sourceCheck.running.Peek() })

	got := mustSource(t, app, s1.URL)
	if got.HasInvalidGroup() || got.Group != "我的组" || got.Comment != "保留我" {
		t.Fatalf("cancelled source must not be marked failed or lose data: %+v", got)
	}
	assertCleanTester(t, tt)
}

type spyPromptBrowser struct {
	inner      host.Browser
	silentSeen atomic.Bool
	errSilent  atomic.Bool
}

func (b *spyPromptBrowser) Open(ctx context.Context, sourceKey, rawURL, title string) error {
	return b.inner.Open(ctx, sourceKey, rawURL, title)
}

func (b *spyPromptBrowser) OpenAwait(ctx context.Context, sourceKey, rawURL, title string, refetch bool) (string, error) {
	if host.IsSilent(ctx) {
		b.silentSeen.Store(true)
	}
	body, err := b.inner.OpenAwait(ctx, sourceKey, rawURL, title, refetch)
	if errors.Is(err, host.ErrPromptSilent) {
		b.errSilent.Store(true)
	}
	return body, err
}

func (b *spyPromptBrowser) Code(ctx context.Context, sourceKey, imageURL string) (string, error) {
	return b.inner.Code(ctx, sourceKey, imageURL)
}

func (b *spyPromptBrowser) External(ctx context.Context, sourceKey, rawURL, mime string) error {
	return b.inner.External(ctx, sourceKey, rawURL, mime)
}

func TestSourceCheckPromptingSourceStaysSilentAndDoesNotBlockOthers(t *testing.T) {
	srv := newLocalNovelServer(t, false)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "chksilent.db"), nil)

	good := baseCheckSource(srv.URL, "good")
	good.Name = "正常源"
	good.SearchURL = srv.URL + "/search?q={{key}}"
	good.Search = &model.ListRule{CheckKeyword: "江南", BookList: ".item", Name: ".title@text", BookURL: ".title@href"}
	good.Info = &model.InfoRule{Name: "#name@text", TocURL: "#toc@href"}
	good.Toc = &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"}
	good.Content = &model.ContentRule{Content: "#content@html"}

	prompting := baseCheckSource(srv.URL, "prompt")
	prompting.Name = "需验证源"
	prompting.SearchURL = srv.URL + "/search?q={{key}}"
	prompting.Search = &model.ListRule{
		BookList: `@js:java.startBrowserAwait(baseUrl + "/captcha"); ".item"`,
		Name:     ".title@text",
		BookURL:  ".title@href",
	}
	if err := db.SaveSources(good, prompting); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()

	spy := &spyPromptBrowser{inner: app.verify}
	app.cfg.Engine.Host.Browser = spy

	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	tt.Frame()

	sourceOverflow(t, tt, "校验当前显示书源")
	waitUntil(t, tt, 3*time.Second, "prompt open", func() bool { return app.sourceCheck.promptOpen.Peek() })
	click(t, tt, "开始校验")
	waitUntil(t, tt, 15*time.Second, "silent check finished", func() bool { return !app.sourceCheck.running.Peek() })

	if !spy.silentSeen.Load() || !spy.errSilent.Load() {
		t.Fatalf("expected browser prompt attempted on silent ctx and suppressed: silentSeen=%v errSilent=%v", spy.silentSeen.Load(), spy.errSilent.Load())
	}
	pg := mustSource(t, app, prompting.URL)
	if !pg.HasInvalidGroup() {
		t.Fatalf("prompting source should record failure group, got %+v", pg)
	}
	gg := mustSource(t, app, good.URL)
	if gg.HasInvalidGroup() {
		t.Fatalf("good source after bad source should still pass: %q", gg.Group)
	}
}
