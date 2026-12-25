package ui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

// assertTextWhole checks that each text on screen has the room it needs: no
// line cut off, no word broken and nothing outside the window.
func assertTextWhole(t *testing.T, app *App, tt *myui.Tester, width float32, font s.Attr, texts ...string) {
	t.Helper()
	assertFitsWidth(t, tt, width, texts...)
	for _, text := range texts {
		r, _ := tt.Find(text)
		if need := app.context().ShapeText(text, font, r.W).Height; need > r.H+0.5 {
			t.Errorf("width %v: %q is cut: needs height %v, has %+v", width, text, need, r)
		}
		for _, word := range strings.Fields(text) {
			if strings.ContainsFunc(word, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				continue // Chinese breaks between any two characters
			}
			if need := app.context().ShapeText(word, font, 0).Width; need > r.W+0.5 {
				t.Errorf("width %v: word %q of %q needs width %v, has %+v", width, word, text, need, r)
			}
		}
	}
}

func saveTestPicture(t *testing.T, tt *myui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("LEGADO_TEST_PICTURES")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

type testStepper struct{ label, dec, inc string }

func typographySteppers(m locales.Messages) []testStepper {
	return []testStepper{
		{m.ReaderFontSize(), m.ReaderDecreaseFontSize(), m.ReaderIncreaseFontSize()},
		{m.ReaderLetterSpacing(), m.ReaderDecreaseLetterSpacing(), m.ReaderIncreaseLetterSpacing()},
		{m.ReaderLineHeight(), m.ReaderDecreaseLineHeight(), m.ReaderIncreaseLineHeight()},
		{m.ReaderParaGap(), m.ReaderDecreaseParaGap(), m.ReaderIncreaseParaGap()},
		{m.ReaderSideMargin(), m.ReaderDecreaseSideMargin(), m.ReaderIncreaseSideMargin()},
		{m.ReaderVerticalMargin(), m.ReaderDecreaseVerticalMargin(), m.ReaderIncreaseVerticalMargin()},
	}
}

// assertStepperRows checks the labels, and that steppers are paired in rows
// (or, when stacked, that all are aligned at the right).
func assertStepperRows(t *testing.T, app *App, tt *myui.Tester, width float32, stacked bool, steppers []testStepper) {
	t.Helper()
	for i, st := range steppers {
		assertTextWhole(t, app, tt, width, s.FontSize(12), st.label)
		assertStepperGeometry(t, tt, width, st.label, st.dec, st.inc)
		if i%2 == 0 {
			continue
		}
		left, _ := tt.Find(steppers[i-1].inc)
		right, _ := tt.Find(st.inc)
		if stacked && (left.X != right.X || right.Y < left.Y+kit.ControlHeight) {
			t.Errorf("width %v: %q and %q are not stacked: %+v %+v", width, steppers[i-1].label, st.label, left, right)
		}
		if !stacked && (left.Y != right.Y || left.X >= right.X) {
			t.Errorf("width %v: %q and %q are not in one row: %+v %+v", width, steppers[i-1].label, st.label, left, right)
		}
	}
}

func TestSettingsTextIsNotCut(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			app, _ := newTestApp(t, t.TempDir()+"/labels.db", nil)
			tt := myui.NewTester(app.View, 360, 1000)
			t.Cleanup(tt.Close)
			t.Cleanup(func() { tt.SetLocale("") })
			tt.SetLocale(lang)
			m := locales.In(lang)

			app.tab.Set(TabSettings)
			waitUntil(t, tt, 2*time.Second, "settings home", func() bool {
				return tt.HasText(m.SettingsAbout()) && len(app.txtTocRules.rules.Peek()) > 0
			})
			prefs := app.prefs.Peek()
			titles := []string{
				m.SettingsAppearance(), m.SettingsTypography(), m.SettingsReplace(), m.SettingsDict(), m.SettingsTxtToc(),
				m.SettingsAllBookmarks(), m.SettingsReadRecords(), m.SettingsOfflineCache(), m.SettingsBackup(), m.SettingsAbout(),
			}
			details := []string{
				m.SettingsAppearanceDesc(), app.themeModeLabel(),
				m.SettingsTypographySummary(fmt.Sprintf("%.0f", prefs.FontSize), fmt.Sprintf("%.1f", prefs.LineHeight), m.SettingsPageModeSwipe()),
				m.SettingsReplaceSummary(len(app.replace.rules.Peek())),
				m.SettingsDictSummary(len(app.dictRules.rules.Peek())),
				m.SettingsTxtTocSummary(len(app.txtTocRules.rules.Peek())),
				m.SettingsAllBookmarksDesc(), m.SettingsReadRecordsDesc(), m.SettingsOfflineCacheDesc(),
				m.SettingsBackupUnconfigured(), m.SettingsAboutDesc(),
			}
			for _, width := range []float32{360, 320, 1280} {
				tt.Resize(width, 1000)
				settle(tt)
				assertTextWhole(t, app, tt, width, s.Of(s.FontSize(14), s.FontWeight(s.Medium)), titles...)
				assertTextWhole(t, app, tt, width, s.FontSize(12), details...)
				saveTestPicture(t, tt, fmt.Sprintf(lang+"-settings-%.0f", width))
			}

			app.openSettingsPage(settingsTypography)
			waitUntil(t, tt, 2*time.Second, "typography page", func() bool { return tt.HasText(m.SettingsCachePrefetch()) })
			steppers := append([]testStepper{
				{m.CacheThreadsLabel(), m.CacheThreadsDecrease(), m.CacheThreadsIncrease()},
				{m.CachePreloadLabel(), m.CachePreloadDecrease(), m.CachePreloadIncrease()},
			}, typographySteppers(m)...)
			for _, width := range []float32{360, 320, 1280} {
				tt.Resize(width, 1000)
				settle(tt)
				assertStepperRows(t, app, tt, width, width == 320, steppers)
				assertTextWhole(t, app, tt, width, s.Of(s.FontSize(13), s.FontWeight(s.Medium)),
					m.ReaderFontWeightNormal(), m.ReaderFontWeightBold(), m.ReaderPageModeSwipeShort(), m.ReaderPageModeScrollShort())
				assertTextWhole(t, app, tt, width, s.FontSize(12),
					m.ReaderThemePaper(), m.ReaderThemeDay(), m.ReaderThemeGreen(), m.ReaderThemeNight())
				saveTestPicture(t, tt, fmt.Sprintf(lang+"-typography-%.0f", width))
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestReaderTypographyPanelTextIsNotCut(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			app, tt := openTwoChapterReader(t)
			t.Cleanup(func() { tt.SetLocale("") })
			tt.Resize(360, 800)
			tt.SetLocale(lang)
			m := locales.In(lang)
			app.reader.showMenu.Set(true)
			app.reader.showConfig.Set(true)
			for _, width := range []float32{360, 320, 1280} {
				tt.Resize(width, 800)
				waitUntil(t, tt, 2*time.Second, "typography panel", func() bool { return tt.HasText(m.ReaderFontSize()) })
				settle(tt)
				assertStepperRows(t, app, tt, width, false, typographySteppers(m))
				panel, ok := tt.Find(m.ReaderSettingsPanelLabel())
				if !ok || panel.H != 300 {
					t.Errorf("width %v: panel height = %v, want 300", width, panel.H)
				}
				if bold, _ := tt.Find(m.ReaderFontWeightBoldA11y()); bold.Y+bold.H > panel.Y+panel.H {
					t.Errorf("width %v: row %+v is below the panel %+v", width, bold, panel)
				}
				if none, _ := tt.Find(m.ReaderPageAnimNoneA11y()); none.Y+none.H > panel.Y+panel.H {
					t.Errorf("width %v: last row %+v is below the panel %+v", width, none, panel)
				}
				saveTestPicture(t, tt, fmt.Sprintf(lang+"-reader-%.0f", width))
			}
			assertCleanTester(t, tt)
		})
	}
}
