package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"

	"legado-mygo/app/ui/kit"
)

func TestCleanAppBgColorAndPrefs(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"   ":         "",
		"#A1b2C3":     "#a1b2c3",
		"  #a1b2c3 ":  "#a1b2c3",
		"#abc":        "#aabbcc",
		"#00ff0080":   "#00ff00",
		"00ff00":      "#00ff00",
		"not-a-color": "",
		"#12345g":     "",
	}
	for in, want := range cases {
		if got := cleanAppBgColor(in); got != want {
			t.Errorf("cleanAppBgColor(%q) = %q, want %q", in, got, want)
		}
	}

	p := DefaultPrefs()
	if p.AppBgColorLight != "" || p.AppBgColorDark != "" || p.AppBgAlphaLight != 100 || p.AppBgAlphaDark != 100 {
		t.Fatalf("default app bg prefs = %+v", p)
	}
	p.AppBgAlphaLight = 150
	p.AppBgAlphaDark = -5
	p.AppBgColorLight = " #ABCDEF80 "
	p.AppBgColorDark = "zzz"
	p.AppBgImageLight = "../escape.png"
	p.AppBgImageDark = "a.png"
	p = p.clamped()
	if p.AppBgAlphaLight != 100 || p.AppBgAlphaDark != 0 {
		t.Fatalf("alpha clamps not applied: %+v", p)
	}
	if p.AppBgColorLight != "#abcdef" || p.AppBgColorDark != "" || p.AppBgImageLight != "" {
		t.Fatalf("color/image clamps not applied: %+v", p)
	}
	p.setAppBgColorFor(false, "#111111")
	p.setAppBgColorFor(true, "#222222")
	p.setAppBgImageFor(false, "day.png", 30)
	p.setAppBgImageFor(true, "night.png", 80)
	if p.AppBgColorFor(false) != "#111111" || p.AppBgColorFor(true) != "#222222" {
		t.Fatalf("day/night colors mixed: %+v", p)
	}
	if f, a := p.AppBgImageFor(false); f != "day.png" || a != 30 {
		t.Fatalf("day image: %q %d", f, a)
	}
	if f, a := p.AppBgImageFor(true); f != "night.png" || a != 80 {
		t.Fatalf("night image: %q %d", f, a)
	}
	if !appPictureActive(p, false) || !appPictureActive(p, true) {
		t.Fatal("expected app picture active")
	}
	p.setAppBgImageFor(true, "", 80)
	if appPictureActive(p, true) || p.AppBgAlphaDark != 80 {
		t.Fatal("clearing picture should keep alpha and disable picture")
	}

	// Unknown JSON keys survive and missing alpha keys default to 100.
	var q ReaderPrefs
	if err := json.Unmarshal([]byte(`{"appBgColorLight":"#123456","futureAppField":{"x":1}}`), &q); err != nil {
		t.Fatal(err)
	}
	if q.AppBgAlphaLight != 100 || q.AppBgAlphaDark != 100 || q.AppBgColorLight != "#123456" {
		t.Fatalf("unmarshal defaults: %+v", q)
	}
	out, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["futureAppField"]; !ok {
		t.Fatalf("unknown field lost: %s", out)
	}
}

func drainPendingAppPosts(a *App) {
	a.ctxMu.Lock()
	fns := a.pendingPosts
	a.pendingPosts = nil
	a.ctxMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func TestAppBgCleanupSharesFolderWithReader(t *testing.T) {
	dir := t.TempDir()
	app, _ := newTestApp(t, filepath.Join(dir, "lib.db"), nil)
	app.cfg.UserDataDir = dir
	bgDir := app.managedBgDir()

	srcDir := t.TempDir()
	files := make([]string, 4)
	for i, size := range [][2]int{{40, 20}, {50, 20}, {60, 20}, {70, 20}} {
		p := filepath.Join(srcDir, string(rune('a'+i))+".png")
		writeSolidPNG(t, p, size[0], size[1])
		name, err := importReaderBg(p, bgDir)
		if err != nil {
			t.Fatal(err)
		}
		files[i] = name
	}
	readerOnly, appOnly, shared, orphan := files[0], files[1], files[2], files[3]
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.BgImagePaper = readerOnly
		p.BgImageDay = shared
		p.setAppBgImageFor(false, appOnly, 90)
		p.setAppBgImageFor(true, shared, 70)
		return p
	})

	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(bgDir, name))
		return err == nil
	}

	// In-flight imports on either side skip cleanup so fresh files survive.
	app.appBg.picking.Set(true)
	orphanPath := filepath.Join(bgDir, "orphan-in-flight.png")
	if err := os.WriteFile(orphanPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.removeUnusedReaderBg()
	if _, err := os.Stat(orphanPath); err != nil {
		t.Fatal("cleanup ran while app picture import in flight")
	}
	app.appBg.picking.Set(false)
	app.reader.bgPicking.Set(true)
	app.removeUnusedReaderBg()
	if _, err := os.Stat(orphanPath); err != nil {
		t.Fatal("cleanup ran while reader picture import in flight")
	}
	app.reader.bgPicking.Set(false)
	app.removeUnusedReaderBg()
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatal("orphan not deleted once imports finished")
	}

	if !exists(readerOnly) || !exists(appOnly) || !exists(shared) || exists(orphan) {
		t.Fatalf("files after cleanup: reader=%v app=%v shared=%v orphan=%v", exists(readerOnly), exists(appOnly), exists(shared), exists(orphan))
	}

	// App clearing its picture deletes only its own file, never reader's.
	app.removeAppBgPicture(false)
	if exists(appOnly) || !exists(readerOnly) || !exists(shared) {
		t.Fatalf("removeAppBgPicture touched wrong files: app=%v reader=%v shared=%v",
			exists(appOnly), exists(readerOnly), exists(shared))
	}
	if got := loadPrefs(app.cfg.Store); got.AppBgImageLight != "" {
		t.Fatalf("persisted app image not cleared: %+v", got.AppBgImageLight)
	}

	// Reader clearing one reference must not delete a file the app still uses.
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.BgImageDay = ""; return p })
	app.removeUnusedReaderBg()
	if !exists(shared) {
		t.Fatal("shared picture deleted while still used by app night")
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.setAppBgImageFor(true, "", 70); return p })
	app.removeUnusedReaderBg()
	if exists(shared) || !exists(readerOnly) {
		t.Fatal("cleanup after clearing night wrong")
	}

	// Nil reader/appBg state must not panic.
	savedReader, savedBg := app.reader, app.appBg
	app.reader, app.appBg = nil, nil
	app.removeUnusedReaderBg()
	app.reader, app.appBg = savedReader, savedBg
}

func TestAppBgCacheBrokenAndMissingFilesDecodeOnce(t *testing.T) {
	dir := t.TempDir()
	app, _ := newTestApp(t, filepath.Join(dir, "cache.db"), nil)
	app.cfg.UserDataDir = dir
	bgDir := app.managedBgDir()
	if err := os.MkdirAll(bgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bgDir, "broken.png"), []byte("this is not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "ok-src.png")
	writeSolidPNG(t, src, 120, 80)
	goodName, err := importReaderBg(src, bgDir)
	if err != nil {
		t.Fatal(err)
	}

	cache := app.appBg.cache
	bg := s.RGB(240, 235, 225)
	if got := cache.bitmapWithColor("../outside.png", 80, 360, 640, bg, s.Color{}); got != nil {
		t.Fatal("traversal name returned a bitmap")
	}
	for _, file := range []string{"missing.png", "broken.png"} {
		cache.Reset()
		for cache.bitmapWithColor(file, 80, 360, 640, bg, s.Color{}) != nil {
			time.Sleep(5 * time.Millisecond)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			drainPendingAppPosts(app)
			cache.mu.Lock()
			ready := cache.ready
			cache.mu.Unlock()
			if ready {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cache.mu.Lock()
		ready, bm, g := cache.ready, cache.bm, cache.gen
		cache.mu.Unlock()
		if !ready || bm != nil {
			t.Fatalf("%s: expected cached nil bitmap, ready=%v bm=%v", file, ready, bm)
		}
		for i := 0; i < 10; i++ {
			if got := cache.bitmapWithColor(file, 80, 360, 640, bg, s.Color{}); got != nil {
				t.Fatalf("%s: unexpected bitmap on repeat", file)
			}
		}
		cache.mu.Lock()
		gAfter := cache.gen
		cache.mu.Unlock()
		if gAfter != g {
			t.Fatalf("%s: gen changed from %d to %d on cache hits (re-decoding per frame)", file, g, gAfter)
		}
	}

	// Valid file decodes off-thread once and reuses the one cached bitmap.
	bm1 := cache.bitmapWithColor(goodName, 60, 360, 640, bg, s.Color{})
	deadline := time.Now().Add(3 * time.Second)
	for bm1 == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		drainPendingAppPosts(app)
		bm1 = cache.bitmapWithColor(goodName, 60, 360, 640, bg, s.Color{})
	}
	if bm1 == nil {
		t.Fatal("valid picture never produced a bitmap")
	}
	for i := 0; i < 5; i++ {
		if bm := cache.bitmapWithColor(goodName, 60, 360, 640, bg, s.Color{}); bm != bm1 {
			t.Fatal("cache returned a different bitmap pointer on hit")
		}
	}
	// Alpha change returns previous bitmap until the new blend is ready, then swaps.
	if prev := cache.bitmapWithColor(goodName, 30, 360, 640, bg, s.Color{}); prev != bm1 {
		t.Fatal("expected previous bitmap while new alpha blends")
	}
	for i := 0; i < 600; i++ {
		drainPendingAppPosts(app)
		bm := cache.bitmapWithColor(goodName, 30, 360, 640, bg, s.Color{})
		if bm != bm1 {
			if bm == nil {
				t.Fatal("nil after blend")
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("alpha change never produced a new bitmap")
}

// Moving a color asks for a new blend many times a second.
func TestBgCacheBlendsOneAtATime(t *testing.T) {
	dir := t.TempDir()
	app, _ := newTestApp(t, filepath.Join(dir, "one.db"), nil)
	app.cfg.UserDataDir = dir
	var names []string
	for _, w := range []int{120, 200} {
		src := filepath.Join(dir, "src.png")
		writeSolidPNG(t, src, w, 80)
		name, err := importReaderBg(src, app.managedBgDir())
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	cache := app.appBg.cache
	gen := cache.gen
	color := func(i int) s.Color { return s.RGB(uint8(i), 100, 100) }
	for i := range 50 {
		cache.bitmapWithColor(names[0], 50, 360, 640, color(i), s.Color{})
	}
	if n := cache.gen - gen; n != 1 {
		t.Fatalf("%d blends at once", n)
	}
	last := color(49)
	deadline := time.Now().Add(5 * time.Second)
	for cache.key.r != last.R || !cache.ready {
		if time.Now().After(deadline) {
			t.Fatal("the last color never arrived")
		}
		drainPendingAppPosts(app)
		cache.bitmapWithColor(names[0], 50, 360, 640, last, s.Color{})
		time.Sleep(2 * time.Millisecond)
	}
	if n := cache.gen - gen; n != 2 {
		t.Fatalf("%d blends for the first and the last color", n)
	}
	// Another picture must not start with the old one.
	if cache.bitmapWithColor(names[1], 50, 360, 640, last, s.Color{}) != nil {
		t.Fatal("the old picture shows in place of the new one")
	}
}

func TestAppBgKeepsTheInterfaceFontAndLeavesTheReaderAlone(t *testing.T) {
	app, _ := newTestApp(t, filepath.Join(t.TempDir(), "font.db"), nil)
	p := app.prefs.Peek()
	p.AppFontChoice, p.AppBgColorLight = readerFontMono, "#204060"
	app.prefs.Set(p)
	th, reader := app.appWindowTheme(p, false), app.appTheme(false)
	if th.Font == "" || th.Font != reader.Font {
		t.Fatalf("font with a background = %q, want %q", th.Font, reader.Font)
	}
	if th.Background != s.Hex("#204060") || !th.Dark {
		t.Fatalf("background = %v dark %v", th.Background, th.Dark)
	}
	if _, _, ok := kit.SurfaceOf(reader); ok || reader.Background == th.Background {
		t.Fatal("the reader takes the interface background")
	}
}
