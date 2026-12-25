package ui

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func TestReplaceRulesTitlesChineseAndLiveEditInReader(t *testing.T) {
	srv := newLocalNovelServer(t, false)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "reader-replace.db"), nil)
	if _, _, err := app.ImportSourcesJSON(makeTestSourceJSON(srv.URL)); err != nil {
		t.Fatal(err)
	}
	contentRule := &model.ReplaceRule{
		ID: 1, Name: "清理雨落", Pattern: "雨落", Replacement: "雨滴",
		ScopeContent: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000,
	}
	titleRule := &model.ReplaceRule{
		ID: 2, Name: "调整标题", Pattern: "渡口", Replacement: "渡口（净化）",
		ScopeTitle: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000,
	}
	if err := db.SaveReplaceRules(contentRule, titleRule); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	tt := myui.NewTester(app.View, 440, 800)
	t.Cleanup(tt.Close)

	click(t, tt, "底部:搜索")
	setReplaceField(t, tt, "搜索关键词", "江南")
	click(t, tt, "搜索")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool { return tt.HasText("江南夜雨录") })
	click(t, tt, "搜索结果:江南夜雨录")
	waitUntil(t, tt, 5*time.Second, "detail chapters", func() bool { return tt.HasText("共 4 章") })

	// Detail TOC shows the processed display title, while the chapter itself stays raw.
	click(t, tt, "查看完整目录 (4 章)")
	waitUntil(t, tt, 5*time.Second, "detail display title", func() bool {
		return tt.HasText("第一章 渡口（净化）夜雨")
	})
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	waitUntil(t, tt, 2*time.Second, "detail after TOC", func() bool { return tt.HasText("共 4 章") })

	click(t, tt, "加入书架")
	click(t, tt, "开始阅读")
	waitUntil(t, tt, 5*time.Second, "reader processed", func() bool {
		body := app.reader.chapterBody.Peek()
		return !app.reader.loading.Peek() && strings.Contains(body, "雨滴") && !strings.Contains(body, "雨落")
	})
	if got := app.reader.chapterTitlePeek(); got != "第一章 渡口（净化）夜雨" {
		t.Fatalf("reader title = %q", got)
	}
	chapter := app.reader.currentChapter()
	raw, ok, err := db.Content(chapter)
	if err != nil || !ok || !strings.Contains(raw, "雨落") || strings.Contains(raw, "雨滴") {
		t.Fatalf("cached text changed: %q, ok=%v, err=%v", raw, ok, err)
	}
	storedChapter, err := db.Chapter(chapter.BookURL, chapter.Index)
	if err != nil || storedChapter == nil || storedChapter.Title != "第一章 渡口夜雨" {
		t.Fatalf("stored chapter title = %+v, %v", storedChapter, err)
	}

	// The reader TOC uses the same processed display title.
	tt.ClickAt(myui.Point{X: 220, Y: 400})
	tt.Frame()
	click(t, tt, "目录")
	waitUntil(t, tt, 5*time.Second, "reader TOC display title", func() bool {
		return tt.HasText("第一章 渡口（净化）夜雨")
	})
	tt.Key(0, myui.KeyEscape)
	settle(tt)

	// Move to a later page, then ensure reprocessing keeps us near the same place.
	tt.Key(0, myui.KeyRight)
	tt.Frame()
	waitUntil(t, tt, 2*time.Second, "turned page", func() bool { return app.reader.pageIdx.Peek() > 0 })
	beforePage, beforePos := app.reader.pageIdx.Peek(), app.reader.charPos.Peek()

	tt.ClickAt(myui.Point{X: 220, Y: 400})
	tt.Frame()
	click(t, tt, "净化")
	waitUntil(t, tt, 2*time.Second, "content controls", func() bool {
		return tt.HasText("本书使用替换净化") && tt.HasText("查看生效规则 (2)") &&
			tt.HasText("原样") && tt.HasText("繁→简") && tt.HasText("简→繁")
	})

	// Traditional conversion is global and applies before title rules.
	click(t, tt, "简→繁")
	waitUntil(t, tt, 5*time.Second, "traditional conversion", func() bool {
		body := app.reader.chapterBody.Peek()
		return app.prefs.Peek().ChineseConverter == 2 && !app.reader.loading.Peek() &&
			strings.Contains(body, "燈籠") && strings.Contains(app.reader.chapterTitlePeek(), "（净化）")
	})
	if math.Abs(float64(app.reader.charPos.Peek()-beforePos)) > 260 || app.reader.pageIdx.Peek() == 0 {
		t.Fatalf("position jumped: page %d->%d, pos %d->%d", beforePage, app.reader.pageIdx.Peek(), beforePos, app.reader.charPos.Peek())
	}

	// Editing an effective rule while the chapter is open re-processes it from raw cache.
	click(t, tt, "查看生效规则 (2)")
	waitUntil(t, tt, 2*time.Second, "effective rule dialog", func() bool {
		return tt.HasText("生效替换规则") && tt.HasText("本章共 2 条生效规则") && tt.HasText("简繁转换已生效")
	})
	tt.Advance(5 * time.Second) // let the import toast expire off the dialog
	click(t, tt, "编辑生效规则:清理雨落")
	waitUntil(t, tt, 2*time.Second, "effective rule editor", func() bool { return tt.HasText("编辑替换规则") })
	setReplaceField(t, tt, "替换为", "新雨")
	click(t, tt, "保存替换规则")
	waitUntil(t, tt, 5*time.Second, "live reprocess", func() bool {
		body := app.reader.chapterBody.Peek()
		return !app.reader.loading.Peek() && strings.Contains(body, "新雨") && !strings.Contains(body, "雨滴")
	})
	raw, _, _ = db.Content(chapter)
	if !strings.Contains(raw, "雨落") || strings.Contains(raw, "新雨") {
		t.Fatalf("live edit wrote processed text to cache: %q", raw)
	}
	if rule, _ := db.ReplaceRule(1); rule == nil || rule.Replacement != "新雨" {
		t.Fatalf("edited rule not saved: %+v", rule)
	}

	// Per-book replacement switch turns rules off without turning conversion off.
	clickInReaderSettings(t, tt, "本书使用替换净化")
	waitUntil(t, tt, 5*time.Second, "rules off for book", func() bool {
		body := app.reader.chapterBody.Peek()
		book, _ := db.Book(app.reader.book.Peek().URL)
		return book != nil && !book.UseReplaceRule() && !app.reader.loading.Peek() &&
			strings.Contains(body, "雨落") && !strings.Contains(body, "新雨") && strings.Contains(body, "燈籠")
	})
	clickInReaderSettings(t, tt, "本书使用替换净化")
	waitUntil(t, tt, 5*time.Second, "rules back on", func() bool {
		body := app.reader.chapterBody.Peek()
		book, _ := db.Book(app.reader.book.Peek().URL)
		return book != nil && book.UseReplaceRule() && !app.reader.loading.Peek() && strings.Contains(body, "新雨")
	})

	// Saved progress keeps the raw title used to match chapters.
	app.reader.persistProgress()
	book, _ := db.Book(app.reader.book.Peek().URL)
	if book == nil || book.DurChapterTitle != "第一章 渡口夜雨" {
		t.Fatalf("saved progress title = %+v", book)
	}
	assertCleanTester(t, tt)
}

func TestChangingChapterDropsStaleProcessedText(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "stale.db"), nil)
	book := &model.Book{
		URL: "https://example.test/b", Origin: "https://example.test", Name: "慢规则书",
		Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	ch1 := &model.Chapter{BookURL: book.URL, URL: "/c1", Title: "第一章 慢", Index: 0}
	ch2 := &model.Chapter{BookURL: book.URL, URL: "/c2", Title: "第二章 快", Index: 1}
	if err := db.ReplaceChapters(book.URL, []*model.Chapter{ch1, ch2}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(ch1, "慢章节正文甲"); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(ch2, "快章节正文乙"); err != nil {
		t.Fatal(err)
	}
	slow := &model.ReplaceRule{
		ID: 1, Name: "慢规则", Pattern: "(.+)", Replacement: "@js: java.lang.Thread.sleep(result.indexOf('甲')>=0 ? 800 : 100); result",
		ScopeContent: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000,
	}
	if err := db.SaveReplaceRules(slow); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	app.reloadShelf()
	tt := myui.NewTester(app.View, 440, 800)
	t.Cleanup(tt.Close)
	click(t, tt, "打开书籍:慢规则书")
	waitUntil(t, tt, 2*time.Second, "first chapter processing", func() bool {
		return app.reader.chapterIdx.Peek() == 0 && app.reader.loading.Peek()
	})

	// Open the menu while the slow rule is still running and jump straight to chapter 2.
	tt.ClickAt(myui.Point{X: 220, Y: 400})
	tt.Frame()
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "TOC while processing", func() bool { return tt.HasText("章节:第二章 快") })
	click(t, tt, "章节:第二章 快")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		body := app.reader.chapterBody.Peek()
		if app.reader.chapterIdx.Peek() == 1 && !app.reader.loading.Peek() &&
			strings.Contains(body, "快章节正文乙") && !strings.Contains(body, "慢章节正文甲") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	{
		body := app.reader.chapterBody.Peek()
		if app.reader.chapterIdx.Peek() != 1 || app.reader.loading.Peek() ||
			!strings.Contains(body, "快章节正文乙") || strings.Contains(body, "慢章节正文甲") {
			t.Fatalf("second chapter not shown: idx=%d loading=%v body=%q err=%q raw=%q",
				app.reader.chapterIdx.Peek(), app.reader.loading.Peek(), body, app.reader.errMsg.Peek(), app.reader.content.rawBody)
		}
	}
	time.Sleep(900 * time.Millisecond)
	tt.Frame()
	body := app.reader.chapterBody.Peek()
	if app.reader.chapterIdx.Peek() != 1 || !strings.Contains(body, "快章节正文乙") || strings.Contains(body, "慢章节正文甲") {
		t.Fatalf("stale result overwrote chapter 2: idx=%d body=%q", app.reader.chapterIdx.Peek(), body)
	}
	if app.reader.chapterTitlePeek() != "第二章 快" {
		t.Fatalf("stale title = %q", app.reader.chapterTitlePeek())
	}
	assertCleanTester(t, tt)
}

func TestReplaceRuleTimeoutDisablesSavesAndTellsUser(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "timeout.db"), nil)
	book := &model.Book{
		URL: "https://example.test/timeout", Origin: "https://example.test", Name: "超时书",
		Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	chapter := &model.Chapter{BookURL: book.URL, URL: "/c1", Title: "第一章", Index: 0}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(book.URL, []*model.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(chapter, "保持原文"); err != nil {
		t.Fatal(err)
	}
	rule := &model.ReplaceRule{
		ID: 1, Name: "超时规则", Pattern: "(.+)", Replacement: "@js: java.lang.Thread.sleep(200); result",
		ScopeContent: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 10,
	}
	if err := db.SaveReplaceRules(rule); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	app.reloadShelf()
	tt := myui.NewTester(app.View, 440, 800)
	t.Cleanup(tt.Close)
	click(t, tt, "打开书籍:超时书")
	waitUntil(t, tt, 5*time.Second, "timeout handled", func() bool {
		saved, _ := db.ReplaceRule(1)
		return !app.reader.loading.Peek() && saved != nil && !saved.IsEnabled &&
			tt.HasText("超时规则") && tt.HasText("已停用")
	})
	if body := app.reader.chapterBody.Peek(); body != "保持原文" {
		t.Fatalf("timed out rule changed text: %q", body)
	}
	assertCleanTester(t, tt)
}

func TestReplaceControlsFitNarrowScreen(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "narrow-replace.db"), nil)
	book := &model.Book{
		URL: "https://example.test/narrow", Origin: "https://example.test", Name: "窄屏书",
		Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	chapter := &model.Chapter{BookURL: book.URL, URL: "/c1", Title: "第一章", Index: 0}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(book.URL, []*model.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveContent(chapter, "体验雨落灯笼"); err != nil {
		t.Fatal(err)
	}
	rule := &model.ReplaceRule{
		ID: 1, Name: "窄屏规则", Group: "测试分组", Pattern: "雨落", Replacement: "雨滴",
		ScopeContent: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000,
	}
	if err := db.SaveReplaceRules(rule); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	app.reloadShelf()
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "底部:设置")
	click(t, tt, "打开替换净化管理")
	waitUntil(t, tt, 2*time.Second, "narrow management", func() bool { return tt.HasText("窄屏规则") })
	clickMenu(t, tt, "规则操作:窄屏规则", "编辑")
	waitUntil(t, tt, 2*time.Second, "narrow editor", func() bool { return tt.HasText("编辑替换规则") })
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "editor closed", func() bool { return !tt.HasText("编辑替换规则") })
	click(t, tt, "返回设置")
	waitUntil(t, tt, 2*time.Second, "settings again", func() bool { return tt.HasText("阅读与外观") })

	click(t, tt, "底部:书架")
	click(t, tt, "打开书籍:窄屏书")
	waitUntil(t, tt, 3*time.Second, "narrow reader", func() bool {
		return !app.reader.loading.Peek() && strings.Contains(app.reader.chapterBody.Peek(), "雨滴")
	})
	tt.ClickAt(myui.Point{X: 180, Y: 380})
	tt.Frame()
	click(t, tt, "净化")
	waitUntil(t, tt, 2*time.Second, "narrow content settings", func() bool {
		return tt.HasText("本书使用替换净化") && tt.HasText("简→繁")
	})
	click(t, tt, "简→繁")
	waitUntil(t, tt, 3*time.Second, "narrow converter works", func() bool {
		return app.prefs.Peek().ChineseConverter == 2 && !app.reader.loading.Peek() &&
			strings.Contains(app.reader.chapterBody.Peek(), "燈籠")
	})
	assertCleanTester(t, tt)
}

func TestJapaneseChapterStaysAsWrittenWithConversionOn(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "japanese.db"), nil)
	book := &model.Book{
		URL: "https://example.test/ja", Origin: "https://example.test", Name: "青春の追録",
		Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	chapter := &model.Chapter{BookURL: book.URL, URL: "/c1", Title: "後悔", Index: 0}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(book.URL, []*model.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	const text = "違う。俺はそんなにできた人間じゃない。\n「無論」"
	if err := db.SaveContent(chapter, text); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 360, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "打开书籍:青春の追録")
	waitUntil(t, tt, 3*time.Second, "reader", func() bool { return app.reader.chapterBody.Peek() == text })
	tt.ClickAt(myui.Point{X: 180, Y: 380})
	tt.Frame()
	click(t, tt, "净化")
	click(t, tt, "繁→简")
	waitUntil(t, tt, 3*time.Second, "conversion on", func() bool {
		return app.prefs.Peek().ChineseConverter == 1 && !app.reader.loading.Peek()
	})
	settle(tt)
	if body, title := app.reader.chapterBody.Peek(), app.reader.chapterTitlePeek(); body != text || title != "後悔" {
		t.Fatalf("Japanese was converted: %q %q", title, body)
	}
	clickInReaderSettings(t, tt, "查看生效规则 (0)")
	waitUntil(t, tt, 2*time.Second, "rules dialog", func() bool { return tt.HasText("生效替换规则") })
	if tt.HasText("简繁转换已生效") {
		t.Fatal("the dialog says a Japanese chapter is converted")
	}
	assertCleanTester(t, tt)
}

func TestRemapUTF16Position(t *testing.T) {
	if got := remapUTF16Position("abcXYZdef", "abcLONGdef", 6); got != 7 {
		t.Fatalf("middle remap = %d, want 7", got)
	}
	if got := remapUTF16Position("abcXYZdef", "abcLONGdef", 9); got != 10 {
		t.Fatalf("end remap = %d, want 10", got)
	}
	if got := remapUTF16Position("😀abc", "😀xbc", 3); got != 3 {
		t.Fatalf("UTF-16 remap = %d, want 3", got)
	}
}

// clickInReaderSettings scrolls the reader's settings sheet until label can be
// clicked: on a small window the sheet does not show all its controls at once.
func clickInReaderSettings(t *testing.T, tt *myui.Tester, label string) {
	t.Helper()
	tt.Frame()
	var err error
	for range 30 {
		if err = tt.Click(label); err == nil {
			return
		}
		tt.Scroll(myui.Point{X: 30, Y: 560}, 0, 60)
		tt.Frame()
	}
	t.Fatalf("click %q in the reader settings: %v", label, err)
}
