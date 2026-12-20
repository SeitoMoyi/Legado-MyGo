package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

type themePlatform struct {
	systemDark atomic.Bool
	mu         sync.Mutex
	sources    []string
}

func (p *themePlatform) SystemDark() bool { return p.systemDark.Load() }

func (p *themePlatform) SetThemeSource(mode string) {
	p.mu.Lock()
	p.sources = append(p.sources, mode)
	p.mu.Unlock()
}

func (p *themePlatform) lastSource() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.sources) == 0 {
		return ""
	}
	return p.sources[len(p.sources)-1]
}

func (p *themePlatform) setSystemDark(app *App, dark bool) {
	p.systemDark.Store(dark)
	app.NotifySystemThemeChanged(dark)
}

func newThemeModeTestApp(t *testing.T, dir string, pick func(string, []string) ([]string, error), plat *themePlatform) (*App, *store.Store) {
	t.Helper()
	dbPath := filepath.Join(dir, "theme.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	app := New(Config{
		Store:          db,
		Engine:         eng,
		DBPath:         dbPath,
		UserDataDir:    dir,
		PickFiles:      pick,
		SystemDark:     plat.SystemDark,
		SetThemeSource: plat.SetThemeSource,
	})
	return app, db
}

func hasTextContaining(tt *myui.Tester, sub string) bool {
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, sub) {
			return true
		}
	}
	return false
}

func clickSettingsLabel(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	tt.Frame()
	tt.Scroll(myui.Point{X: 300, Y: 420}, 0, -3000)
	tt.Frame()
	var err error
	for range 80 {
		if err = tt.Click(label); err == nil {
			return
		}
		tt.Scroll(myui.Point{X: 300, Y: 420}, 0, 60)
		tt.Frame()
	}
	t.Fatalf("click %q in settings: %v; texts=%q", label, err, tt.Texts())
}

func TestThemeModeFollowSystemSettingsAndReader(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "双章书.txt")
	content := "第一章 开篇\n第一段正文，夜雨初歇。\n\n第二章 远行\n第二段正文，晨光微熹。\n"
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	plat := &themePlatform{}
	app, db := newThemeModeTestApp(t, dir, func(string, []string) ([]string, error) {
		return []string{file}, nil
	}, plat)
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	if app.prefs.Peek().ThemeMode != ThemeModeSystem || app.prefs.Peek().ThemeID != ThemeModeSystem {
		t.Fatalf("default themes = mode %q id %q, want system", app.prefs.Peek().ThemeMode, app.prefs.Peek().ThemeID)
	}
	if got := plat.lastSource(); got != ThemeModeSystem {
		t.Fatalf("initial platform source = %q, want system", got)
	}

	// Settings page: three explicit choices with accessible labels and status.
	click(t, tt, "导航:设置")
	click(t, tt, "打开外观与主题")
	waitUntil(t, tt, 2*time.Second, "appearance card", func() bool {
		return tt.HasText("应用外观 · 日夜模式") && tt.HasText("主题模式:跟随系统")
	})
	clickSettingsLabel(t, tt, "主题模式:跟随系统")
	if app.prefs.Peek().ThemeMode != ThemeModeSystem {
		t.Fatalf("theme mode after choosing follow-system = %q", app.prefs.Peek().ThemeMode)
	}
	if !hasTextContaining(tt, "当前：跟随系统（日间）") {
		t.Fatalf("settings status does not show follow-system day: %q", tt.Texts())
	}

	plat.setSystemDark(app, true)
	waitUntil(t, tt, 2*time.Second, "follow-system dark in settings", func() bool {
		p := app.prefs.Peek()
		theme := app.context().Theme()
		return app.systemDark.Peek() && p.ThemeMode == ThemeModeSystem &&
			p.EffectiveDark(true) && p.DarkUI && theme != nil && theme.Dark
	})
	if rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek()); rt.ID != "night" {
		t.Fatalf("reader theme in system dark = %q, want night", rt.ID)
	}
	if !hasTextContaining(tt, "当前：跟随系统（夜间）") {
		t.Fatalf("settings status does not show follow-system night: %q", tt.Texts())
	}
	if saved := loadPrefs(db); saved.ThemeMode != ThemeModeSystem || !saved.DarkUI {
		t.Fatalf("saved prefs after system dark = %+v", saved)
	}

	plat.setSystemDark(app, false)
	waitUntil(t, tt, 2*time.Second, "follow-system light in settings", func() bool {
		p := app.prefs.Peek()
		theme := app.context().Theme()
		return !app.systemDark.Peek() && p.ThemeMode == ThemeModeSystem &&
			!p.EffectiveDark(false) && !p.DarkUI && theme != nil && !theme.Dark
	})
	if rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek()); rt.ID != "paper" {
		t.Fatalf("reader theme in system light = %q, want paper", rt.ID)
	}
	if !hasTextContaining(tt, "当前：跟随系统（日间）") {
		t.Fatalf("settings status after system light: %q", tt.Texts())
	}

	// Explicit day/night choices set only the app mode and leave the reader palette.
	clickSettingsLabel(t, tt, "主题模式:夜间")
	waitUntil(t, tt, 2*time.Second, "explicit dark mode", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeDark && p.ThemeID == ThemeModeSystem && p.DarkUI &&
			theme != nil && theme.Dark && plat.lastSource() == ThemeModeDark
	})
	if rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek()); rt.ID != "paper" {
		t.Fatalf("app dark left the reader palette at %+v, want follow-system paper", rt)
	}
	if !hasTextContaining(tt, "当前：固定夜间") {
		t.Fatalf("settings status does not show fixed night: %q", tt.Texts())
	}

	clickSettingsLabel(t, tt, "主题模式:日间")
	waitUntil(t, tt, 2*time.Second, "explicit light mode", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeLight && p.ThemeID == ThemeModeSystem && !p.DarkUI &&
			theme != nil && !theme.Dark && plat.lastSource() == ThemeModeLight
	})
	plat.setSystemDark(app, true)
	waitUntil(t, tt, 2*time.Second, "system change ignored by fixed app light", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return app.systemDark.Peek() && p.ThemeMode == ThemeModeLight && !p.DarkUI &&
			theme != nil && !theme.Dark
	})
	if rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek()); rt.ID != "night" || !rt.Dark {
		t.Fatalf("follow-system reader in system dark = %+v, want night", rt)
	}

	// Returning to follow-system applies the current OS dark state immediately.
	clickSettingsLabel(t, tt, "主题模式:跟随系统")
	waitUntil(t, tt, 2*time.Second, "back to follow-system dark", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeSystem && p.ThemeID == ThemeModeSystem && p.DarkUI && app.systemDark.Peek() &&
			theme != nil && theme.Dark && plat.lastSource() == ThemeModeSystem
	})

	// Selector remains usable and fits at 360px and 720px+ widths.
	tt.Resize(360, 760)
	settle(tt)
	tt.Scroll(myui.Point{X: 180, Y: 420}, 0, 600)
	settle(tt)
	for _, label := range []string{"主题模式:跟随系统", "主题模式:日间", "主题模式:夜间"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("selector %q not found at 360px: %q", label, tt.Texts())
		}
		if r.X < 0 || r.X+r.W > 360.5 {
			t.Errorf("selector %q does not fit 360px: %+v", label, r)
		}
	}
	clickSettingsLabel(t, tt, "主题模式:日间")
	waitUntil(t, tt, 2*time.Second, "360px selector click", func() bool {
		return app.prefs.Peek().ThemeMode == ThemeModeLight
	})
	clickSettingsLabel(t, tt, "主题模式:跟随系统")
	waitUntil(t, tt, 2*time.Second, "360px follow-system click", func() bool {
		return app.prefs.Peek().ThemeMode == ThemeModeSystem
	})
	tt.Resize(1000, 700)
	settle(tt)
	tt.Scroll(myui.Point{X: 500, Y: 420}, 0, 600)
	settle(tt)
	for _, label := range []string{"主题模式:跟随系统", "主题模式:日间", "主题模式:夜间"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("selector %q not found at 1000px: %q", label, tt.Texts())
		}
		if r.X < 0 || r.X+r.W > 1000.5 {
			t.Errorf("selector %q does not fit 1000px: %+v", label, r)
		}
	}

	// Open the local book and verify the reader and its canvas follow the system.
	if err := tt.Click("导航:书架"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "book imported", func() bool { return tt.HasText("双章书") })
	if err := tt.Click("打开书籍:双章书"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "reader laid out", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.currentLayout() != nil && !app.reader.loading.Peek()
	})
	nightBG := LookupReaderTheme("night").BG
	paperBG := LookupReaderTheme("paper").BG
	waitUntil(t, tt, 2*time.Second, "reader follows system dark", func() bool {
		theme := app.context().Theme()
		rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek())
		return theme != nil && theme.Dark && rt.ID == "night" && theme.Background == nightBG
	})
	readerPixel := func() uint8 {
		img := tt.Image()
		return img.RGBAAt(900, 200).R
	}
	if r := readerPixel(); r > 80 {
		t.Fatalf("dark reader background sampled R=%d, want dark", r)
	}

	plat.setSystemDark(app, false)
	waitUntil(t, tt, 2*time.Second, "reader follows system light", func() bool {
		theme := app.context().Theme()
		rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek())
		return theme != nil && !theme.Dark && rt.ID == "paper" && theme.Background == paperBG
	})
	if r := readerPixel(); r < 180 {
		t.Fatalf("light reader background sampled R=%d, want light", r)
	}

	// Top-bar day/night button toggles only the reader palette.
	tt.ClickAt(myui.Point{X: 500, Y: 370})
	waitUntil(t, tt, 2*time.Second, "reader menu", func() bool { return app.reader.showMenu.Peek() })
	click(t, tt, "日夜")
	waitUntil(t, tt, 2*time.Second, "reader toggle leaves app appearance", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeSystem && p.ThemeID == "night" && p.LightTheme == "paper" && !p.DarkUI &&
			theme != nil && !theme.Dark && theme.Background == nightBG
	})
	if r := readerPixel(); r > 80 {
		t.Fatalf("explicit night reader background sampled R=%d, want dark", r)
	}
	click(t, tt, "日夜")
	waitUntil(t, tt, 2*time.Second, "reader toggle returns to light", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeSystem && p.ThemeID == "paper" && !p.DarkUI &&
			theme != nil && !theme.Dark && theme.Background == paperBG
	})
	if r := readerPixel(); r < 180 {
		t.Fatalf("toggled light reader background sampled R=%d, want light", r)
	}

	// Theme swatch in the reader appearance tab changes only the reader palette.
	click(t, tt, "排版")
	click(t, tt, "外观")
	waitUntil(t, tt, 2*time.Second, "reader appearance tab", func() bool {
		return app.reader.showConfig.Peek() && tt.HasText("配色")
	})
	clickInReaderSettings(t, tt, "配色:护眼")
	waitUntil(t, tt, 2*time.Second, "reader swatch selects green", func() bool {
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeSystem && p.ThemeID == "green" && p.LightTheme == "green" && !p.DarkUI
	})
	plat.setSystemDark(app, true)
	waitUntil(t, tt, 2*time.Second, "swatch green stays while system turns dark", func() bool {
		theme := app.context().Theme()
		rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek())
		return app.systemDark.Peek() && app.prefs.Peek().ThemeMode == ThemeModeSystem &&
			app.prefs.Peek().ThemeID == "green" && app.prefs.Peek().DarkUI &&
			theme != nil && theme.Dark && rt.ID == "green"
	})

	// Reader sheet's quick follow-system control re-enters system mode.
	clickInReaderSettings(t, tt, "配色:跟随系统")
	waitUntil(t, tt, 2*time.Second, "reader follow-system control", func() bool {
		theme := app.context().Theme()
		rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek())
		return app.prefs.Peek().ThemeMode == ThemeModeSystem && app.prefs.Peek().ThemeID == ThemeModeSystem &&
			app.prefs.Peek().DarkUI && theme != nil && theme.Dark && rt.ID == "night" &&
			plat.lastSource() == ThemeModeSystem
	})
	plat.setSystemDark(app, false)
	waitUntil(t, tt, 2*time.Second, "reader follow-system light again", func() bool {
		theme := app.context().Theme()
		rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek())
		return app.prefs.Peek().ThemeMode == ThemeModeSystem && app.prefs.Peek().ThemeID == ThemeModeSystem &&
			!app.prefs.Peek().DarkUI && theme != nil && !theme.Dark && rt.ID == "green"
	})

	if saved := loadPrefs(db); saved.ThemeMode != ThemeModeSystem || saved.ThemeID != ThemeModeSystem ||
		saved.LightTheme != "green" || saved.DarkUI {
		t.Fatalf("saved prefs after reader theme flow = %+v", saved)
	}
	assertCleanTester(t, tt)
}

func TestReaderPaletteDecoupledFromAppThemeMode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "配色书.txt")
	content := "第一章 开始\n第一段正文，夜雨初歇。\n\n第二章 继续\n第二段正文，晨光微熹。\n"
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	plat := &themePlatform{}
	app, db := newThemeModeTestApp(t, dir, func(string, []string) ([]string, error) {
		return []string{file}, nil
	}, plat)
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	// (d) Settings still switches the app UI across follow-system, light and dark.
	click(t, tt, "导航:设置")
	click(t, tt, "打开外观与主题")
	waitUntil(t, tt, 2*time.Second, "appearance card", func() bool {
		return tt.HasText("应用外观 · 日夜模式") && tt.HasText("主题模式:夜间")
	})
	clickSettingsLabel(t, tt, "主题模式:跟随系统")
	waitUntil(t, tt, 2*time.Second, "app follow-system light", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeSystem && !p.DarkUI && theme != nil && !theme.Dark &&
			plat.lastSource() == ThemeModeSystem
	})
	clickSettingsLabel(t, tt, "主题模式:日间")
	waitUntil(t, tt, 2*time.Second, "app light", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeLight && !p.DarkUI && theme != nil && !theme.Dark &&
			plat.lastSource() == ThemeModeLight
	})
	clickSettingsLabel(t, tt, "主题模式:夜间")
	waitUntil(t, tt, 2*time.Second, "app dark", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeDark && p.ThemeID == ThemeModeSystem && p.DarkUI &&
			theme != nil && theme.Dark && plat.lastSource() == ThemeModeDark
	})

	// (a) Default typography swatch in app dark updates only the reader palette.
	click(t, tt, "返回设置")
	clickSettingsLabel(t, tt, "打开默认阅读排版")
	waitUntil(t, tt, 2*time.Second, "typography page", func() bool {
		return tt.HasText("阅读排版") && tt.HasText("配色:米纸")
	})
	clickSettingsLabel(t, tt, "配色:米纸")
	waitUntil(t, tt, 2*time.Second, "typography paper in app dark", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeDark && p.ThemeID == "paper" && p.LightTheme == "paper" &&
			p.DarkUI && theme != nil && theme.Dark &&
			p.EffectiveReaderTheme(app.systemDark.Peek()).ID == "paper"
	})
	click(t, tt, "返回设置")

	// Open the book and select reader palettes while the app stays dark.
	click(t, tt, "导航:书架")
	click(t, tt, "导入本地")
	waitUntil(t, tt, 3*time.Second, "book imported", func() bool { return tt.HasText("配色书") })
	if err := tt.Click("打开书籍:配色书"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "reader laid out", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.currentLayout() != nil && !app.reader.loading.Peek()
	})
	readerPixel := func() uint8 {
		img := tt.Image()
		return img.RGBAAt(900, 200).R
	}
	paperBG := LookupReaderTheme("paper").BG
	greenBG := LookupReaderTheme("green").BG
	nightBG := LookupReaderTheme("night").BG
	waitUntil(t, tt, 2*time.Second, "reader paper in app dark", func() bool {
		theme := app.context().Theme()
		rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek())
		return theme != nil && theme.Dark && theme.Background == paperBG && rt.ID == "paper"
	})
	if r := readerPixel(); r < 180 {
		t.Fatalf("paper reader in app dark sampled R=%d, want light paper", r)
	}
	tt.ClickAt(myui.Point{X: 500, Y: 370})
	waitUntil(t, tt, 2*time.Second, "reader menu", func() bool { return app.reader.showMenu.Peek() })
	click(t, tt, "排版")
	click(t, tt, "外观")
	waitUntil(t, tt, 2*time.Second, "reader appearance tab", func() bool {
		return app.reader.showConfig.Peek() && tt.HasText("配色")
	})
	clickInReaderSettings(t, tt, "配色:护眼")
	waitUntil(t, tt, 2*time.Second, "reader green in app dark", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeDark && p.ThemeID == "green" && p.LightTheme == "green" &&
			p.DarkUI && theme != nil && theme.Dark && theme.Background == greenBG &&
			p.EffectiveReaderTheme(app.systemDark.Peek()).ID == "green"
	})
	if r := readerPixel(); r < 180 {
		t.Fatalf("green reader in app dark sampled R=%d, want light green", r)
	}

	// (c) Reader 日夜 toggles night and the light palette without touching app mode.
	click(t, tt, "收起阅读设置")
	settle(tt)
	click(t, tt, "日夜")
	waitUntil(t, tt, 2*time.Second, "reader night in app dark", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeDark && p.ThemeID == "night" && p.LightTheme == "green" &&
			p.DarkUI && theme != nil && theme.Dark && theme.Background == nightBG
	})
	if r := readerPixel(); r > 80 {
		t.Fatalf("night reader in app dark sampled R=%d, want dark", r)
	}
	click(t, tt, "日夜")
	waitUntil(t, tt, 2*time.Second, "reader back to green in app dark", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeDark && p.ThemeID == "green" && p.LightTheme == "green" &&
			p.DarkUI && theme != nil && theme.Dark && theme.Background == greenBG
	})

	// Reader follow-system only changes ThemeID, never the app mode.
	click(t, tt, "排版")
	click(t, tt, "外观")
	waitUntil(t, tt, 2*time.Second, "reader appearance again", func() bool {
		return app.reader.showConfig.Peek() && tt.HasText("配色")
	})
	clickInReaderSettings(t, tt, "配色:跟随系统")
	waitUntil(t, tt, 2*time.Second, "reader follow-system keeps app dark", func() bool {
		p := app.prefs.Peek()
		rt := p.EffectiveReaderTheme(app.systemDark.Peek())
		return p.ThemeMode == ThemeModeDark && p.ThemeID == ThemeModeSystem && p.DarkUI && rt.ID == "green"
	})
	click(t, tt, "收起阅读设置")
	settle(tt)
	if err := tt.Click("返回书架"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 2*time.Second, "left reader", func() bool { return app.screen.Peek() == ScreenMain })

	// (b) In app light mode, reader night keeps the app UI light.
	click(t, tt, "导航:设置")
	click(t, tt, "打开外观与主题")
	waitUntil(t, tt, 2*time.Second, "appearance card again", func() bool {
		return tt.HasText("主题模式:夜间")
	})
	clickSettingsLabel(t, tt, "主题模式:日间")
	waitUntil(t, tt, 2*time.Second, "app light again", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeLight && p.ThemeID == ThemeModeSystem && !p.DarkUI &&
			theme != nil && !theme.Dark && plat.lastSource() == ThemeModeLight
	})
	click(t, tt, "导航:书架")
	if err := tt.Click("打开书籍:配色书"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "reader reopened", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.currentLayout() != nil && !app.reader.loading.Peek()
	})
	tt.ClickAt(myui.Point{X: 500, Y: 370})
	waitUntil(t, tt, 2*time.Second, "reader menu reopened", func() bool { return app.reader.showMenu.Peek() })
	click(t, tt, "排版")
	click(t, tt, "外观")
	waitUntil(t, tt, 2*time.Second, "reader appearance reopened", func() bool {
		return app.reader.showConfig.Peek() && tt.HasText("配色")
	})
	clickInReaderSettings(t, tt, "配色:夜间")
	waitUntil(t, tt, 2*time.Second, "reader night in app light", func() bool {
		theme := app.context().Theme()
		p := app.prefs.Peek()
		return p.ThemeMode == ThemeModeLight && p.ThemeID == "night" && !p.DarkUI &&
			theme != nil && !theme.Dark && theme.Background == nightBG &&
			p.EffectiveReaderTheme(app.systemDark.Peek()).ID == "night"
	})
	if r := readerPixel(); r > 80 {
		t.Fatalf("night reader in app light sampled R=%d, want dark", r)
	}

	if saved := loadPrefs(db); saved.ThemeMode != ThemeModeLight || saved.ThemeID != "night" || saved.DarkUI {
		t.Fatalf("saved prefs after decoupled flows = %+v", saved)
	}
	assertCleanTester(t, tt)
}

func TestBackupRestoreThemeModeFollowSystem(t *testing.T) {
	dir := t.TempDir()
	zipPath := makeBackupZipFile(t, dir, "theme-system.zip", map[string][]byte{
		"config.xml": []byte(`<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <string name="themeMode">0</string>
</map>`),
	})
	plat := &themePlatform{}
	app, db := newThemeModeTestApp(t, dir, func(string, []string) ([]string, error) {
		return []string{zipPath}, nil
	}, plat)
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	click(t, tt, "打开外观与主题")
	waitUntil(t, tt, 2*time.Second, "appearance card", func() bool {
		return tt.HasText("主题模式:夜间")
	})
	clickSettingsLabel(t, tt, "主题模式:夜间")
	waitUntil(t, tt, 2*time.Second, "local dark mode before restore", func() bool {
		theme := app.context().Theme()
		return app.prefs.Peek().ThemeMode == ThemeModeDark && theme != nil && theme.Dark
	})

	click(t, tt, "返回设置")
	clickSettingsLabel(t, tt, "打开备份与恢复")
	waitUntil(t, tt, 2*time.Second, "backup screen", func() bool {
		return tt.HasText("恢复本地备份") || tt.HasText("从本地文件恢复")
	})
	click(t, tt, "从本地文件恢复")
	waitUntil(t, tt, 2*time.Second, "restore confirm", func() bool {
		return tt.HasText("确认恢复")
	})
	click(t, tt, "确认恢复")
	waitUntil(t, tt, 5*time.Second, "restored follow-system mode", func() bool {
		p := app.prefs.Peek()
		theme := app.context().Theme()
		return p.ThemeMode == ThemeModeSystem && !p.DarkUI && !p.EffectiveDark(app.systemDark.Peek()) &&
			theme != nil && !theme.Dark && plat.lastSource() == ThemeModeSystem
	})
	if saved := loadPrefs(db); saved.ThemeMode != ThemeModeSystem || saved.DarkUI {
		t.Fatalf("restored prefs = %+v, want follow-system light", saved)
	}
	if rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek()); rt.ID != "paper" {
		t.Fatalf("restored reader theme = %q, want paper", rt.ID)
	}

	plat.setSystemDark(app, true)
	waitUntil(t, tt, 2*time.Second, "restored follow-system reacts to dark", func() bool {
		p := app.prefs.Peek()
		theme := app.context().Theme()
		return app.systemDark.Peek() && p.ThemeMode == ThemeModeSystem && p.DarkUI &&
			theme != nil && theme.Dark
	})
	if rt := app.prefs.Peek().EffectiveReaderTheme(app.systemDark.Peek()); rt.ID != "night" {
		t.Fatalf("restored follow-system reader theme = %q, want night", rt.ID)
	}
	assertCleanTester(t, tt)
}
