package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
	"golang.org/x/image/font/gofont/goregular"

	"legado-mygo/app/typeset"
	"legado-mygo/core/store"
	"legado-mygo/locales"
	platfonts "legado-mygo/platform/fonts"
)

func writeTestBook(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "字体长卷.txt")
	var b strings.Builder
	b.WriteString("第一章 长卷\n")
	for i := range 180 {
		fmt.Fprintf(&b, "第%d段，雨落在青石板上，渡口见——别带旁人，檐下灯笼轻轻摇曳。\n", i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func openFontTestReader(t *testing.T, pick func(string, []string) ([]string, error)) (*App, *store.Store, *myui.Tester, string) {
	t.Helper()
	dir := t.TempDir()
	book := writeTestBook(t, dir)
	dbPath := filepath.Join(dir, "font.db")
	app, db := newTestApp(t, dbPath, pick)
	app.ImportLocalFiles([]string{book})
	tt := myui.NewTester(app.View, 1040, 1100)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 5*time.Second, "font test book imported", func() bool {
		return len(app.books.Peek()) == 1
	})
	if err := tt.Click("打开书籍:字体长卷"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "font test reader laid out", func() bool {
		lay := app.reader.currentLayout()
		return !app.reader.loading.Peek() && lay != nil && len(lay.Pages) >= 5
	})
	return app, db, tt, dbPath
}

func openFontDialogUI(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	if !app.reader.showMenu.Peek() {
		tt.ClickAt(myui.Point{X: 520, Y: 550})
		settle(tt)
	}
	if !app.reader.showConfig.Peek() {
		if err := tt.Click("排版"); err != nil {
			t.Fatalf("open compact settings: %v", err)
		}
		settle(tt)
	}
	if err := tt.Click("外观"); err != nil {
		t.Fatalf("open appearance tab: %v", err)
	}
	settle(tt)
	for range 8 {
		r, ok := tt.Find("选择阅读字体")
		if ok && r.Y >= 0 && r.Y+r.H <= 1100 {
			break
		}
		tt.SendScroll(myui.Point{X: 520, Y: 480}, myui.ScrollEvent{DY: 280, Precise: true})
		tt.Frame()
	}
	if err := tt.Click("选择阅读字体"); err != nil {
		t.Fatalf("open font dialog: %v", err)
	}
	settle(tt)
}

func writeGoFont(t *testing.T, dir string) (string, platfonts.Info) {
	t.Helper()
	path := filepath.Join(dir, "Go-Regular.ttf")
	if err := os.WriteFile(path, goregular.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := platfonts.Inspect(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	return path, info
}

func importAndSelectGoFont(t *testing.T, app *App, tt *myui.Tester, fontPath string) (readerFont, platfonts.Info) {
	t.Helper()
	info, err := platfonts.Inspect(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	app.cfg.PickFiles = func(_ string, _ []string) ([]string, error) {
		return []string{fontPath}, nil
	}
	openFontDialogUI(t, app, tt)
	if err := tt.Click("导入字体"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "font imported", func() bool {
		return !app.fonts.busy.Peek() && len(app.fonts.list.Peek()) == 1
	})
	font := app.fonts.list.Peek()[0]
	if font.Family != info.Family {
		t.Fatalf("font family = %q, want %q", font.Family, info.Family)
	}
	if err := tt.Click("选择字体:" + font.Key()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "font selected", func() bool {
		return app.prefs.Peek().FontChoice == font.Key() && app.reader.currentLayout() != nil &&
			app.reader.currentLayout().Config.Font == app.fontFamilyForChoice(font.Key())
	})
	if lay := app.reader.currentLayout(); lay == nil || lay.TotalUTF16 != typeset.UTF16Len(app.reader.chapterBody.Peek()) {
		t.Fatalf("chosen font layout lost text coverage: %+v", lay)
	}
	if got := loadPrefs(app.cfg.Store).FontChoice; got != font.Key() {
		t.Fatalf("saved font choice = %q, want %q", got, font.Key())
	}
	return font, info
}

func TestReaderFontControlsApplyAndReachLayout(t *testing.T) {
	app, _, tt, _ := openFontTestReader(t, nil)
	openFontDialogUI(t, app, tt)
	if !tt.HasText("默认") || !tt.HasText("系统黑体") || !tt.HasText("等宽") {
		t.Fatalf("built-in font choices missing: %q", tt.Texts())
	}
	if err := tt.Click("关闭字体设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("排版"); err != nil {
		t.Fatal(err)
	}

	if err := tt.Click("字重:加粗"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("增大字间距"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("增大段距"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("增大上下边距"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "typography controls in layout", func() bool {
		p := app.prefs.Peek()
		lay := app.reader.currentLayout()
		return p.FontBold && p.LetterSpacing > 0 && p.ParaGap > 10 && p.MarginY > 20 && lay != nil &&
			lay.Config.Bold && lay.Config.LetterSpacing == p.LetterSpacing &&
			lay.Config.ParaGap == p.ParaGap
	})
	assertCleanTester(t, tt)
}

func TestFontImportSelectAndDeleteInUse(t *testing.T) {
	app, _, tt, _ := openFontTestReader(t, nil)
	fontPath, _ := writeGoFont(t, t.TempDir())
	font, _ := importAndSelectGoFont(t, app, tt, fontPath)

	stored := filepath.Join(app.fontsDir(), font.ID)
	if got, err := os.ReadFile(stored); err != nil || len(got) != len(goregular.TTF) {
		t.Fatalf("stored font = %d bytes, %v", len(got), err)
	}

	openFontDialogUI(t, app, tt)
	deleteLabel := "删除字体:" + font.ID
	if err := tt.Click(deleteLabel); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("删除字体？") {
		t.Fatalf("delete confirmation missing: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stored); err != nil {
		t.Fatalf("cancel deleted the font: %v", err)
	}

	if err := tt.Click(deleteLabel); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("删除字体"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "font deleted", func() bool {
		return !app.fonts.busy.Peek() && len(app.fonts.list.Peek()) == 0 &&
			app.prefs.Peek().FontChoice == readerFontDefault
	})
	if _, err := os.Stat(stored); !os.IsNotExist(err) {
		t.Fatalf("font file still exists: %v", err)
	}
	if got := loadPrefs(app.cfg.Store).FontChoice; got != readerFontDefault {
		t.Fatalf("deleting the in-use font saved %q", got)
	}
	waitUntil(t, tt, 3*time.Second, "default font after delete", func() bool {
		lay := app.reader.currentLayout()
		return lay != nil && lay.Config.Font == app.cfg.FontFamily()
	})
	assertCleanTester(t, tt)
}

func TestCorruptFontImportShowsError(t *testing.T) {
	app, _, tt, _ := openFontTestReader(t, nil)
	bad := filepath.Join(t.TempDir(), "broken.ttf")
	if err := os.WriteFile(bad, []byte("not a font"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.cfg.PickFiles = func(_ string, _ []string) ([]string, error) {
		return []string{bad}, nil
	}
	openFontDialogUI(t, app, tt)
	if err := tt.Click("导入字体"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 3*time.Second, "invalid font error", func() bool {
		return !app.fonts.busy.Peek() && strings.Contains(app.fonts.status.Peek(), "不是有效")
	})
	if !tt.HasText(app.fonts.status.Peek()) {
		t.Fatalf("invalid font error not shown: %q", tt.Texts())
	}
	if fontDirHasFonts(app.fontsDir()) {
		t.Fatal("corrupt font was copied into the font directory")
	}
	assertCleanTester(t, tt)
}

func TestImportedFontSurvivesRestart(t *testing.T) {
	app1, db1, tt1, dbPath := openFontTestReader(t, nil)
	fontPath, _ := writeGoFont(t, t.TempDir())
	font, _ := importAndSelectGoFont(t, app1, tt1, fontPath)
	assertCleanTester(t, tt1)
	tt1.Close()
	if err := db1.Close(); err != nil {
		t.Fatal(err)
	}

	app2, _ := newTestApp(t, dbPath, nil)
	tt2 := myui.NewTester(app2.View, 1040, 1100)
	t.Cleanup(tt2.Close)
	waitUntil(t, tt2, 5*time.Second, "font registered on restart", func() bool {
		return !app2.fonts.busy.Peek() && len(app2.fonts.list.Peek()) == 1 &&
			app2.prefs.Peek().FontChoice == font.Key()
	})
	if got := app2.readerFontFamily(app2.prefs.Peek()); !strings.HasPrefix(got, font.Registered+", ") {
		t.Fatalf("reader font after restart = %q, want %q", got, font.Registered)
	}
	if err := tt2.Click("打开书籍:字体长卷"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt2, 5*time.Second, "reader uses imported font after restart", func() bool {
		lay := app2.reader.currentLayout()
		return !app2.reader.loading.Peek() && lay != nil && strings.HasPrefix(lay.Config.Font, font.Registered+", ")
	})
	assertCleanTester(t, tt2)
}

func TestMissingOrCorruptImportedFontFallsBackWithMessage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(path string) error
	}{
		{"missing", os.Remove},
		{"corrupt", func(path string) error { return os.WriteFile(path, []byte("broken"), 0o644) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app1, db1, tt1, dbPath := openFontTestReader(t, nil)
			fontPath, _ := writeGoFont(t, t.TempDir())
			font, _ := importAndSelectGoFont(t, app1, tt1, fontPath)
			assertCleanTester(t, tt1)
			tt1.Close()
			if err := db1.Close(); err != nil {
				t.Fatal(err)
			}
			if err := tc.damage(filepath.Join(app1.fontsDir(), font.ID)); err != nil {
				t.Fatal(err)
			}

			app2, _ := newTestApp(t, dbPath, nil)
			tt2 := myui.NewTester(app2.View, 1040, 1100)
			t.Cleanup(tt2.Close)
			waitUntil(t, tt2, 5*time.Second, "missing selected font falls back", func() bool {
				return !app2.fonts.busy.Peek() && app2.prefs.Peek().FontChoice == readerFontDefault
			})
			if !tt2.HasText("所选阅读字体已丢失或损坏，已恢复默认字体") {
				t.Fatalf("fallback message missing: %q", tt2.Texts())
			}
			assertCleanTester(t, tt2)
		})
	}
}

func TestSameNamedFontsGetDistinctRegistrations(t *testing.T) {
	root := t.TempDir()
	first := goregular.TTF
	second := append(append([]byte(nil), goregular.TTF...), 0)
	firstPath := filepath.Join(root, "Go A.ttf")
	secondPath := filepath.Join(root, "Go B.ttf")
	if err := os.WriteFile(firstPath, first, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, second, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "fonts")
	res := scanAndImportFonts(dir, []string{firstPath, secondPath}, "")
	if len(res.importErrors) != 0 || len(res.fonts) != 2 {
		t.Fatalf("scan fonts = %+v", res)
	}
	if res.fonts[0].Family == "" || res.fonts[0].Family != res.fonts[1].Family {
		t.Fatalf("test fonts should share a family: %+v", res.fonts)
	}
	if res.fonts[0].Registered == res.fonts[1].Registered {
		t.Fatalf("same-family fonts shared registration %q", res.fonts[0].Registered)
	}
}

// A long family name is shortened inside its button on a phone, in the font
// dialog, and stays inside its chip in the appearance panel.
func TestLongFontNameStaysInButton(t *testing.T) {
	app, _, tt, _ := openFontTestReader(t, nil)
	openFontDialogUI(t, app, tt)
	waitUntil(t, tt, 5*time.Second, "fonts read", func() bool { return !app.fonts.busy.Peek() })
	font := readerFont{
		ID:         "0123456789abcdef-FantasqueSansMNerdFontMono-Regular.ttf",
		Family:     "FantasqueSansM Nerd Font Mono Extra Condensed",
		Registered: "monospace",
	}
	app.fonts.list.Set([]readerFont{font})
	app.context().CloseToast("") // of the book import, over the dialog
	tt.Resize(360, 800)
	settle(tt)

	inside := func(where, text string) (button, label myui.Rect) {
		t.Helper()
		button, ok := tt.Find("选择字体:" + font.Key())
		if !ok {
			t.Fatalf("%s: no button for the font", where)
		}
		label, ok = tt.Find(text)
		if !ok {
			t.Fatalf("%s: no name %q", where, text)
		}
		if label.W <= 0 || label.X < button.X+14 || label.X+label.W > button.X+button.W-14 {
			t.Errorf("%s: name %v goes out of its button %v", where, label, button)
		}
		return button, label
	}
	button, label := inside("dialog", font.Family)
	del, ok := tt.Find("删除字体:" + font.ID)
	if !ok || button.X+button.W > del.X || del.X+del.W > 360 {
		t.Errorf("font button %v and delete button %v", button, del)
	}
	if label.H > button.H {
		t.Errorf("the name takes more than one line: %v in %v", label, button)
	}

	// The font in use has a longer text, and the button still works.
	click(t, tt, "选择字体:"+font.Key())
	settle(tt)
	if got := app.prefs.Peek().FontChoice; got != font.Key() {
		t.Fatalf("chosen font = %q", got)
	}
	inside("chip in use", font.Family+" ·")
	app.fonts.openDialog()
	settle(tt)
	inside("dialog in use", locales.FontInUseSuffix(font.Family))
	assertCleanTester(t, tt)
}
