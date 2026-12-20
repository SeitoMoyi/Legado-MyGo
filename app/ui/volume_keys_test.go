package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

func TestVolumeKeyPageTurnCaptureAndNavigation(t *testing.T) {
	dir := t.TempDir()
	app, _ := newTestApp(t, filepath.Join(dir, "vol.db"), nil)

	var mu sync.Mutex
	capture := false
	app.cfg.CanVolumeKeyPage = true
	app.cfg.SetVolumeKeyPage = func(active bool) {
		mu.Lock()
		capture = active
		mu.Unlock()
	}
	isCapturing := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return capture
	}

	txtPath := filepath.Join(dir, "vol_book.txt")
	var sb strings.Builder
	sb.WriteString("第一章 音量键测试\n")
	for i := 0; i < 80; i++ {
		sb.WriteString("这是用于测试安卓音量键翻页的一段长正文内容，确保单章可以分成多页阅读。\n")
	}
	if err := os.WriteFile(txtPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	tt := myui.NewTester(app.View, 360, 760)
	defer tt.Close()
	tt.Frame()

	if isCapturing() {
		t.Fatal("volume key capture should be off on bookshelf")
	}

	app.ImportLocalFiles([]string{txtPath})
	waitUntil(t, tt, 5*time.Second, "book imported", func() bool {
		return len(app.books.Peek()) == 1
	})
	click(t, tt, "打开书籍:vol_book")
	waitUntil(t, tt, 5*time.Second, "reader ready", func() bool {
		lay := app.reader.currentLayout()
		return app.screen.Peek() == ScreenReader && !app.reader.loading.Peek() && lay != nil && len(lay.Pages) >= 2
	})
	settle(tt)

	if !isCapturing() {
		t.Fatal("volume key capture should be active while reading")
	}

	// Volume down turns to next page; volume up turns back.
	app.HandleVolumeKey(1)
	waitUntil(t, tt, 2*time.Second, "next page via volume down", func() bool {
		return app.reader.pageIdx.Peek() == 1
	})
	app.HandleVolumeKey(-1)
	waitUntil(t, tt, 2*time.Second, "prev page via volume up", func() bool {
		return app.reader.pageIdx.Peek() == 0
	})

	// Opening reader menu disables capture and ignores volume keys.
	app.reader.showMenu.Set(true)
	settle(tt)
	if isCapturing() {
		t.Fatal("volume key capture should pause while reader menu is open")
	}
	app.HandleVolumeKey(1)
	settle(tt)
	if app.reader.pageIdx.Peek() != 0 {
		t.Fatalf("volume key turned page while menu open: page=%d", app.reader.pageIdx.Peek())
	}

	// Closing menu restores capture.
	app.reader.showMenu.Set(false)
	settle(tt)
	if !isCapturing() {
		t.Fatal("volume key capture should resume after closing menu")
	}

	// Returning to bookshelf disables capture, and toggling the setting off keeps it off.
	app.reader.closeReader()
	settle(tt)
	if isCapturing() {
		t.Fatal("volume key capture should stop after leaving reader")
	}

	click(t, tt, "底部:设置")
	click(t, tt, "打开默认阅读排版")
	waitUntil(t, tt, 2*time.Second, "volume switch visible", func() bool {
		return tt.HasText("音量键翻页")
	})
	click(t, tt, "音量键翻页")
	waitUntil(t, tt, 2*time.Second, "volume pref disabled", func() bool {
		return !app.prefs.Peek().VolumeKeyPage
	})
	assertCleanTester(t, tt)
}
