package backup_test

import (
	"testing"

	"legado-mygo/core/backup"
	"legado-mygo/core/model"
)

func TestReaderCustomColorsBackupRoundTripAndIgnoreTheme(t *testing.T) {
	src, _ := openTestStore(t)
	rawPrefs := `{"themeId":"custom-night","lightTheme":"custom","darkTheme":"custom-night","customBg":"#112233","customFg":"#aabbcc","customFgAuto":false,"nightCustomBg":"#010a14","nightCustomFg":"#ffffff","nightCustomFgAuto":true,"bgImageCustom":"c1.png","bgAlphaCustom":66,"bgImageCustomNight":"c2.png","bgAlphaCustomNight":44}`
	if err := src.SetSetting(model.SettingReaderPrefs, rawPrefs); err != nil {
		t.Fatal(err)
	}
	data, err := backup.Build(src, backup.BuildOptions{DeviceID: "dev-1"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	dst, _ := openTestStore(t)
	if _, err := backup.Restore(dst, parsed, backup.RestoreOptions{DeviceID: "dev-2"}); err != nil {
		t.Fatal(err)
	}
	gotRaw, _, err := dst.Setting(model.SettingReaderPrefs)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := readReaderPrefsJSON(t, gotRaw)
	for k, want := range map[string]any{
		"themeId": "custom-night", "lightTheme": "custom", "darkTheme": "custom-night",
		"customBg": "#112233", "customFg": "#aabbcc", "customFgAuto": false,
		"nightCustomBg": "#010a14", "nightCustomFg": "#ffffff", "nightCustomFgAuto": true,
		"bgImageCustom": "c1.png", "bgAlphaCustom": float64(66),
		"bgImageCustomNight": "c2.png", "bgAlphaCustomNight": float64(44),
	} {
		if m[k] != want {
			t.Errorf("restored %s = %#v, want %#v", k, m[k], want)
		}
	}

	// Ignoring theme mode keeps local day/night choices but still restores colors.
	if _, err := backup.Restore(dst, parsed, backup.RestoreOptions{
		DeviceID: "dev-2",
		Ignore:   backup.IgnoreOptions{ThemeMode: true},
	}); err != nil {
		t.Fatal(err)
	}
	// Seed different local theme keys and restore again over them.
	seed := `{"themeId":"paper","lightTheme":"paper","darkTheme":"night","customBg":"#112233"}`
	if err := dst.SetSetting(model.SettingReaderPrefs, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(dst, parsed, backup.RestoreOptions{
		DeviceID: "dev-2",
		Ignore:   backup.IgnoreOptions{ThemeMode: true},
	}); err != nil {
		t.Fatal(err)
	}
	gotRaw, _, _ = dst.Setting(model.SettingReaderPrefs)
	m, _ = readReaderPrefsJSON(t, gotRaw)
	if m["themeId"] != "paper" || m["lightTheme"] != "paper" || m["darkTheme"] != "night" {
		t.Errorf("Ignore.ThemeMode overwrote theme choices: %v", m)
	}
	if m["customBg"] != "#112233" || m["bgImageCustom"] != "c1.png" {
		t.Errorf("Ignore.ThemeMode dropped custom color palette values: %v", m)
	}
}
