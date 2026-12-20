package ui

import (
	"math"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

func tapPointForZone(zone int, width, height float32) myui.Point {
	col := float32(zone % 3)
	row := float32(zone / 3)
	return myui.Point{
		X: (col + 0.5) * width / 3,
		Y: (row + 0.5) * height / 3,
	}
}

func actionsWithNextPageAt(zone int) [9]int {
	actions := [9]int{-1, -1, -1, -1, clickActionMenu, -1, -1, -1, -1}
	if zone == clickZoneCenter {
		actions[0] = clickActionMenu
	}
	actions[zone] = clickActionNextPage
	return actions
}

func TestTapZoneGridTapsAllNineRegionsInPagedMode(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	const width, height = 1040, 740
	for zone := 0; zone < clickZoneCount; zone++ {
		actions := actionsWithNextPageAt(zone)
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
		rs.pageIdx.Set(0)
		rs.charPos.Set(0)
		rs.showMenu.Set(false)
		tt.Frame()
		tt.ClickAt(tapPointForZone(zone, width, height))
		if got := rs.pageIdx.Peek(); got != 1 {
			t.Fatalf("zone %d (%s): page = %d, want 1", zone, clickZoneName(zone), got)
		}
		if rs.showMenu.Peek() {
			t.Fatalf("zone %d (%s): unexpectedly opened menu", zone, clickZoneName(zone))
		}
	}
	assertCleanTester(t, tt)
}

func TestTapZoneActionsDispatch(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = false; return p })
	settle(tt)
	waitUntil(t, tt, 3*time.Second, "paged layout", func() bool {
		return rs.currentLayout() != nil && len(rs.currentLayout().Pages) > 1
	})
	rs.pageIdx.Set(0)
	rs.charPos.Set(0)
	actions := [9]int{
		clickActionNone, clickActionMenu, clickActionNextChapter,
		clickActionPrevPage, clickActionNextPage, clickActionChapterList,
		clickActionPrevChapter, clickActionNextPage, clickActionNextPage,
	}
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
	settle(tt)
	const width, height = 412, 820

	tt.ClickAt(tapPointForZone(0, width, height)) // none
	if rs.pageIdx.Peek() != 0 || rs.chapterIdx.Peek() != 0 || rs.showMenu.Peek() || rs.showTOC.Peek() {
		t.Fatal("无 action changed reader state")
	}
	tt.ClickAt(tapPointForZone(1, width, height)) // menu
	if !rs.showMenu.Peek() {
		t.Fatal("菜单 action did not open the menu")
	}
	rs.showMenu.Set(false)
	settle(tt)
	tt.ClickAt(tapPointForZone(4, width, height)) // next page
	if rs.pageIdx.Peek() != 1 {
		t.Fatalf("下一页 action: page=%d", rs.pageIdx.Peek())
	}
	tt.ClickAt(tapPointForZone(3, width, height)) // previous page
	if rs.pageIdx.Peek() != 0 {
		t.Fatalf("上一页 action: page=%d", rs.pageIdx.Peek())
	}
	tt.ClickAt(tapPointForZone(5, width, height)) // chapter list
	if !rs.showTOC.Peek() {
		t.Fatal("目录 action did not open the chapter list")
	}
	rs.showTOC.Set(false)
	settle(tt)
	tt.ClickAt(tapPointForZone(2, width, height)) // next chapter
	waitUntil(t, tt, 3*time.Second, "下一章 action", func() bool {
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek()
	})
	settle(tt)
	tt.ClickAt(tapPointForZone(6, width, height)) // previous chapter
	waitUntil(t, tt, 3*time.Second, "上一章 action", func() bool {
		return rs.chapterIdx.Peek() == 0 && !rs.loading.Peek()
	})
	actions[7] = clickActionRefresh
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
	settle(tt)
	version := rs.textVersion.Peek()
	tt.ClickAt(tapPointForZone(7, width, height))
	waitUntil(t, tt, 3*time.Second, "刷新本章 action", func() bool {
		return !rs.loading.Peek() && rs.textVersion.Peek() > version
	})
	assertCleanTester(t, tt)
}

func TestTapZoneBookmarkActionOpensDialog(t *testing.T) {
	app, tt := openDesktopReader(t)
	actions := defaultClickActions()
	actions[0] = clickActionBookmark
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
	settle(tt)
	tt.ClickAt(tapPointForZone(0, 1040, 740))
	waitUntil(t, tt, 2*time.Second, "bookmark dialog from tap zone", func() bool {
		return tt.HasText("新建书签") && app.bookmarks.dialogOpen.Peek()
	})
	click(t, tt, "取消")
	assertCleanTester(t, tt)
}

func TestTapZoneGridTapsAllNineRegionsInScrollMode(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	const width, height = 412, 820
	for zone := 0; zone < clickZoneCount; zone++ {
		actions := actionsWithNextPageAt(zone)
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
		rs.showMenu.Set(false)
		rs.scrollState.ScrollTo(0, 0)
		rs.charPos.Set(0)
		settle(tt)
		before := rs.scrollState.Y()
		tt.ClickAt(tapPointForZone(zone, width, height))
		if got := rs.scrollState.Y(); got <= before {
			t.Fatalf("zone %d (%s): scroll stayed at %v", zone, clickZoneName(zone), got)
		}
		if rs.showMenu.Peek() {
			t.Fatalf("zone %d (%s): unexpectedly opened menu", zone, clickZoneName(zone))
		}
	}
	assertCleanTester(t, tt)
}

func TestTapZonesKeepButtonsAndIgnoreDrags(t *testing.T) {
	t.Run("scroll", func(t *testing.T) {
		app, tt := openScrollReader(t)
		rs := app.reader
		actions := defaultClickActions()
		actions[2] = clickActionNextChapter // the 菜单 button sits in the top-right region
		actions[1] = clickActionNextChapter // drag begins in the top-center region
		actions[8] = clickActionMenu        // the 下一章 button sits in the bottom-right region
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
		settle(tt)

		if err := tt.Click("菜单"); err != nil {
			t.Fatal(err)
		}
		settle(tt)
		if !rs.showMenu.Peek() || rs.chapterIdx.Peek() != 0 {
			t.Fatalf("菜单 button: menu=%v chapter=%d", rs.showMenu.Peek(), rs.chapterIdx.Peek())
		}
		tt.ClickAt(myui.Point{X: 206, Y: 410})
		settle(tt)
		if rs.showMenu.Peek() {
			t.Fatal("tapping the reading surface did not close the scroll-mode menu")
		}

		tt.Drag(myui.Point{X: 206, Y: 220}, myui.Point{X: 206, Y: 380})
		settle(tt)
		if rs.chapterIdx.Peek() != 0 || rs.showMenu.Peek() {
			t.Fatalf("drag counted as tap: chapter=%d menu=%v", rs.chapterIdx.Peek(), rs.showMenu.Peek())
		}

		tt.SendScroll(myui.Point{X: 206, Y: 410}, myui.ScrollEvent{DY: 500, Precise: true})
		settle(tt)
		if rs.scrollState.Y() <= 0 {
			t.Fatal("wheel/touchpad scrolling stopped working")
		}
		rs.scrollState.ScrollTo(0, math.MaxFloat32)
		settle(tt)
		if err := tt.Click("下一章"); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, tt, 3*time.Second, "next chapter button", func() bool {
			return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek()
		})
		if rs.showMenu.Peek() {
			t.Fatal("下一章 button triggered the surrounding tap zone")
		}
	})

	t.Run("paged", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		rs := app.reader
		actions := defaultClickActions()
		actions[5] = clickActionNextChapter // right-middle region of the swipe
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
		rs.pageIdx.Set(0)
		rs.charPos.Set(0)
		settle(tt)

		tt.Drag(myui.Point{X: 900, Y: 370}, myui.Point{X: 500, Y: 370})
		if rs.pageIdx.Peek() != 1 || rs.chapterIdx.Peek() != 0 {
			t.Fatalf("swipe after regions: page=%d chapter=%d", rs.pageIdx.Peek(), rs.chapterIdx.Peek())
		}
		tt.SendScroll(myui.Point{X: 520, Y: 370}, myui.ScrollEvent{DY: 50})
		if rs.pageIdx.Peek() != 2 {
			t.Fatalf("wheel after regions: page=%d, want 2", rs.pageIdx.Peek())
		}
		tt.Key(0, myui.KeyLeft)
		if rs.pageIdx.Peek() != 1 {
			t.Fatalf("keyboard after regions: page=%d, want 1", rs.pageIdx.Peek())
		}
	})
}

func TestTapZoneSafeAreaAndDialogs(t *testing.T) {
	t.Run("safe area", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		tt.Resize(420, 760)
		settle(tt)
		actions := [9]int{clickActionNextPage, -1, -1, -1, clickActionMenu, -1, -1, -1, -1}
		app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ClickActions = actions; return p })
		app.reader.pageIdx.Set(0)
		app.reader.charPos.Set(0)
		tt.SetInsets(40, 20, 20, 20)
		settle(tt)
		tt.ClickAt(myui.Point{X: 145, Y: 260})
		if app.reader.pageIdx.Peek() != 1 || app.reader.showMenu.Peek() {
			t.Fatalf("safe-area tap: page=%d menu=%v", app.reader.pageIdx.Peek(), app.reader.showMenu.Peek())
		}
	})

	t.Run("reader settings", func(t *testing.T) {
		app, tt := openDesktopReader(t)
		tt.Resize(360, 760)
		settle(tt)
		tt.ClickAt(myui.Point{X: 180, Y: 380})
		if err := tt.Click("排版设置"); err != nil {
			t.Fatal(err)
		}
		tt.SendScroll(myui.Point{X: 180, Y: 430}, myui.ScrollEvent{DY: 360, Precise: true})
		settle(tt)
		if err := tt.Click("调整点击区域"); err != nil {
			t.Fatal(err)
		}
		assertTapZoneGrid(t, tt, 360)

		if err := tt.Click("点击区域:左上"); err != nil {
			t.Fatal(err)
		}
		if tt.HasText("朗读") || tt.HasText("搜索内容") || tt.HasText("同步") {
			t.Fatalf("unsupported actions shown: %q", tt.Texts())
		}
		if err := tt.Click("操作:目录"); err != nil {
			t.Fatal(err)
		}
		if got := app.prefs.Peek().ClickActions[0]; got != clickActionChapterList {
			t.Fatalf("top-left action = %d, want %d", got, clickActionChapterList)
		}

		if err := tt.Click("点击区域:中间"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("操作:无"); err != nil {
			t.Fatal(err)
		}
		if got := app.prefs.Peek().ClickActions[clickZoneCenter]; got != clickActionMenu {
			t.Fatalf("center was not repaired to menu: %v", app.prefs.Peek().ClickActions)
		}
		waitUntil(t, tt, 2*time.Second, "menu repair toast", func() bool {
			return tt.HasText("当前没有配置菜单区域，已自动恢复中间区域为菜单")
		})
		if err := tt.Click("恢复默认点击区域"); err != nil {
			t.Fatal(err)
		}
		if app.prefs.Peek().ClickActions != defaultClickActions() {
			t.Fatalf("restore defaults = %v", app.prefs.Peek().ClickActions)
		}
		if err := tt.Click("关闭点击区域"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("settings tab", func(t *testing.T) {
		app, _ := newTestApp(t, t.TempDir()+"/settings.db", nil)
		tt := myui.NewTester(app.View, 360, 760)
		t.Cleanup(tt.Close)
		if err := tt.Click("底部:设置"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("打开默认阅读排版"); err != nil {
			t.Fatal(err)
		}
		for range 12 {
			if r, ok := tt.Find("调整点击区域"); ok && r.Y >= 60 && r.Y+r.H <= 700 {
				break
			}
			tt.SendScroll(myui.Point{X: 180, Y: 450}, myui.ScrollEvent{DY: 320, Precise: true})
			tt.Frame()
		}
		if err := tt.Click("调整点击区域"); err != nil {
			t.Fatalf("open from settings tab: %v", err)
		}
		assertTapZoneGrid(t, tt, 360)
		if err := tt.Click("关闭点击区域"); err != nil {
			t.Fatal(err)
		}
		assertCleanTester(t, tt)
	})
}

func assertTapZoneGrid(t *testing.T, tt *myui.Tester, windowWidth float32) {
	t.Helper()
	if !tt.HasText("点击区域设置") {
		t.Fatalf("tap zone dialog missing: %q", tt.Texts())
	}
	rowY := [3]float32{}
	for zone := 0; zone < clickZoneCount; zone++ {
		r, ok := tt.Find("点击区域:" + clickZoneName(zone))
		if !ok {
			t.Fatalf("missing tap zone %s: %q", clickZoneName(zone), tt.Texts())
		}
		if r.W <= 0 || r.H <= 0 || r.X < 0 || r.X+r.W > windowWidth+0.5 {
			t.Errorf("zone %s box outside phone width %v: %+v", clickZoneName(zone), windowWidth, r)
		}
		row := zone / 3
		if zone%3 == 0 {
			rowY[row] = r.Y
		} else if math.Abs(float64(r.Y-rowY[row])) > 1 {
			t.Errorf("zone %s not aligned in row %d: y=%v, first=%v", clickZoneName(zone), row, r.Y, rowY[row])
		}
	}
}
