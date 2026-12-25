package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func openStage3Book(t *testing.T, width, height float32, scroll bool, chapterCount int) (*App, *myui.Tester) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "测试长篇.txt")
	var sb strings.Builder
	for i := 1; i <= chapterCount; i++ {
		fmt.Fprintf(&sb, "第%d章 标题%d\n", i, i)
		for p := range 70 {
			fmt.Fprintf(&sb, "这是第%d章的第%d段正文，山路蜿蜒而上，雾气从谷底漫起，远处传来钟声。\n", i, p)
		}
	}
	if err := os.WriteFile(file, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "stage3.db"), nil)
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = scroll; return p })
	app.ImportLocalFiles([]string{file})
	tt := myui.NewTester(app.View, width, height)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 8*time.Second, "book imported", func() bool { return len(app.books.Peek()) == 1 })
	app.openReaderFromShelf(app.books.Peek()[0])
	waitUntil(t, tt, 5*time.Second, "reader ready", func() bool {
		rs := app.reader
		if app.screen.Peek() != ScreenReader || rs.loading.Peek() || rs.currentLayout() == nil {
			return false
		}
		if scroll {
			return rs.scrollState.MaxY() > 100
		}
		return len(rs.currentLayout().Pages) > 0
	})
	settle(tt)
	return app, tt
}

func openStage3Menu(t *testing.T, app *App, tt *myui.Tester, x, y float32) {
	t.Helper()
	tt.ClickAt(myui.Point{X: x, Y: y})
	waitUntil(t, tt, 2*time.Second, "reader menu", func() bool { return app.reader.showMenu.Peek() })
	settle(tt)
}

func TestReaderCompactSettingsPanelHeightAndTabs(t *testing.T) {
	app, tt := openStage3Book(t, 360, 800, false, 4)
	openStage3Menu(t, app, tt, 180, 400)

	for _, label := range []string{"返回书架", "阅读更多选项", "上一章", "下一章", "目录", "日夜", "排版", "净化"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("reader chrome missing %q: %q", label, tt.Texts())
		}
	}
	if tt.HasText("跳转") {
		t.Fatalf("old jump button text still shown: %q", tt.Texts())
	}

	click(t, tt, "排版")
	waitUntil(t, tt, 2*time.Second, "compact settings", func() bool {
		return tt.HasText("阅读设置面板") && tt.HasText("减小字号") && tt.HasText("字重:普通") && tt.HasText("滚动")
	})
	first, _ := tt.Find("阅读设置面板")
	checkPanel := func(tab string) {
		t.Helper()
		r, ok := tt.Find("阅读设置面板")
		if r != first {
			t.Errorf("%s: panel moved from %+v to %+v", tab, first, r)
		}
		if !ok {
			t.Fatalf("%s: settings panel missing", tab)
		}
		if r.H <= 0 || r.H > 800*0.42 {
			t.Errorf("%s: panel height %.1f exceeds 42%% of 800px", tab, r.H)
		}
		if r.Y < 800*0.60-0.5 {
			t.Errorf("%s: panel top %.1f leaves less than 60%% of viewport uncovered", tab, r.Y)
		}
		if r.X < -0.5 || r.X+r.W > 360.5 || r.Y+r.H > 800.5 {
			t.Errorf("%s: panel outside viewport: %+v", tab, r)
		}
	}
	checkPanel("排版")

	before := app.prefs.Peek().FontSize
	click(t, tt, "增大字号")
	waitUntil(t, tt, 2*time.Second, "live font size", func() bool { return app.prefs.Peek().FontSize == before+1 })

	click(t, tt, "外观")
	waitUntil(t, tt, 2*time.Second, "appearance tab", func() bool {
		return tt.HasText("配色:米纸") && tt.HasText("配色:跟随系统") && tt.HasText("自定义点击区域") && tt.HasText("选择字体:default")
	})
	checkPanel("外观")

	click(t, tt, "净化")
	waitUntil(t, tt, 2*time.Second, "purify tab", func() bool {
		return tt.HasText("本书使用替换净化") && tt.HasText("切换移除重复标题") &&
			tt.HasText("管理替换规则") && tt.HasText("繁→简") && tt.HasText("简→繁") && tt.HasText("原样")
	})
	checkPanel("净化")

	click(t, tt, "收起阅读设置")
	waitUntil(t, tt, 2*time.Second, "settings closed", func() bool {
		_, open := tt.Find("阅读设置面板")
		_, directory := tt.Find("目录")
		return !open && directory
	})
	assertCleanTester(t, tt)
}

func TestReaderScrubberPreviewAndReleaseJump(t *testing.T) {
	app, tt := openStage3Book(t, 412, 820, true, 3)
	rs := app.reader
	footer, ok := tt.Find("滚动进度百分比")
	if !ok || footer.Y < 0 || footer.Y+footer.H > 820.5 {
		t.Fatalf("scroll progress footer missing or offscreen: %+v ok=%v", footer, ok)
	}
	tt.SendScroll(myui.Point{X: 206, Y: 410}, myui.ScrollEvent{DY: 400, Precise: true})
	settle(tt)
	if rs.scrollState.Y() <= 0 || !tt.HasText("滚动进度百分比") {
		t.Fatalf("scroll footer not visible after scrolling: y=%.1f texts=%q", rs.scrollState.Y(), tt.Texts())
	}
	openStage3Menu(t, app, tt, 206, 410)

	if tt.HasText("跳转") {
		t.Fatalf("old jump button text still shown: %q", tt.Texts())
	}
	r, ok := tt.Find("章节进度")
	if !ok || r.W < 120 {
		t.Fatalf("chapter scrubber missing or too narrow: %+v ok=%v", r, ok)
	}
	y := r.Y + r.H/2
	tt.PressButton(myui.Point{X: r.X + r.W*0.1, Y: y}, 0, 1)
	settle(tt)
	if !tt.HasText("章节预览") {
		t.Fatalf("scrubber preview pill not shown while pressed: %q", tt.Texts())
	}
	tt.MoveTo(myui.Point{X: r.X + r.W*0.55, Y: y})
	settle(tt)
	waitUntil(t, tt, 2*time.Second, "scrubber preview target", func() bool {
		return tt.HasText("第 2/3 章 · 第2章 标题2")
	})
	preview, ok := tt.Find("章节预览")
	barTop, barOK := tt.Find("阅读底部栏")
	if !ok || !barOK || preview.Y < 0 || preview.Y+preview.H > barTop.Y+1 {
		t.Errorf("scrubber preview pill not floating cleanly above bar: preview=%+v ok=%v bar=%+v", preview, ok, barTop)
	}
	if rs.chapterIdx.Peek() != 0 || rs.chapterTitlePeek() != "第1章 标题1" {
		t.Fatalf("preview jumped early: idx=%d title=%q", rs.chapterIdx.Peek(), rs.chapterTitlePeek())
	}

	tt.MoveTo(myui.Point{X: r.X + r.W*0.9, Y: y})
	tt.ReleaseButton(myui.Point{X: r.X + r.W*0.9, Y: y}, 0)
	waitUntil(t, tt, 4*time.Second, "scrubber release jumps chapter", func() bool {
		return rs.chapterIdx.Peek() == 2 && !rs.loading.Peek() && rs.chapterTitlePeek() == "第3章 标题3"
	})
	waitUntil(t, tt, 2*time.Second, "preview pill hidden", func() bool { return !tt.HasText("章节预览") })
	assertCleanTester(t, tt)
}

func TestTocUpgradedHeaderSearchAutoScrollAndReverse(t *testing.T) {
	app, tt := openStage3Book(t, 360, 760, false, 30)
	rs := app.reader
	rs.loadChapter(19, 0, false)
	waitUntil(t, tt, 4*time.Second, "chapter 20", func() bool {
		return rs.chapterIdx.Peek() == 19 && !rs.loading.Peek()
	})
	settle(tt)

	openStage3Menu(t, app, tt, 180, 380)
	click(t, tt, "目录")
	waitUntil(t, tt, 3*time.Second, "toc open", func() bool {
		return rs.showTOC.Peek() && tt.HasText("搜索章节名") && tt.HasText("倒序") && tt.HasText("TXT目录选项")
	})
	if tt.HasText("目录 · 书签") {
		t.Fatalf("duplicate toc/bookmark heading shown: %q", tt.Texts())
	}
	if !tt.HasText("关闭目录") {
		t.Fatalf("toc close control missing: %q", tt.Texts())
	}
	currentLabel := "章节:第20章 标题20"
	waitUntil(t, tt, 3*time.Second, "auto-scroll to current chapter", func() bool {
		r, ok := tt.Find(currentLabel)
		return ok && r.Y >= 52 && r.Y+r.H <= 760
	})

	fill(t, tt, "搜索章节名", "第21章")
	waitUntil(t, tt, 3*time.Second, "chapter search filters", func() bool {
		return tt.HasText("第21章 标题21") && !tt.HasText("第20章 标题20") &&
			!tt.HasText("第22章 标题22") && tt.HasText("清除章节搜索")
	})
	click(t, tt, "清除章节搜索")
	waitUntil(t, tt, 3*time.Second, "search cleared and current visible", func() bool {
		r, ok := tt.Find(currentLabel)
		return !tt.HasText("清除章节搜索") && ok && r.Y >= 52 && r.Y+r.H <= 760 &&
			tt.HasText("第20章 标题20") && tt.HasText("第30章 标题30")
	})

	fill(t, tt, "搜索章节名", "第25章")
	waitUntil(t, tt, 2*time.Second, "search again", func() bool {
		return tt.HasText("第25章 标题25") && !tt.HasText("第20章 标题20")
	})
	click(t, tt, "定位当前章")
	waitUntil(t, tt, 3*time.Second, "locate current clears search and scrolls", func() bool {
		r, ok := tt.Find(currentLabel)
		return !tt.HasText("清除章节搜索") && ok && r.Y >= 52 && r.Y+r.H <= 760
	})

	click(t, tt, "书签")
	waitUntil(t, tt, 3*time.Second, "bookmarks tab clean header", func() bool {
		return tt.HasText("搜索本书书签") && tt.HasText("目录") && tt.HasText("书签")
	})
	if tt.HasText("目录 · 书签") {
		t.Fatalf("duplicate toc/bookmark heading shown on bookmarks tab: %q", tt.Texts())
	}
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "back to toc tab", func() bool { return tt.HasText("搜索章节名") })
	click(t, tt, "关闭目录")
	waitUntil(t, tt, 2*time.Second, "toc closed", func() bool { return !rs.showTOC.Peek() })

	// Reverse order should auto-scroll to the current chapter at its new position.
	rs.loadChapter(0, 0, false)
	waitUntil(t, tt, 4*time.Second, "chapter 1", func() bool {
		return rs.chapterIdx.Peek() == 0 && !rs.loading.Peek()
	})
	settle(tt)
	openStage3Menu(t, app, tt, 180, 380)
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "toc reopened", func() bool { return rs.showTOC.Peek() && tt.HasText("倒序") })
	click(t, tt, "倒序")
	waitUntil(t, tt, 3*time.Second, "reverse auto-scroll to current", func() bool {
		r, ok := tt.Find("章节:第1章 标题1")
		if !ok || r.Y < 52 || r.Y+r.H > 760 {
			return false
		}
		if err := tt.Click("章节:第1章 标题1"); err != nil {
			return false
		}
		return true
	})
	assertCleanTester(t, tt)
}

func TestTapZoneActionListReachableAt360x640(t *testing.T) {
	app, tt := openStage3Book(t, 360, 640, false, 2)
	openStage3Menu(t, app, tt, 180, 320)
	click(t, tt, "排版")
	click(t, tt, "外观")
	clickInSettings(t, tt, "自定义点击区域")
	waitUntil(t, tt, 2*time.Second, "tap zone dialog", func() bool { return tt.HasText("点击区域设置") })
	assertTapZoneGrid(t, tt, 360)
	for _, pos := range []string{"左上", "中上", "右上", "左中", "正中", "右中", "左下", "中下", "右下"} {
		if !tt.HasText(pos) {
			t.Fatalf("tap zone position hint %q missing: %q", pos, tt.Texts())
		}
	}
	click(t, tt, "点击区域:左上")
	waitUntil(t, tt, 2*time.Second, "action list", func() bool {
		return tt.HasText("选择操作") && tt.HasText("点击区域操作列表")
	})
	listBox, ok := tt.Find("点击区域操作列表")
	if !ok || listBox.W <= 0 || listBox.H <= 0 || listBox.H > 420 || listBox.Y < 0 || listBox.Y+listBox.H > 640.5 {
		t.Fatalf("tap zone action list box invalid: %+v ok=%v", listBox, ok)
	}
	target := "操作:切换替换净化"
	for i := 0; i < 12; i++ {
		r, found := tt.Find(target)
		if found && r.Y >= listBox.Y && r.Y+r.H <= listBox.Y+listBox.H+1 && r.Y >= 0 && r.Y+r.H <= 640 {
			break
		}
		tt.Scroll(myui.Point{X: listBox.Center().X, Y: listBox.Center().Y}, 0, 140)
		settle(tt)
	}
	click(t, tt, target)
	waitUntil(t, tt, 2*time.Second, "action selected and grid shown", func() bool {
		return app.prefs.Peek().ClickActions[0] == clickActionReplace && tt.HasText("点击区域设置") &&
			tt.HasText("切换替换净化")
	})
	cell, ok := tt.Find("点击区域:左上")
	if !ok {
		t.Fatal("top-left grid cell missing after selecting action")
	}
	actionText, ok := tt.Find("切换替换净化")
	if !ok {
		t.Fatal("wrapped action label missing in grid cell")
	}
	if actionText.X < cell.X-0.5 || actionText.X+actionText.W > cell.X+cell.W+0.5 ||
		actionText.Y < cell.Y-0.5 || actionText.Y+actionText.H > cell.Y+cell.H+0.5 {
		t.Errorf("action text clipped outside grid cell: text=%+v cell=%+v", actionText, cell)
	}
	if cell.H < 58 {
		t.Errorf("grid cell too short to allow wrapped action: %+v", cell)
	}
	click(t, tt, "关闭点击区域")
	waitUntil(t, tt, 2*time.Second, "tap zone dialog closed", func() bool { return !tt.HasText("点击区域设置") })

	// Landscape: the action list still scrolls to the last action without clipping.
	tt.Resize(640, 360)
	settle(tt)
	app.openTapZoneDialog()
	waitUntil(t, tt, 2*time.Second, "landscape tap zone dialog", func() bool {
		return tt.HasText("点击区域设置") && tt.HasText("点击一个区域选择操作")
	})
	click(t, tt, "点击区域:右下")
	waitUntil(t, tt, 2*time.Second, "landscape action list", func() bool {
		return tt.HasText("点击区域操作列表") && tt.HasText("点击区域：右下")
	})
	listBox, ok = tt.Find("点击区域操作列表")
	if !ok || listBox.H <= 0 || listBox.Y < 0 || listBox.Y+listBox.H > 360.5 {
		t.Fatalf("landscape action list box invalid: %+v ok=%v", listBox, ok)
	}
	target = "操作:刷新本章"
	for i := 0; i < 12; i++ {
		r, found := tt.Find(target)
		if found && r.Y >= listBox.Y && r.Y+r.H <= listBox.Y+listBox.H+1 && r.Y >= 0 && r.Y+r.H <= 360 {
			break
		}
		tt.Scroll(myui.Point{X: listBox.Center().X, Y: listBox.Center().Y}, 0, 120)
		settle(tt)
	}
	click(t, tt, target)
	waitUntil(t, tt, 2*time.Second, "landscape action selected", func() bool {
		return app.prefs.Peek().ClickActions[clickZoneCount-1] == clickActionRefresh &&
			tt.HasText("点击一个区域选择操作")
	})
	click(t, tt, "关闭点击区域")
	assertCleanTester(t, tt)
}

func TestReaderAndTocResponsiveNarrowAndDesktop(t *testing.T) {
	app, tt := openStage3Book(t, 360, 760, false, 12)
	rs := app.reader
	openStage3Menu(t, app, tt, 180, 380)
	for _, label := range []string{"返回书架", "阅读更多选项", "上一章", "下一章", "目录", "日夜", "排版", "净化"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("narrow chrome missing %q: %q", label, tt.Texts())
		}
		if r.X < -0.5 || r.X+r.W > 360.5 || r.Y < -0.5 || r.Y+r.H > 760.5 {
			t.Errorf("narrow chrome %q outside viewport: %+v", label, r)
		}
	}
	for _, label := range []string{"测试长篇", "第1章 标题1"} {
		r, ok := tt.Find(label)
		if !ok || r.X < -0.5 || r.X+r.W > 360.5 {
			t.Errorf("narrow title %q outside viewport: %+v ok=%v", label, r, ok)
		}
	}
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "narrow toc", func() bool {
		return rs.showTOC.Peek() && tt.HasText("搜索章节名") && tt.HasText("关闭目录")
	})
	if tt.HasText("点击空白关闭目录") {
		t.Fatalf("narrow toc should be full screen without desktop backdrop: %q", tt.Texts())
	}
	panel, ok := tt.Find("目录面板")
	if !ok || panel.X < -0.5 || panel.X+panel.W > 360.5 || panel.W < 350 || panel.Y < -0.5 || panel.Y+panel.H > 760.5 {
		t.Errorf("narrow toc panel invalid: %+v ok=%v", panel, ok)
	}
	if !tt.HasText("阅读正文") {
		t.Fatalf("reader body not mounted behind narrow toc: %q", tt.Texts())
	}
	click(t, tt, "关闭目录")
	waitUntil(t, tt, 2*time.Second, "narrow toc closed", func() bool { return !rs.showTOC.Peek() })

	tt.Resize(960, 700)
	settle(tt)
	openStage3Menu(t, app, tt, 480, 350)
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "desktop toc", func() bool {
		return rs.showTOC.Peek() && tt.HasText("点击空白关闭目录") && tt.HasText("关闭目录")
	})
	drawer, ok := tt.Find("目录面板")
	if !ok || drawer.X < -0.5 || drawer.X > 1 || drawer.W > 360.5 || drawer.W < 300 || drawer.H < 690 {
		t.Errorf("desktop drawer box invalid: %+v ok=%v", drawer, ok)
	}
	backdrop, ok := tt.Find("点击空白关闭目录")
	if !ok || backdrop.X < drawer.X+drawer.W-1 || backdrop.X+backdrop.W > 960.5 || backdrop.H < 690 {
		t.Errorf("desktop backdrop invalid: %+v ok=%v drawer=%+v", backdrop, ok, drawer)
	}
	if !tt.HasText("阅读正文") {
		t.Fatalf("reader body not mounted behind desktop drawer: %q", tt.Texts())
	}
	click(t, tt, "点击空白关闭目录")
	waitUntil(t, tt, 2*time.Second, "backdrop closes toc", func() bool {
		return !rs.showTOC.Peek() && app.screen.Peek() == ScreenReader
	})
	assertCleanTester(t, tt)
}

func TestBookmarkRowActionsSeparatedFromJump(t *testing.T) {
	app, tt := openStage3Book(t, 412, 820, true, 2)
	rs := app.reader
	book := rs.book.Peek()
	b1 := model.NewBookmark(book.Name, book.Author, 0, 0, "第1章 标题1", "山路蜿蜒而上")
	b1.Content = "跳跃目标备注"
	b2 := model.NewBookmark(book.Name, book.Author, 1, 0, "第2章 标题2", "雾气从谷底漫起")
	b2.Content = "直接删除备注"
	for _, bm := range []*model.Bookmark{b1, b2} {
		if err := app.cfg.Store.SaveBookmark(bm); err != nil {
			t.Fatal(err)
		}
	}
	app.bookmarks.version.Update(func(v int) int { return v + 1 })
	openStage3Menu(t, app, tt, 206, 410)
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "toc open", func() bool { return rs.showTOC.Peek() && tt.HasText("书签") })
	click(t, tt, "书签")
	waitUntil(t, tt, 3*time.Second, "bookmarks listed", func() bool {
		return tt.HasText("跳跃目标备注") && tt.HasText("直接删除备注")
	})
	if tt.HasText("目录 · 书签") {
		t.Fatalf("duplicate toc/bookmark heading shown: %q", tt.Texts())
	}
	editBox, ok := tt.Find("编辑书签:第1章 标题1")
	if !ok {
		t.Fatal("edit bookmark button missing")
	}
	jumpText, ok := tt.Find("跳跃目标备注")
	if !ok {
		t.Fatal("bookmark jump content missing")
	}
	if editBox.X < jumpText.X+jumpText.W-0.5 || editBox.Y+editBox.H <= jumpText.Y || editBox.Y >= jumpText.Y+jumpText.H {
		t.Errorf("edit button not cleanly separated from jump target: edit=%+v text=%+v", editBox, jumpText)
	}

	click(t, tt, "编辑书签:第1章 标题1")
	waitUntil(t, tt, 2*time.Second, "edit dialog", func() bool { return tt.HasText("编辑书签") })
	if !rs.showTOC.Peek() || rs.chapterIdx.Peek() != 0 {
		t.Fatalf("editing bookmark closed toc or jumped: toc=%v idx=%d", rs.showTOC.Peek(), rs.chapterIdx.Peek())
	}
	setReplaceField(t, tt, "书签备注", "修改后的备注")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "bookmark edited", func() bool {
		list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		for _, bm := range list {
			if bm.Time == b1.Time && bm.Content == "修改后的备注" {
				return true
			}
		}
		return false
	})
	waitUntil(t, tt, 2*time.Second, "edited note shown in toc", func() bool {
		return rs.showTOC.Peek() && tt.HasText("修改后的备注") && rs.chapterIdx.Peek() == 0
	})
	click(t, tt, "删除书签:第2章 标题2")
	waitUntil(t, tt, 3*time.Second, "bookmark deleted directly", func() bool {
		list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		return len(list) == 1 && list[0].Time == b1.Time && rs.showTOC.Peek() &&
			rs.chapterIdx.Peek() == 0 && !tt.HasText("直接删除备注")
	})
	click(t, tt, "关闭目录")
	waitUntil(t, tt, 2*time.Second, "toc closed", func() bool { return !rs.showTOC.Peek() })
	assertCleanTester(t, tt)
}

func TestShelfOverflowHoldsWholeBookActions(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-overflow.db"), nil)
	online := &model.Book{
		URL: "https://example.test/book", Origin: "https://example.test", OriginName: "测试站",
		Name: "在线书", Author: "作者", Type: model.BookText, CanUpdate: true, TotalChapterNum: 3,
	}
	local := &model.Book{
		URL: "/tmp/local.txt", Origin: model.LocalOrigin, Name: "本地书", Author: "作者", Type: model.BookText,
	}
	for _, b := range []*model.Book{online, local} {
		if err := db.SaveBook(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.ReplaceChapters(online.URL, []*model.Chapter{{
		BookURL: online.URL, URL: "https://example.test/ch/1", Title: "第一章", Index: 0,
	}}); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 2*time.Second, "shelf books", func() bool {
		return tt.HasText("在线书") && tt.HasText("本地书")
	})
	longPressBook(t, tt, "在线书")
	waitUntil(t, tt, 2*time.Second, "detail shown", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "在线书"
	})
	click(t, tt, "详情更多选项")
	waitUntil(t, tt, 2*time.Second, "detail overflow menu", func() bool {
		return tt.HasText("整书换源") && tt.HasText("离线缓存")
	})
	click(t, tt, "离线缓存")
	waitUntil(t, tt, 2*time.Second, "cache choice dialog", func() bool {
		return tt.HasText("选择缓存范围") && tt.HasText("离线缓存 · 在线书")
	})
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "cache dialog closed", func() bool { return !tt.HasText("选择缓存范围") })
	click(t, tt, "详情更多选项")
	waitUntil(t, tt, 2*time.Second, "detail overflow reopened", func() bool { return tt.HasText("整书换源") })
	click(t, tt, "整书换源")
	waitUntil(t, tt, 3*time.Second, "whole-book source switch opens", func() bool {
		return app.sourceSwitchOpen.Peek() && tt.HasText("整书换源")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "source switch closed", func() bool { return !app.sourceSwitchOpen.Peek() })
	assertCleanTester(t, tt)
}

func TestReaderOverflowSameTitleToggleStaysOpen(t *testing.T) {
	app, tt := openStage3Book(t, 360, 800, false, 2)
	openStage3Menu(t, app, tt, 180, 400)
	click(t, tt, "阅读更多选项")
	waitUntil(t, tt, 2*time.Second, "overflow menu", func() bool {
		return tt.HasText("添加书签") && tt.HasText("切换移除重复标题") && tt.HasText("移除重复标题：")
	})
	click(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "same title kept", func() bool {
		return app.reader.sameTitleDisabled.Peek() && tt.HasText("移除重复标题：已保留") &&
			tt.HasText("阅读更多选项菜单")
	})
	click(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "same title removed again", func() bool {
		return !app.reader.sameTitleDisabled.Peek() && tt.HasText("移除重复标题：") &&
			!tt.HasText("移除重复标题：已保留")
	})
	assertCleanTester(t, tt)
}

func TestReaderPanelCoversSystemBarsAndCentersValues(t *testing.T) {
	app, tt := openStage3Book(t, 360, 800, false, 2)
	tt.SetInsets(24, 0, 20, 0)
	settle(tt)
	openStage3Menu(t, app, tt, 180, 400)
	if r, ok := tt.Find("阅读顶部栏"); !ok || r.Y != 0 {
		t.Errorf("top bar starts below the status bar: %+v ok=%v", r, ok)
	}
	if r, ok := tt.Find("阅读底部栏"); !ok || r.Y+r.H != 800 {
		t.Errorf("bottom bar leaves a gap at the gesture bar: %+v ok=%v", r, ok)
	}
	click(t, tt, "排版")
	settle(tt)
	if r, ok := tt.Find("阅读设置面板"); !ok || r.Y+r.H != 800 {
		t.Errorf("settings leave a gap at the gesture bar: %+v ok=%v", r, ok)
	}
	assertStepperGeometry(t, tt, 360, "字号", "减小字号", "增大字号")
	if theme := app.context().Theme(); theme.Accent != app.prefs.Peek().EffectiveReaderTheme(false).FG {
		t.Errorf("reader controls do not use the reading theme: accent %v", theme.Accent)
	}
	assertCleanTester(t, tt)
}

func assertStepperGeometry(t *testing.T, tt *myui.Tester, width float32, label, decLabel, incLabel string) {
	t.Helper()
	name, ok := tt.Find(label)
	if !ok {
		t.Fatalf("width %v: stepper label %q missing; texts=%q", width, label, tt.Texts())
	}
	dec, ok := tt.Find(decLabel)
	if !ok {
		t.Fatalf("width %v: stepper decrement %q missing; texts=%q", width, decLabel, tt.Texts())
	}
	inc, ok := tt.Find(incLabel)
	if !ok {
		t.Fatalf("width %v: stepper increment %q missing; texts=%q", width, incLabel, tt.Texts())
	}
	value, ok := tt.Find(locales.KitStepperValue(label))
	if !ok {
		t.Fatalf("width %v: stepper value for %q missing; texts=%q", width, label, tt.Texts())
	}
	for _, r := range []struct {
		name string
		rect myui.Rect
	}{
		{label, name},
		{decLabel, dec},
		{incLabel, inc},
		{locales.KitStepperValue(label), value},
	} {
		if r.rect.H <= 0 || r.rect.W <= 0 {
			t.Errorf("width %v: %s has empty rect %+v", width, r.name, r.rect)
		}
		if r.rect.X < -0.5 || r.rect.X+r.rect.W > width+0.5 {
			t.Errorf("width %v: %s overflows viewport: %+v", width, r.name, r.rect)
		}
	}
	if name.X+name.W > dec.X+0.5 {
		t.Errorf("width %v: %s label is not left of minus: label=%+v minus=%+v", width, label, name, dec)
	}
	if dec.X+dec.W > value.X+0.5 || value.X+value.W > inc.X+0.5 {
		t.Errorf("width %v: %s capsule order invalid: minus=%+v value=%+v plus=%+v", width, label, dec, value, inc)
	}
	if inc.X+inc.W-dec.X > 104.5 {
		t.Errorf("width %v: %s capsule too wide: %.1f", width, label, inc.X+inc.W-dec.X)
	}
	mid := (dec.X + dec.W + inc.X) / 2
	valueMid := value.X + value.W/2
	if diff := valueMid - mid; diff < -1 || diff > 1 {
		t.Errorf("width %v: %s value not centered between minus and plus: valueMid=%.1f capsuleMid=%.1f", width, label, valueMid, mid)
	}
	centerY := dec.Y + dec.H/2
	if diff := value.Y + value.H/2 - centerY; diff < -1.5 || diff > 1.5 {
		t.Errorf("width %v: %s value vertically misaligned: value=%+v minus=%+v", width, label, value, dec)
	}
	if diff := name.Y + name.H/2 - centerY; diff < -2 || diff > 2 {
		t.Errorf("width %v: %s label vertically misaligned: label=%+v minus=%+v", width, label, name, dec)
	}
}

func TestReaderSteppersLabelsLeftCapsulesRightAt360AndDesktop(t *testing.T) {
	app, tt := openStage3Book(t, 360, 800, false, 2)
	openStage3Menu(t, app, tt, 180, 400)
	click(t, tt, "排版")
	waitUntil(t, tt, 2*time.Second, "compact steppers", func() bool {
		return tt.HasText("阅读设置面板") && tt.HasText("字号") && tt.HasText("左右边距")
	})
	steppers := []struct{ label, dec, inc string }{
		{"字号", "减小字号", "增大字号"},
		{"字距", "减小字间距", "增大字间距"},
		{"行距", "减小行距", "增大行距"},
		{"段距", "减小段距", "增大段距"},
		{"左右边距", "减小边距", "增大边距"},
		{"上下边距", "减小上下边距", "增大上下边距"},
	}
	checkAll := func(width float32) {
		t.Helper()
		for _, s := range steppers {
			assertStepperGeometry(t, tt, width, s.label, s.dec, s.inc)
		}
	}
	checkAll(360)
	panel, ok := tt.Find("阅读设置面板")
	if !ok {
		t.Fatal("reader settings panel missing")
	}
	if r, ok := tt.Find("增大上下边距"); !ok || r.X+r.W > panel.X+panel.W-13.5 {
		t.Errorf("reader capsule not right-aligned inside panel: inc=%+v panel=%+v ok=%v", r, panel, ok)
	}

	tt.Resize(960, 700)
	settle(tt)
	checkAll(960)
	if r, ok := tt.Find("增大上下边距"); !ok || r.X+r.W > 960.5 {
		t.Errorf("wide reader capsule out of bounds: %+v ok=%v", r, ok)
	}
	assertCleanTester(t, tt)
}
