package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/core/model"
)

func TestBookmarkFromReaderMenuAndSelection(t *testing.T) {
	app, tt := openDesktopReader(t)
	// Reader menu at the current position.
	tt.ClickAt(tapPointForZone(clickZoneCenter, 1040, 740))
	settle(tt)
	click(t, tt, "阅读更多选项")
	click(t, tt, "添加书签")
	waitUntil(t, tt, 2*time.Second, "new bookmark dialog", func() bool { return tt.HasText("新建书签") })
	setReplaceField(t, tt, "书签备注", "菜单书签")
	click(t, tt, "保存")
	book := app.reader.book.Peek()
	waitUntil(t, tt, 3*time.Second, "bookmark saved", func() bool {
		list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		return len(list) == 1 && !app.bookmarks.dialogOpen.Peek()
	})
	list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
	if list[0].Content != "菜单书签" || strings.TrimSpace(list[0].BookText) == "" || list[0].ChapterIndex != 0 {
		t.Fatalf("menu bookmark = %+v", list[0])
	}

	// A bookmark from selected text keeps the exact selected range.
	p, _ := charPoint(t, app, 0, 4, false)
	longPressAt(tt, p, false)
	selected := app.reader.selectionText()
	selectedPos := app.reader.sel.start.Peek()
	click(t, tt, "为选中文字添加书签")
	waitUntil(t, tt, 2*time.Second, "selection bookmark dialog", func() bool { return tt.HasText("新建书签") })
	setReplaceField(t, tt, "书签备注", "选词书签")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "second bookmark saved", func() bool {
		l, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		return len(l) == 2 && !app.bookmarks.dialogOpen.Peek()
	})
	list, _ = app.cfg.Store.BookmarksFor(book.Name, book.Author)
	found := false
	for _, bm := range list {
		if bm.Content == "选词书签" {
			found = true
			if bm.BookText != selected || bm.ChapterPos != selectedPos {
				t.Errorf("selection bookmark text=%q pos=%d, want %q at %d", bm.BookText, bm.ChapterPos, selected, selectedPos)
			}
		}
	}
	if !found {
		t.Fatalf("selection bookmark missing: %+v", list)
	}
	assertCleanTester(t, tt)
}

func TestTocBookmarkTabJumpsAfterRulesMoveText(t *testing.T) {
	app, tt := openScrollReader(t)
	rs := app.reader
	book := rs.book.Peek()
	// Move down so the bookmark quotes a distinctive visible passage.
	tt.SendScroll(myui.Point{X: 206, Y: 410}, myui.ScrollEvent{DY: 600, Precise: true})
	settle(tt)
	waitUntil(t, tt, 2*time.Second, "scrolled chapter", func() bool { return rs.charPos.Peek() > 0 })

	tt.ClickAt(tapPointForZone(clickZoneCenter, 412, 820))
	settle(tt)
	click(t, tt, "阅读更多选项")
	click(t, tt, "添加书签")
	waitUntil(t, tt, 2*time.Second, "bookmark dialog", func() bool { return tt.HasText("新建书签") })
	setReplaceField(t, tt, "书签备注", "位置书签")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "bookmark stored", func() bool {
		l, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		return len(l) == 1 && !app.bookmarks.dialogOpen.Peek()
	})
	list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
	bm := list[0]

	// A replacement inserts two characters before the quoted text, moving it.
	rule := model.NewReplaceRule()
	rule.Name = "插入标记"
	rule.Pattern = "山路"
	rule.Replacement = "【山路】"
	rule.IsRegex = false
	rule.ScopeContent = true
	if err := app.cfg.Store.SaveReplaceRules(rule); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	rs.reprocessCurrent()
	waitUntil(t, tt, 3*time.Second, "reprocessed chapter", func() bool {
		return !rs.loading.Peek() && strings.Contains(rs.chapterBody.Peek(), "【山路】")
	})
	body := rs.chapterBody.Peek()
	foundPos := resolveBookmarkPos(body, bm.BookText, bm.ChapterPos)
	if foundPos == bm.ChapterPos {
		t.Fatalf("replacement did not move quoted text: pos still %d", foundPos)
	}

	// Move to the second chapter, then jump back through the TOC bookmark list.
	rs.loadChapter(1, 0, false)
	waitUntil(t, tt, 3*time.Second, "second chapter", func() bool {
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek()
	})
	settle(tt)
	tt.ClickAt(tapPointForZone(clickZoneCenter, 412, 820))
	settle(tt)
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "toc open", func() bool {
		return app.reader.showTOC.Peek() && tt.HasText("书签") && tt.HasText("搜索章节名")
	})
	click(t, tt, "书签")
	waitUntil(t, tt, 3*time.Second, "bookmark listed", func() bool { return tt.HasText("位置书签") })
	// Search inside the book's bookmarks.
	setReplaceField(t, tt, "搜索本书书签", "位置")
	waitUntil(t, tt, 2*time.Second, "bookmark search", func() bool { return tt.HasText("位置书签") })
	// Tap the bookmark row to jump.
	click(t, tt, "位置书签")
	waitUntil(t, tt, 5*time.Second, "jumped bookmark", func() bool {
		return rs.chapterIdx.Peek() == 0 && !rs.loading.Peek() && rs.charPos.Peek() == foundPos
	})
	if rs.showTOC.Peek() {
		t.Fatal("TOC stayed open after bookmark jump")
	}
	assertCleanTester(t, tt)
}

func TestTocBookmarkEditAndDelete(t *testing.T) {
	app, tt := openScrollReader(t)
	book := app.reader.book.Peek()
	b1 := model.NewBookmark(book.Name, book.Author, 0, 10, "第一章 起", "山路蜿蜒")
	b1.Content = "旧备注"
	b2 := model.NewBookmark(book.Name, book.Author, 1, 20, "第二章 承", "雾气从谷底漫起")
	b2.Content = "另一条"
	if err := app.cfg.Store.SaveBookmark(b1); err != nil {
		t.Fatal(err)
	}
	if err := app.cfg.Store.SaveBookmark(b2); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "toc", func() bool {
		return app.reader.showTOC.Peek() && tt.HasText("书签") && tt.HasText("搜索章节名")
	})
	click(t, tt, "书签")
	waitUntil(t, tt, 3*time.Second, "bookmarks shown", func() bool { return tt.HasText("旧备注") && tt.HasText("另一条") })

	setReplaceField(t, tt, "搜索本书书签", "雾气")
	waitUntil(t, tt, 2*time.Second, "filtered bookmarks", func() bool {
		return tt.HasText("另一条") && !tt.HasText("旧备注")
	})
	click(t, tt, "编辑书签:第二章 承")
	waitUntil(t, tt, 2*time.Second, "edit dialog", func() bool { return tt.HasText("编辑书签") })
	setReplaceField(t, tt, "书签备注", "改过的备注")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "edited note", func() bool {
		list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		for _, bm := range list {
			if bm.Time == b2.Time {
				return bm.Content == "改过的备注"
			}
		}
		return false
	})
	waitUntil(t, tt, 2*time.Second, "reloaded list", func() bool { return tt.HasText("改过的备注") })
	click(t, tt, "编辑书签:第二章 承")
	waitUntil(t, tt, 2*time.Second, "edit dialog again", func() bool { return tt.HasText("编辑书签") })
	click(t, tt, "删除这个书签")
	waitUntil(t, tt, 3*time.Second, "bookmark deleted", func() bool {
		list, _ := app.cfg.Store.BookmarksFor(book.Name, book.Author)
		return len(list) == 1 && list[0].Time == b1.Time
	})
	assertCleanTester(t, tt)
}

func TestAllBookmarksGroupSearchExportAndOpen(t *testing.T) {
	app, tt := openScrollReader(t)
	book := app.reader.book.Peek()
	// Leave the reader to reach Settings.
	tt.Key(0, myui.KeyEscape)
	settle(tt)
	if app.screen.Peek() != ScreenMain {
		t.Fatalf("reader did not close: screen=%v", app.screen.Peek())
	}
	// Add a second book and bookmarks from both, outside this book's shelf state.
	other := &model.Book{URL: "/tmp/另一本.txt", Origin: model.LocalOrigin, Name: "另一本", Author: "乙作者", Type: model.BookText}
	if err := app.cfg.Store.SaveBook(other); err != nil {
		t.Fatal(err)
	}
	bm1 := model.NewBookmark(book.Name, book.Author, 0, 25, "第一章 起", "山路蜿蜒而上")
	bm1.Content = "起点备注"
	bm2 := model.NewBookmark("另一本", "乙作者", 0, 5, "楔子", "关键内容")
	bm2.Content = "关键字备注"
	bm3 := model.NewBookmark("不存在", "无名", 0, 0, "序", "没有这本书")
	for _, bm := range []*model.Bookmark{bm1, bm2, bm3} {
		if err := app.cfg.Store.SaveBookmark(bm); err != nil {
			t.Fatal(err)
		}
	}
	// Open Settings -> All bookmarks.
	click(t, tt, "底部:设置")
	settle(tt)
	click(t, tt, "打开全部书签")
	waitUntil(t, tt, 3*time.Second, "all bookmarks", func() bool {
		return tt.HasText("另一本(乙作者)") && tt.HasText(book.Name+"("+book.Author+")") && tt.HasText("不存在(无名)")
	})
	// Search across books.
	setReplaceField(t, tt, "搜索全部书签", "关键字")
	waitUntil(t, tt, 2*time.Second, "search all bookmarks", func() bool {
		return tt.HasText("关键字备注") && !tt.HasText("起点备注")
	})
	// Export JSON and Markdown.
	type export struct {
		name string
		data []byte
	}
	saved := make(chan export, 1)
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		saved <- export{name, data}
		return "/tmp/" + name, nil
	}
	nextExport := func(ext string) []byte {
		t.Helper()
		select {
		case e := <-saved:
			if !strings.HasSuffix(e.name, ext) {
				t.Fatalf("exported %q, want %s", e.name, ext)
			}
			return e.data
		case <-time.After(2 * time.Second):
			t.Fatalf("no %s export", ext)
		}
		return nil
	}
	setReplaceField(t, tt, "搜索全部书签", "")
	waitUntil(t, tt, 2*time.Second, "all restored", func() bool { return tt.HasText("起点备注") })
	clickMenu(t, tt, "导出书签", "导出 JSON")
	savedData := nextExport(".json")
	var arr []map[string]any
	if err := json.Unmarshal(savedData, &arr); err != nil {
		t.Fatalf("exported JSON: %v (%s)", err, savedData)
	}
	if len(arr) != 3 {
		t.Fatalf("exported %d bookmarks: %s", len(arr), savedData)
	}
	for _, key := range []string{"time", "bookName", "bookAuthor", "chapterIndex", "chapterPos", "chapterName", "bookText", "content"} {
		if _, ok := arr[0][key]; !ok {
			t.Errorf("exported JSON missing %q: %v", key, arr[0])
		}
	}
	clickMenu(t, tt, "导出书签", "导出 Markdown")
	md := string(nextExport(".md"))
	if !strings.Contains(md, "## 另一本 乙作者") || !strings.Contains(md, "#### 楔子") || !strings.Contains(md, "###### 原文\n 关键内容") || !strings.Contains(md, "###### 摘要\n 关键字备注") {
		t.Fatalf("markdown export = %q", md)
	}

	// Tapping a bookmark of a book not on the shelf tells the user.
	click(t, tt, "没有这本书")
	waitUntil(t, tt, 2*time.Second, "not on shelf toast", func() bool { return tt.HasText("书架上没有这本书：不存在") })

	// Tapping a bookmark of a shelf book opens it at the place.
	// first clear search (already empty) and click the bookmark text.
	bm1.BookText = "山路蜿蜒而上"
	click(t, tt, "起点备注")
	waitUntil(t, tt, 5*time.Second, "opened bookmark reader", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.chapterIdx.Peek() == bm1.ChapterIndex &&
			!app.reader.loading.Peek() && app.reader.charPos.Peek() == resolveBookmarkPos(app.reader.chapterBody.Peek(), bm1.BookText, bm1.ChapterPos)
	})
	assertCleanTester(t, tt)
}

func TestResolveBookmarkPosFindsQuotedTextAfterRulesChange(t *testing.T) {
	after := "新增开头。第一段内容。\n渡口见，别带旁人。\n第三段内容。"
	oldPos := typeset.UTF16Len("第一段内容。\n")
	got := resolveBookmarkPos(after, "渡口见，别带旁人。", oldPos)
	want := typeset.UTF16Len("新增开头。第一段内容。\n")
	if got != want {
		t.Fatalf("resolved pos = %d, want %d", got, want)
	}
	if got := resolveBookmarkPos(after, "", oldPos); got != oldPos {
		t.Fatalf("empty quote changed pos to %d", got)
	}
	// The nearest of repeated quotes wins.
	body := "开头甲乙。重复句。中间。重复句。结尾。"
	second := strings.Index(body, "重复句。") + strings.Index(body[strings.Index(body, "重复句。")+1:], "重复句。") + 1
	pos := typeset.UTF16Len(body[:second])
	if got := resolveBookmarkPos(body, "重复句。", pos); got != pos {
		t.Fatalf("nearest repeated quote = %d, want %d", got, pos)
	}
}

func TestBackClosesTheBookmarkDialogBeforeTheReader(t *testing.T) {
	for _, key := range []myui.Key{myui.KeyEscape, myui.KeyBack} {
		app, tt := openDesktopReader(t)
		app.openBookmarkEditorAt(0, "")
		settle(tt)
		tt.Key(0, myui.KeyEscape)
		settle(tt)
		if app.bookmarks.dialogOpen.Peek() || app.screen.Peek() != ScreenReader {
			t.Fatalf("escape: dialog open %v, screen %v", app.bookmarks.dialogOpen.Peek(), app.screen.Peek())
		}
		tt.Key(0, key)
		settle(tt)
		if app.screen.Peek() == ScreenReader {
			t.Fatalf("key %v did not leave the reader", key)
		}
	}
}

func TestBookmarkOfAMissingChapterStaysPut(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	at := rs.chapterIdx.Peek()
	rs.jumpToBookmark(model.NewBookmark("书", "", 9999, 0, "没了", "没了"))
	waitUntil(t, tt, 2*time.Second, "missing chapter notice", func() bool { return tt.HasText("目录里已经没有这个书签的章节") })
	if rs.pendingBookmark != nil || rs.chapterIdx.Peek() != at {
		t.Fatalf("pending %+v, chapter %d", rs.pendingBookmark, rs.chapterIdx.Peek())
	}
}
