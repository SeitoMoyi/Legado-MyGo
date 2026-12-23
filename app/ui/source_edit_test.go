package ui

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func TestSourceEditTabsRoundTripAndUnknownFields(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "edit.db"), nil)
	raw := `{
		"bookSourceName": "音频书源甲",
		"bookSourceUrl": "https://audio-edit.example",
		"bookSourceType": 1,
		"enabled": true,
		"enabledExplore": false,
		"enabledCookieJar": false,
		"searchUrl": "https://audio-edit.example/s?q={{key}}",
		"ruleSearch": {"bookList": ".item", "name": ".t@text", "updateTime": "ignored-android-rule", "myRuleExtra": "keep-rule-extra"},
		"ruleExplore": {"bookList": ".ex"},
		"ruleBookInfo": {"name": "#n", "updateTime": "ignored-info-update"},
		"ruleToc": {"chapterList": ".ch", "updateTime": ".time"},
		"ruleContent": {"content": "#c", "webJs": "1+1"},
		"ruleReview": {"reviewUrl": "https://review.example"},
		"myUnknownField": {"nested": [1, 2, 3]}
	}`
	var list []map[string]any
	_ = json.Unmarshal([]byte("["+raw+"]"), &list)
	parsed, err := model.ParseSources("[" + raw + "]")
	if err != nil {
		t.Fatal(err)
	}
	parsed[0].CustomOrder = 7
	if err := db.SaveSources(parsed...); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAllowBadCert(parsed[0].URL, true); err != nil {
		t.Fatal(err)
	}
	unknownType := &model.BookSource{Name: "奇怪类型源", URL: "https://type99.example", Type: 99, Enabled: true, CustomOrder: 1}
	if err := db.SaveSources(unknownType); err != nil {
		t.Fatal(err)
	}

	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	tt.Frame()

	clickMenu(t, tt, "书源操作:音频书源甲", "编辑")
	waitUntil(t, tt, 3*time.Second, "editor opened", func() bool { return app.screen.Peek() == ScreenSourceEdit })

	// Walk all six tabs.
	for _, tab := range []string{"搜索", "发现", "详情", "目录", "正文", "基本"} {
		click(t, tt, tab)
		tt.Frame()
	}
	click(t, tt, "搜索")
	tt.Frame()
	click(t, tt, "基本")
	replaceLabeled(t, tt, "书源名称", "音频改名乙")
	replaceLabeled(t, tt, "备注 (comment)", "新备注")

	// Edit updateTime on toc (Android exposes it there, but not in search/info).
	click(t, tt, "目录")
	replaceLabeled(t, tt, "更新时间 (updateTime)", "text")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "save and return", func() bool { return app.screen.Peek() == ScreenMain })

	got := mustSource(t, app, "https://audio-edit.example")
	if got.Name != "音频改名乙" || got.Type != model.SourceAudio || got.Comment != "新备注" {
		t.Fatalf("edited fields wrong: name=%q type=%d comment=%q", got.Name, got.Type, got.Comment)
	}
	if got.EnabledExplore || got.EnabledCookies || !got.AllowBadCert {
		t.Fatalf("switches/allowBadCert wrong: %+v", got)
	}
	if got.CustomOrder != 7 {
		t.Fatalf("custom order changed: %d", got.CustomOrder)
	}
	if v, ok := got.Extra.Get("myUnknownField"); !ok || v == nil {
		t.Fatalf("unknown JSON field lost: %+v", got.Extra)
	}
	if sv, ok := got.Search.Extra.Get("myRuleExtra"); !ok || sv != "keep-rule-extra" {
		t.Fatalf("rule Extra lost: %v %v", sv, ok)
	}
	if got.Search.UpdateTime != "ignored-android-rule" || got.Info.UpdateTime != "ignored-info-update" {
		t.Fatalf("unexposed search/info updateTime clobbered: %q %q", got.Search.UpdateTime, got.Info.UpdateTime)
	}
	if got.Toc.UpdateTime != "text" {
		t.Fatalf("toc updateTime edit not saved: %q", got.Toc.UpdateTime)
	}
	if got.Review == nil {
		t.Fatal("ruleReview lost")
	}
	if got.Content.WebJS != "1+1" {
		t.Fatalf("webJs lost: %q", got.Content.WebJS)
	}

	// Unknown integer type 99 editable and preserved.
	clickMenu(t, tt, "书源操作:奇怪类型源", "编辑")
	waitUntil(t, tt, 3*time.Second, "type99 editor", func() bool { return app.screen.Peek() == ScreenSourceEdit })
	replaceLabeled(t, tt, "书源名称", "奇怪类型源改名")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "type99 saved", func() bool { return app.screen.Peek() == ScreenMain })
	g99 := mustSource(t, app, "https://type99.example")
	if g99.Type != 99 || g99.Name != "奇怪类型源改名" {
		t.Fatalf("type 99 lost: type=%d name=%q", g99.Type, g99.Name)
	}
	assertCleanTester(t, tt)
}

func TestSourceEditNewValidationUnsavedAndDuplicate(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "val.db"), nil)
	if err := db.SaveSources(&model.BookSource{URL: "https://dup.example", Name: "已有源", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	tt.Frame()

	sourceOverflow(t, tt, "新建书源")
	waitUntil(t, tt, 3*time.Second, "new source editor", func() bool { return app.screen.Peek() == ScreenSourceEdit })

	// Pristine new source closes without discard prompt.
	click(t, tt, "返回")
	waitUntil(t, tt, 3*time.Second, "pristine close", func() bool { return app.screen.Peek() == ScreenMain })
	if tt.HasText("放弃未保存的修改？") {
		t.Fatal("pristine source should not ask discard")
	}

	sourceOverflow(t, tt, "新建书源")
	waitUntil(t, tt, 3*time.Second, "new source editor again", func() bool { return app.screen.Peek() == ScreenSourceEdit })
	replaceLabeled(t, tt, "书源名称", "临时源")

	// Esc triggers unsaved prompt; 取消 keeps editing; second Esc + discard closes.
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "discard dialog", func() bool { return app.sourceEdit.discardOpen.Peek() })
	click(t, tt, "取消")
	tt.Frame()
	if app.screen.Peek() != ScreenSourceEdit || app.sourceEdit.discardOpen.Peek() {
		t.Fatal("cancel discard should stay in editor")
	}

	// Duplicate URL blocks save with live warning.
	replaceLabeled(t, tt, "书源地址", "https://dup.example")
	tt.Frame()
	if !tt.HasText("该书源地址已存在") {
		t.Fatalf("expected live duplicate warning, texts=%q", tt.Texts())
	}
	click(t, tt, "保存")
	tt.Frame()
	if app.screen.Peek() != ScreenSourceEdit {
		t.Fatal("duplicate save must not leave editor")
	}
	got, _ := db.Source("https://dup.example")
	if got == nil || got.Name != "已有源" {
		t.Fatalf("existing source clobbered by duplicate save: %+v", got)
	}

	// New distinct URL with empty name blocked.
	replaceLabeled(t, tt, "书源地址", "https://new-empty-name.example")
	replaceLabeled(t, tt, "书源名称", "")
	click(t, tt, "保存")
	tt.Frame()
	if !tt.HasText("书源名称不能为空") {
		t.Fatalf("expected name-required warning, texts=%q", tt.Texts())
	}
	if s, _ := db.Source("https://new-empty-name.example"); s != nil {
		t.Fatal("invalid empty-name source was saved")
	}

	// Fill name and save creates new source with default flags.
	replaceLabeled(t, tt, "书源名称", "新建的源")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "new source saved", func() bool {
		s, _ := db.Source("https://new-empty-name.example")
		return s != nil && s.Name == "新建的源" && app.screen.Peek() == ScreenMain
	})
	assertCleanTester(t, tt)
}

func TestSourceEditCopyPasteSaveDebugAndLargeJSLibAt360(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "cp.db"), nil)
	existing := &model.BookSource{
		URL: "https://cp-old.example", Name: "复制源", Enabled: true, EnabledExplore: true, EnabledCookies: true,
		SearchURL: "https://cp-old.example/s?q={{key}}",
		Search:    &model.ListRule{BookList: ".item"},
	}
	if err := db.SaveSources(existing); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()

	copied := ""
	app.cfg.Clipboard = func(txt string) { copied = txt }
	tt := myui.NewTester(app.View, 360, 640)
	t.Cleanup(tt.Close)
	click(t, tt, "底部:书源")
	tt.Frame()

	sourceMore(t, tt, "复制源", "编辑")
	waitUntil(t, tt, 3*time.Second, "editor at 360", func() bool { return app.screen.Peek() == ScreenSourceEdit })

	click(t, tt, "书源编辑更多选项")
	tt.Frame()
	click(t, tt, "复制书源")
	tt.Frame()
	parsedCopy, err := model.ParseSources(copied)
	if err != nil || len(parsedCopy) != 1 || parsedCopy[0].URL != existing.URL {
		t.Fatalf("copied JSON invalid: %q err=%v", copied, err)
	}

	// Paste new JSON into form; DB unchanged until 保存 clicked.
	pasteSrc := `{"bookSourceName":"粘贴的新源","bookSourceUrl":"https://cp-pasted.example","bookSourceType":0,"enabled":true,"jsLib":"` + strings.Repeat("function helper(){ return 1; }\n", 4000) + `"}`
	app.sourceEdit.readClipboard = func() string { return pasteSrc }
	click(t, tt, "书源编辑更多选项")
	tt.Frame()
	click(t, tt, "粘贴书源")
	tt.Frame()
	if s, _ := db.Source("https://cp-pasted.example"); s != nil {
		t.Fatal("paste must not auto-save to DB")
	}
	if app.sourceEdit.str["name"].Peek() != "粘贴的新源" {
		t.Fatalf("paste did not load form: %q", app.sourceEdit.str["name"].Peek())
	}

	// Large jsLib is present on 基本 tab; switch tabs at 360px without freezing.
	start := time.Now()
	click(t, tt, "基本")
	tt.Frame()
	click(t, tt, "正文")
	tt.Frame()
	click(t, tt, "基本")
	tt.Frame()
	if time.Since(start) > 5*time.Second {
		t.Fatalf("tab switching with large jsLib took too long: %v", time.Since(start))
	}

	// Manual paste dialog when clipboard is empty.
	app.sourceEdit.readClipboard = func() string { return "" }
	click(t, tt, "书源编辑更多选项")
	tt.Frame()
	click(t, tt, "粘贴书源")
	waitUntil(t, tt, 3*time.Second, "manual paste dialog", func() bool { return app.sourceEdit.pasteOpen.Peek() })
	manual := `{"bookSourceName":"手动粘贴源","bookSourceUrl":" https://manual-paste.example ","myField":7,"ruleReview":{"reviewUrl":"r"}}`
	replaceText(t, tt, "书源 JSON 内容", manual)
	click(t, tt, "载入表单")
	tt.Frame()
	if app.sourceEdit.str["name"].Peek() != "手动粘贴源" {
		t.Fatalf("manual paste did not apply: %q", app.sourceEdit.str["name"].Peek())
	}

	// Save and debug lands on debug screen and stores the pasted source.
	click(t, tt, "书源编辑更多选项")
	tt.Frame()
	click(t, tt, "保存并调试")
	waitUntil(t, tt, 8*time.Second, "saved and debug screen", func() bool {
		s, _ := db.Source("https://manual-paste.example")
		return s != nil && app.screen.Peek() == ScreenSourceDebug
	})
	if app.sourceDebug.presetCancel != nil {
		app.sourceDebug.presetCancel()
	}
	pasted := mustSource(t, app, "https://manual-paste.example")
	if v, ok := pasted.Extra.Get("myField"); !ok || v == nil || pasted.Review == nil {
		t.Fatalf("pasting lost fields the form does not show: %s", pasted.JSON())
	}
	assertCleanTester(t, tt)
}

func TestSourceEditURLChangeKeepsBooksOrderSecretsCookiesAndDetailEntry(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "rename.db"), nil)
	a := &model.BookSource{URL: "https://a-rename.example", Name: "源甲", Enabled: true, EnabledExplore: true, EnabledCookies: true}
	b := &model.BookSource{URL: "https://b-rename.example", Name: "源乙", Enabled: true, EnabledExplore: true, EnabledCookies: true}
	if err := db.SaveSources(a, b); err != nil {
		t.Fatal(err)
	}
	if err := db.ReorderSources([]string{b.URL, a.URL}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBook(&model.Book{URL: "https://a-rename.example/b/1", Name: "书甲", Author: "作者", Origin: a.URL, OriginName: "源甲"}); err != nil {
		t.Fatal(err)
	}
	_ = app.cfg.Engine.Host.Secrets.SetSecret("userInfo_"+a.URL, `{"token":"t"}`)
	eng := app.cfg.Engine
	eng.Net.Cookies.Set(a.URL, "sid=abc123")

	app.reloadSources()
	app.reloadShelf()
	app.reader.book.Set(app.books.Peek()[0].Clone()) // open in the reader too
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")
	tt.Frame()

	sourceMore(t, tt, "源甲", "编辑")
	waitUntil(t, tt, 3*time.Second, "rename editor", func() bool { return app.screen.Peek() == ScreenSourceEdit })
	replaceLabeled(t, tt, "书源地址", "https://b-rename-new.example")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "rename saved", func() bool { return app.screen.Peek() == ScreenMain })

	list, err := db.Sources()
	if err != nil || len(list) != 2 || list[0].URL != b.URL || list[1].URL != "https://b-rename-new.example" {
		t.Fatalf("manual order broken after rename: %+v err=%v", list, err)
	}
	bk, err := db.Book("https://a-rename.example/b/1")
	if err != nil || bk == nil {
		t.Fatalf("book lost after source URL change: %+v %v", bk, err)
	}
	bookOrigin := bk.Origin
	if bookOrigin != "https://b-rename-new.example" {
		t.Fatalf("book origin not migrated: %q", bookOrigin)
	}
	// The books in memory must follow, or they do not load until a restart.
	if o := app.books.Peek()[0].Origin; o != "https://b-rename-new.example" {
		t.Fatalf("the shelf still has the old source: %q", o)
	}
	if o := app.reader.book.Peek().Origin; o != "https://b-rename-new.example" {
		t.Fatalf("the open book still has the old source: %q", o)
	}
	if _, ok := app.cfg.Engine.Host.Secrets.Secret("userInfo_" + a.URL); ok {
		t.Fatal("old login secret still present")
	}
	if v, ok := app.cfg.Engine.Host.Secrets.Secret("userInfo_https://b-rename-new.example"); !ok || v != `{"token":"t"}` {
		t.Fatalf("login secret not moved: %q %v", v, ok)
	}
	if ck := eng.Net.Cookies.Get("https://b-rename-new.example"); !strings.Contains(ck, "sid=abc123") {
		t.Fatalf("cookies not moved: %q", ck)
	}

	// Detail overflow menu -> 编辑书源.
	app.detailBook.Set(&model.Book{URL: "https://b-rename-new.example/b/1", Name: "书甲", Origin: "https://b-rename-new.example"})
	app.detailSource.Set(list[1])
	app.screen.Set(ScreenDetail)
	tt.Frame()
	click(t, tt, "详情更多选项")
	tt.Frame()
	click(t, tt, "编辑书源")
	waitUntil(t, tt, 3*time.Second, "detail edit source", func() bool {
		return app.screen.Peek() == ScreenSourceEdit && app.sourceEdit.str["url"].Peek() == "https://b-rename-new.example"
	})
	assertCleanTester(t, tt)
}

func TestSourceEditLoginAction(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "editlogin.db"), nil)
	src := &model.BookSource{URL: "https://login-edit.example", Name: "登录源", Enabled: true}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	t.Cleanup(func() {
		if f := app.login.Peek(); f != nil && f.cancel != nil {
			f.cancel()
		}
	})
	click(t, tt, "导航:书源")
	tt.Frame()

	sourceMore(t, tt, "登录源", "编辑")
	waitUntil(t, tt, 3*time.Second, "login editor", func() bool { return app.screen.Peek() == ScreenSourceEdit })

	// Without loginUrl/loginUi: warning toast and nothing saved.
	click(t, tt, "书源编辑更多选项")
	tt.Frame()
	click(t, tt, "登录")
	tt.Frame()
	if app.login.Peek() != nil || !tt.HasText("当前书源未配置登录方式") {
		t.Fatalf("expected no-login toast, texts=%q", tt.Texts())
	}

	// With loginUi JSON: saves the form and opens the login form dialog.
	replaceLabeled(t, tt, "登录界面 (loginUi)", `[{"name":"账号","type":"text"}]`)
	click(t, tt, "书源编辑更多选项")
	tt.Frame()
	click(t, tt, "登录")
	waitUntil(t, tt, 5*time.Second, "login form opened after save", func() bool {
		return app.login.Peek() != nil
	})
	if app.screen.Peek() != ScreenSourceEdit {
		t.Fatalf("login from editor should stay on editor screen, got %v", app.screen.Peek())
	}
	saved, err := db.Source("https://login-edit.example")
	if err != nil || saved == nil || saved.LoginUI == "" {
		t.Fatalf("loginUi not saved before login: %+v err=%v", saved, err)
	}
	f := app.login.Peek()
	if f.cancel != nil {
		f.cancel()
	}
	app.login.Set(nil)
	tt.Frame()
	assertCleanTester(t, tt)
}

// replaceLabeled replaces the text of the editor field named label. The label
// is shown above the box, and a click on it focuses the box.
func replaceLabeled(t *testing.T, tt *myui.Tester, label, text string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("field %q not found: %q", label, tt.Texts())
	}
	if r.Y > 400 {
		tt.Scroll(myui.Point{X: 200, Y: 400}, 0, r.Y-300)
		tt.Frame()
	}
	click(t, tt, label)
	tt.Frame()
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Key(0, myui.KeyBackspace)
	tt.Type(text)
}
