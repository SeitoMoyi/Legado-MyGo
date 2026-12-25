package ui

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"golang.org/x/image/font/gofont/goregular"

	"legado-mygo/locales"
	platfonts "legado-mygo/platform/fonts"
)

func widenFontAdvances(t *testing.T, data []byte, factor uint16) []byte {
	t.Helper()
	out := append([]byte(nil), data...)
	if len(out) < 12 {
		t.Fatal("font too short")
	}
	numTables := int(binary.BigEndian.Uint16(out[4:6]))
	var hhea, hmtx int
	for i := 0; i < numTables; i++ {
		rec := 12 + i*16
		if rec+16 > len(out) {
			t.Fatal("bad table directory")
		}
		off := int(binary.BigEndian.Uint32(out[rec+8 : rec+12]))
		switch string(out[rec : rec+4]) {
		case "hhea":
			hhea = off
		case "hmtx":
			hmtx = off
		}
	}
	if hhea == 0 || hmtx == 0 || hhea+36 > len(out) {
		t.Fatal("missing hhea or hmtx")
	}
	n := int(binary.BigEndian.Uint16(out[hhea+34 : hhea+36]))
	for i := 0; i < n; i++ {
		p := hmtx + i*4
		adv := uint32(binary.BigEndian.Uint16(out[p:p+2])) * uint32(factor)
		if adv > 0xFFFF {
			adv = 0xFFFF
		}
		binary.BigEndian.PutUint16(out[p:p+2], uint16(adv))
	}
	return out
}

func openAppFontSettingsUI(t *testing.T, tt *myui.Tester, width float32) {
	t.Helper()
	nav := "底部:设置"
	if width >= 720 {
		nav = "导航:设置"
	}
	click(t, tt, nav)
	waitUntil(t, tt, 3*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })
	clickSettingsLabel(t, tt, "打开外观与主题")
	settle(tt)
	if _, ok := tt.Find("选择界面字体"); !ok {
		t.Fatal("interface font settings entry missing")
	}
}

func openAppFontDialogUI(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	clickSettingsLabel(t, tt, "选择界面字体")
	waitUntil(t, tt, 5*time.Second, "initial font scan finished", func() bool {
		return app.fonts.dialog.Peek() && !app.fonts.busy.Peek()
	})
}

func TestAppFontLogicPrefsAndResolution(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "logic.db"), nil)
	if DefaultPrefs().AppFontChoice != "" {
		t.Fatalf("DefaultPrefs AppFontChoice = %q, want empty", DefaultPrefs().AppFontChoice)
	}
	if err := db.SetSetting(prefsSettingKey, `{"fontChoice":"mono"}`); err != nil {
		t.Fatal(err)
	}
	p := loadPrefs(db)
	if p.AppFontChoice != "" || p.FontChoice != "mono" {
		t.Fatalf("missing appFontChoice loaded as %+v", p)
	}
	for _, choice := range []string{"", readerFontDefault} {
		if got := app.appFontFamily(choice); got != "" {
			t.Errorf("appFontFamily(%q) = %q, want system default empty", choice, got)
		}
	}
	if app.appTheme(false).Font != "" || app.appTheme(true).Font != "" {
		t.Fatalf("default appTheme Font = %q", app.appTheme(false).Font)
	}
	if app.appFontLabel("") != locales.FontDefault() {
		t.Fatalf("appFontLabel empty = %q", app.appFontLabel(""))
	}

	f := readerFont{ID: "abc123-test.ttf", Family: "Test Sans", Registered: "LegadoImport_test"}
	list := []readerFont{f}
	key := f.Key()
	if got := appFontFamilyIn(list, key); got != f.Registered+", system-ui" {
		t.Fatalf("imported app family = %q, want %q", got, f.Registered+", system-ui")
	}
	if got := appFontFamilyIn(list, "import:missing.ttf"); got != "" {
		t.Fatalf("unknown import family = %q, want default", got)
	}
	if got := appFontFamilyIn(list, "unknown-choice"); got != "" {
		t.Fatalf("unknown choice family = %q, want default", got)
	}
	app.fonts.list.Set(list)
	if app.appFontFamily(key) != f.Registered+", system-ui" || app.appFontLabel(key) != f.Family {
		t.Fatalf("app font lookup failed: family=%q label=%q", app.appFontFamily(key), app.appFontLabel(key))
	}
	if got := app.readerHeaderFont(ReaderPrefs{}); got != app.cfg.FontFamily() {
		t.Errorf("header font without a choice = %q", got)
	}
	if got := app.readerHeaderFont(ReaderPrefs{AppFontChoice: key}); got != app.appFontFamily(key) {
		t.Errorf("header font = %q, want the interface font", got)
	}
	if app.appFontFamily("import:missing.ttf") != "" || app.appFontLabel("import:missing.ttf") != locales.FontDefault() {
		t.Fatal("missing font did not fall back to default family and label")
	}
	readerFam := app.fontFamilyForChoice(key)
	if !strings.Contains(readerFam, f.Registered) || !strings.Contains(readerFam, app.cfg.FontFamily()) {
		t.Fatalf("reader font chain = %q", readerFam)
	}
	if strings.Contains(app.appFontFamily(key), "serif") || app.appFontFamily(key) == readerFam {
		t.Fatalf("app font fallback must not use reader serif chain: %q vs %q", app.appFontFamily(key), readerFam)
	}

	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.FontChoice = key
		p.AppFontChoice = key
		return p
	})
	raw, ok, err := db.Setting(prefsSettingKey)
	if err != nil || !ok || !strings.Contains(raw, `"appFontChoice":"`+key+`"`) {
		t.Fatalf("saved prefs JSON missing appFontChoice: ok=%v err=%v raw=%s", ok, err, raw)
	}
	saved := loadPrefs(db)
	if saved.AppFontChoice != key || saved.FontChoice != key {
		t.Fatalf("round trip prefs = %+v", saved)
	}

	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.AppFontChoice = ""; return p })
	if loadPrefs(db).AppFontChoice != "" || app.readerFontFamily(app.prefs.Peek()) != readerFam {
		t.Fatal("clearing interface font changed reading font")
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.AppFontChoice = key; p.FontChoice = readerFontMono; return p })
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.AppFontChoice = ""; return p })
	if app.readerFontFamily(app.prefs.Peek()) != "monospace" || app.appFontFamily(app.prefs.Peek().AppFontChoice) != "" {
		t.Fatal("interface and reading font choices interfered")
	}
}

func TestAppFontLogicConfirmDeleteResetsUses(t *testing.T) {
	for _, tc := range []struct {
		name      string
		readerUse bool
		appUse    bool
	}{
		{"app only", false, true},
		{"reader only", true, false},
		{"both", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, db := newTestApp(t, filepath.Join(t.TempDir(), "del.db"), nil)
			f := readerFont{ID: "abc123-delete.ttf", Family: "Delete Sans", Registered: "LegadoImport_del"}
			key := f.Key()
			app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				if tc.readerUse {
					p.FontChoice = key
				} else {
					p.FontChoice = readerFontMono
				}
				if tc.appUse {
					p.AppFontChoice = key
				}
				return p
			})
			tt := myui.NewTester(app.View, 800, 600)
			t.Cleanup(tt.Close)
			app.fonts.deleteID.Set(f.ID)
			app.fonts.confirmDelete()
			p := app.prefs.Peek()
			wantReader := readerFontMono
			if tc.readerUse {
				wantReader = readerFontDefault
			}
			if p.FontChoice != wantReader || p.AppFontChoice != "" {
				t.Fatalf("after confirmDelete prefs FontChoice=%q AppFontChoice=%q, want %q and empty", p.FontChoice, p.AppFontChoice, wantReader)
			}
			saved := loadPrefs(db)
			if saved.FontChoice != wantReader || saved.AppFontChoice != "" {
				t.Fatalf("saved after delete: %+v", saved)
			}
			waitUntil(t, tt, 5*time.Second, "delete scan finished", func() bool { return !app.fonts.busy.Peek() })
		})
	}
}

func TestAppFontSingleWeightAndWideShaping(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.ttf")
	widePath := filepath.Join(dir, "wide.ttf")
	wideData := widenFontAdvances(t, goregular.TTF, 3)
	if err := os.WriteFile(basePath, goregular.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(widePath, wideData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := platfonts.RegisterFile(basePath, goregular.TTF, "AppTestBaseGo"); err != nil {
		t.Fatal(err)
	}
	if err := platfonts.RegisterFile(widePath, wideData, "AppTestWideGo"); err != nil {
		t.Fatal(err)
	}

	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "shape.db"), nil)
	tt := myui.NewTester(app.View, 800, 600)
	t.Cleanup(tt.Close)
	ctx := app.context()
	if ctx == nil {
		t.Fatal("no UI context")
	}

	fam := appFontFamilyIn([]readerFont{{ID: "a.ttf", Registered: "AppTestBaseGo"}}, "import:a.ttf")
	for _, w := range []s.Weight{s.Regular, s.Medium, s.Semibold, s.Bold} {
		tl := ctx.ShapeText("Interface 字重 600", s.Of(s.Font(fam), s.FontSize(16), s.FontWeight(w)), 0)
		if tl.Width <= 0 || tl.Height <= 0 {
			t.Fatalf("weight %v produced empty layout: %+v", w, tl)
		}
	}
	cjk := ctx.ShapeText("中文回退测试", s.Of(s.Font(fam), s.FontSize(16)), 0)
	if cjk.Width <= 0 || cjk.Height <= 0 {
		t.Fatalf("Chinese fallback produced empty layout: %+v", cjk)
	}

	sample := "Wide font interface label check"
	baseW := ctx.ShapeText(sample, s.Of(s.Font("AppTestBaseGo"), s.FontSize(16)), 0).Width
	wideW := ctx.ShapeText(sample, s.Of(s.Font("AppTestWideGo"), s.FontSize(16)), 0).Width
	if baseW <= 0 || wideW < baseW*2 {
		t.Fatalf("wide font is not wider: base=%v wide=%v", baseW, wideW)
	}
}

func TestAppFontChooseImportAndIndependenceUI(t *testing.T) {
	dir := t.TempDir()
	book := writeTestBook(t, dir)
	fontPath, info := writeGoFont(t, t.TempDir())
	app, db := newTestApp(t, filepath.Join(dir, "appfont.db"), func(string, []string) ([]string, error) {
		return []string{fontPath}, nil
	})
	app.ImportLocalFiles([]string{book})
	tt := myui.NewTester(app.View, 1040, 1100)
	t.Cleanup(tt.Close)
	settle(tt)
	if got := app.context().Theme().Font; got != "" {
		t.Fatalf("initial window theme Font = %q, want system default empty", got)
	}

	openAppFontSettingsUI(t, tt, 1040)
	if _, ok := tt.Find("选择界面字体"); !ok {
		t.Fatal("interface font button missing")
	}
	assertFitsWidth(t, tt, 1040, "选择界面字体")
	openAppFontDialogUI(t, app, tt)
	if !app.fonts.dialog.Peek() || !app.fonts.targetApp.Peek() {
		t.Fatal("interface font dialog did not open in app mode")
	}
	if !tt.HasText(locales.AppFontTitle()) || tt.HasText("当前：默认") == false {
		t.Fatalf("app dialog labels missing: %q", tt.Texts())
	}
	if _, ok := tt.Find("选择字体:sans"); ok {
		t.Fatal("app font dialog should not list reading-only sans option")
	}
	if _, ok := tt.Find("选择字体:mono"); ok {
		t.Fatal("app font dialog should not list reading-only mono option")
	}
	click(t, tt, "选择字体:default")
	settle(tt)
	if app.prefs.Peek().AppFontChoice != "" || app.context().Theme().Font != "" {
		t.Fatal("default choice should keep system interface font")
	}

	openAppFontDialogUI(t, app, tt)
	click(t, tt, "导入字体")
	waitUntil(t, tt, 5*time.Second, "interface dialog font imported", func() bool {
		return !app.fonts.busy.Peek() && len(app.fonts.list.Peek()) == 1
	})
	font := app.fonts.list.Peek()[0]
	if font.Family != info.Family {
		t.Fatalf("imported family = %q, want %q", font.Family, info.Family)
	}
	click(t, tt, "选择字体:"+font.Key())
	wantThemeFont := font.Registered + ", system-ui"
	waitUntil(t, tt, 3*time.Second, "window theme switched without restart", func() bool {
		return app.context().Theme().Font == wantThemeFont && loadPrefs(db).AppFontChoice == font.Key()
	})
	if app.fonts.dialog.Peek() {
		t.Fatal("dialog did not close after choosing interface font")
	}
	if app.prefs.Peek().FontChoice != readerFontDefault {
		t.Fatalf("reading font changed to %q when choosing interface font", app.prefs.Peek().FontChoice)
	}
	if !tt.HasText(locales.FontCurrent(font.Family)) {
		t.Fatalf("settings entry does not show chosen font: %q", tt.Texts())
	}

	click(t, tt, "返回设置")
	click(t, tt, "导航:书架")
	settle(tt)
	if app.context().Theme().Font != wantThemeFont {
		t.Fatalf("shelf theme Font = %q, want %q", app.context().Theme().Font, wantThemeFont)
	}

	click(t, tt, "打开书籍:字体长卷")
	waitUntil(t, tt, 5*time.Second, "reader laid out", func() bool {
		lay := app.reader.currentLayout()
		return !app.reader.loading.Peek() && lay != nil && len(lay.Pages) >= 5
	})
	if app.context().Theme().Font != wantThemeFont {
		t.Fatalf("reader window theme Font = %q, want %q", app.context().Theme().Font, wantThemeFont)
	}
	lay := app.reader.currentLayout()
	if strings.Contains(lay.Config.Font, font.Registered) {
		t.Fatalf("book body font %q used interface font %q", lay.Config.Font, font.Registered)
	}

	openFontDialogUI(t, app, tt)
	if !tt.HasText(locales.FontReaderFontTitle()) {
		t.Fatal("reader font dialog title not shown from reader")
	}
	click(t, tt, "选择字体:sans")
	waitUntil(t, tt, 5*time.Second, "reader font switched to sans", func() bool {
		lay := app.reader.currentLayout()
		return lay != nil && lay.Config.Font == "sans-serif"
	})
	if app.context().Theme().Font != wantThemeFont || loadPrefs(db).AppFontChoice != font.Key() {
		t.Fatalf("changing reading font disturbed interface font: theme=%q pref=%q",
			app.context().Theme().Font, loadPrefs(db).AppFontChoice)
	}
	assertCleanTester(t, tt)
}

func TestAppFontDeleteConfirmationUsesUI(t *testing.T) {
	fontPath, _ := writeGoFont(t, t.TempDir())
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "delui.db"), func(string, []string) ([]string, error) {
		return []string{fontPath}, nil
	})
	tt := myui.NewTester(app.View, 1040, 1100)
	t.Cleanup(tt.Close)
	settle(tt)

	// Import once through the interface font dialog.
	openAppFontSettingsUI(t, tt, 1040)
	openAppFontDialogUI(t, app, tt)
	click(t, tt, "导入字体")
	waitUntil(t, tt, 5*time.Second, "font imported", func() bool {
		return !app.fonts.busy.Peek() && len(app.fonts.list.Peek()) == 1
	})
	font := app.fonts.list.Peek()[0]
	key := font.Key()
	delLabel := "删除字体:" + font.ID

	// Used by nothing yet.
	click(t, tt, delLabel)
	if !tt.HasText(locales.FontDeleteEffectNone()) {
		t.Fatalf("unused font delete body missing none effect: %q", tt.Texts())
	}
	click(t, tt, "取消")

	// Select as interface font only.
	click(t, tt, "选择字体:"+key)
	openAppFontDialogUI(t, app, tt)
	click(t, tt, delLabel)
	if !tt.HasText(locales.FontDeleteEffectApp()) || tt.HasText("阅读字体正在使用它") {
		t.Fatalf("app-only delete body wrong: %q", tt.Texts())
	}
	click(t, tt, "取消")
	if app.prefs.Peek().AppFontChoice != key || len(app.fonts.list.Peek()) != 1 {
		t.Fatal("cancel delete changed font state")
	}

	// Also select as reading font through the reader font dialog.
	click(t, tt, "关闭字体设置")
	click(t, tt, "返回设置")
	clickSettingsLabel(t, tt, "打开默认阅读排版")
	clickSettingsLabel(t, tt, "选择阅读字体")
	if !tt.HasText(locales.FontReaderFontTitle()) {
		t.Fatalf("reader font dialog not opened from typography settings: %q", tt.Texts())
	}
	click(t, tt, "选择字体:"+key)
	settle(tt)
	if app.prefs.Peek().FontChoice != key || app.prefs.Peek().AppFontChoice != key {
		t.Fatalf("expected both fonts in use, got %+v", app.prefs.Peek())
	}

	click(t, tt, "返回设置")
	clickSettingsLabel(t, tt, "打开外观与主题")
	settle(tt)
	openAppFontDialogUI(t, app, tt)
	click(t, tt, delLabel)
	if !tt.HasText(locales.FontDeleteEffectBoth()) {
		t.Fatalf("both-used delete body missing both effect: %q", tt.Texts())
	}
	click(t, tt, "删除字体")
	wantTheme := app.appTheme(app.prefs.Peek().DarkUI).Font
	waitUntil(t, tt, 5*time.Second, "font deleted and both prefs reset", func() bool {
		p := app.prefs.Peek()
		return !app.fonts.busy.Peek() && len(app.fonts.list.Peek()) == 0 &&
			p.FontChoice == readerFontDefault && p.AppFontChoice == "" &&
			loadPrefs(db).AppFontChoice == "" && app.context().Theme().Font == wantTheme
	})
	assertCleanTester(t, tt)
}

func TestAppFontSurvivesRestartUI(t *testing.T) {
	dir := t.TempDir()
	fontPath, _ := writeGoFont(t, t.TempDir())
	dbPath := filepath.Join(dir, "restart.db")
	pick := func(string, []string) ([]string, error) { return []string{fontPath}, nil }

	app1, db1 := newTestApp(t, dbPath, pick)
	book := writeTestBook(t, dir)
	app1.ImportLocalFiles([]string{book})
	tt1 := myui.NewTester(app1.View, 1040, 1100)
	waitUntil(t, tt1, 5*time.Second, "book imported", func() bool { return len(app1.books.Peek()) == 1 })

	openAppFontSettingsUI(t, tt1, 1040)
	openAppFontDialogUI(t, app1, tt1)
	click(t, tt1, "导入字体")
	waitUntil(t, tt1, 5*time.Second, "font imported", func() bool {
		return !app1.fonts.busy.Peek() && len(app1.fonts.list.Peek()) == 1
	})
	font := app1.fonts.list.Peek()[0]
	click(t, tt1, "选择字体:"+font.Key())
	wantThemeFont := font.Registered + ", system-ui"
	waitUntil(t, tt1, 3*time.Second, "theme updated on shelf", func() bool {
		return app1.context().Theme().Font == wantThemeFont
	})
	click(t, tt1, "返回设置")
	click(t, tt1, "导航:书架")
	click(t, tt1, "打开书籍:字体长卷")
	waitUntil(t, tt1, 5*time.Second, "reader open with interface font", func() bool {
		return !app1.reader.loading.Peek() && app1.reader.currentLayout() != nil &&
			app1.context().Theme().Font == wantThemeFont
	})
	tt1.Close()
	if err := db1.Close(); err != nil {
		t.Fatal(err)
	}

	app2, db2 := newTestApp(t, dbPath, nil)
	tt2 := myui.NewTester(app2.View, 1040, 1100)
	t.Cleanup(tt2.Close)
	waitUntil(t, tt2, 5*time.Second, "saved interface font applied on launch", func() bool {
		return !app2.fonts.busy.Peek() && len(app2.fonts.list.Peek()) == 1 &&
			app2.context().Theme().Font == wantThemeFont && loadPrefs(db2).AppFontChoice == font.Key()
	})
	openAppFontSettingsUI(t, tt2, 1040)
	if app2.context().Theme().Font != wantThemeFont || !tt2.HasText(locales.FontCurrent(font.Family)) {
		t.Fatalf("after restart settings label or theme wrong: theme=%q texts=%q", app2.context().Theme().Font, tt2.Texts())
	}
	click(t, tt2, "返回设置")
	click(t, tt2, "导航:书架")
	click(t, tt2, "打开书籍:字体长卷")
	waitUntil(t, tt2, 5*time.Second, "reader on restarted app uses interface font", func() bool {
		return !app2.reader.loading.Peek() && app2.reader.currentLayout() != nil &&
			app2.context().Theme().Font == wantThemeFont
	})
	if strings.Contains(app2.reader.currentLayout().Config.Font, font.Registered) {
		t.Fatalf("book body font after restart = %q, should stay reading font", app2.reader.currentLayout().Config.Font)
	}
	assertCleanTester(t, tt2)
}

func TestAppFontMissingOrCorruptFallsBackUI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(string) error
	}{
		{"missing", os.Remove},
		{"corrupt", func(path string) error { return os.WriteFile(path, []byte("broken"), 0o644) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fontPath, _ := writeGoFont(t, t.TempDir())
			dbPath := filepath.Join(dir, "missing.db")
			app1, db1 := newTestApp(t, dbPath, func(string, []string) ([]string, error) {
				return []string{fontPath}, nil
			})
			tt1 := myui.NewTester(app1.View, 1000, 800)
			openAppFontSettingsUI(t, tt1, 1000)
			openAppFontDialogUI(t, app1, tt1)
			click(t, tt1, "导入字体")
			waitUntil(t, tt1, 5*time.Second, "font imported", func() bool {
				return !app1.fonts.busy.Peek() && len(app1.fonts.list.Peek()) == 1
			})
			font := app1.fonts.list.Peek()[0]
			click(t, tt1, "选择字体:"+font.Key())
			waitUntil(t, tt1, 3*time.Second, "app font applied", func() bool {
				return app1.context().Theme().Font != ""
			})
			tt1.Close()
			if err := db1.Close(); err != nil {
				t.Fatal(err)
			}
			if err := tc.damage(filepath.Join(app1.fontsDir(), font.ID)); err != nil {
				t.Fatal(err)
			}

			app2, db2 := newTestApp(t, dbPath, nil)
			tt2 := myui.NewTester(app2.View, 1000, 800)
			t.Cleanup(tt2.Close)
			waitUntil(t, tt2, 5*time.Second, "missing interface font falls back", func() bool {
				return !app2.fonts.busy.Peek() && app2.prefs.Peek().AppFontChoice == "" &&
					loadPrefs(db2).AppFontChoice == "" && app2.context().Theme().Font == ""
			})
			if !tt2.HasText(locales.AppFontMissingFallback()) {
				t.Fatalf("missing fallback toast not shown: %q", tt2.Texts())
			}
			assertCleanTester(t, tt2)
		})
	}
}

func TestAppFontWideFontNarrow360LayoutUI(t *testing.T) {
	dir := t.TempDir()
	widePath := filepath.Join(dir, "WideInterface.ttf")
	wideData := widenFontAdvances(t, goregular.TTF, 3)
	if err := os.WriteFile(widePath, wideData, 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "wide.db"), func(string, []string) ([]string, error) {
		return []string{widePath}, nil
	})
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	settle(tt)

	openAppFontSettingsUI(t, tt, 360)
	openAppFontDialogUI(t, app, tt)
	click(t, tt, "导入字体")
	waitUntil(t, tt, 5*time.Second, "wide font imported", func() bool {
		return !app.fonts.busy.Peek() && len(app.fonts.list.Peek()) == 1
	})
	font := app.fonts.list.Peek()[0]
	key := font.Key()

	assertFitsWidth(t, tt, 360,
		"选择字体:default", "选择字体:"+key, "删除字体:"+font.ID, "导入字体", "关闭字体设置")
	ctx := app.context()
	wideW := ctx.ShapeText("Wide preview", s.Of(s.Font(font.Registered), s.FontSize(16)), 0).Width
	if wideW <= 0 {
		t.Fatalf("wide font not registered for preview: width=%v", wideW)
	}
	click(t, tt, "选择字体:"+key)
	waitUntil(t, tt, 3*time.Second, "wide interface font applied", func() bool {
		return app.context().Theme().Font == font.Registered+", system-ui"
	})
	assertFitsWidth(t, tt, 360, "选择界面字体", "返回设置")
	openAppFontDialogUI(t, app, tt)
	click(t, tt, "选择字体:default")
	waitUntil(t, tt, 3*time.Second, "back to system default interface font", func() bool {
		return app.context().Theme().Font == "" && loadPrefs(db).AppFontChoice == ""
	})
	click(t, tt, "返回设置")
	assertFitsWidth(t, tt, 360, "打开外观与主题", "底部:设置", "底部:书架")
	assertCleanTester(t, tt)
}
