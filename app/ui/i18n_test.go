package ui

import (
	"path/filepath"
	"strings"
	"testing"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func TestI18nLanguageSwitchLiveInSettings(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "i18n.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var tt *myui.Tester
	chosen := ""
	eng := source.New(db)
	app := New(Config{
		Store:  db,
		Engine: eng,
		ChosenLocale: func() string {
			return chosen
		},
		SetLocale: func(tag string) {
			chosen = tag
			if tt != nil {
				tt.SetLocale(tag)
			}
		},
	})

	tt = myui.NewTester(app.View, 960, 720)
	defer tt.Close()
	tt.Frame()

	// Default source language is zh-Hans.
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), locales.In("zh-Hans").TabShelf()) {
		t.Fatalf("expected Chinese bookshelf tab initially, texts=%q", tt.Texts())
	}

	// Navigate to Settings -> Appearance & Theme.
	tt.Click(locales.In("zh-Hans").NavPrefix(locales.In("zh-Hans").TabSettings()))
	tt.Frame()
	tt.Click(locales.In("zh-Hans").SettingsOpenAppearance())
	tt.Frame()

	// Switch to English via the language segmented control.
	tt.Click(locales.In("zh-Hans").SettingsLanguageA11y(locales.In("zh-Hans").LangEn()))
	tt.Frame()

	if chosen != "en" {
		t.Fatalf("expected SetLocale(\"en\"), got %q", chosen)
	}

	enTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		locales.In("en").TabShelf(),
		locales.In("en").TabExplore(),
		locales.In("en").TabSearch(),
		locales.In("en").TabSources(),
		locales.In("en").TabSettings(),
		locales.In("en").SettingsAppearance(),
		locales.In("en").SettingsLanguage(),
		locales.In("en").SettingsLangCurrentFixed(locales.In("en").LangEn()),
	} {
		if !strings.Contains(enTexts, want) {
			t.Errorf("expected English text %q after switching to en; got:\n%s", want, enTexts)
		}
	}

	// Switch to Bookshelf tab while in English and verify shelf renders in English.
	tt.Click(locales.In("en").NavPrefix(locales.In("en").TabShelf()))
	tt.Frame()
	shelfTexts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(shelfTexts, locales.In("en").TabShelf()) {
		t.Errorf("expected English bookshelf header, got:\n%s", shelfTexts)
	}

	// Go back to Settings -> Appearance & Theme and switch back to zh-Hans.
	tt.Click(locales.In("en").NavPrefix(locales.In("en").TabSettings()))
	tt.Frame()
	tt.Click(locales.In("en").SettingsLanguageA11y(locales.In("en").LangZhHans()))
	tt.Frame()

	if chosen != "zh-Hans" {
		t.Fatalf("expected SetLocale(\"zh-Hans\"), got %q", chosen)
	}
	zhTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		locales.In("zh-Hans").TabShelf(),
		locales.In("zh-Hans").SettingsAppearance(),
		locales.In("zh-Hans").SettingsLanguage(),
		locales.In("zh-Hans").SettingsLangCurrentFixed(locales.In("zh-Hans").LangZhHans()),
	} {
		if !strings.Contains(zhTexts, want) {
			t.Errorf("expected Chinese text %q after switching back to zh-Hans; got:\n%s", want, zhTexts)
		}
	}

	// Switch back to Follow System ("") and verify reset.
	tt.Click(locales.In("zh-Hans").SettingsLanguageA11y(locales.In("zh-Hans").LangSystem()))
	tt.Frame()
	if chosen != "" {
		t.Fatalf("expected SetLocale(\"\") for Follow System, got %q", chosen)
	}

	assertCleanTester(t, tt)
}
