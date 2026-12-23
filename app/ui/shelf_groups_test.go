package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func saveShelfBook(t *testing.T, app *App, db interface {
	SaveBook(*model.Book) error
}, b *model.Book) {
	t.Helper()
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
}

func shelfOrderFromUI(t *testing.T, tt *myui.Tester, names []string) []string {
	t.Helper()
	type item struct {
		name string
		y, x float32
	}
	items := make([]item, 0, len(names))
	for _, name := range names {
		r, ok := tt.Find("打开书籍:" + name)
		if !ok {
			t.Fatalf("book %q not shown; texts=%q", name, tt.Texts())
		}
		items = append(items, item{name: name, y: r.Y, x: r.X})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if diff := items[i].y - items[j].y; diff > 12 || diff < -12 {
			return items[i].y < items[j].y
		}
		return items[i].x < items[j].x
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.name
	}
	return out
}

func shelfOverflow(t *testing.T, tt *myui.Tester, item string) {
	t.Helper()
	click(t, tt, "书架更多选项")
	click(t, tt, item)
	tt.Frame()
}

func setShelfLayoutUI(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	shelfOverflow(t, tt, "布局与排序")
	click(t, tt, "布局:"+label)
	click(t, tt, "关闭")
	tt.Frame()
}

func setShelfSortUI(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	shelfOverflow(t, tt, "布局与排序")
	click(t, tt, "排序:"+label)
	click(t, tt, "关闭")
	tt.Frame()
}

func longPressBook(t *testing.T, tt *myui.Tester, name string) {
	t.Helper()
	r, ok := tt.Find("打开书籍:" + name)
	if !ok {
		t.Fatalf("book %q not shown; texts=%q", name, tt.Texts())
	}
	p := r.Center()
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	settle(tt)
}

func TestShelfListAndGridLayoutsResponsive(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-layout.db"), nil)
	names := make([]string, 0, 8)
	for i := 1; i <= 8; i++ {
		name := fmt.Sprintf("布局书%d", i)
		names = append(names, name)
		saveShelfBook(t, app, db, &model.Book{
			URL: fmt.Sprintf("http://layout.test/book/%d", i), Origin: "http://layout.test",
			OriginName: "布局源", Name: name, Author: "作者", Type: model.BookText,
			TotalChapterNum: 10, DurChapterIndex: i - 1,
		})
	}
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Initial state is the list.
	if app.prefs.Peek().BookshelfLayout != model.BookshelfLayoutList {
		t.Fatalf("default layout = %d", app.prefs.Peek().BookshelfLayout)
	}
	if _, ok := tt.Find("封面:" + names[0]); !ok {
		t.Fatalf("list view missing first book; texts=%q", tt.Texts())
	}
	openRects := map[string]myui.Rect{}
	for _, name := range names[:3] {
		r, ok := tt.Find("打开书籍:" + name)
		if !ok {
			t.Fatalf("list opening %q missing", name)
		}
		openRects[name] = r
	}
	if openRects[names[0]].Y >= openRects[names[1]].Y {
		t.Fatalf("list rows should stack vertically: %v %v", openRects[names[0]], openRects[names[1]])
	}

	// Every layout choice persists and changes card columns and widths.
	layoutCases := []struct {
		label string
		value int
		cols  int
	}{
		{"3列", model.BookshelfLayout3, 3},
		{"4列", model.BookshelfLayout4, 4},
		{"5列", model.BookshelfLayout5, 5},
		{"6列", model.BookshelfLayout6, 6},
	}
	var prevWidth float32
	for _, c := range layoutCases {
		setShelfLayoutUI(t, tt, c.label)
		if got := app.prefs.Peek().BookshelfLayout; got != c.value {
			t.Fatalf("layout after %s = %d, want %d", c.label, got, c.value)
		}
		if raw, ok, _ := db.Setting(prefsSettingKey); !ok || !strings.Contains(raw, fmt.Sprintf(`"bookshelfLayout":%d`, c.value)) {
			t.Fatalf("layout not persisted after %s: %s", c.label, raw)
		}
		rects := make([]myui.Rect, c.cols)
		for i := 0; i < c.cols; i++ {
			cover, ok := tt.Find("封面:" + names[i])
			if !ok || cover.W <= 0 || cover.H <= 0 {
				t.Fatalf("%s: cover %q missing (%+v, %v)", c.label, names[i], cover, ok)
			}
			rects[i] = cover
			if ratio := cover.W / cover.H; ratio < 0.70 || ratio > 0.78 {
				t.Errorf("%s: cover %q ratio %.2f, want about 3:4", c.label, names[i], ratio)
			}
			if cover.X+cover.W > 360-4 {
				t.Errorf("%s: cover %q overflows 360px window: %+v", c.label, names[i], cover)
			}
			if prevWidth > 0 && cover.W >= prevWidth {
				t.Errorf("%s: cover width %.1f did not shrink from %.1f", c.label, cover.W, prevWidth)
			}
		}
		for i := 1; i < c.cols; i++ {
			if diff := rects[i].Y - rects[0].Y; diff > 1 || diff < -1 {
				t.Errorf("%s: book %d not in first row: %.1f vs %.1f", c.label, i+1, rects[i].Y, rects[0].Y)
			}
			if rects[i].X <= rects[i-1].X {
				t.Errorf("%s: books not left to right: %+v", c.label, rects)
			}
		}
		prevWidth = rects[0].W
		if len(names) > c.cols {
			next, ok := tt.Find("封面:" + names[c.cols])
			if ok && next.Y <= rects[0].Y {
				t.Errorf("%s: book %d wrapped above first row", c.label, c.cols+1)
			}
		}
	}

	// Wide window still respects column count and uses more width per card.
	tt.Resize(900, 760)
	tt.Frame()
	setShelfLayoutUI(t, tt, "4列")
	wideCover, ok := tt.Find("封面:" + names[0])
	if !ok || wideCover.W <= prevWidth {
		t.Fatalf("wide 4-column cover width = %.1f, want > %.1f", wideCover.W, prevWidth)
	}
	wideRects := make([]myui.Rect, 0, 4)
	for i := 0; i < 4; i++ {
		r, ok := tt.Find("封面:" + names[i])
		if !ok {
			t.Fatalf("wide layout missing book %d", i+1)
		}
		wideRects = append(wideRects, r)
	}
	for i := 1; i < len(wideRects); i++ {
		if diff := wideRects[i].Y - wideRects[0].Y; diff > 1 || diff < -1 {
			t.Errorf("wide 4-column book %d not in first row: %+v", i+1, wideRects)
		}
	}

	// Switching back to list restores stacked rows.
	tt.Resize(360, 760)
	tt.Frame()
	setShelfLayoutUI(t, tt, "列表")
	if got := app.prefs.Peek().BookshelfLayout; got != model.BookshelfLayoutList {
		t.Fatalf("layout after 列表 = %d", got)
	}
	r0, _ := tt.Find("打开书籍:" + names[0])
	r1, _ := tt.Find("打开书籍:" + names[1])
	if r0.Y >= r1.Y {
		t.Fatalf("list did not restore vertically: %v %v", r0, r1)
	}
	assertCleanTester(t, tt)
}

func TestShelfSortModesManualReorderAndGroupOverride(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-sort.db"), nil)
	books := []*model.Book{
		{URL: "http://sort.test/a", Name: "Alpha", Author: "作者B", Type: model.BookText, DurChapterTime: 100, LatestChapterTime: 50, Order: 2},
		{URL: "http://sort.test/b", Name: "Beta", Author: "作者A", Type: model.BookText, DurChapterTime: 300, LatestChapterTime: 10, Order: 1},
		{URL: "http://sort.test/c", Name: "Gamma", Author: "作者A", Type: model.BookText, DurChapterTime: 100, LatestChapterTime: 400, Order: 3},
		{URL: "http://sort.test/d", Name: "Delta", Author: "作者B", Type: model.BookText, DurChapterTime: 300, LatestChapterTime: 200, Order: 4},
	}
	for _, b := range books {
		b.Origin = "http://sort.test"
		b.OriginName = "排序源"
		saveShelfBook(t, app, db, b)
	}
	names := []string{"Alpha", "Beta", "Gamma", "Delta"}
	tt := myui.NewTester(app.View, 420, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	sortCases := []struct {
		label string
		value int
		want  []string
	}{
		{"按阅读时间", model.BookshelfSortReadTime, []string{"Beta", "Delta", "Alpha", "Gamma"}},
		{"按更新时间", model.BookshelfSortUpdateTime, []string{"Gamma", "Delta", "Alpha", "Beta"}},
		{"按书名", model.BookshelfSortName, []string{"Alpha", "Beta", "Delta", "Gamma"}},
		{"综合排序", model.BookshelfSortComposite, []string{"Gamma", "Beta", "Delta", "Alpha"}},
		{"按作者", model.BookshelfSortAuthor, []string{"Beta", "Gamma", "Alpha", "Delta"}},
		{"手动排序", model.BookshelfSortManual, []string{"Beta", "Alpha", "Gamma", "Delta"}},
	}
	for _, c := range sortCases {
		setShelfSortUI(t, tt, c.label)
		if got := app.prefs.Peek().BookshelfSort; got != c.value {
			t.Fatalf("sort after %s = %d, want %d", c.label, got, c.value)
		}
		got := shelfOrderFromUI(t, tt, names)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("sort %s = %v, want %v", c.label, got, c.want)
		}
	}

	// Manual sort shows move controls and persists reorders.
	if _, ok := tt.Find("上移书籍:Beta"); !ok {
		t.Fatalf("manual mode missing move controls; texts=%q", tt.Texts())
	}
	click(t, tt, "下移书籍:Beta")
	tt.Frame()
	wantAfterDown := []string{"Alpha", "Beta", "Gamma", "Delta"}
	if got := shelfOrderFromUI(t, tt, names); strings.Join(got, ",") != strings.Join(wantAfterDown, ",") {
		t.Fatalf("after down = %v, want %v", got, wantAfterDown)
	}
	click(t, tt, "置顶书籍:Delta")
	tt.Frame()
	wantAfterTop := []string{"Delta", "Alpha", "Beta", "Gamma"}
	if got := shelfOrderFromUI(t, tt, names); strings.Join(got, ",") != strings.Join(wantAfterTop, ",") {
		t.Fatalf("after top = %v, want %v", got, wantAfterTop)
	}
	manual := model.SortBooks(app.books.Peek(), model.BookshelfSortManual)
	orderNames := make([]string, len(manual))
	for i, b := range manual {
		orderNames[i] = b.Name
	}
	if strings.Join(orderNames, ",") != strings.Join(wantAfterTop, ",") {
		t.Fatalf("persisted manual order = %v, want %v", orderNames, wantAfterTop)
	}

	// Per-group sort overrides the global sort.
	g, err := db.AddCustomBookGroup("专属排序", model.BookshelfSortReadTime, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits("http://sort.test/a", g.GroupID); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits("http://sort.test/b", g.GroupID); err != nil {
		t.Fatal(err)
	}
	app.reloadBookGroups()
	app.reloadShelf()
	tt.Frame()
	setShelfSortUI(t, tt, "按书名")
	allOrder := shelfOrderFromUI(t, tt, names)
	if strings.Join(allOrder, ",") != "Alpha,Beta,Delta,Gamma" {
		t.Fatalf("global name sort = %v", allOrder)
	}
	click(t, tt, "书架分组:专属排序")
	tt.Frame()
	if app.prefs.Peek().ActiveBookGroup != g.GroupID {
		t.Fatalf("active group = %d, want %d", app.prefs.Peek().ActiveBookGroup, g.GroupID)
	}
	onlyTwo := []string{"Alpha", "Beta"}
	got := shelfOrderFromUI(t, tt, onlyTwo)
	if strings.Join(got, ",") != "Beta,Alpha" {
		t.Fatalf("group sort override = %v, want Beta,Alpha (read time)", got)
	}
	if _, ok := tt.Find("下移书籍:Beta"); ok {
		t.Fatalf("manual controls should not show when group overrides to read time")
	}
	assertCleanTester(t, tt)
}

func TestShelfGroupsManageAssignFilterHideDelete(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-groups.db"), nil)
	saveShelfBook(t, app, db, &model.Book{
		URL: "http://group.test/1", Origin: "http://group.test", OriginName: "分组源",
		Name: "书一", Author: "作者甲", Type: model.BookText, TotalChapterNum: 5,
	})
	saveShelfBook(t, app, db, &model.Book{
		URL: "http://group.test/2", Origin: "http://group.test", OriginName: "分组源",
		Name: "书二", Author: "作者乙", Type: model.BookText, TotalChapterNum: 5,
	})
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Create a custom group with sort override from the manage dialog.
	shelfOverflow(t, tt, "管理分组")
	for _, name := range []string{"全部", "本地", "音频", "网络未分组"} {
		if !tt.HasText(name) {
			t.Errorf("manage dialog missing default group %q: %q", name, tt.Texts())
		}
	}
	click(t, tt, "新建分组")
	fill(t, tt, "分组名称", "追更")
	click(t, tt, "按更新时间")
	click(t, tt, "保存")
	tt.Frame()
	groups, err := db.BookGroups()
	if err != nil {
		t.Fatal(err)
	}
	custom := findBookGroup(groups, 1)
	if custom == nil || custom.GroupName != "追更" || custom.BookSort != model.BookshelfSortUpdateTime || !custom.EnableRefresh || !custom.Show {
		t.Fatalf("created custom group = %+v (all=%+v)", custom, groups)
	}
	click(t, tt, "关闭")
	tt.Frame()

	// Assign 书一 from Detail using the checklist dialog.
	longPressBook(t, tt, "书一")
	waitUntil(t, tt, 3*time.Second, "detail shown", func() bool { return tt.HasText("未分组") })
	click(t, tt, "详情更多选项")
	click(t, tt, "设置分组")
	waitUntil(t, tt, 3*time.Second, "group dialog", func() bool { return tt.HasText("设置书籍分组") })
	if tt.Checked("追更") {
		t.Fatal("new group should start unchecked for this book")
	}
	click(t, tt, "追更")
	if !tt.Checked("追更") {
		t.Fatal("group checkbox did not toggle")
	}
	click(t, tt, "确定")
	waitUntil(t, tt, 3*time.Second, "assign saved", func() bool {
		b, _ := db.Book("http://group.test/1")
		return b != nil && b.Group == 1
	})
	if !tt.HasText("追更") || tt.HasText("未分组") {
		t.Fatalf("detail badges after assign: %q", tt.Texts())
	}
	click(t, tt, "返回")
	tt.Frame()

	// Custom tab filters the shelf to assigned books.
	if !tt.HasText("追更") {
		t.Fatalf("custom group tab missing: %q", tt.Texts())
	}
	click(t, tt, "书架分组:追更")
	tt.Frame()
	if app.prefs.Peek().ActiveBookGroup != 1 {
		t.Fatalf("active group = %d, want 1", app.prefs.Peek().ActiveBookGroup)
	}
	if _, ok := tt.Find("打开书籍:书一"); !ok {
		t.Fatalf("assigned book missing from group tab: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开书籍:书二"); ok {
		t.Fatalf("unassigned book should be filtered out of custom group")
	}

	// Hide the active custom group: it disappears from tabs and active falls back to All.
	shelfOverflow(t, tt, "管理分组")
	hideLabel := "显示分组:追更"
	// Rows inside the scroll view: scroll down until the custom row is reachable.
	for i := 0; i < 6; i++ {
		tt.Frame()
		if r, ok := tt.Find(hideLabel); ok && r.Center().Y < 720 {
			break
		}
		tt.Scroll(myui.Point{X: 210, Y: 400}, 0, 250)
	}
	if !tt.Checked(hideLabel) {
		t.Fatalf("custom group switch should be checked; find=%v", func() bool { _, ok := tt.Find(hideLabel); return ok }())
	}
	click(t, tt, hideLabel)
	waitUntil(t, tt, 3*time.Second, "group hidden", func() bool {
		groups, _ := db.BookGroups()
		g := findBookGroup(groups, 1)
		return g != nil && !g.Show
	})
	if app.prefs.Peek().ActiveBookGroup != model.BookGroupAll {
		t.Fatalf("hiding active group left active=%d, want -1", app.prefs.Peek().ActiveBookGroup)
	}
	tt.Advance(4 * time.Second)
	tt.Frame()
	click(t, tt, "关闭")
	tt.Frame()
	if _, ok := tt.Find("书架分组:追更"); ok {
		t.Fatalf("hidden group tab still visible")
	}
	if _, ok := tt.Find("打开书籍:书二"); !ok {
		t.Fatalf("all books should show after active group hidden: %q", tt.Texts())
	}

	// Delete custom group and verify book bits are cleared.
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
	if !tt.HasText("只会失去这个分组标记") {
		t.Fatalf("delete group confirmation missing: %q", tt.Texts())
	}
	click(t, tt, "取消")
	tt.Frame()
	if groups, _ := db.BookGroups(); findBookGroup(groups, 1) == nil {
		t.Fatal("group deleted before confirmation")
	}
	click(t, tt, delLabel)
	click(t, tt, "确认删除")
	waitUntil(t, tt, 3*time.Second, "group deleted", func() bool {
		groups, _ := db.BookGroups()
		return findBookGroup(groups, 1) == nil
	})
	b1, _ := db.Book("http://group.test/1")
	if b1 == nil || b1.Group&1 != 0 {
		t.Fatalf("deleted group bit remains on book: %+v", b1)
	}
	tt.Advance(4 * time.Second)
	tt.Frame()
	click(t, tt, "关闭")
	tt.Frame()

	// Quick-create a group from inside the assignment dialog; it stays checked.
	longPressBook(t, tt, "书二")
	waitUntil(t, tt, 3*time.Second, "detail book2", func() bool { return tt.HasText("书二") })
	click(t, tt, "详情更多选项")
	click(t, tt, "设置分组")
	waitUntil(t, tt, 3*time.Second, "group dialog book2", func() bool { return tt.HasText("设置书籍分组") })
	click(t, tt, "新建分组")
	fill(t, tt, "分组名称", "精选")
	click(t, tt, "保存")
	tt.Frame()
	if !tt.Checked("精选") {
		t.Fatalf("group created from assign dialog should be auto-checked; texts=%q", tt.Texts())
	}
	click(t, tt, "确定")
	waitUntil(t, tt, 3*time.Second, "quick group assigned", func() bool {
		b, _ := db.Book("http://group.test/2")
		return b != nil && b.Group&1 != 0
	})
	groups, _ = db.BookGroups()
	if g := findBookGroup(groups, 1); g == nil || g.GroupName != "精选" {
		t.Fatalf("quick-created group = %+v", g)
	}
	if !tt.HasText("精选") || tt.HasText("未分组") {
		t.Fatalf("detail badges after quick group assign: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestShelfRefreshRespectsGroupAndMarksFailures(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	hitCount := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return hits[path]
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/ok"):
			fmt.Fprint(w, `<ul><li><a href="/c/1">第一章</a></li><li><a href="/c/2">第二章</a></li></ul>`)
		case strings.HasPrefix(r.URL.Path, "/fail"):
			fmt.Fprint(w, `<ul></ul>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-refresh.db"), nil)
	src := &model.BookSource{
		URL: srv.URL, Name: "更新源", Enabled: true,
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	okBook := &model.Book{
		URL: srv.URL + "/ok/book", TocURL: srv.URL + "/ok/book", Origin: srv.URL, OriginName: "更新源",
		Name: "顺利书", Author: "甲", Type: model.BookText | model.BookUpdateError,
		TotalChapterNum: 1, CanUpdate: true, LatestChapterTime: 1000,
	}
	failBook := &model.Book{
		URL: srv.URL + "/fail/book", TocURL: srv.URL + "/fail/book", Origin: srv.URL, OriginName: "更新源",
		Name: "失败书", Author: "乙", Type: model.BookText,
		TotalChapterNum: 1, CanUpdate: true,
	}
	saveShelfBook(t, app, db, okBook)
	saveShelfBook(t, app, db, failBook)

	g, err := db.AddCustomBookGroup("安静分组", -1, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBookGroupBits(okBook.URL, g.GroupID); err != nil {
		t.Fatal(err)
	}
	app.reloadBookGroups()
	app.reloadShelf()

	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Group with refresh disabled shows a message and does not request the source.
	click(t, tt, "书架分组:安静分组")
	tt.Frame()
	click(t, tt, "刷新目录")
	waitUntil(t, tt, 2*time.Second, "disabled refresh message", func() bool {
		return tt.HasText("当前分组「安静分组」已关闭目录刷新")
	})
	if hitCount("/ok/book") != 0 {
		t.Fatalf("disabled group refreshed %d times", hitCount("/ok/book"))
	}

	// All group refreshes both books: success clears error and updates chapters, failure sets the bit.
	click(t, tt, "书架分组:全部")
	tt.Frame()
	click(t, tt, "刷新目录")
	waitUntil(t, tt, 5*time.Second, "refresh done", func() bool {
		return !app.shelfBusy.Peek() && strings.Contains(app.shelfStatus.Peek(), "目录更新完成")
	})
	if hitCount("/ok/book") == 0 || hitCount("/fail/book") == 0 {
		t.Fatalf("refresh hits = %v, want both books", hits)
	}
	gotOK, _ := db.Book(okBook.URL)
	if gotOK == nil || gotOK.Type&model.BookUpdateError != 0 {
		t.Fatalf("successful book still has error bit: %+v", gotOK)
	}
	if gotOK.TotalChapterNum != 2 || gotOK.LatestChapterTime <= 1000 || gotOK.LatestChapterTitle != "第二章" {
		t.Fatalf("successful book metadata not updated: %+v", gotOK)
	}
	if chs, _ := db.Chapters(okBook.URL); len(chs) != 2 {
		t.Fatalf("successful book chapters = %d, want 2", len(chs))
	}
	gotFail, _ := db.Book(failBook.URL)
	if gotFail == nil || gotFail.Type&model.BookUpdateError == 0 {
		t.Fatalf("failed book missing update error bit: %+v", gotFail)
	}

	// The failed book now appears in the 更新失败 tab.
	tt.Frame()
	if !tt.HasText("更新失败") {
		t.Fatalf("更新失败 tab missing: %q", tt.Texts())
	}
	click(t, tt, "书架分组:更新失败")
	tt.Frame()
	if _, ok := tt.Find("打开书籍:失败书"); !ok {
		t.Fatalf("failed book not in error group: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开书籍:顺利书"); ok {
		t.Fatalf("successful book should not be in error group")
	}
	assertCleanTester(t, tt)
}

func TestShelfGroupEditReorderAndBadges(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-group-edit.db"), nil)
	saveShelfBook(t, app, db, &model.Book{
		URL: "http://editgroup.test/1", Origin: "http://editgroup.test", OriginName: "源",
		Name: "编辑测试书", Author: "作者", Type: model.BookText,
	})
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	shelfOverflow(t, tt, "管理分组")
	click(t, tt, "新建分组")
	fill(t, tt, "分组名称", "待改分组")
	click(t, tt, "保存")
	tt.Frame()
	tt.Advance(4 * time.Second)
	tt.Frame()

	scrollUntilFound := func(label string) {
		t.Helper()
		for i := 0; i < 8; i++ {
			tt.Frame()
			if r, ok := tt.Find(label); ok && r.Center().Y < 720 {
				return
			}
			tt.Scroll(myui.Point{X: 210, Y: 400}, 0, 220)
		}
	}
	scrollUntilFound("编辑分组:待改分组")
	click(t, tt, "编辑分组:待改分组")
	setReplaceField(t, tt, "分组名称", "改名分组")
	click(t, tt, "按作者")
	click(t, tt, "允许刷新目录")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "group edited", func() bool {
		groups, _ := db.BookGroups()
		g := findBookGroup(groups, 1)
		return g != nil && g.GroupName == "改名分组" && g.BookSort == model.BookshelfSortAuthor && !g.EnableRefresh
	})
	if !tt.HasText("排序：按作者") || !tt.HasText("不刷新") || !tt.HasText("改名分组") {
		t.Fatalf("edited group badges missing: %q", tt.Texts())
	}

	scrollUntilFound("上移分组:改名分组")
	click(t, tt, "上移分组:改名分组")
	waitUntil(t, tt, 3*time.Second, "group reordered", func() bool {
		groups, _ := db.BookGroups()
		customIdx, errorIdx := -1, -1
		for i, g := range groups {
			if g.GroupID == 1 {
				customIdx = i
			}
			if g.GroupID == model.BookGroupError {
				errorIdx = i
			}
		}
		return customIdx >= 0 && errorIdx >= 0 && customIdx < errorIdx
	})
	tt.Advance(4 * time.Second)
	tt.Frame()
	click(t, tt, "关闭")
	tt.Frame()
	if !tt.HasText("改名分组") {
		t.Fatalf("renamed group tab missing: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}
