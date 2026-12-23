package backup_test

import (
	"encoding/json"
	"strings"
	"testing"

	"legado-mygo/core/backup"
	"legado-mygo/core/model"
)

func readReaderPrefsJSON(t *testing.T, raw string) (map[string]any, struct {
	DoublePage    string `json:"doublePage"`
	AutoReadSpeed int    `json:"autoReadSpeed"`
}) {
	t.Helper()
	var fields struct {
		DoublePage    string `json:"doublePage"`
		AutoReadSpeed int    `json:"autoReadSpeed"`
	}
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	return m, fields
}

func TestReaderLayoutPrefsBackupRoundTrip(t *testing.T) {
	src, _ := openTestStore(t)
	rawPrefs := `{"doublePage":"2","autoReadSpeed":23,"bgImagePaper":"abc123.png","bgAlphaPaper":45,"bgImageNight":"def456.png","bgAlphaNight":60,"futureKeep":{"x":1}}`
	if err := src.SetSetting(model.SettingReaderPrefs, rawPrefs); err != nil {
		t.Fatal(err)
	}
	rcData := []byte(`[{"name":"自定义","bgAlpha":55,"bgType":2}]`)
	srData := []byte(`{"lineSpacingExtra":1.23,"bgAlpha":77}`)
	if err := src.SetPassthrough("readConfig.json", rcData); err != nil {
		t.Fatal(err)
	}
	if err := src.SetPassthrough("shareReadConfig.json", srData); err != nil {
		t.Fatal(err)
	}

	data, err := backup.Build(src, backup.BuildOptions{DeviceID: "dev-1"})
	if err != nil {
		t.Fatal(err)
	}
	entries := readZipEntries(t, data)
	xmlOut := string(entries["config.xml"])
	if !strings.Contains(xmlOut, `name="doubleHorizontalPage"`) || !strings.Contains(xmlOut, `>2</string>`) {
		t.Errorf("config.xml missing doubleHorizontalPage=2:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `name="autoReadSpeed"`) || !strings.Contains(xmlOut, `value="23"`) {
		t.Errorf("config.xml missing autoReadSpeed=23:\n%s", xmlOut)
	}
	if string(entries["readConfig.json"]) != string(rcData) || string(entries["shareReadConfig.json"]) != string(srData) {
		t.Fatal("readConfig.json / shareReadConfig.json not byte-identical in backup")
	}

	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := openTestStore(t)
	if _, err := backup.Restore(dst, parsed, backup.RestoreOptions{DeviceID: "dev-2"}); err != nil {
		t.Fatal(err)
	}
	gotRaw, ok, err := dst.Setting(model.SettingReaderPrefs)
	if err != nil || !ok {
		t.Fatalf("restored prefs missing: %v", err)
	}
	m, fields := readReaderPrefsJSON(t, gotRaw)
	if fields.DoublePage != "2" || fields.AutoReadSpeed != 23 {
		t.Fatalf("restored double/auto = %+v, want 2 / 23", fields)
	}
	if m["bgImagePaper"] != "abc123.png" || m["bgAlphaPaper"] != float64(45) || m["bgImageNight"] != "def456.png" {
		t.Fatalf("per-theme bg fields lost: %v", m)
	}
	if _, ok := m["futureKeep"]; !ok {
		t.Fatalf("unknown future field lost: %v", m)
	}
	rcGot, _, _ := dst.Passthrough("readConfig.json")
	srGot, _, _ := dst.Passthrough("shareReadConfig.json")
	if string(rcGot) != string(rcData) || string(srGot) != string(srData) {
		t.Fatal("passthrough readConfig bytes changed on restore")
	}
}

func TestReaderLayoutAndroidConfigRestoreAndIgnore(t *testing.T) {
	baseCfg := []byte(`<?xml version="1.0" encoding="utf-8" standalone="no"?><map>
    <string name="doubleHorizontalPage">3</string>
    <int name="autoReadSpeed" value="7" />
    <string name="mygo_reader_prefs">{"doublePage":"1","autoReadSpeed":40,"bgAlphaDay":50}</string>
</map>`)
	data := makeZip(t, map[string][]byte{"config.xml": baseCfg})

	s, _ := openTestStore(t)
	if err := s.SetSetting(model.SettingReaderPrefs, `{"doublePage":"0","autoReadSpeed":15,"bgAlphaDay":80}`); err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "dev-1"}); err != nil {
		t.Fatal(err)
	}
	gotRaw, _, _ := s.Setting(model.SettingReaderPrefs)
	_, fields := readReaderPrefsJSON(t, gotRaw)
	// Dedicated Android keys win over mygo_reader_prefs defaults so both match.
	if fields.DoublePage != "3" || fields.AutoReadSpeed != 7 {
		t.Fatalf("restored from Android config = %+v, want doublePage 3, speed 7", fields)
	}

	// Ignore.ReadingConfig leaves local double/auto settings untouched.
	if _, err := backup.Restore(s, parsed, backup.RestoreOptions{DeviceID: "dev-1", Ignore: backup.IgnoreOptions{ReadingConfig: true}}); err != nil {
		t.Fatal(err)
	}
	gotRaw, _, _ = s.Setting(model.SettingReaderPrefs)
	_, fields = readReaderPrefsJSON(t, gotRaw)
	if fields.DoublePage != "3" || fields.AutoReadSpeed != 7 {
		t.Fatalf("Ignore.ReadingConfig changed double/auto = %+v", fields)
	}

	// Out-of-range values clamp on import.
	bad := makeZip(t, map[string][]byte{"config.xml": []byte(`<?xml version="1.0"?><map>
    <string name="doubleHorizontalPage">9</string>
    <int name="autoReadSpeed" value="0" />
</map>`)})
	bp, err := backup.Parse(bad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s, bp, backup.RestoreOptions{DeviceID: "dev-1"}); err != nil {
		t.Fatal(err)
	}
	gotRaw, _, _ = s.Setting(model.SettingReaderPrefs)
	_, fields = readReaderPrefsJSON(t, gotRaw)
	if fields.DoublePage != "0" || fields.AutoReadSpeed != 1 {
		t.Fatalf("clamped double/auto = %+v, want 0 / 1", fields)
	}
}
