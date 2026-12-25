package ui

import (
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/locales"
)

func pickerHexLabel(tt *myui.Tester) string {
	if _, ok := tt.Find("Hex"); ok {
		return "Hex"
	}
	return "十六进制"
}

func clickDialogLabel(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	for range 15 {
		if err := tt.Click(label); err == nil {
			tt.Frame()
			return
		}
		sx, sy := float32(200), float32(400)
		dy := float32(100)
		if pr, ok := tt.Find(locales.ReaderCustomColorsTitle()); ok {
			sx, sy = pr.Center().X, pr.Center().Y
			if r, ok := tt.Find(label); ok && r.Center().Y < pr.Y+60 {
				dy = -100
			}
		}
		tt.Scroll(myui.Point{X: sx, Y: sy}, 0, dy)
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	t.Fatalf("click %q in custom color dialog: failed; texts=%q", label, tt.Texts())
}

func typeDialogHex(t *testing.T, tt *myui.Tester, hex string) {
	t.Helper()
	label := pickerHexLabel(tt)
	clickDialogLabel(t, tt, label)
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Type(hex)
	tt.Frame()
}

func colorNear(got, want s.Color) bool {
	diff := func(a, b uint8) int {
		d := int(a) - int(b)
		if d < 0 {
			return -d
		}
		return d
	}
	return diff(got.R, want.R) <= 2 && diff(got.G, want.G) <= 2 && diff(got.B, want.B) <= 2
}

func assertCustomSwatchOnScreen(t *testing.T, app *App, tt *myui.Tester, id string) {
	t.Helper()
	rt := app.prefs.Peek().readerThemeByID(id)
	r, ok := tt.Find(locales.ReaderThemeA11y(rt.DisplayLabel()))
	if !ok {
		t.Fatalf("swatch %s not on screen", id)
	}
	pixel := tt.Image().RGBAAt(int(r.X+5), int(r.Center().Y))
	got := s.RGB(pixel.R, pixel.G, pixel.B)
	if !colorNear(got, rt.BG) {
		t.Fatalf("swatch %s fill pixel = %v, want BG %s", id, got, readerHexOf(rt.BG))
	}
}

func TestReaderCustomColorsAppearancePanelAndDialogUI(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h float32
	}{{"360px", 360, 800}, {"wide", 900, 800}} {
		t.Run(size.name, func(t *testing.T) {
			pngPath := filepath.Join(t.TempDir(), "picked.png")
			writeSolidPNG(t, pngPath, 600, 900)
			pick := func(string, []string) ([]string, error) { return []string{pngPath}, nil }
			app, tt := openLayoutReader(t, nil, size.w, size.h, pick)

			openReaderMenuAt(t, app, tt, myui.Point{X: size.w / 2, Y: 380})
			click(t, tt, locales.ReaderPanelTabTypography())
			waitUntil(t, tt, 2*time.Second, "settings panel open", func() bool { return app.reader.showConfig.Peek() })
			click(t, tt, locales.ReaderPanelTabAppearance())
			waitUntil(t, tt, 2*time.Second, "appearance tab", func() bool {
				return app.reader.showConfig.Peek() && app.reader.configTab.Peek() == 1 && tt.HasText(locales.RlBgLabel())
			})

			// Pick the day custom set from the swatches: page and prefs change at once.
			clickInSettings(t, tt, locales.ReaderThemeA11y(locales.ReaderThemeCustom()))
			settle(tt)
			p := app.prefs.Peek()
			if p.ThemeID != customDayThemeID || p.LightTheme != customDayThemeID {
				t.Fatalf("custom swatch: theme=%q light=%q", p.ThemeID, p.LightTheme)
			}
			if loadPrefs(app.cfg.Store).ThemeID != customDayThemeID {
				t.Fatal("custom swatch choice not saved to DB")
			}
			if got := app.context().Theme().Background; got != p.readerThemeByID(customDayThemeID).BG {
				t.Fatalf("window theme BG = %+v, want custom BG", got)
			}
			assertCustomSwatchOnScreen(t, app, tt, customDayThemeID)
			assertCustomSwatchOnScreen(t, app, tt, customNightThemeID)

			// Open the editor from the appearance panel.
			clickInSettings(t, tt, locales.ReaderCustomColorsTitle())
			waitUntil(t, tt, 2*time.Second, "custom color dialog", func() bool {
				return app.customColorUI().open.Peek() && tt.HasText(locales.ReaderCustomPreviewSample())
			})

			// Touch tap on the ColorPicker hex field keeps it focused.
			hexLabel := pickerHexLabel(tt)
			tt.UsePointer(myui.PointerTouch, 0.5)
			clickDialogLabel(t, tt, hexLabel)
			if !tt.Focused(hexLabel) {
				t.Fatalf("touch tap left hex field %q unfocused", hexLabel)
			}

			// Dragging/typing BG applies to the page at once, writes DB only when settled.
			typeDialogHex(t, tt, "#123456")
			rt := readerThemeGet(app)
			if rt.ID != customDayThemeID || readerHexOf(rt.BG) != "#123456" {
				t.Fatalf("page did not apply typed BG at once: %+v", rt)
			}
			wantAuto := autoReaderFG(s.Hex("#123456"))
			if rt.FG != wantAuto || readerContrastRatio(rt.BG, rt.FG) < 7 {
				t.Fatalf("auto FG on dark typed BG = %s, want %s", readerHexOf(rt.FG), readerHexOf(wantAuto))
			}
			if saved := loadPrefs(app.cfg.Store); saved.CustomBG == "#123456" {
				t.Fatal("BG was written to DB on every keystroke instead of debounce")
			}
			typeDialogHex(t, tt, "#1a2b3c")
			tt.Advance(customSaveDelay + 50*time.Millisecond)
			settle(tt)
			if saved := loadPrefs(app.cfg.Store); saved.CustomBG != "#1a2b3c" {
				t.Fatalf("debounced save = %q, want #1a2b3c", saved.CustomBG)
			}

			// Translucent hex input is stored opaque.
			typeDialogHex(t, tt, "#11223380")
			if got := app.prefs.Peek().CustomBG; got != "#112233" {
				t.Fatalf("translucent typed BG stored as %q", got)
			}
			tt.Advance(customSaveDelay + 50*time.Millisecond)
			settle(tt)

			// Switch to manual FG with very low contrast: allowed, warning shown.
			clickDialogLabel(t, tt, locales.ReaderCustomFGColor())
			typeDialogHex(t, tt, "#112234")
			p = app.prefs.Peek()
			if p.CustomFGAuto || p.CustomFG != "#112234" {
				t.Fatalf("manual FG not recorded: auto=%v fg=%q", p.CustomFGAuto, p.CustomFG)
			}
			if !tt.HasText(locales.ReaderCustomLowContrast()) {
				t.Fatalf("low contrast warning missing; texts=%q", tt.Texts())
			}
			if got := readerThemeGet(app).FG; got != s.Hex("#112234") {
				t.Fatalf("page FG did not use manual color: %s", readerHexOf(got))
			}

			// Return to automatic FG: warning clears and auto FG returns.
			clickDialogLabel(t, tt, locales.ReaderCustomUseAutoFG())
			p = app.prefs.Peek()
			rt = p.readerThemeByID(customDayThemeID)
			if !p.CustomFGAuto || readerThemeGet(app).FG != autoReaderFG(rt.BG) {
				t.Fatalf("auto FG button did not restore automatic text color: %+v", rt)
			}
			if tt.HasText(locales.ReaderCustomLowContrast()) {
				t.Fatal("low contrast warning still shown after auto FG")
			}
			tt.UsePointer(myui.PointerMouse, 0.5)

			// Switch to the night custom set in the dialog, set its own BG.
			clickDialogLabel(t, tt, locales.ReaderCustomSlotLabel(locales.ReaderThemeCustomNight()))
			p = app.prefs.Peek()
			if p.ThemeID != customNightThemeID || p.DarkTheme != customNightThemeID {
				t.Fatalf("slot button did not select night custom set: theme=%q dark=%q", p.ThemeID, p.DarkTheme)
			}
			clickDialogLabel(t, tt, locales.ReaderCustomBGColor())
			typeDialogHex(t, tt, "#203040")
			if got := app.prefs.Peek().NightCustomBG; got != "#203040" {
				t.Fatalf("night custom BG = %q, want #203040 (must not overwrite day set)", got)
			}
			if app.prefs.Peek().CustomBG != "#112233" {
				t.Fatalf("night edit clobbered day BG: %q", app.prefs.Peek().CustomBG)
			}

			// Close immediately (before debounce): OnCleanup flushes to DB.
			clickDialogLabel(t, tt, locales.FontDone())
			waitUntil(t, tt, 2*time.Second, "dialog closed", func() bool { return !app.customColorUI().open.Peek() })
			settle(tt)
			saved := loadPrefs(app.cfg.Store)
			if saved.NightCustomBG != "#203040" || saved.CustomBG != "#112233" {
				t.Fatalf("close flush did not persist colors: night=%q day=%q", saved.NightCustomBG, saved.CustomBG)
			}
			rt = readerThemeGet(app)
			if rt.ID != customNightThemeID || !rt.Dark || readerHexOf(rt.BG) != "#203040" {
				t.Fatalf("active night custom palette = %+v", rt)
			}

			// Background picture for custom-night goes to its own slot and clean-up keeps both sets' files.
			clickInSettings(t, tt, locales.RlBgChoose())
			waitUntil(t, tt, 3*time.Second, "night custom bg imported", func() bool {
				return loadPrefs(app.cfg.Store).BgImageCustomNight != "" && !app.reader.bgPicking.Peek()
			})
			cnImg := app.prefs.Peek().BgImageCustomNight
			clickInSettings(t, tt, locales.ReaderThemeA11y(locales.ReaderThemeCustom()))
			settle(tt)
			clickInSettings(t, tt, locales.RlBgChoose())
			waitUntil(t, tt, 3*time.Second, "day custom bg imported", func() bool {
				p := loadPrefs(app.cfg.Store)
				return p.BgImageCustom != "" && !app.reader.bgPicking.Peek()
			})
			p = app.prefs.Peek()
			if p.BgImagePaper != "" || p.BgImageCustomNight != cnImg {
				t.Fatalf("custom bg images leaked to other sets: paper=%q day=%q night=%q", p.BgImagePaper, p.BgImageCustom, p.BgImageCustomNight)
			}

			// Day/night button switches between custom-night and remembered day set (custom).
			clickInSettings(t, tt, locales.ReaderCollapseSettings())
			waitUntil(t, tt, 2*time.Second, "settings panel closed", func() bool { return !app.reader.showConfig.Peek() })
			tt.Key(0, myui.KeyEscape)
			waitUntil(t, tt, 2*time.Second, "reader chrome hidden", func() bool { return !app.reader.showMenu.Peek() })
			openReaderMenuAt(t, app, tt, myui.Point{X: size.w / 2, Y: 380})
			if app.prefs.Peek().ThemeID != customDayThemeID {
				t.Fatalf("expected day custom active before day/night toggle, got %q", app.prefs.Peek().ThemeID)
			}
			click(t, tt, locales.ReaderDayNight())
			p = app.prefs.Peek()
			if p.ThemeID != customNightThemeID || p.LightTheme != customDayThemeID || p.DarkUI {
				t.Fatalf("day/night to night = theme %q light %q darkUI %v", p.ThemeID, p.LightTheme, p.DarkUI)
			}
			click(t, tt, locales.ReaderDayNight())
			p = app.prefs.Peek()
			if p.ThemeID != customDayThemeID || p.DarkTheme != customNightThemeID {
				t.Fatalf("day/night back to day = theme %q dark %q", p.ThemeID, p.DarkTheme)
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestReaderCustomColorsSettingsTypographyUI(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h float32
	}{{"360px", 360, 800}, {"wide", 900, 800}} {
		t.Run(size.name, func(t *testing.T) {
			app, _ := newTestApp(t, filepath.Join(t.TempDir(), "typ.db"), nil)
			app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				p.ThemeID = "paper"
				p.LightTheme = "paper"
				p.ThemeMode = ThemeModeLight
				return p
			})
			tt := myui.NewTester(app.View, size.w, size.h)
			t.Cleanup(tt.Close)

			if size.w >= 720 {
				click(t, tt, "导航:设置")
			} else {
				click(t, tt, "底部:设置")
			}
			waitUntil(t, tt, 2*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })
			clickSettingsLabel(t, tt, locales.SettingsOpenTypography())
			waitUntil(t, tt, 2*time.Second, "typography page", func() bool {
				return app.settingsPage.Peek() == settingsTypography
			})

			// Both new sets appear in settings and fit 360 px / wide without cut labels.
			clickSettingsLabel(t, tt, locales.ReaderThemeA11y(locales.ReaderThemeCustomNight()))
			settle(tt)
			assertTextWhole(t, app, tt, size.w, s.FontSize(12),
				locales.ReaderThemePaper(), locales.ReaderThemeDay(), locales.ReaderThemeGreen(),
				locales.ReaderThemeNight(), locales.ReaderThemeCustom(), locales.ReaderThemeCustomNight())
			assertFitsWidth(t, tt, size.w, locales.ReaderCustomColorsTitle())

			p := app.prefs.Peek()
			if p.ThemeID != customNightThemeID || p.DarkTheme != customNightThemeID || p.LightTheme != "paper" {
				t.Fatalf("settings swatch night custom = theme %q dark %q light %q", p.ThemeID, p.DarkTheme, p.LightTheme)
			}
			if saved := loadPrefs(app.cfg.Store); saved.ThemeID != customNightThemeID || saved.DarkTheme != customNightThemeID {
				t.Fatalf("settings swatch not saved: theme=%q dark=%q", saved.ThemeID, saved.DarkTheme)
			}

			// Entry opens the editor from settings too; edits apply and save.
			clickSettingsLabel(t, tt, locales.ReaderCustomColorsTitle())
			waitUntil(t, tt, 2*time.Second, "dialog from settings", func() bool {
				return app.customColorUI().open.Peek() && tt.HasText(locales.ReaderCustomPreviewSample())
			})
			assertFitsWidth(t, tt, size.w,
				locales.ReaderCustomColorsTitle(), locales.ReaderCustomBGColor(), locales.ReaderCustomFGColor(), locales.FontDone())
			typeDialogHex(t, tt, "#314152")
			if app.prefs.Peek().readerThemeByID(customNightThemeID).BG != s.Hex("#314152") {
				t.Fatal("typed night BG did not reach theme")
			}
			// Touch tap Done blurs/closes and flushes immediately.
			tt.UsePointer(myui.PointerTouch, 0.5)
			clickDialogLabel(t, tt, locales.FontDone())
			tt.UsePointer(myui.PointerMouse, 0.5)
			waitUntil(t, tt, 2*time.Second, "settings dialog closed", func() bool { return !app.customColorUI().open.Peek() })
			if got := loadPrefs(app.cfg.Store).NightCustomBG; got != "#314152" {
				t.Fatalf("settings dialog close did not save BG: %q", got)
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestReaderCustomColorsEnglishNarrow360UI(t *testing.T) {
	app, tt := openLayoutReader(t, nil, 360, 800, nil)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("en")
	settle(tt)
	m := locales.In("en")

	openReaderMenuAt(t, app, tt, myui.Point{X: 180, Y: 380})
	click(t, tt, m.ReaderPanelTabTypography())
	waitUntil(t, tt, 2*time.Second, "settings panel open", func() bool { return app.reader.showConfig.Peek() })
	click(t, tt, m.ReaderPanelTabAppearance())
	waitUntil(t, tt, 2*time.Second, "appearance tab", func() bool {
		return app.reader.showConfig.Peek() && app.reader.configTab.Peek() == 1 && tt.HasText(m.RlBgLabel())
	})

	clickInSettings(t, tt, locales.ReaderThemeA11y(m.ReaderThemeCustom()))
	settle(tt)
	assertTextWhole(t, app, tt, 360, s.FontSize(12),
		m.ReaderThemePaper(), m.ReaderThemeDay(), m.ReaderThemeGreen(),
		m.ReaderThemeNight(), m.ReaderThemeCustom(), m.ReaderThemeCustomNight())
	assertFitsWidth(t, tt, 360, m.ReaderCustomColorsTitle())

	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.CustomBG = "#112233"
		p.CustomFG, p.CustomFGAuto = "#112234", false
		return p
	})
	clickInSettings(t, tt, m.ReaderCustomColorsTitle())
	waitUntil(t, tt, 2*time.Second, "English custom color dialog", func() bool {
		return app.customColorUI().open.Peek() && tt.HasText(m.ReaderCustomPreviewSample())
	})
	assertTextWhole(t, app, tt, 360, s.FontSize(13), m.ReaderThemeCustom(), m.ReaderThemeCustomNight())
	assertTextWhole(t, app, tt, 360, s.FontSize(12), m.ReaderCustomLowContrast(), m.ReaderCustomFGManualState())
	assertFitsWidth(t, tt, 360,
		m.ReaderCustomBGColor(), m.ReaderCustomFGColor(), m.ReaderCustomUseAutoFG(), m.FontDone())
	clickDialogLabel(t, tt, m.FontDone())
	waitUntil(t, tt, 2*time.Second, "dialog closed", func() bool { return !app.customColorUI().open.Peek() })
	assertCleanTester(t, tt)
}
