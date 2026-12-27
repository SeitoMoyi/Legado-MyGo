package ui

import (
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/locales"
)

// checkHexTyping retypes the end of the hex text box of a color picker one key
// at a time. A half-typed color such as #1234 reads as one with opacity; the
// text box must keep it as typed, and write it in full once it is left.
func checkHexTyping(t *testing.T, tt *myui.Tester, leave func(), color func() string) {
	t.Helper()
	hex := pickerHexLabel(tt)
	value := func() string {
		t.Helper()
		a, ok := tt.AccessNamed(hex)
		if !ok {
			t.Fatalf("no hex text box among %q", tt.Texts())
		}
		return a.Value
	}
	want := func(text, applied string) {
		t.Helper()
		settle(tt)
		if got := value(); got != text {
			t.Fatalf("the text box says %q, want %q", got, text)
		}
		if got := color(); got != applied {
			t.Fatalf("the color is %s, want %s", got, applied)
		}
	}
	if err := tt.Focus(hex); err != nil {
		t.Fatal(err)
	}
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Type("#123456")
	want("#123456", "#123456")
	tt.Key(0, myui.KeyBackspace)
	want("#12345", "#123456")
	tt.Key(0, myui.KeyBackspace)
	want("#1234", "#112233")
	tt.Advance(2 * time.Second) // a pause in the middle changes nothing
	want("#1234", "#112233")
	tt.Type("a")
	want("#1234a", "#112233")
	tt.Type("0")
	want("#1234a0", "#1234a0")

	// A color with opacity loses it when the text box is left.
	tt.Type("80")
	want("#1234a080", "#1234a0")
	leave()
	tt.Advance(time.Second)
	want("#1234a0", "#1234a0")
}

func TestReaderCustomColorHexTyping(t *testing.T) {
	app, tt := openLayoutReader(t, nil, 412, 800, nil)
	app.customColorUI().open.Set(true)
	waitUntil(t, tt, 2*time.Second, "custom color dialog", func() bool { return tt.HasText(locales.ReaderCustomPreviewSample()) })
	checkHexTyping(t, tt, func() { app.context().Blur() },
		func() string { return readerHexOf(app.prefs.Peek().readerThemeByID(customDayThemeID).BG) })
}

func TestAppBgColorHexTyping(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "hex.db"), nil)
	app.setThemeMode(ThemeModeLight)
	tt := myui.NewTester(app.View, 412, 800)
	t.Cleanup(tt.Close)
	settle(tt)
	openAppBgSettingsPage(t, tt, 412)
	clickAppBgColorWell(t, tt)
	waitUntil(t, tt, 2*time.Second, "color picker", func() bool { _, ok := tt.Find("黑色"); return ok })
	checkHexTyping(t, tt, func() { app.context().Blur() },
		func() string { return app.prefs.Peek().AppBgColorLight })

	// Closing the page while such a color is typed leaves none behind.
	if err := tt.Focus(pickerHexLabel(tt)); err != nil {
		t.Fatal(err)
	}
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Type("#00ff0080")
	app.appBg.targetDark.Set(true)
	settle(tt)
	if got := app.appBg.dayColor.Peek(); got.A != 255 {
		t.Fatalf("the day color kept its opacity: %+v", got)
	}
}
