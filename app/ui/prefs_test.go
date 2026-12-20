package ui

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestReaderPrefsDefaultsAndUnknownFields(t *testing.T) {
	raw := `{"fontSize":21,"futureControl":{"mode":"new"}}`
	var p ReaderPrefs
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.FontChoice != readerFontDefault || p.LetterSpacing != 0 || p.FontBold {
		t.Fatalf("new fields did not use defaults: %+v", p)
	}
	if p.ClickActions != defaultClickActions() {
		t.Fatalf("click actions = %v, want %v", p.ClickActions, defaultClickActions())
	}

	p = p.clamped()
	if p.ClickActions[clickZoneCenter] != clickActionMenu {
		t.Fatalf("layout without a menu was not repaired: %v", p.ClickActions)
	}
	if p.FontSize != 21 {
		t.Fatalf("font size = %v, want 21", p.FontSize)
	}

	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	wantUnknown := map[string]any{"mode": "new"}
	if !reflect.DeepEqual(got["futureControl"], wantUnknown) {
		t.Fatalf("unknown field = %#v, want %#v", got["futureControl"], wantUnknown)
	}
	if got["fontChoice"] != readerFontDefault {
		t.Fatalf("fontChoice = %#v", got["fontChoice"])
	}
}

func TestReaderPrefsClampRangesAndKeepArrayComparable(t *testing.T) {
	p := DefaultPrefs()
	p.LetterSpacing = 20
	p.FontSize = 99
	p.ClickActions[clickZoneCenter] = clickActionNextPage
	p = p.clamped()
	if p.LetterSpacing != 4 || p.FontSize != 32 {
		t.Fatalf("clamped prefs = %+v", p)
	}
	if p.ClickActions[clickZoneCenter] != clickActionMenu {
		t.Fatalf("center was not repaired to menu: %v", p.ClickActions)
	}
	// ReaderPrefs is used as a Watch key, so it must remain comparable.
	_ = p == DefaultPrefs()
}

func TestReaderPrefsThemeModeMigrationAndNormalization(t *testing.T) {
	if def := DefaultPrefs(); def.ThemeMode != ThemeModeSystem {
		t.Fatalf("default theme mode = %q, want %q", def.ThemeMode, ThemeModeSystem)
	}

	var legacyDark ReaderPrefs
	if err := json.Unmarshal([]byte(`{"darkUi":true,"themeId":"night"}`), &legacyDark); err != nil {
		t.Fatal(err)
	}
	if legacyDark.ThemeMode != ThemeModeDark {
		t.Fatalf("legacy darkUi=true theme mode = %q, want %q", legacyDark.ThemeMode, ThemeModeDark)
	}

	var legacyLight ReaderPrefs
	if err := json.Unmarshal([]byte(`{"darkUi":false,"themeId":"paper"}`), &legacyLight); err != nil {
		t.Fatal(err)
	}
	if legacyLight.ThemeMode != ThemeModeLight {
		t.Fatalf("legacy darkUi=false theme mode = %q, want %q", legacyLight.ThemeMode, ThemeModeLight)
	}

	var unknown ReaderPrefs
	if err := json.Unmarshal([]byte(`{"themeMode":"sepia","darkUi":true}`), &unknown); err != nil {
		t.Fatal(err)
	}
	if got := unknown.clamped().ThemeMode; got != ThemeModeSystem {
		t.Fatalf("unknown theme mode clamped to %q, want %q", got, ThemeModeSystem)
	}

	var explicitSystem ReaderPrefs
	if err := json.Unmarshal([]byte(`{"themeMode":"system","darkUi":true}`), &explicitSystem); err != nil {
		t.Fatal(err)
	}
	if got := explicitSystem.clamped().ThemeMode; got != ThemeModeSystem {
		t.Fatalf("explicit system mode = %q, want %q", got, ThemeModeSystem)
	}

	out, err := json.Marshal(legacyDark.clamped())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["themeMode"] != ThemeModeDark {
		t.Fatalf("marshaled themeMode = %#v, want %q", got["themeMode"], ThemeModeDark)
	}
}

func TestReaderPrefsEffectiveTheme(t *testing.T) {
	base := DefaultPrefs()
	base.LightTheme = "green"
	base.ThemeID = "paper"

	// System mode follows the OS appearance and remembers the light palette.
	base.ThemeMode = ThemeModeSystem
	if base.EffectiveDark(false) || !base.EffectiveDark(true) {
		t.Fatalf("system EffectiveDark(false)=%v EffectiveDark(true)=%v", base.EffectiveDark(false), base.EffectiveDark(true))
	}
	if rt := base.EffectiveReaderTheme(false); rt.ID != "green" || rt.Dark {
		t.Fatalf("system light reader theme = %+v, want green", rt)
	}
	if rt := base.EffectiveReaderTheme(true); rt.ID != "night" || !rt.Dark {
		t.Fatalf("system dark reader theme = %+v, want night", rt)
	}

	// Explicit light ignores OS dark and falls back to the remembered light palette.
	light := base
	light.ThemeMode = ThemeModeLight
	light.ThemeID = "day"
	if light.EffectiveDark(true) {
		t.Fatal("light mode reported dark")
	}
	if rt := light.EffectiveReaderTheme(true); rt.ID != "day" {
		t.Fatalf("light reader theme = %+v, want day", rt)
	}
	light.ThemeID = "night"
	if rt := light.EffectiveReaderTheme(true); rt.ID != "green" {
		t.Fatalf("fixed light with night ThemeID = %+v, want remembered green", rt)
	}

	// Explicit dark forces night even when the OS is light.
	dark := base
	dark.ThemeMode = ThemeModeDark
	dark.ThemeID = "paper"
	if !dark.EffectiveDark(false) {
		t.Fatal("dark mode reported light")
	}
	if rt := dark.EffectiveReaderTheme(false); rt.ID != "night" || !rt.Dark {
		t.Fatalf("dark reader theme = %+v, want night", rt)
	}
	dark.ThemeID = "night"
	if rt := dark.EffectiveReaderTheme(false); rt.ID != "night" {
		t.Fatalf("dark reader theme with night ThemeID = %+v, want night", rt)
	}
}

func TestReaderPrefsBookshelfDefaultsClampAndActiveGroup(t *testing.T) {
	def := DefaultPrefs()
	if def.BookshelfLayout != 0 || def.BookshelfSort != 0 || def.ActiveBookGroup != -1 {
		t.Fatalf("bookshelf defaults = layout %d sort %d active %d", def.BookshelfLayout, def.BookshelfSort, def.ActiveBookGroup)
	}
	var old ReaderPrefs
	if err := json.Unmarshal([]byte(`{"fontSize":20,"futureShelf":{"x":1}}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.BookshelfLayout != 0 || old.BookshelfSort != 0 || old.ActiveBookGroup != -1 {
		t.Fatalf("legacy prefs bookshelf defaults = %+v", old)
	}
	p := DefaultPrefs()
	p.BookshelfLayout = 99
	p.BookshelfSort = -4
	p.ActiveBookGroup = 0
	p = p.clamped()
	if p.BookshelfLayout != 4 || p.BookshelfSort != 0 || p.ActiveBookGroup != -1 {
		t.Fatalf("clamped bookshelf prefs = %+v", p)
	}
	p = DefaultPrefs()
	p.BookshelfLayout = -2
	p.BookshelfSort = 12
	p.ActiveBookGroup = 8
	p = p.clamped()
	if p.BookshelfLayout != 0 || p.BookshelfSort != 5 || p.ActiveBookGroup != 8 {
		t.Fatalf("clamped bookshelf prefs = %+v", p)
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(out, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["activeBookGroupId"] != 8.0 || raw["bookshelfSort"] != 5.0 {
		t.Fatalf("bookshelf prefs JSON = %s", out)
	}
}
