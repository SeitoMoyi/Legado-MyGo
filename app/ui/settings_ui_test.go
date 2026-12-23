package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

func settingsHomeReady(tt *myui.Tester) bool {
	return tt.HasText("阅读与外观") && tt.HasText("打开外观与主题")
}

func assertFitsWidth(t *testing.T, tt *myui.Tester, width float32, labels ...string) {
	t.Helper()
	for _, label := range labels {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("width %v: missing %q; texts=%q", width, label, tt.Texts())
		}
		if r.H <= 0 || r.X < -0.5 || r.X+r.W > width+0.5 {
			t.Errorf("width %v: %q rect=%+v out of bounds", width, label, r)
		}
	}
}

func TestUnifiedSettingsHomeAndSubpages(t *testing.T) {
	app, _ := newTestApp(t, t.TempDir()+"/settings.db", nil)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)

	click(t, tt, "底部:设置")
	waitUntil(t, tt, 2*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })

	sections := []string{"阅读与外观", "内容处理", "书架与记录", "数据与关于"}
	rows := []string{
		"打开外观与主题", "打开默认阅读排版", "打开替换净化管理", "打开字典规则管理",
		"打开TXT目录规则管理", "打开全部书签", "打开阅读记录", "打开离线缓存管理",
		"打开备份与恢复", "打开关于与数据安全",
	}
	for _, text := range append(sections, rows...) {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("settings home missing %q; texts=%q", text, tt.Texts())
		}
	}
	if !tt.HasText("本地 TXT 章节标题识别 · 26 条规则") {
		t.Errorf("TXT rule count row missing single summary: %q", tt.Texts())
	}
	if !hasTextContaining(tt, "字号 19") || !hasTextContaining(tt, "左右翻页") {
		t.Errorf("typography summary missing on home: %q", tt.Texts())
	}
	assertFitsWidth(t, tt, 360, append(rows, sections...)...)

	// Quick theme switch in the Settings header toggles day/night.
	click(t, tt, "快速切换主题")
	waitUntil(t, tt, 2*time.Second, "quick theme to dark", func() bool {
		theme := app.context().Theme()
		return app.prefs.Peek().ThemeMode == ThemeModeDark && theme != nil && theme.Dark
	})
	click(t, tt, "快速切换主题")
	waitUntil(t, tt, 2*time.Second, "quick theme to light", func() bool {
		theme := app.context().Theme()
		return app.prefs.Peek().ThemeMode == ThemeModeLight && theme != nil && !theme.Dark
	})

	// About subpage: button returns home and keeps the home scroll position.
	clickSettingsLabel(t, tt, "打开关于与数据安全")
	waitUntil(t, tt, 2*time.Second, "about page", func() bool {
		return app.settingsPage.Peek() == settingsAbout && tt.HasText("版本 "+appVersion)
	})
	aboutScroll := app.settingsScroll.Y()
	if aboutScroll <= 1 {
		t.Fatalf("settings home did not scroll before entering about: y=%v", aboutScroll)
	}
	for _, text := range []string{"数据与安全", "HTTPS 坏证书", "Legado MyGo 阅读器", "版本 " + appVersion, "返回设置"} {
		if !tt.HasText(text) {
			t.Errorf("about page missing %q: %q", text, tt.Texts())
		}
	}
	if !hasTextContaining(tt, "数据库位置：") {
		t.Errorf("about page missing database location: %q", tt.Texts())
	}
	assertFitsWidth(t, tt, 360, "返回设置", "Legado MyGo 阅读器", "版本 "+appVersion)
	click(t, tt, "返回设置")
	waitUntil(t, tt, 2*time.Second, "about return home", func() bool {
		return app.settingsPage.Peek() == settingsHome && settingsHomeReady(tt)
	})
	if got := app.settingsScroll.Y(); got < aboutScroll-0.5 || got > aboutScroll+0.5 {
		t.Errorf("home scroll after returning from about = %v, want %v", got, aboutScroll)
	}
	if r, ok := tt.Find("打开关于与数据安全"); !ok || r.Y < 0 || r.Y+r.H > 800 {
		t.Errorf("home scroll did not keep about row in view: ok=%v rect=%+v", ok, r)
	}

	// Appearance subpage: Escape returns home and keeps scroll.
	clickSettingsLabel(t, tt, "打开外观与主题")
	waitUntil(t, tt, 2*time.Second, "appearance page", func() bool {
		return app.settingsPage.Peek() == settingsAppearance && tt.HasText("应用外观 · 日夜模式")
	})
	appScroll := app.settingsScroll.Y()
	for _, text := range []string{"外观与主题", "主题模式:跟随系统", "主题模式:日间", "主题模式:夜间", "当前：固定日间", "返回设置"} {
		if !tt.HasText(text) {
			t.Errorf("appearance page missing %q: %q", text, tt.Texts())
		}
	}
	assertFitsWidth(t, tt, 360, "返回设置", "主题模式:跟随系统", "主题模式:日间", "主题模式:夜间")
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 2*time.Second, "appearance escape home", func() bool {
		return app.settingsPage.Peek() == settingsHome && settingsHomeReady(tt)
	})
	if got := app.settingsScroll.Y(); got < appScroll-0.5 || got > appScroll+0.5 {
		t.Errorf("home scroll after Escape = %v, want %v", got, appScroll)
	}

	// Typography subpage: Back returns home and includes cache controls.
	clickSettingsLabel(t, tt, "打开默认阅读排版")
	waitUntil(t, tt, 2*time.Second, "typography page", func() bool {
		return app.settingsPage.Peek() == settingsTypography && tt.HasText("缓存与预读")
	})
	typeScroll := app.settingsScroll.Y()
	for _, text := range []string{
		"默认阅读排版", "下载线程", "预读章数", "阅读排版", "减小字号", "增大字号",
		"减小行距", "增大行距", "减小边距", "增大边距", "左右翻页", "连续滚动",
		"配色:夜间", "选择阅读字体", "调整点击区域", "返回设置",
	} {
		if !tt.HasText(text) {
			t.Errorf("typography page missing %q: %q", text, tt.Texts())
		}
	}
	assertFitsWidth(t, tt, 360, "返回设置", "减小字号", "增大字号", "左右翻页", "连续滚动")
	tt.Key(0, myui.KeyBack)
	waitUntil(t, tt, 2*time.Second, "typography back home", func() bool {
		return app.settingsPage.Peek() == settingsHome && settingsHomeReady(tt)
	})
	if got := app.settingsScroll.Y(); got < typeScroll-0.5 || got > typeScroll+0.5 {
		t.Errorf("home scroll after Back = %v, want %v", got, typeScroll)
	}

	// Wide desktop: all content fits and stays centered in a readable column.
	for _, width := range []float32{960, 1280} {
		tt.Resize(width, 800)
		settle(tt)
		app.settingsScroll.ScrollTo(0, 0)
		settle(tt)
		pane := width - sidebarWidth
		center := sidebarWidth + pane/2
		for _, label := range rows {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("width %v: home missing %q", width, label)
			}
			if r.X < sidebarWidth || r.X+r.W > width+0.5 {
				t.Errorf("width %v: home %q rect=%+v out of pane", width, label, r)
			}
			if r.W > 760.5 {
				t.Errorf("width %v: home %q width=%v exceeds 760", width, label, r.W)
			}
			if c := r.X + r.W/2; c < center-4 || c > center+4 {
				t.Errorf("width %v: home %q center=%v, want %v", width, label, c, center)
			}
		}
		click(t, tt, "打开外观与主题")
		waitUntil(t, tt, 2*time.Second, "wide appearance page", func() bool {
			return app.settingsPage.Peek() == settingsAppearance && tt.HasText("应用外观 · 日夜模式")
		})
		for _, label := range []string{"返回设置", "主题模式:跟随系统", "主题模式:日间", "主题模式:夜间"} {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("width %v: appearance missing %q", width, label)
			}
			if r.X < -0.5 || r.X+r.W > width+0.5 {
				t.Errorf("width %v: appearance %q rect=%+v out of bounds", width, label, r)
			}
		}
		if r, ok := tt.Find("应用外观 · 日夜模式"); !ok || r.X < sidebarWidth || r.X+r.W > width+0.5 {
			t.Errorf("width %v: appearance card rect=%+v out of bounds", width, r)
		}
		click(t, tt, "返回设置")
		waitUntil(t, tt, 2*time.Second, "wide appearance return home", func() bool {
			return app.settingsPage.Peek() == settingsHome && settingsHomeReady(tt)
		})
	}
	assertCleanTester(t, tt)
}

func TestUnifiedSettingsManageScreensReturnHome(t *testing.T) {
	app, _ := newTestApp(t, t.TempDir()+"/manage.db", nil)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)

	click(t, tt, "底部:设置")
	waitUntil(t, tt, 2*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })

	cases := []struct {
		label   string
		open    func() bool
		marker  string
		useBack bool
	}{
		{"打开替换净化管理", func() bool { return app.replace.manageOpen.Peek() }, "搜索替换规则", false},
		{"打开全部书签", func() bool { return app.bookmarks.manageOpen.Peek() }, "搜索全部书签", true},
		{"打开字典规则管理", func() bool { return app.dictRules.manageOpen.Peek() }, "新建规则", false},
		{"打开TXT目录规则管理", func() bool { return app.txtTocRules.manageOpen.Peek() }, "新建TXT目录规则", true},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			clickSettingsLabel(t, tt, tc.label)
			waitUntil(t, tt, 2*time.Second, tc.label+" opened", func() bool {
				return tc.open() && hasTextContaining(tt, tc.marker)
			})
			homeScroll := app.settingsScroll.Y()
			if tc.useBack {
				tt.Key(0, myui.KeyBack)
			} else {
				tt.Key(0, myui.KeyEscape)
			}
			waitUntil(t, tt, 2*time.Second, tc.label+" returned home", func() bool {
				return !tc.open() && app.settingsPage.Peek() == settingsHome && settingsHomeReady(tt)
			})
			if got := app.settingsScroll.Y(); got < homeScroll-0.5 || got > homeScroll+0.5 {
				t.Errorf("home scroll after leaving %s = %v, want %v", tc.label, got, homeScroll)
			}
			if tt.HasText("返回设置") {
				t.Errorf("manage screen back button still visible after leaving %s", tc.label)
			}
		})
	}
	assertCleanTester(t, tt)
}

func TestSettingsSteppersLabelsLeftCapsulesRightAt360AndDesktop(t *testing.T) {
	app, _ := newTestApp(t, t.TempDir()+"/settings-steppers.db", nil)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)

	click(t, tt, "底部:设置")
	waitUntil(t, tt, 2*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })
	clickSettingsLabel(t, tt, "打开默认阅读排版")
	waitUntil(t, tt, 2*time.Second, "typography page", func() bool {
		return app.settingsPage.Peek() == settingsTypography && tt.HasText("缓存与预读")
	})
	steppers := []struct{ label, dec, inc string }{
		{"下载线程", "减少下载线程", "增加下载线程"},
		{"预读章数", "减少预读章数", "增加预读章数"},
		{"字号", "减小字号", "增大字号"},
		{"字距", "减小字间距", "增大字间距"},
		{"行距", "减小行距", "增大行距"},
		{"段距", "减小段距", "增大段距"},
		{"左右边距", "减小边距", "增大边距"},
		{"上下边距", "减小上下边距", "增大上下边距"},
	}
	checkAll := func(width float32) {
		t.Helper()
		for _, s := range steppers {
			assertStepperGeometry(t, tt, width, s.label, s.dec, s.inc)
		}
	}
	checkAll(360)
	for _, width := range []float32{960, 1280} {
		tt.Resize(width, 800)
		settle(tt)
		checkAll(width)
	}
	assertCleanTester(t, tt)
}

func TestAppVersionIsThatOfThePackages(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct{ Version string }
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if config.Version != appVersion {
		t.Errorf("the app says %s, mygo.json %s", appVersion, config.Version)
	}
}
