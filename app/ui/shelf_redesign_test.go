package ui

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func shelfBookForTest(name, url, origin string, typ int) *model.Book {
	return &model.Book{
		URL: url, Origin: origin, OriginName: "测试源", Name: name, Author: "作者",
		Type: typ, TotalChapterNum: 10, DurChapterIndex: 1, LatestChapterTitle: "第十章",
	}
}

func TestShelfHeaderResponsiveGroupCountAndOverflow(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-redesign-header.db"), nil)
	b1 := shelfBookForTest("精选书", "http://header.test/1", "http://header.test", model.BookText)
	b2 := shelfBookForTest("普通书", "http://header.test/2", "http://header.test", model.BookText)
	localBook := &model.Book{
		URL: "http://header.test/local.txt", Origin: model.LocalOrigin, OriginName: "本地书.txt",
		Name: "本地书", Author: "作者", Type: model.BookText | model.BookLocal,
	}
	saveShelfBook(t, app, db, b1)
	saveShelfBook(t, app, db, b2)
	saveShelfBook(t, app, db, localBook)
	group, err := db.AddCustomBookGroup("精选", -1, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits(b1.URL, group.GroupID); err != nil {
		t.Fatal(err)
	}
	app.reloadBookGroups()
	app.reloadShelf()

	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	if _, ok := tt.Find("当前分组共 3 本"); !ok {
		t.Fatalf("all-group count badge missing: %q", tt.Texts())
	}
	click(t, tt, "书架分组:精选")
	tt.Frame()
	if _, ok := tt.Find("当前分组共 1 本"); !ok {
		t.Fatalf("filtered count badge missing: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开书籍:普通书"); ok {
		t.Fatal("filtered group should hide unassigned book")
	}
	click(t, tt, "书架分组:全部")
	tt.Frame()
	if _, ok := tt.Find("当前分组共 3 本"); !ok {
		t.Fatalf("count did not restore after switching group: %q", tt.Texts())
	}

	// Narrow header: icon-only adaptive actions plus one overflow button.
	if tt.HasExactText("刷新") || tt.HasExactText("导入") {
		t.Fatalf("narrow header should hide action text: %q", tt.Texts())
	}
	refresh, okRefresh := tt.Find("刷新目录")
	importBtn, okImport := tt.Find("导入本地")
	more, okMore := tt.Find("书架更多选项")
	if !okRefresh || !okImport || !okMore {
		t.Fatalf("narrow header controls missing: refresh=%v import=%v more=%v texts=%q", okRefresh, okImport, okMore, tt.Texts())
	}
	for name, r := range map[string]myui.Rect{"刷新目录": refresh, "导入本地": importBtn, "书架更多选项": more} {
		if r.W < 38 || r.H < 38 || r.W > 46 || r.H > 46 {
			t.Errorf("narrow %s rect = %+v, want compact square icon button", name, r)
		}
		if r.X < 0 || r.X+r.W > 360.5 {
			t.Errorf("narrow %s out of window: %+v", name, r)
		}
	}
	if !(refresh.X < importBtn.X && importBtn.X < more.X) {
		t.Errorf("narrow header action order = refresh %+v import %+v more %+v", refresh, importBtn, more)
	}

	countTheme := func() int {
		n := 0
		for _, text := range tt.Texts() {
			if text == "切换主题" {
				n++
			}
		}
		return n
	}
	closedTheme := countTheme()
	click(t, tt, "书架更多选项")
	if got := countTheme(); got != closedTheme+1 {
		t.Fatalf("narrow overflow theme item missing; closed=%d open=%d, all=%q", closedTheme, got, tt.Texts())
	}
	for _, item := range []string{"布局与排序", "管理分组", "离线缓存", "切换主题"} {
		if _, ok := tt.Find(item); !ok {
			t.Fatalf("narrow overflow missing %q: %q", item, tt.Texts())
		}
	}
	wasDark := app.prefs.Peek().EffectiveDark(app.systemDark.Peek())
	click(t, tt, "切换主题")
	waitUntil(t, tt, 2*time.Second, "mobile theme toggle", func() bool {
		return app.prefs.Peek().EffectiveDark(app.systemDark.Peek()) != wasDark
	})
	click(t, tt, "书架更多选项")
	click(t, tt, "切换主题")
	waitUntil(t, tt, 2*time.Second, "mobile theme toggle back", func() bool {
		return app.prefs.Peek().EffectiveDark(app.systemDark.Peek()) == wasDark
	})

	// Wide header: adaptive actions show icon and text; theme toggle leaves overflow.
	tt.Resize(900, 760)
	tt.Frame()
	if !tt.HasExactText("刷新") || !tt.HasExactText("导入") {
		t.Fatalf("wide header should show action labels: %q", tt.Texts())
	}
	wideRefresh, okRefresh := tt.Find("刷新目录")
	wideImport, okImport := tt.Find("导入本地")
	wideMore, okMore := tt.Find("书架更多选项")
	if !okRefresh || !okImport || !okMore {
		t.Fatalf("wide header controls missing: %q", tt.Texts())
	}
	for name, r := range map[string]myui.Rect{"刷新目录": wideRefresh, "导入本地": wideImport} {
		if r.W <= r.H || r.H < 38 {
			t.Errorf("wide %s rect = %+v, want icon and text button", name, r)
		}
		if r.X < 0 || r.X+r.W > 900.5 {
			t.Errorf("wide %s out of window: %+v", name, r)
		}
	}
	if wideMore.X < wideImport.X || wideMore.X+wideMore.W > 900.5 {
		t.Errorf("wide overflow rect = %+v, import = %+v", wideMore, wideImport)
	}
	closedTheme = countTheme()
	click(t, tt, "书架更多选项")
	for _, item := range []string{"布局与排序", "管理分组", "离线缓存"} {
		if _, ok := tt.Find(item); !ok {
			t.Fatalf("wide overflow missing %q: %q", item, tt.Texts())
		}
	}
	if got := countTheme(); got != closedTheme {
		t.Fatalf("wide overflow should not duplicate theme toggle; closed=%d open=%d, all=%q", closedTheme, got, tt.Texts())
	}
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	assertCleanTester(t, tt)
}

func TestShelfTabsSingleRowScrollHorizontallyOnPhone(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-redesign-tabs.db"), nil)
	saveShelfBook(t, app, db, shelfBookForTest("分组书", "http://tabs.test/1", "http://tabs.test", model.BookText))
	names := []string{"书架分组:全部"}
	for i := 1; i <= 8; i++ {
		name := fmt.Sprintf("这是一个很长的追更分组名称%d", i)
		if _, err := db.AddCustomBookGroup(name, -1, true); err != nil {
			t.Fatal(err)
		}
		names = append(names, "书架分组:"+name)
	}
	app.reloadBookGroups()
	app.reloadShelf()
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	var baseY float32
	found := 0
	for _, label := range names {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("group tab %q missing: %q", label, tt.Texts())
		}
		if found == 0 {
			baseY = r.Y
		} else if diff := r.Y - baseY; diff > 1 || diff < -1 {
			t.Fatalf("group tab %q wrapped to y=%.1f (base %.1f); rects must stay in one row", label, r.Y, baseY)
		}
		found++
	}
	if found < 4 {
		t.Fatalf("expected several group tabs, found %d", found)
	}
	first, _ := tt.Find(names[0])
	last, _ := tt.Find(names[len(names)-1])
	if last.X+last.W <= 360 {
		t.Fatalf("test tabs do not overflow 360px: first=%+v last=%+v", first, last)
	}
	beforeX := last.X
	tt.Scroll(myui.Point{X: 180, Y: first.Center().Y}, 220, 0)
	tt.Frame()
	after, ok := tt.Find(names[len(names)-1])
	if !ok {
		t.Fatalf("last tab missing after horizontal scroll: %q", tt.Texts())
	}
	if after.X >= beforeX-1 {
		t.Fatalf("horizontal scroll did not move tabs: last x %.1f -> %.1f", beforeX, after.X)
	}

	// Status banner can be dismissed with its close button.
	app.shelfStatus.Set("目录更新完成")
	tt.Frame()
	if !tt.HasText("目录更新完成") {
		t.Fatalf("status banner missing: %q", tt.Texts())
	}
	closeBtn, ok := tt.Find("关闭提示")
	if !ok || closeBtn.X < 0 || closeBtn.X+closeBtn.W > 360.5 {
		t.Fatalf("status close button = %+v, ok=%v", closeBtn, ok)
	}
	click(t, tt, "关闭提示")
	waitUntil(t, tt, 2*time.Second, "status dismissed", func() bool {
		return app.shelfStatus.Peek() == "" && !tt.HasText("目录更新完成")
	})
	assertCleanTester(t, tt)
}

func TestShelfBookOverflowMenuAndDestructiveConfirmations(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-redesign-menu.db"), nil)
	online := shelfBookForTest("在线书", "http://menu.test/online", "http://menu.test", model.BookText)
	failed := shelfBookForTest("失败书", "http://menu.test/failed", "http://menu.test", model.BookText|model.BookUpdateError)
	localBook := &model.Book{
		URL: "http://menu.test/local.txt", Origin: model.LocalOrigin, OriginName: "本地书.txt",
		Name: "本地书", Author: "作者", Type: model.BookText | model.BookLocal,
	}
	for _, b := range []*model.Book{online, failed, localBook} {
		saveShelfBook(t, app, db, b)
	}
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, old := range []string{"详情:在线书", "分组:在线书", "移出:在线书"} {
		if _, ok := tt.Find(old); ok {
			t.Fatalf("book row still shows removed inline action %q", old)
		}
	}
	for _, b := range []*model.Book{online, failed, localBook} {
		if _, ok := tt.Find("书籍操作:" + b.Name); ok {
			t.Fatalf("book row still shows per-book overflow button for %q", b.Name)
		}
	}
	if !tt.HasText("更新失败") || !tt.HasText("本地") {
		t.Fatalf("row badges missing update error or local tag: %q", tt.Texts())
	}

	// Long-press opens detail; its overflow holds the shelf book actions.
	longPressBook(t, tt, "在线书")
	waitUntil(t, tt, 3*time.Second, "detail open", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "在线书"
	})
	click(t, tt, "详情更多选项")
	for _, item := range []string{"整书换源", "离线缓存", "设置分组", "移出书架"} {
		if _, ok := tt.Find(item); !ok {
			t.Fatalf("detail overflow missing %q for online shelf book: %q", item, tt.Texts())
		}
	}
	click(t, tt, "整书换源")
	waitUntil(t, tt, 2*time.Second, "shelf source switch dialog", func() bool {
		return tt.HasText("整书换源 · 在线书")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "source switch closed", func() bool { return !app.sourceSwitchOpen.Peek() })
	click(t, tt, "详情更多选项")
	click(t, tt, "离线缓存")
	waitUntil(t, tt, 2*time.Second, "shelf offline cache choices", func() bool {
		return tt.HasText("离线缓存 · 在线书") && tt.HasText("共 10 章，当前进度按第 2 章计算")
	})
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "cache choice closed", func() bool { return !tt.HasText("选择缓存范围") })
	click(t, tt, "返回")
	waitUntil(t, tt, 2*time.Second, "back to shelf", func() bool { return app.screen.Peek() == ScreenMain })

	longPressBook(t, tt, "本地书")
	waitUntil(t, tt, 3*time.Second, "local detail open", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "本地书"
	})
	click(t, tt, "详情更多选项")
	if _, ok := tt.Find("整书换源"); ok {
		t.Fatalf("local book should not offer source switch: %q", tt.Texts())
	}
	if _, ok := tt.Find("离线缓存"); ok {
		t.Fatalf("local book should not offer offline cache download: %q", tt.Texts())
	}
	for _, item := range []string{"设置分组", "移出书架"} {
		if _, ok := tt.Find(item); !ok {
			t.Fatalf("local detail overflow missing %q: %q", item, tt.Texts())
		}
	}
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	click(t, tt, "返回")
	waitUntil(t, tt, 2*time.Second, "back to shelf after local", func() bool { return app.screen.Peek() == ScreenMain })

	// Removing from shelf needs confirmation; cancel leaves the book untouched.
	longPressBook(t, tt, "在线书")
	waitUntil(t, tt, 3*time.Second, "detail open for remove", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "在线书"
	})
	click(t, tt, "移出书架")
	tt.Frame()
	if !tt.HasText("确定要将《在线书》移出书架吗？") {
		t.Fatalf("remove confirmation missing book name: %q", tt.Texts())
	}
	if b, _ := db.Book(online.URL); b == nil {
		t.Fatal("book removed before confirmation")
	}
	click(t, tt, "取消")
	tt.Frame()
	if b, _ := db.Book(online.URL); b == nil {
		t.Fatal("cancelled remove deleted book")
	}
	click(t, tt, "返回")
	waitUntil(t, tt, 2*time.Second, "back to shelf after cancel", func() bool { return app.screen.Peek() == ScreenMain })
	if _, ok := tt.Find("打开书籍:在线书"); !ok {
		t.Fatalf("cancelled remove hid book row: %q", tt.Texts())
	}
	longPressBook(t, tt, "在线书")
	waitUntil(t, tt, 3*time.Second, "detail open for remove confirm", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "在线书"
	})
	click(t, tt, "移出书架")
	tt.Frame()
	click(t, tt, "确认移出")
	waitUntil(t, tt, 2*time.Second, "book removed after confirm", func() bool {
		b, _ := db.Book(online.URL)
		return b == nil
	})
	tt.Frame()
	click(t, tt, "返回")
	waitUntil(t, tt, 2*time.Second, "back to shelf after remove", func() bool { return app.screen.Peek() == ScreenMain })
	if _, ok := tt.Find("打开书籍:在线书"); ok {
		t.Fatal("removed book row still shown")
	}

	// Detail removal uses the same confirmation flow.
	detailBook := shelfBookForTest("详情书", "http://menu.test/detail", "http://menu.test", model.BookText)
	saveShelfBook(t, app, db, detailBook)
	tt.Frame()
	longPressBook(t, tt, "详情书")
	waitUntil(t, tt, 2*time.Second, "detail open", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "详情书"
	})
	click(t, tt, "移出书架")
	tt.Frame()
	if !tt.HasText("确定要将《详情书》移出书架吗？") {
		t.Fatalf("detail remove confirmation missing book name: %q", tt.Texts())
	}
	click(t, tt, "取消")
	tt.Frame()
	if b, _ := db.Book(detailBook.URL); b == nil || !app.detailInShelf.Peek() {
		t.Fatal("cancelled detail removal changed shelf state")
	}
	click(t, tt, "移出书架")
	click(t, tt, "确认移出")
	waitUntil(t, tt, 2*time.Second, "detail book removed after confirm", func() bool {
		b, _ := db.Book(detailBook.URL)
		return b == nil && !app.detailInShelf.Peek()
	})
	tt.Frame()
	if !tt.HasText("加入书架") {
		t.Fatalf("detail did not update after removal: %q", tt.Texts())
	}
	click(t, tt, "返回")
	tt.Frame()
	assertCleanTester(t, tt)
}

func TestCustomGroupDeletionRequiresConfirmation(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-redesign-group-delete.db"), nil)
	book := shelfBookForTest("保留书", "http://groupdel.test/1", "http://groupdel.test", model.BookText)
	saveShelfBook(t, app, db, book)
	group, err := db.AddCustomBookGroup("追更", -1, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits(book.URL, group.GroupID); err != nil {
		t.Fatal(err)
	}
	app.reloadBookGroups()
	app.reloadShelf()
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	shelfOverflow(t, tt, "管理分组")
	delLabel := "删除分组:追更"
	for i := 0; i < 6; i++ {
		tt.Frame()
		if r, ok := tt.Find(delLabel); ok && r.Center().Y < 720 {
			break
		}
		tt.Scroll(myui.Point{X: 210, Y: 400}, 0, 250)
	}
	click(t, tt, delLabel)
	tt.Frame()
	if !tt.HasText("确定要删除分组「追更」吗？") || !tt.HasText("书籍仍会保留在书架，只会失去这个分组标记") {
		t.Fatalf("group deletion confirmation text missing: %q", tt.Texts())
	}
	click(t, tt, "取消")
	tt.Frame()
	if groups, _ := db.BookGroups(); findBookGroup(groups, group.GroupID) == nil {
		t.Fatal("group deleted before confirmation")
	}
	if b, _ := db.Book(book.URL); b == nil || b.Group&group.GroupID == 0 {
		t.Fatalf("cancelled group deletion changed book bits: %+v", b)
	}
	click(t, tt, delLabel)
	click(t, tt, "确认删除")
	waitUntil(t, tt, 2*time.Second, "group deleted after confirm", func() bool {
		groups, _ := db.BookGroups()
		return findBookGroup(groups, group.GroupID) == nil
	})
	b, _ := db.Book(book.URL)
	if b == nil {
		t.Fatal("deleting group removed the book from the shelf")
	}
	if b.Group&group.GroupID != 0 {
		t.Fatalf("deleted group bit remains on book: %+v", b)
	}
	tt.Frame()
	assertCleanTester(t, tt)
}

func TestShelfGridCoverMetricsAndReveal(t *testing.T) {
	for _, width := range []float32{360, 420, 900} {
		for cols := 3; cols <= 6; cols++ {
			cardW, pad, coverW, coverH := shelfGridMetrics(width, cols)
			wantCover := max(cardW-2*pad-2, float32(48))
			if diff := coverW - wantCover; diff > 0.01 || diff < -0.01 {
				t.Errorf("width %.0f cols %d: CoverW=%.2f, want %.2f", width, cols, coverW, wantCover)
			}
			inner := cardW - 2*pad - 2
			if coverW > inner+0.01 {
				t.Errorf("width %.0f cols %d: CoverW=%.2f overflows card inner width %.2f", width, cols, coverW, inner)
			}
			if coverW >= cardW {
				t.Errorf("width %.0f cols %d: CoverW=%.2f not strictly inside card width %.2f", width, cols, coverW, cardW)
			}
			if ratio := coverW / coverH; ratio < 0.74 || ratio > 0.76 {
				t.Errorf("width %.0f cols %d: cover ratio %.3f, want 3:4", width, cols, ratio)
			}
			total := cardW*float32(cols) + shelfGridGap(cols)*float32(cols-1)
			if total > shelfGridContentWidth(width)+0.01 {
				t.Errorf("width %.0f cols %d: cards %.2f exceed content width %.2f", width, cols, total, shelfGridContentWidth(width))
			}
		}
	}

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-redesign-grid.db"), nil)
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("格书%d", i+1)
		typ := model.BookText
		origin := "http://grid.test"
		if i == 4 {
			typ |= model.BookUpdateError
		}
		if i == 5 {
			origin = model.LocalOrigin
			typ |= model.BookLocal
		}
		saveShelfBook(t, app, db, &model.Book{
			URL: fmt.Sprintf("http://grid.test/%d", i+1), Origin: origin, OriginName: "格源",
			Name: name, Author: "作者", Type: typ, TotalChapterNum: 5,
		})
	}
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	setShelfLayoutUI(t, tt, "6列")
	if !tt.HasText("本地") || !tt.HasText("更新失败") {
		t.Fatalf("grid badges missing local/error tags: %q", tt.Texts())
	}
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("格书%d", i+1)
		cover, ok := tt.Find("封面:" + name)
		if !ok {
			t.Fatalf("grid cover %q missing: %q", name, tt.Texts())
		}
		open, ok := tt.Find("打开书籍:" + name)
		if !ok {
			t.Fatalf("grid row %q missing: %q", name, tt.Texts())
		}
		if cover.X < open.X-0.5 || cover.X+cover.W > open.X+open.W+0.5 {
			t.Errorf("cover %q at %+v overflows its card row %+v", name, cover, open)
		}
		if open.X < 0 || open.X+open.W > 360.5 {
			t.Errorf("grid card %q outside window: %+v", name, open)
		}
		if menu, ok := tt.Find("书籍操作:" + name); ok {
			t.Errorf("grid card %q still shows per-book menu: %+v", name, menu)
		}
	}
	assertCleanTester(t, tt)

	// Grid lists also reveal a requested book by scrolling to its row.
	app2, db2 := newTestApp(t, filepath.Join(t.TempDir(), "shelf-redesign-grid-reveal.db"), nil)
	var books []*model.Book
	for i := 0; i < 30; i++ {
		b := shelfBookForTest(fmt.Sprintf("长格%02d", i), fmt.Sprintf("http://gridreveal.test/%d", i), "http://gridreveal.test", model.BookText)
		saveShelfBook(t, app2, db2, b)
		books = append(books, b)
	}
	app2.setShelfLayout(model.BookshelfLayout4)
	tt2 := myui.NewTester(app2.View, 420, 600)
	t.Cleanup(tt2.Close)
	tt2.Frame()
	last := books[len(books)-1]
	app2.shelfReveal.Set(last.URL)
	waitUntil(t, tt2, 3*time.Second, "grid reveal scroll", func() bool {
		return app2.shelfReveal.Peek() == "" && app2.shelfScroll.Y() > 0
	})
	tt2.Frame()
	r, ok := tt2.Find("打开书籍:" + last.Name)
	if !ok || r.Y < 0 || r.Y+r.H > 600 {
		t.Fatalf("revealed grid book %q rect = %+v, ok=%v scrollY=%.1f", last.Name, r, ok, app2.shelfScroll.Y())
	}
	assertCleanTester(t, tt2)
}
