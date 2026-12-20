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
