package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func importLocalBookForSearchEdit(t *testing.T, app *App, db *store.Store, name, content string) (*model.Book, []*model.Chapter, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	b, chs, err := local.ImportToStore(db, path)
	if err != nil {
		t.Fatal(err)
	}
	return b, chs, path
}

func openSearchDialogFromReaderMenu(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	app.reader.showMenu.Set(true)
	settle(tt)
	clickMenu(t, tt, "阅读更多选项", "全文搜索")
	waitUntil(t, tt, 3*time.Second, "content search dialog", func() bool {
		return app.contentSearch.open.Peek()
	})
	settle(tt)
}

func openEditDialogFromReaderMenu(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	app.reader.showMenu.Set(true)
	settle(tt)
	clickMenu(t, tt, "阅读更多选项", "编辑内容")
	waitUntil(t, tt, 5*time.Second, "edit dialog loaded", func() bool {
		return app.chapterEdit.open.Peek() && !app.chapterEdit.loading.Peek()
	})
	settle(tt)
}

func typeSearchAndSubmit(t *testing.T, app *App, tt *myui.Tester, q string) {
	t.Helper()
	app.contentSearch.query.Set("")
	settle(tt)
	fill(t, tt, "全书搜索内容", q)
	settle(tt)
	click(t, tt, "搜索")
}

func resultRowLabel(r contentSearchHit) string {
	return r.ChapterTitle + "\n" + r.Before + r.Query + r.After
}

func TestContentSearchMenuJumpNavListAndRestore(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "cs.db"), nil)
	txt := "第一章 灯起\n" +
		strings.Repeat("渡口夜色渐深，雨声落在瓦上。", 8) + "青灯一盏照江心。\n" +
		strings.Repeat("渔舟唱晚归入小巷深处。", 12) + "青灯半盏映孤影。\n" +
		"第二章 灯影\n" + strings.Repeat("江面大雾慢慢散开。", 10) + "青灯依旧立在桥头。\n" +
		"第三章 天明\n" + strings.Repeat("晨光照在青石板上。", 20) + "\n"
	b, _, _ := importLocalBookForSearchEdit(t, app, db, "夜雨.txt", txt)
	stored, err := db.Book(b.URL)
	if err != nil || stored == nil {
		t.Fatalf("stored book: %v", err)
	}
	app.openReaderFromShelf(stored)
	tt := myui.NewTester(app.View, 360, 740)
	t.Cleanup(tt.Close)
	rs := app.reader
	st := app.contentSearch
	waitUntil(t, tt, 5*time.Second, "chapter 0 ready", func() bool {
		return rs.chapterIdx.Peek() == 0 && !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "青灯")
	})
	rs.goToUTF16(7)
	settle(tt)

	openSearchDialogFromReaderMenu(t, app, tt)
	tt.Resize(360, 740)
	typeSearchAndSubmit(t, app, tt, "青灯")
	waitUntil(t, tt, 5*time.Second, "3 search results", func() bool {
		return !st.running.Peek() && len(st.results.Peek()) == 3
	})
	res := st.results.Peek()
	if res[0].ChapterIndex != 0 || res[1].ChapterIndex != 0 || res[2].ChapterIndex != 1 {
		t.Fatalf("unexpected result chapter indices: %+v", res)
	}
	if st.skipped.Peek() != 0 {
		t.Fatalf("local skipped = %d", st.skipped.Peek())
	}

	savedIdx, savedPos := rs.chapterIdx.Peek(), rs.charPos.Peek()
	// Click the second result row in the dialog (same chapter, later match).
	r1 := res[1]
	click(t, tt, resultRowLabel(r1))
	waitUntil(t, tt, 3*time.Second, "jump to result 1", func() bool {
		s0, s1 := st.hlStart.Peek(), st.hlEnd.Peek()
		return st.modeOpen.Peek() && !st.open.Peek() && rs.chapterIdx.Peek() == 0 &&
			s0 == r1.OffsetUTF16 && typeset.TextRange(rs.chapterBody.Peek(), s0, s1) == "青灯"
	})
	if rs.charPos.Peek() != st.hlStart.Peek() {
		t.Fatalf("reader position %d != highlight start %d", rs.charPos.Peek(), st.hlStart.Peek())
	}
	for _, label := range []string{"上一个", "下一个", "结果列表", "菜单", "退出"} {
		if !tt.HasText(label) {
			t.Fatalf("search nav bar missing %q: %q", label, tt.Texts())
		}
	}

	// Next crosses into chapter 2; next again clamps at the last result.
	click(t, tt, "下一个")
	waitUntil(t, tt, 5*time.Second, "next result in chapter 2", func() bool {
		s0, s1 := st.hlStart.Peek(), st.hlEnd.Peek()
		return st.current.Peek() == 2 && rs.chapterIdx.Peek() == 1 &&
			s0 == res[2].OffsetUTF16 && typeset.TextRange(rs.chapterBody.Peek(), s0, s1) == "青灯"
	})
	click(t, tt, "下一个")
	settle(tt)
	if st.current.Peek() != 2 || rs.chapterIdx.Peek() != 1 {
		t.Fatalf("next at end wrapped or moved: cur=%d ch=%d", st.current.Peek(), rs.chapterIdx.Peek())
	}

	// Step back twice to first result (back into chapter 1).
	click(t, tt, "上一个")
	waitUntil(t, tt, 3*time.Second, "prev to index 1", func() bool { return st.current.Peek() == 1 && st.hlStart.Peek() >= 0 })
	click(t, tt, "上一个")
	waitUntil(t, tt, 5*time.Second, "prev back to chapter 1", func() bool {
		return st.current.Peek() == 0 && rs.chapterIdx.Peek() == 0 && st.hlStart.Peek() == res[0].OffsetUTF16
	})
	click(t, tt, "上一个")
	settle(tt)
	if st.current.Peek() != 0 {
		t.Fatalf("prev at start moved: %d", st.current.Peek())
	}

	// Reopen list from bar keeps results without re-running the search.
	searchedBefore := st.searched.Peek()
	click(t, tt, "结果列表")
	waitUntil(t, tt, 3*time.Second, "results list reopened", func() bool { return st.open.Peek() })
	if len(st.results.Peek()) != 3 || st.searched.Peek() != searchedBefore || st.query.Peek() != "青灯" {
		t.Fatalf("reopening list restarted or changed search: n=%d searched=%d", len(st.results.Peek()), st.searched.Peek())
	}
	// Escape closes dialog without cancelling search mode; bar remains.
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	if st.open.Peek() || !st.modeOpen.Peek() {
		t.Fatalf("escape state: open=%v mode=%v", st.open.Peek(), st.modeOpen.Peek())
	}

	// Menu button shows reader menu while keeping search navigation state.
	click(t, tt, "菜单")
	settle(tt)
	if !rs.showMenu.Peek() || !st.modeOpen.Peek() {
		t.Fatalf("menu state: showMenu=%v mode=%v", rs.showMenu.Peek(), st.modeOpen.Peek())
	}
	rs.showMenu.Set(false)
	settle(tt)

	// Exit -> restore prompt -> Yes returns to original position and DB progress.
	click(t, tt, "退出")
	waitUntil(t, tt, 3*time.Second, "restore prompt", func() bool {
		return st.restoreOpen.Peek() && !st.modeOpen.Peek()
	})
	if !tt.HasText("是否恢复到跳转前的阅读进度？") {
		t.Fatalf("restore prompt text missing: %q", tt.Texts())
	}
	click(t, tt, "恢复")
	waitUntil(t, tt, 3*time.Second, "restored position", func() bool {
		return !st.restoreOpen.Peek() && rs.chapterIdx.Peek() == savedIdx && rs.charPos.Peek() == savedPos
	})
	if dbBook, _ := db.Book(b.URL); dbBook == nil || dbBook.DurChapterIndex != savedIdx || dbBook.DurChapterPos != savedPos {
		t.Fatalf("DB progress not restored: %+v", dbBook)
	}

	// Second cycle: reopen dialog via reader overflow (keeps list), jump, exit -> keep current.
	openSearchDialogFromReaderMenu(t, app, tt)
	waitUntil(t, tt, 3*time.Second, "restored results list", func() bool { return len(st.results.Peek()) == 3 })
	click(t, tt, resultRowLabel(res[2]))
	waitUntil(t, tt, 5*time.Second, "second jump to chapter 2", func() bool {
		return rs.chapterIdx.Peek() == 1 && st.hlStart.Peek() == res[2].OffsetUTF16 && !rs.loading.Peek()
	})
	jumpedPos := rs.charPos.Peek()
	click(t, tt, "退出")
	waitUntil(t, tt, 3*time.Second, "second restore prompt", func() bool { return st.restoreOpen.Peek() })
	click(t, tt, "保持当前")
	settle(tt)
	if rs.chapterIdx.Peek() != 1 || rs.charPos.Peek() != jumpedPos || st.restoreOpen.Peek() || st.modeOpen.Peek() {
		t.Fatalf("keep current failed: ch=%d pos=%d prompt=%v mode=%v", rs.chapterIdx.Peek(), rs.charPos.Peek(), st.restoreOpen.Peek(), st.modeOpen.Peek())
	}

	// Back/Esc with bar closed now closes the reader and never asks to restore.
	tt.Resize(800, 700)
	settle(tt)
	assertCleanTester(t, tt)
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "reader closed on back", func() bool {
		return app.screen.Peek() != ScreenReader || !rs.open
	})
	if st.restoreOpen.Peek() {
		t.Fatal("restore prompt appeared after search mode had exited")
	}
}

func TestContentSearchFromSelectionMenuPrefillsAndSearches(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "sel.db"), nil)
	txt := "第一章 选词\n" + strings.Repeat("山色空蒙雨亦奇，渡口无人舟自横。", 6) +
		"渔火点点照归人。\n" + strings.Repeat("远山含黛水含烟，旧事如烟散。", 6) + "\n"
	b, _, _ := importLocalBookForSearchEdit(t, app, db, "选词.txt", txt)
	stored, _ := db.Book(b.URL)
	app.openReaderFromShelf(stored)
	tt := myui.NewTester(app.View, 412, 800)
	t.Cleanup(tt.Close)
	rs := app.reader
	waitUntil(t, tt, 5*time.Second, "local chapter ready", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "渔火点点")
	})
	body := rs.chapterBody.Peek()
	start := typeset.UTF16Len(body[:strings.Index(body, "渔火点点")])
	rs.setSelection(start, start+typeset.UTF16Len("渔火点点"))
	settle(tt)

	clickMenu(t, tt, "更多", "全文搜索")
	st := app.contentSearch
	waitUntil(t, tt, 5*time.Second, "auto search from selection", func() bool {
		return st.open.Peek() && st.started.Peek() && !st.running.Peek() && len(st.results.Peek()) == 1
	})
	if st.query.Peek() != "渔火点点" || rs.sel.active.Peek() {
		t.Fatalf("selection search state: query=%q selActive=%v", st.query.Peek(), rs.sel.active.Peek())
	}
	click(t, tt, resultRowLabel(st.results.Peek()[0]))
	waitUntil(t, tt, 3*time.Second, "selection result highlighted", func() bool {
		return st.modeOpen.Peek() && typeset.TextRange(rs.chapterBody.Peek(), st.hlStart.Peek(), st.hlEnd.Peek()) == "渔火点点"
	})
	assertCleanTester(t, tt)
}

func TestContentSearchOnlineCachedSkippedReplaceAndCancel(t *testing.T) {
	bodies := map[string]string{
		"/c/1": "第一章缓存。青灯常亮，青灯照路。",
		"/c/2": "第二章缓存。孤舟蓑笠翁。",
		"/c/3": "第三章未缓存正文里的秘词灯塔。",
		"/c/4": "第四章未缓存正文里的灯塔。",
	}
	var hits3, hits4 atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/c/3" {
			hits3.Add(1)
		}
		if r.URL.Path == "/c/4" {
			hits4.Add(1)
		}
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, body)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, db, tt := startWith(t, siteSource(srv.URL, "缓存搜索源", false))
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.PreDownloadNum = 0; return p })
	b := &model.Book{URL: srv.URL + "/b", Origin: srv.URL, OriginName: "缓存搜索源", Name: "缓存书"}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	var chs []*model.Chapter
	for i := 1; i <= 4; i++ {
		chs = append(chs, &model.Chapter{BookURL: b.URL, URL: fmt.Sprintf("%s/c/%d", srv.URL, i), Index: i - 1, Title: fmt.Sprintf("第%d章", i)})
	}
	if err := db.ReplaceChapters(b.URL, chs); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(chs[0], bodies["/c/1"]); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(chs[1], bodies["/c/2"]); err != nil {
		t.Fatal(err)
	}
	app.openReaderFromShelf(b)
	rs := app.reader
	st := app.contentSearch
	waitUntil(t, tt, 5*time.Second, "cached ch0 open", func() bool {
		return rs.chapterIdx.Peek() == 0 && !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "青灯常亮")
	})

	openSearchDialogFromReaderMenu(t, app, tt)
	typeSearchAndSubmit(t, app, tt, "青灯")
	waitUntil(t, tt, 5*time.Second, "cached results only", func() bool {
		return !st.running.Peek() && len(st.results.Peek()) == 2
	})
	if st.searched.Peek() != 2 || st.skipped.Peek() != 2 || st.total.Peek() != 2 {
		t.Fatalf("searched=%d total=%d skipped=%d", st.searched.Peek(), st.total.Peek(), st.skipped.Peek())
	}
	if !tt.HasText("2 章未缓存，未搜索") {
		t.Fatalf("uncached chapter notice not on screen: %q", tt.Texts())
	}

	// Replacement rules are off by default even when book uses them, and apply when checked.
	rule := model.NewReplaceRule()
	rule.Name = "青灯改明灯"
	rule.Pattern = "青灯"
	rule.Replacement = "明灯"
	rule.IsRegex = false
	rule.ScopeContent = true
	rule.IsEnabled = true
	if err := db.SaveReplaceRules(rule); err != nil {
		t.Fatal(err)
	}
	b.SetUseReplaceRule(true)
	_ = db.SaveBook(b)
	rs.book.Peek().SetUseReplaceRule(true)

	typeSearchAndSubmit(t, app, tt, "明灯")
	waitUntil(t, tt, 5*time.Second, "replace off finds 0", func() bool {
		return !st.running.Peek() && st.started.Peek() && st.searched.Peek() == 2
	})
	if len(st.results.Peek()) != 0 || !tt.HasText(locales.ContentSearchEmpty()) {
		t.Fatalf("replace off found results: %d", len(st.results.Peek()))
	}
	click(t, tt, "使用替换净化")
	settle(tt)
	if !st.replaceOn.Peek() {
		t.Fatal("checkbox click did not enable replacement")
	}
	typeSearchAndSubmit(t, app, tt, "明灯")
	waitUntil(t, tt, 5*time.Second, "replace on finds 明灯", func() bool {
		return !st.running.Peek() && len(st.results.Peek()) == 2
	})
	for _, h := range st.results.Peek() {
		if h.Query != "明灯" {
			t.Fatalf("hit query %q", h.Query)
		}
	}

	// Uncached keyword from ch3 returns nothing and never downloads ch3 from the site.
	typeSearchAndSubmit(t, app, tt, "灯塔")
	waitUntil(t, tt, 5*time.Second, "uncached keyword not searched", func() bool {
		return !st.running.Peek() && st.searched.Peek() == 2
	})
	if len(st.results.Peek()) != 0 || hits3.Load() != 0 || hits4.Load() != 0 {
		t.Fatalf("uncached chapters searched or fetched: results=%d hits3=%d hits4=%d", len(st.results.Peek()), hits3.Load(), hits4.Load())
	}

	// Stopping mid-run cancels via the UI button and keeps partial results.
	// Seed 300 more cached chapters with long text so the scan spans several hundred ms.
	longPrefix := strings.Repeat("长风破浪会有时，直挂云帆济沧海。", 2200)
	allChs := append([]*model.Chapter{}, chs...)
	for i := 10; i < 310; i++ {
		ch := &model.Chapter{BookURL: b.URL, URL: fmt.Sprintf("%s/c/%d", srv.URL, i), Index: i - 1, Title: fmt.Sprintf("第%d章", i)}
		allChs = append(allChs, ch)
	}
	if err := db.ReplaceChapters(b.URL, allChs); err != nil {
		t.Fatal(err)
	}
	for _, ch := range allChs[4:] {
		if err := db.SaveContent(ch, fmt.Sprintf("孤帆远影碧空尽\n%s", longPrefix)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SaveEditedContent(chs[0], "孤帆远影碧空尽\n"+bodies["/c/1"]); err != nil {
		t.Fatal(err)
	}
	rs.chapters.Set(allChs)
	typeSearchAndSubmit(t, app, tt, "孤帆远影")
	waitUntil(t, tt, 10*time.Second, "first results", func() bool { return len(st.results.Peek()) > 0 })
	stoppedClicked := false
	for i := 0; i < 50; i++ {
		tt.Frame()
		if !st.running.Peek() {
			break
		}
		if err := tt.Click("停止"); err == nil {
			stoppedClicked = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !stoppedClicked {
		t.Fatalf("did not click 停止 while running: running=%v results=%d", st.running.Peek(), len(st.results.Peek()))
	}
	settle(tt)
	if st.running.Peek() || !st.stopped.Peek() || !tt.HasText("已停止") {
		t.Fatalf("stop state: running=%v stopped=%v", st.running.Peek(), st.stopped.Peek())
	}
	if n := len(st.results.Peek()); n == 0 || n >= 302 || st.searched.Peek() >= 302 {
		t.Fatalf("partial results after stop = %d (searched=%d)", n, st.searched.Peek())
	}
	// Background scan must really have halted: once the batch that was already
	// finished has arrived, progress stays frozen, short of the end.
	time.Sleep(150 * time.Millisecond)
	settle(tt)
	frozenSearched, frozenN := st.searched.Peek(), len(st.results.Peek())
	time.Sleep(150 * time.Millisecond)
	settle(tt)
	if st.searched.Peek() != frozenSearched || len(st.results.Peek()) != frozenN || frozenSearched >= 302 {
		t.Fatalf("scan kept running after 停止: searched %d -> %d, results %d -> %d",
			frozenSearched, st.searched.Peek(), frozenN, len(st.results.Peek()))
	}
	assertCleanTester(t, tt)
}

func TestContentSearchNewQueryDropsInFlightOld(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">占位</div></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, db, tt := startWith(t, siteSource(srv.URL, "并发搜索源", false))
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.PreDownloadNum = 0; return p })
	b := &model.Book{URL: srv.URL + "/b", Origin: srv.URL, OriginName: "并发搜索源", Name: "并发书"}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	longText := strings.Repeat("旧词青灯在句首，后面是长段落填充。", 2500)
	var chs []*model.Chapter
	for i := 0; i < 200; i++ {
		ch := &model.Chapter{BookURL: b.URL, URL: fmt.Sprintf("%s/c/%d", srv.URL, i+10), Index: i, Title: fmt.Sprintf("第%d章", i+1)}
		chs = append(chs, ch)
		if err := db.SaveContent(ch, longText); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.ReplaceChapters(b.URL, chs); err != nil {
		t.Fatal(err)
	}
	app.openReaderFromShelf(b)
	rs := app.reader
	waitUntil(t, tt, 5*time.Second, "book open", func() bool { return !rs.loading.Peek() && rs.chapterBody.Peek() != "" })

	st := app.contentSearch
	app.openContentSearch("青灯", true)
	time.Sleep(40 * time.Millisecond)
	// Submit a second query from the dialog while the first scan may still be running.
	app.contentSearch.query.Set("绝不存在的新词")
	settle(tt)
	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "second query finished cleanly", func() bool {
		return !st.running.Peek()
	})
	settle(tt)
	if st.query.Peek() != "绝不存在的新词" || len(st.results.Peek()) != 0 || st.searched.Peek() != 200 {
		t.Fatalf("late posts from old query leaked: q=%q n=%d searched=%d total=%d",
			st.query.Peek(), len(st.results.Peek()), st.searched.Peek(), st.total.Peek())
	}
}

func TestChapterEditOnlineSaveResetFailedAndClickActions(t *testing.T) {
	var bodyText atomic.Value
	var failCh atomic.Bool
	var chHits atomic.Int32
	bodyText.Store("原始段落一。青灯初上。\n原始段落二，江风微凉。")
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/c/1" {
			http.NotFound(w, r)
			return
		}
		chHits.Add(1)
		if failCh.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div id="content">%s</div></body></html>`, strings.ReplaceAll(bodyText.Load().(string), "\n", "<br/>"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, db, tt := startWith(t, siteSource(srv.URL, "章节编辑源", false))
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.PreDownloadNum = 0; return p })
	b := &model.Book{URL: srv.URL + "/b", Origin: srv.URL, OriginName: "章节编辑源", Name: "编辑书"}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	chs := []*model.Chapter{
		{BookURL: b.URL, URL: srv.URL + "/c/1", Index: 0, Title: "第一章 编辑"},
		{BookURL: b.URL, URL: srv.URL + "/c/2", Index: 1, Title: "第二章 后续"},
	}
	if err := db.ReplaceChapters(b.URL, chs); err != nil {
		t.Fatal(err)
	}
	app.openReaderFromShelf(b)
	rs := app.reader
	waitUntil(t, tt, 5*time.Second, "online chapter loaded", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "原始段落二")
	})
	ch0 := rs.chapters.Peek()[0]

	var copied string
	app.cfg.Clipboard = func(s string) { copied = s }

	// Copy all and unsaved-changes confirmation (cancel -> keep editing -> Esc -> discard).
	openEditDialogFromReaderMenu(t, app, tt)
	st := app.chapterEdit
	origEditText := st.text.Peek()
	click(t, tt, "全部复制")
	settle(tt)
	if copied != ch0.Title+"\n"+origEditText || !st.open.Peek() {
		t.Fatalf("copy all: len=%d open=%v", len(copied), st.open.Peek())
	}

	fill(t, tt, "章节正文编辑框", "未保存追加句")
	waitUntil(t, tt, 3*time.Second, "editor dirty", func() bool { return st.dirty() })
	click(t, tt, "取消")
	settle(tt)
	if !st.discardOpen.Peek() || !st.open.Peek() || !tt.HasText("放弃未保存的修改？") {
		t.Fatalf("cancel dirty did not warn: discard=%v open=%v", st.discardOpen.Peek(), st.open.Peek())
	}
	click(t, tt, "继续编辑")
	settle(tt)
	if st.discardOpen.Peek() || !st.open.Peek() || !strings.Contains(st.text.Peek(), "未保存追加句") {
		t.Fatal("keep editing lost text or state")
	}
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	if !st.discardOpen.Peek() || !st.open.Peek() {
		t.Fatalf("Esc on dirty editor did not warn: open=%v discard=%v", st.open.Peek(), st.discardOpen.Peek())
	}
	click(t, tt, "放弃修改")
	waitUntil(t, tt, 3*time.Second, "discard closes editor", func() bool { return !st.open.Peek() })
	if got, ok, _ := db.Content(ch0); !ok || strings.Contains(got, "未保存追加句") {
		t.Fatalf("discarded edit reached store: %q ok=%v", got, ok)
	}
	if strings.Contains(rs.chapterBody.Peek(), "未保存追加句") {
		t.Fatal("discarded edit reached reader body")
	}

	// Save applies to reader in place, stores in DB, keeps position, survives TOC refresh and reopen.
	rs.goToUTF16(6)
	settle(tt)
	openEditDialogFromReaderMenu(t, app, tt)
	hitsBeforeSave := chHits.Load()
	fill(t, tt, "章节正文编辑框", "【用户新增结尾】")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "save closes editor and updates reader", func() bool {
		return !st.open.Peek() && strings.Contains(rs.chapterBody.Peek(), "【用户新增结尾】")
	})
	if chHits.Load() != hitsBeforeSave {
		t.Fatalf("save refetched chapter from network: hits %d -> %d", hitsBeforeSave, chHits.Load())
	}
	if got, ok, _ := db.Content(ch0); !ok || !strings.Contains(got, "【用户新增结尾】") {
		t.Fatalf("edit not in chapter_contents: %q", got)
	}
	if rs.charPos.Peek() != 6 {
		t.Fatalf("position not mapped after append edit: charPos=%d want 6", rs.charPos.Peek())
	}

	// Independent store handle on same file proves persistence on disk.
	db2, err := store.Open(app.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := db2.Content(ch0); !ok || !strings.Contains(got, "【用户新增结尾】") {
		t.Fatalf("persisted edit missing from second store: %q ok=%v", got, ok)
	}
	db2.Close()

	chsAgain, _ := db.Chapters(b.URL)
	if err := db.ReplaceChapters(b.URL, chsAgain); err != nil {
		t.Fatal(err)
	}
	rs.closeReader()
	app.openReaderFromShelf(b)
	waitUntil(t, tt, 5*time.Second, "edited chapter after reopen", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "【用户新增结尾】")
	})

	// Online reset fetches from network again and updates both editor, reader and cache.
	bodyText.Store("网络重新抓取的全新原文。明月照大江。")
	openEditDialogFromReaderMenu(t, app, tt)
	hitsBeforeReset := chHits.Load()
	click(t, tt, "恢复原文")
	waitUntil(t, tt, 5*time.Second, "online reset refetched", func() bool {
		return !st.busy.Peek() && st.err.Peek() == "" &&
			strings.Contains(st.text.Peek(), "明月照大江") && strings.Contains(rs.chapterBody.Peek(), "明月照大江")
	})
	if chHits.Load() <= hitsBeforeReset {
		t.Fatalf("reset did not hit network: hits %d -> %d", hitsBeforeReset, chHits.Load())
	}
	if strings.Contains(rs.chapterBody.Peek(), "【用户新增结尾】") {
		t.Fatal("reset reader still shows edited text")
	}
	if got, _, _ := db.Content(ch0); got != st.initial {
		t.Fatalf("stored online original %q != editor %q", got, st.initial)
	}
	click(t, tt, "取消")
	waitUntil(t, tt, 3*time.Second, "clean close after reset", func() bool { return !st.open.Peek() && !st.discardOpen.Peek() })

	// Failed network reset keeps the user's saved edit in store and editor.
	openEditDialogFromReaderMenu(t, app, tt)
	fill(t, tt, "章节正文编辑框", "第二次编辑保留我")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "second edit saved", func() bool {
		return !st.open.Peek() && strings.Contains(rs.chapterBody.Peek(), "第二次编辑保留我")
	})
	openEditDialogFromReaderMenu(t, app, tt)
	failCh.Store(true)
	click(t, tt, "恢复原文")
	waitUntil(t, tt, 5*time.Second, "failed reset error", func() bool {
		return !st.busy.Peek() && st.err.Peek() != ""
	})
	if !st.open.Peek() || !strings.Contains(st.text.Peek(), "第二次编辑保留我") ||
		!strings.Contains(rs.chapterBody.Peek(), "第二次编辑保留我") {
		t.Fatal("failed reset clobbered user edit")
	}
	if got, _, _ := db.Content(ch0); !strings.Contains(got, "第二次编辑保留我") {
		t.Fatalf("failed reset changed stored edit: %q", got)
	}
	if !tt.HasText("恢复原文失败，已保留当前修改：" + st.err.Peek()[len("恢复原文失败，已保留当前修改："):]) {
		// Just verify the prefix is visible on screen.
		found := false
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, "恢复原文失败，已保留当前修改") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("reset error not visible: %q", tt.Texts())
		}
	}
	failCh.Store(false)
	// Close cleanly via reset to clear dirty flag.
	click(t, tt, "恢复原文")
	waitUntil(t, tt, 5*time.Second, "recovery reset ok", func() bool { return st.err.Peek() == "" && !st.busy.Peek() })
	click(t, tt, "取消")
	waitUntil(t, tt, 3*time.Second, "editor closed", func() bool { return !st.open.Peek() })

	// Tap-zone actions 8 and 11 dispatch to edit and search dialogs.
	rs.runClickAction(clickActionEditContent, 0)
	waitUntil(t, tt, 5*time.Second, "action 8 opens editor", func() bool { return st.open.Peek() && !st.loading.Peek() })
	st.requestClose()
	settle(tt)
	rs.runClickAction(clickActionSearchText, 0)
	waitUntil(t, tt, 3*time.Second, "action 11 opens search", func() bool { return app.contentSearch.open.Peek() })
	tt.Key(0, myui.KeyEscape)
	settle(tt)

	for _, w := range []float32{360, 800} {
		tt.Resize(w, 740)
		settle(tt)
	}
	assertCleanTester(t, tt)
}

func TestChapterEditLocalTXTOverrideKeepsFileAndResetReadsFile(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "ltx.db"), nil)
	origText := "第一章 原文\n原文第一段，春山可望。\n原文第二段，秋水长天。\n第二章 后续\n第二章正文。\n"
	b, _, filePath := importLocalBookForSearchEdit(t, app, db, "本地原稿.txt", origText)
	stored, _ := db.Book(b.URL)
	app.openReaderFromShelf(stored)
	tt := myui.NewTester(app.View, 412, 800)
	t.Cleanup(tt.Close)
	rs := app.reader
	waitUntil(t, tt, 5*time.Second, "local txt loaded", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "春山可望")
	})
	ch0 := rs.chapters.Peek()[0]
	if _, ok, _ := db.Content(ch0); ok {
		t.Fatal("local chapter unexpectedly cached in chapter_contents before edit")
	}

	openEditDialogFromReaderMenu(t, app, tt)
	st := app.chapterEdit
	if strings.TrimSpace(st.text.Peek()) == "" || !strings.Contains(st.text.Peek(), "原文第二段") {
		t.Fatalf("editor raw local text = %q", st.text.Peek())
	}
	fill(t, tt, "章节正文编辑框", "【本地修改末段】")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "local edit shown in reader", func() bool {
		return !st.open.Peek() && strings.Contains(rs.chapterBody.Peek(), "【本地修改末段】")
	})
	if disk, err := os.ReadFile(filePath); err != nil || string(disk) != origText {
		t.Fatalf("user TXT file changed on disk: err=%v content=%q", err, string(disk))
	}
	if got, ok, _ := db.Content(ch0); !ok || !strings.Contains(got, "【本地修改末段】") {
		t.Fatal("local override row missing")
	}

	// Reopen reader: override survives.
	rs.closeReader()
	app.openReaderFromShelf(stored)
	waitUntil(t, tt, 5*time.Second, "local override after reopen", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "【本地修改末段】")
	})

	// Refreshing keeps the edit, and an unshelved book says why it cannot be saved.
	rs.refreshChapter()
	waitUntil(t, tt, 5*time.Second, "refresh keeps the local edit", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "【本地修改末段】")
	})
	rs.inShelf = false
	openEditDialogFromReaderMenu(t, app, tt)
	fill(t, tt, "章节正文编辑框", "未上架")
	click(t, tt, "保存")
	settle(tt)
	if !st.open.Peek() || !tt.HasText("这本书不在书架上，无法保存修改。请先加入书架。") {
		t.Fatalf("unshelved save: open=%v err=%q", st.open.Peek(), st.err.Peek())
	}
	st.discardAndClose()
	settle(tt)
	rs.inShelf = true

	// Reset deletes override and reads original text from file.
	openEditDialogFromReaderMenu(t, app, tt)
	click(t, tt, "恢复原文")
	waitUntil(t, tt, 5*time.Second, "local reset restores file text", func() bool {
		return !st.busy.Peek() && st.err.Peek() == "" &&
			strings.Contains(rs.chapterBody.Peek(), "原文第二段") && !strings.Contains(rs.chapterBody.Peek(), "【本地修改末段】")
	})
	if _, ok, _ := db.Content(ch0); ok {
		t.Fatal("local reset left override row in chapter_contents")
	}
	if disk, _ := os.ReadFile(filePath); string(disk) != origText {
		t.Fatal("user TXT file modified after reset")
	}
}

func TestChapterEditEPUBImageSurvivesEdit(t *testing.T) {
	dir := t.TempDir()
	epubFile := filepath.Join(dir, "插图样书.epub")
	writeImageEPUBForUITest(t, epubFile)

	app, _ := newTestApp(t, filepath.Join(dir, "img.db"), func(_ string, _ []string) ([]string, error) {
		return []string{epubFile}, nil
	})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "EPUB imported", func() bool { return tt.HasText("插图样书") })
	if err := tt.Click("打开书籍:插图样书"); err != nil {
		t.Fatal(err)
	}
	rs := app.reader
	waitUntil(t, tt, 5*time.Second, "EPUB chapter and image laid out", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "正文开头") &&
			layoutImage(rs.currentLayout(), testEPUBImageSrc) != nil
	})

	openEditDialogFromReaderMenu(t, app, tt)
	st := app.chapterEdit
	if !strings.Contains(st.text.Peek(), "<img") {
		t.Fatalf("raw EPUB body in editor lost img markup: %q", st.text.Peek())
	}
	fill(t, tt, "章节正文编辑框", "编辑新加的插图说明段落。")
	click(t, tt, "保存")
	waitUntil(t, tt, 5*time.Second, "EPUB edit saved and image still laid out", func() bool {
		return !st.open.Peek() && strings.Contains(rs.chapterBody.Peek(), "编辑新加的插图说明段落。") &&
			layoutImage(rs.currentLayout(), testEPUBImageSrc) != nil
	})
	assertCleanTester(t, tt)
}
