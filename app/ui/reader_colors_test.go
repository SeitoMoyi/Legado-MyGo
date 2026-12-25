package ui

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestReaderCustomAutoFGContrastEverywhere(t *testing.T) {
	var bgs []s.Color
	for v := 0; v < 256; v++ {
		bgs = append(bgs, s.RGB(uint8(v), uint8(v), uint8(v)))
	}
	steps := []uint8{0, 51, 102, 153, 204, 255}
	for _, r := range steps {
		for _, g := range steps {
			for _, b := range steps {
				bgs = append(bgs, s.RGB(r, g, b))
			}
		}
	}
	rng := rand.New(rand.NewSource(20261226))
	for range 4000 {
		bgs = append(bgs, s.RGB(uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256))))
	}

	minRatio := math.MaxFloat64
	minBarRatio := math.MaxFloat64
	for _, bg := range bgs {
		fg := autoReaderFG(bg)
		if fg.A != 255 {
			t.Fatalf("auto FG on %s is not opaque: %+v", readerHexOf(bg), fg)
		}
		ratio := readerContrastRatio(bg, fg)
		if ratio < 4.5 {
			t.Fatalf("auto FG %s on BG %s has contrast %.4f (< 4.5)", readerHexOf(fg), readerHexOf(bg), ratio)
		}
		best := max(readerContrastRatio(bg, readerWhite), readerContrastRatio(bg, readerBlack))
		if ratio < min(best, autoTextContrast)-1e-9 {
			t.Fatalf("auto FG on %s has contrast %v of %v", readerHexOf(bg), ratio, best)
		}
		if best >= 7 && ratio < 7 {
			t.Fatalf("7:1 was achievable on %s but auto FG got %.3f", readerHexOf(bg), ratio)
		}
		if ratio < minRatio {
			minRatio = ratio
		}

		p := DefaultPrefs()
		p.ThemeID = customDayThemeID
		p.CustomBG = readerHexOf(bg)
		rt := p.EffectiveReaderTheme(false)
		if rt.BG != bg || rt.FG != fg || rt.Dark != (readerLuminance(fg) > readerLuminance(bg)) {
			t.Fatalf("custom theme mismatch on %s: %+v fg %+v", readerHexOf(bg), rt, fg)
		}
		if mc := readerContrastRatio(rt.Muted, rt.BG); mc < 4.5 {
			t.Fatalf("Muted contrast on %s = %.3f (< 4.5)", readerHexOf(bg), mc)
		}
		bc := readerContrastRatio(rt.BarBG, rt.FG)
		if bc < 4.5 {
			t.Fatalf("BarBG text contrast on %s = %.3f (< 4.5)", readerHexOf(bg), bc)
		}
		if bc < minBarRatio {
			minBarRatio = bc
		}
		if rt.BarBG.A != 255 || rt.Muted.A != 255 {
			t.Fatalf("derived colors not opaque on %s", readerHexOf(bg))
		}
	}
	t.Logf("min auto FG contrast = %.4f, min BarBG text contrast = %.4f", minRatio, minBarRatio)
}

func TestReaderCustomThemeMissingBrokenAndManual(t *testing.T) {
	var p ReaderPrefs
	if err := json.Unmarshal([]byte(`{"themeId":"custom"}`), &p); err != nil {
		t.Fatal(err)
	}
	p = p.clamped()
	rt := p.EffectiveReaderTheme(false)
	if rt.BG != s.Hex(defaultCustomDayBG) || rt.FG != autoReaderFG(rt.BG) {
		t.Fatalf("missing custom keys should use defaults: %+v", rt)
	}
	if p.DarkTheme != "night" {
		t.Fatalf("missing darkTheme default = %q, want night", p.DarkTheme)
	}

	// Broken and translucent values never panic and never give translucent colors.
	broken := []string{"", "#12", "#zzzzzz", "red-ish", "1234567", "####", "  "}
	for _, bad := range broken {
		var q ReaderPrefs
		data := `{"themeId":"custom","customBg":` + jsonString(bad) + `,"customFg":"#010203","customFgAuto":false,"nightCustomBg":` + jsonString(bad) + `,"nightCustomFg":` + jsonString(bad) + `,"nightCustomFgAuto":false}`
		if err := json.Unmarshal([]byte(data), &q); err != nil {
			t.Fatal(err)
		}
		q = q.clamped()
		day := q.EffectiveReaderTheme(false)
		if day.BG.A != 255 || day.FG.A != 255 || day.BG != s.Hex(defaultCustomDayBG) {
			t.Fatalf("broken custom day bg %q gave %+v", bad, day)
		}
		// Manual FG #010203 is valid even though contrast is low: user choice kept.
		if day.FG != s.Hex("#010203") {
			t.Fatalf("manual FG lost for broken bg %q: %+v", bad, day.FG)
		}
		nt := q.readerThemeByID(customNightThemeID)
		if nt.BG != s.Hex(defaultCustomNightBG) || nt.FG != autoReaderFG(nt.BG) {
			t.Fatalf("broken custom night colors should fall back to defaults: %+v", nt)
		}
	}

	// Translucent hex stored by an external writer is forced opaque.
	var q ReaderPrefs
	if err := json.Unmarshal([]byte(`{"themeId":"custom","customBg":"#10203080","customFg":"#40506040","customFgAuto":false}`), &q); err != nil {
		t.Fatal(err)
	}
	rt = q.EffectiveReaderTheme(false)
	if rt.BG != s.Hex("#102030") || rt.FG != s.Hex("#405060") || rt.BG.A != 255 || rt.FG.A != 255 {
		t.Fatalf("translucent custom colors not made opaque: bg=%+v fg=%+v", rt.BG, rt.FG)
	}

	// Manual FG whose contrast is under 4.5 stays chosen; Dark comes from BG only.
	p = DefaultPrefs()
	p.ThemeID = customDayThemeID
	p.CustomBG = "#ffffff"
	p.CustomFGAuto = false
	p.CustomFG = "#f5f5f5"
	rt = p.EffectiveReaderTheme(false)
	if rt.FG != s.Hex("#f5f5f5") || rt.Dark || readerContrastRatio(rt.BG, rt.FG) >= 4.5 {
		t.Fatalf("manual low-contrast FG not kept: %+v", rt)
	}

	// Invalid LightTheme / DarkTheme combinations clamp to safe sets.
	p.LightTheme = customNightThemeID
	p.DarkTheme = customDayThemeID
	p = p.clamped()
	if p.LightTheme != "paper" || p.DarkTheme != "night" {
		t.Fatalf("night/day ids crossed: light=%q dark=%q", p.LightTheme, p.DarkTheme)
	}

	// Unknown ids still fall back to paper.
	p.ThemeID = "no-such-theme"
	if p.EffectiveReaderTheme(false).ID != "paper" {
		t.Fatal("unknown themeId should fall back to paper")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestReaderCustomPrefsRoundTripAndBgPerSet(t *testing.T) {
	p := DefaultPrefs()
	p.ThemeID = customNightThemeID
	p.DarkTheme = customNightThemeID
	p.LightTheme = customDayThemeID
	p.CustomBG = "#102a43"
	p.CustomFG = "#d9e2ec"
	p.CustomFGAuto = false
	p.NightCustomBG = "#0b132b"
	p.NightCustomFG = "#e0fbfc"
	p.NightCustomFGAuto = false
	p.setBgImageFor(customDayThemeID, "custom-day.png", 70)
	p.setBgImageFor(customNightThemeID, "custom-night.png", 40)
	p.setBgImageFor("paper", "paper.png", 90)

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var got ReaderPrefs
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	got = got.clamped()
	if got.CustomBG != p.CustomBG || got.CustomFG != p.CustomFG || got.CustomFGAuto {
		t.Fatalf("day custom colors lost: %+v", got)
	}
	if got.NightCustomBG != p.NightCustomBG || got.NightCustomFG != p.NightCustomFG || got.NightCustomFGAuto {
		t.Fatalf("night custom colors lost: %+v", got)
	}
	if got.DarkTheme != customNightThemeID || got.LightTheme != customDayThemeID {
		t.Fatalf("remembered day/night themes lost: light=%q dark=%q", got.LightTheme, got.DarkTheme)
	}
	if f, a := got.BgImageFor(customDayThemeID); f != "custom-day.png" || a != 70 {
		t.Fatalf("custom bg image = %q %d", f, a)
	}
	if f, a := got.BgImageFor(customNightThemeID); f != "custom-night.png" || a != 40 {
		t.Fatalf("custom-night bg image = %q %d", f, a)
	}
	if f, a := got.BgImageFor("paper"); f != "paper.png" || a != 90 {
		t.Fatalf("paper bg image changed = %q %d", f, a)
	}
}

func TestReaderCustomDayNightSwitchingAndSystem(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "toggle.db"), nil)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ThemeID = "green"
		p.LightTheme = "green"
		p.DarkTheme = customNightThemeID
		p.ThemeMode = ThemeModeLight
		return p
	})

	app.toggleReaderTheme()
	p := app.prefs.Peek()
	if p.ThemeID != customNightThemeID || p.LightTheme != "green" || p.DarkTheme != customNightThemeID {
		t.Fatalf("first toggle to night = theme %q light %q dark %q", p.ThemeID, p.LightTheme, p.DarkTheme)
	}
	if rt := p.EffectiveReaderTheme(false); rt.ID != customNightThemeID || !rt.Dark {
		t.Fatalf("effective theme after night toggle = %+v", rt)
	}
	app.toggleReaderTheme()
	p = app.prefs.Peek()
	if p.ThemeID != "green" || p.LightTheme != "green" || p.DarkTheme != customNightThemeID {
		t.Fatalf("toggle back to day = theme %q light %q dark %q", p.ThemeID, p.LightTheme, p.DarkTheme)
	}

	// Remembering a new night swatch replaces custom-night; old saved prefs use night.
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ThemeID = "night"
		p.DarkTheme = "night"
		return p
	})
	app.toggleReaderTheme()
	app.toggleReaderTheme()
	if p := app.prefs.Peek(); p.ThemeID != "night" || p.DarkTheme != "night" || p.LightTheme != "green" {
		t.Fatalf("after two toggles with night DarkTheme = %+v", p)
	}
	if saved := loadPrefs(app.cfg.Store); saved.ThemeID != "night" || saved.DarkTheme != "night" {
		t.Fatalf("toggle theme not persisted: %+v", saved)
	}
	if got := app.prefs.Peek().darkReaderTheme().ID; got != "night" {
		t.Fatalf("darkReaderTheme with DarkTheme=night = %q, want night", got)
	}

	// Follow-system reader palette uses the remembered night theme in system dark.
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ThemeID = ThemeModeSystem
		p.LightTheme = customDayThemeID
		p.DarkTheme = customNightThemeID
		return p
	})
	p = app.prefs.Peek()
	if p.EffectiveReaderTheme(false).ID != customDayThemeID || p.EffectiveReaderTheme(true).ID != customNightThemeID {
		t.Fatalf("follow-system custom day/night = %+v / %+v", p.EffectiveReaderTheme(false), p.EffectiveReaderTheme(true))
	}
}

func TestReaderCustomBgCleanupKeepsCustomPictures(t *testing.T) {
	dir := t.TempDir()
	app, _ := newTestApp(t, filepath.Join(dir, "bg.db"), nil)
	bgDir := app.managedBgDir()
	if bgDir == "" {
		t.Fatal("managedBgDir empty")
	}
	if err := os.MkdirAll(bgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"paper-used.png", "custom-used.png", "cn-used.png", "orphan.png"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(bgDir, name), []byte("fake"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.setBgImageFor("paper", "paper-used.png", 100)
		p.setBgImageFor(customDayThemeID, "custom-used.png", 80)
		p.setBgImageFor(customNightThemeID, "cn-used.png", 60)
		return p
	})
	app.removeUnusedReaderBg()

	for _, name := range []string{"paper-used.png", "custom-used.png", "cn-used.png"} {
		if _, err := os.Stat(filepath.Join(bgDir, name)); err != nil {
			t.Fatalf("picture %s used by a color set was deleted: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(bgDir, "orphan.png")); !os.IsNotExist(err) {
		t.Fatalf("orphan picture was not cleaned up: %v", err)
	}
}

// Automatic text must not glare on a dark page.
func TestReaderCustomAutoTextIsSoft(t *testing.T) {
	for _, hex := range []string{defaultCustomNightBG, "#000000", "#ffffff", defaultCustomDayBG} {
		if r := readerContrastRatio(s.Hex(hex), autoReaderFG(s.Hex(hex))); r > 14 {
			t.Errorf("text on %s has contrast %.1f", hex, r)
		}
	}
}

// Colors move no text, so picking one must not lay the chapter out again.
func TestReaderColorsKeepTheLayout(t *testing.T) {
	app, tt := openLayoutReader(t, nil, 420, 820, nil)
	before := app.reader.currentLayout()
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ThemeID, p.CustomBG, p.BgAlphaPaper = customDayThemeID, "#335577", 40
		return p
	})
	settle(tt)
	if app.reader.currentLayout() != before {
		t.Error("a new color laid the chapter out again")
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.LetterSpacing++; return p })
	settle(tt)
	if app.reader.currentLayout() == before {
		t.Error("a new letter spacing kept the old layout")
	}
	assertCleanTester(t, tt)
}
