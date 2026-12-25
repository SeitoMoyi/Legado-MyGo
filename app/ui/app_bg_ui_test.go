package ui

import (
	"bytes"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
)

func appBgContrastTest(a, b s.Color) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	lum := func(c s.Color) float64 {
		return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func clickAppBgColorWell(t *testing.T, tt *myui.Tester) {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RoleColorWell {
			b := a.Bounds
			tt.ClickAt(myui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			return
		}
	}
	t.Fatalf("no ColorWell on screen: %q", tt.Texts())
}

func openAppBgSettingsPage(t *testing.T, tt *myui.Tester, width float32) {
	t.Helper()
	nav := "底部:设置"
	if width >= 720 {
		nav = "导航:设置"
	}
	click(t, tt, nav)
	waitUntil(t, tt, 3*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })
	clickSettingsLabel(t, tt, "打开界面背景")
	waitUntil(t, tt, 3*time.Second, "app bg subpage", func() bool { return tt.HasText("恢复默认颜色") })
}

func TestAppBgDefaultUnchangedPixelForPixel(t *testing.T) {
	dir := t.TempDir()
	app, _ := newTestApp(t, filepath.Join(dir, "def.db"), nil)
	var darkCalls []bool
	app.cfg.SetDarkScreen = func(d bool) { darkCalls = append(darkCalls, d) }

	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	settle(tt)

	th0 := app.context().Theme()
	defTh := kit.AppTheme(false)
	if _, _, ok := kit.SurfaceOf(th0); ok {
		t.Fatal("default theme carries custom surface state")
	}
	if th0.Dark != defTh.Dark || th0.Background != defTh.Background || th0.Surface != defTh.Surface || th0.Text != defTh.Text {
		t.Fatalf("default theme colours changed: %+v vs %+v", th0, defTh)
	}
	// Warm-up navigation round trip so async shelf work has finished first.
	click(t, tt, "底部:设置")
	waitUntil(t, tt, 3*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })
	click(t, tt, "底部:书架")
	settle(tt)
	img0 := tt.Image()
	pix0 := append([]byte(nil), img0.Pix...)

	click(t, tt, "底部:设置")
	waitUntil(t, tt, 2*time.Second, "settings home", func() bool { return settingsHomeReady(tt) })
	clickSettingsLabel(t, tt, "打开界面背景")
	waitUntil(t, tt, 3*time.Second, "app bg subpage", func() bool { return tt.HasText("恢复默认颜色") })
	assertFitsWidth(t, tt, 360, "恢复默认颜色", "选择背景图", "降低界面背景图不透明度", "界面背景日间设置", "界面背景夜间设置")

	click(t, tt, "返回设置")
	waitUntil(t, tt, 2*time.Second, "back on settings home", func() bool { return settingsHomeReady(tt) })
	click(t, tt, "底部:书架")
	settle(tt)

	thAfter := app.context().Theme()
	if _, _, ok := kit.SurfaceOf(thAfter); ok || thAfter.Background != defTh.Background {
		t.Fatal("theme changed after visiting app bg page without edits")
	}
	if !bytes.Equal(tt.Image().Pix, pix0) {
		t.Fatal("shelf pixels changed after opening and leaving app bg settings with defaults")
	}
	if len(darkCalls) > 0 && darkCalls[len(darkCalls)-1] {
		t.Fatalf("status bar icons switched to dark background mode on default shelf: %v", darkCalls)
	}
	assertCleanTester(t, tt)
}

func TestAppBgColourPickerDayNightAndPersistence(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h float32
	}{
		{"360px", 360, 800},
		{"wide", 1000, 800},
	} {
		t.Run(size.name, func(t *testing.T) {
			dir := t.TempDir()
			app, db := newTestApp(t, filepath.Join(dir, "c.db"), nil)
			app.setThemeMode(ThemeModeLight)
			var darkCalls []bool
			app.cfg.SetDarkScreen = func(d bool) { darkCalls = append(darkCalls, d) }

			tt := myui.NewTester(app.View, size.w, size.h)
			t.Cleanup(tt.Close)
			settle(tt)
			openAppBgSettingsPage(t, tt, size.w)

			// Daytime colour: swatch Black flips polarity to dark text-on-light reversed.
			clickAppBgColorWell(t, tt)
			waitUntil(t, tt, 2*time.Second, "color picker popover", func() bool {
				_, ok := tt.Find("黑色")
				return ok
			})
			click(t, tt, "黑色")
			th := app.context().Theme()
			if !th.Dark || th.Background.R != 0 || th.Background.G != 0 || th.Background.B != 0 || th.Background.A != 255 {
				t.Fatalf("live theme after Black swatch: dark=%v bg=%+v", th.Dark, th.Background)
			}
			if _, _, ok := kit.SurfaceOf(th); !ok {
				t.Fatal("custom colour theme missing surface state")
			}
			if appBgContrastTest(th.Text, th.Background) < 4.5 {
				t.Fatal("text not readable after picking Black in light appearance")
			}
			if appBgContrastTest(th.TextMuted, th.Surface.Over(th.Background)) < 4.5 {
				t.Fatal("muted text not readable on derived surface")
			}
			if len(darkCalls) == 0 || !darkCalls[len(darkCalls)-1] {
				t.Fatalf("status bar icons did not switch for dark background: %v", darkCalls)
			}
			waitUntil(t, tt, 3*time.Second, "debounced day colour save", func() bool {
				return loadPrefs(db).AppBgColorLight == "#000000"
			})

			// Hex with alpha stores opaque RGB.
			tt.Click("十六进制")
			tt.Key(myui.Cmd, myui.KeyA)
			tt.Type("#00ff0080")
			settle(tt)
			th = app.context().Theme()
			if th.Background.R != 0 || th.Background.G != 255 || th.Background.B != 0 || th.Background.A != 255 {
				t.Fatalf("hex with alpha not made opaque in live theme: %+v", th.Background)
			}
			waitUntil(t, tt, 3*time.Second, "saved opaque day hex", func() bool {
				return loadPrefs(db).AppBgColorLight == "#00ff00"
			})

			// Escape closes the picker popover, not the settings subpage.
			tt.Key(0, myui.KeyEscape)
			settle(tt)
			if _, ok := tt.Find("黑色"); ok {
				t.Fatal("Escape did not close picker popover")
			}
			if !tt.HasText("恢复默认颜色") {
				t.Fatal("Escape closed the settings subpage while picker was open")
			}

			// Reset colour restores exact default theme and persisted key.
			click(t, tt, "恢复默认颜色")
			settle(tt)
			if got := loadPrefs(db); got.AppBgColorLight != "" {
				t.Fatalf("reset did not persist empty colour: %q", got.AppBgColorLight)
			}
			if th := app.context().Theme(); th.Background != kit.AppTheme(false).Background {
				t.Fatalf("theme after reset differs from default: %+v", th.Background)
			}

			// Night tab is independent from daytime and works for dark appearance.
			click(t, tt, "界面背景夜间设置")
			settle(tt)
			if !app.appBg.targetDark.Peek() {
				t.Fatal("night tab did not switch target")
			}
			clickAppBgColorWell(t, tt)
			waitUntil(t, tt, 2*time.Second, "night color picker popover", func() bool {
				_, ok := tt.Find("黑色")
				return ok
			})
			tt.Click("十六进制")
			tt.Key(myui.Cmd, myui.KeyA)
			tt.Type("#ffffff")
			settle(tt)
			tt.Key(0, myui.KeyEscape)
			settle(tt)
			waitUntil(t, tt, 3*time.Second, "saved night colour", func() bool {
				return loadPrefs(db).AppBgColorDark == "#ffffff"
			})
			if got := loadPrefs(db).AppBgColorLight; got != "" {
				t.Fatalf("night edit touched day colour: %q", got)
			}

			app.setThemeMode(ThemeModeDark)
			settle(tt)
			th = app.context().Theme()
			if th.Dark || th.Background.R != 255 || th.Background.G != 255 || th.Background.B != 255 {
				t.Fatalf("bright night colour in dark appearance should flip text dark: dark=%v bg=%+v", th.Dark, th.Background)
			}
			if len(darkCalls) == 0 || darkCalls[len(darkCalls)-1] {
				t.Fatalf("status bar icons should be dark on white night background: %v", darkCalls)
			}
			assertFitsWidth(t, tt, size.w, "恢复默认颜色", "选择背景图")
			click(t, tt, "恢复默认颜色")
			settle(tt)
			if got := loadPrefs(db); got.AppBgColorDark != "" || got.AppBgColorLight != "" {
				t.Fatalf("night reset left values: %+v", got)
			}
			assertCleanTester(t, tt)
		})
	}
}

func countAppPicturePixels(pix *image.RGBA, w, h int) int {
	cnt := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := pix.RGBAAt(x, y)
			// The picture is bluer than green by 50; it fades towards a grey page.
			if d := int(c.B) - int(c.G); d >= 10 && d <= 58 {
				cnt++
			}
		}
	}
	return cnt
}

func TestAppBgPictureLifecycleAndReaderIsolation(t *testing.T) {
	cases := []struct {
		name string
		dark bool
		w, h float32
	}{
		{"light-360", false, 360, 800},
		{"dark-360", true, 360, 800},
		{"light-wide", false, 1000, 760},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src.png")
			writeSolidPNG(t, src, 480, 900)
			pick := func(string, []string) ([]string, error) { return []string{src}, nil }
			app, db := newTestApp(t, filepath.Join(dir, "p.db"), pick)
			app.cfg.UserDataDir = dir
			if tc.dark {
				app.setThemeMode(ThemeModeDark)
			}

			tt := myui.NewTester(app.View, tc.w, tc.h)
			t.Cleanup(tt.Close)
			tt.SetInsets(40, 20, 24, 30)
			settle(tt)

			openAppBgSettingsPage(t, tt, tc.w)
			click(t, tt, "选择背景图")
			waitUntil(t, tt, 5*time.Second, "app picture imported and drawn", func() bool {
				settle(tt)
				return countAppPicturePixels(tt.Image(), int(tc.w), int(tc.h)) > 3000
			})

			th := app.context().Theme()
			_, pic, ok := kit.SurfaceOf(th)
			if !ok || !pic || th.Surface.A == 255 || th.Surface.A == 0 || th.Background.A != 255 {
				t.Fatalf("picture active theme wrong: ok=%v pic=%v surfaceA=%d bgA=%d", ok, pic, th.Surface.A, th.Background.A)
			}
			// Edge and safe-area points show picture behind bars or scrim: check
			// left/right edge points and near-bottom edge are not default bg colour.
			img := tt.Image()
			defBg := th.Background
			samples := [][2]int{
				{2, int(tc.h / 2)}, {int(tc.w) - 3, int(tc.h / 2)}, {int(tc.w / 2), int(tc.h) - 3},
			}
			for _, pt := range samples {
				c := img.RGBAAt(pt[0], pt[1])
				if c.R == defBg.R && c.G == defBg.G && c.B == defBg.B {
					t.Fatalf("edge point %v shows plain background %+v instead of picture/surface", pt, c)
				}
			}
			// Text and the system's icons read on the bare picture.
			for x := 0; x < int(tc.w); x += 5 {
				px := img.RGBAAt(x, 4)
				if c := appBgContrastTest(th.TextMuted, s.RGB(px.R, px.G, px.B)); c < 4.5 {
					t.Fatalf("status bar strip %v at %d: contrast %.2f", px, x, c)
				}
			}
			// The bottom bar goes on behind the gesture bar.
			if tc.w < 720 {
				in, below := img.RGBAAt(60, int(tc.h)-27), img.RGBAAt(60, int(tc.h)-8)
				if max(in.G, below.G)-min(in.G, below.G) > 3 {
					t.Fatalf("bottom bar %v, strip below it %v", in, below)
				}
			}

			// Opacity stepper persists alpha and back.
			click(t, tt, "降低界面背景图不透明度")
			settle(tt)
			if f, a := app.prefs.Peek().AppBgImageFor(tc.dark); f == "" || a != 95 {
				t.Fatalf("decrement opacity: file=%q alpha=%d", f, a)
			}
			if got := loadPrefs(db); func() int { _, a := got.AppBgImageFor(tc.dark); return a }() != 95 {
				t.Fatal("opacity 95 not saved to database")
			}
			click(t, tt, "提高界面背景图不透明度")
			settle(tt)
			if _, a := app.prefs.Peek().AppBgImageFor(tc.dark); a != 100 {
				t.Fatalf("increment opacity alpha = %d, want 100", a)
			}

			// Reader keeps its own background and theme; app picture layer unmounts.
			readerCacheBefore := app.reader.bg
			storedBook, _, _ := importLocalBookForSearchEdit(t, app, db, "背景隔离.txt", "第一章 测试\n正文内容用于测试界面背景隔离。\n")
			app.openReaderFromShelf(storedBook)
			settle(tt)
			if app.screen.Peek() != ScreenReader {
				t.Fatalf("expected reader screen, got %v", app.screen.Peek())
			}
			waitUntil(t, tt, 3*time.Second, "reader picture replaced by reader page", func() bool {
				settle(tt)
				return countAppPicturePixels(tt.Image(), int(tc.w), int(tc.h)) < 1000
			})
			if _, _, ok := kit.SurfaceOf(app.context().Theme()); ok {
				t.Fatal("reader window theme carries app custom surface state")
			}
			if app.reader.bg != readerCacheBefore || app.reader.bg == app.appBg.cache {
				t.Fatal("reader and app share a bitmap cache or reader cache replaced")
			}

			app.reader.closeReader()
			settle(tt)
			if app.screen.Peek() == ScreenReader {
				t.Fatal("closeReader did not leave reader")
			}
			waitUntil(t, tt, 5*time.Second, "app picture restored after reader", func() bool {
				settle(tt)
				th := app.context().Theme()
				_, pic, ok := kit.SurfaceOf(th)
				return ok && pic && th.Surface.A < 255 &&
					countAppPicturePixels(tt.Image(), int(tc.w), int(tc.h)) > 3000
			})

			// Re-open app bg subpage to exercise missing-file fallback and removal.
			if !tt.HasText("移除背景图") {
				nav := "底部:设置"
				if tc.w >= 720 {
					nav = "导航:设置"
				}
				click(t, tt, nav)
				waitUntil(t, tt, 3*time.Second, "settings home after reader", func() bool { return settingsHomeReady(tt) })
				clickSettingsLabel(t, tt, "打开界面背景")
			}
			waitUntil(t, tt, 3*time.Second, "app bg subpage for removal", func() bool { return tt.HasText("移除背景图") })

			// Missing file falls back to colour without crash and stops decoding.
			picFile, _ := app.prefs.Peek().AppBgImageFor(tc.dark)
			picPath := filepath.Join(app.managedBgDir(), picFile)
			if err := os.Remove(picPath); err != nil {
				t.Fatal(err)
			}
			app.appBg.cache.Reset()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				settle(tt)
				app.appBg.cache.mu.Lock()
				ready, bm := app.appBg.cache.ready, app.appBg.cache.bm
				app.appBg.cache.mu.Unlock()
				if ready {
					if bm != nil {
						t.Fatal("deleted picture still produced a bitmap")
					}
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			settle(tt)
			if count := countAppPicturePixels(tt.Image(), int(tc.w), int(tc.h)); count > 1000 {
				t.Fatalf("missing picture still drawing picture pixels (%d)", count)
			}
			if th := app.context().Theme(); th.Background.A != 255 {
				t.Fatal("fallback background not opaque")
			}

			// Re-pick restores picture, then remove deletes file and prefs.
			click(t, tt, "选择背景图")
			waitUntil(t, tt, 5*time.Second, "picture re-imported", func() bool {
				settle(tt)
				return countAppPicturePixels(tt.Image(), int(tc.w), int(tc.h)) > 3000
			})
			picFile, _ = app.prefs.Peek().AppBgImageFor(tc.dark)
			click(t, tt, "移除背景图")
			settle(tt)
			if f, _ := app.prefs.Peek().AppBgImageFor(tc.dark); f != "" {
				t.Fatalf("picture pref not cleared: %q", f)
			}
			if f, _ := loadPrefs(db).AppBgImageFor(tc.dark); f != "" {
				t.Fatalf("picture db pref not cleared: %q", f)
			}
			if _, err := os.Stat(filepath.Join(app.managedBgDir(), picFile)); !os.IsNotExist(err) {
				t.Fatalf("picture file still on disk after removal: %v", err)
			}
			th = app.context().Theme()
			if _, pic, ok := kit.SurfaceOf(th); ok || pic || th.Surface.A != 255 {
				t.Fatalf("after removal theme did not return to default: ok=%v pic=%v A=%d", ok, pic, th.Surface.A)
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestAppBgDialogIsOpaqueOverPicture(t *testing.T) {
	openDlg := myui.NewSignal(true)
	var pageBgCol, opaqueSurf s.Color
	view := func() {
		c := myui.Current()
		c.SetTheme(kit.AppThemeForBg(false, "#336699", true))
		pageBgCol = kit.PageBackground()
		opaqueSurf = kit.OpaqueSurfaceColor()
		myui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			myui.Row().Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				myui.Box().Style(s.Width(150), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0)))
				myui.Box().Style(s.Width(150), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255)))
			})
			myui.Dialog(openDlg, func(panel myui.Element) {
				myui.Text("对话框内容")
			})
		})
	}
	tt := myui.NewTester(view, 300, 600)
	t.Cleanup(tt.Close)
	settle(tt)

	if pageBgCol.A != 0 {
		t.Fatalf("page background not transparent over picture: %+v", pageBgCol)
	}
	if opaqueSurf.A != 255 {
		t.Fatalf("opaque surface colour has alpha %d", opaqueSurf.A)
	}

	var b myui.Rect
	found := false
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RoleDialog {
			b = a.Bounds
			found = true
			break
		}
	}
	if !found {
		t.Fatal("dialog not on screen")
	}
	img := tt.Image()
	pts := [][2]int{
		{int(b.X + 12), int(b.Y + 12)}, {int(b.X + b.W - 13), int(b.Y + 12)},
		{int(b.X + 12), int(b.Y + b.H - 13)}, {int(b.X + b.W - 13), int(b.Y + b.H - 13)},
	}
	p0 := img.RGBAAt(pts[0][0], pts[0][1])
	for _, pt := range pts[1:] {
		p := img.RGBAAt(pt[0], pt[1])
		if p != p0 {
			t.Fatalf("dialog corner pixels differ over black/white halves: %+v vs %+v", p0, p)
		}
	}
	if base, _ := kit.PictureColors("#336699", false); p0.R != base.R || p0.G != base.G || p0.B != base.B || p0.A != 255 {
		t.Fatalf("dialog panel background = %+v, want opaque %+v", p0, base)
	}
}

// The swipe row paints the page color behind itself; over a picture it must not.
func TestAppBgPictureShowsBehindShelfRows(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.png")
	writeSolidPNG(t, src, 480, 900)
	app, _ := newTestApp(t, filepath.Join(dir, "p.db"), func(string, []string) ([]string, error) { return []string{src}, nil })
	app.cfg.UserDataDir = dir
	book := filepath.Join(dir, "背景书架.txt")
	if err := os.WriteFile(book, []byte("第一章 测试\n正文。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.ImportLocalFiles([]string{book})
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 3*time.Second, "book row", func() bool { return tt.HasText("背景书架") })
	app.pickAppBg(false)
	var row myui.Rect
	for _, a := range tt.AccessAll() {
		if strings.HasPrefix(a.Name, "打开书籍:背景书架") {
			row = a.Bounds
		}
	}
	if row.W == 0 {
		t.Fatal("no row")
	}
	x, y := int(row.X+row.W-4), int(row.Y+row.H-4)
	waitUntil(t, tt, 5*time.Second, "picture behind the row", func() bool {
		settle(tt)
		c := tt.Image().RGBAAt(x, y)
		return int(c.B)-int(c.G) >= 10
	})
	assertCleanTester(t, tt)
}
