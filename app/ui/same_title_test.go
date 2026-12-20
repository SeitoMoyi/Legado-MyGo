package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

func openSameTitleSettings(t *testing.T, tt *myui.Tester) {
	t.Helper()
	tt.ClickAt(myui.Point{X: 220, Y: 400})
	tt.Frame()
	click(t, tt, "排版设置")
	waitUntil(t, tt, 2*time.Second, "same title control", func() bool {
		return tt.HasText("切换移除重复标题")
	})
}

func TestSameTitleToggleOnlineBook(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "same-title-online.db"), nil)
	book := &model.Book{
		URL: "https://example.test/same-title", Origin: "https://example.test", Name: "重复标题书",
		Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	chapter := &model.Chapter{BookURL: book.URL, URL: "/c1", Title: "第一章 雨夜", Index: 0}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(book.URL, []*model.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	raw := "第一章 雨夜\n正文第一段。"
	if err := db.SaveContent(chapter, raw); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 440, 800)
	t.Cleanup(tt.Close)

	click(t, tt, "打开书籍:重复标题书")
	waitUntil(t, tt, 3*time.Second, "title removed", func() bool {
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == "正文第一段。" &&
			app.reader.sameTitleRemoved.Peek() && !app.reader.sameTitleDisabled.Peek()
	})

	openSameTitleSettings(t, tt)
	waitUntil(t, tt, 2*time.Second, "removed label", func() bool { return tt.HasText("移除重复标题：已移除") })

	clickInReaderSettings(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "title restored", func() bool {
		lay := app.reader.currentLayout()
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == raw &&
			!app.reader.sameTitleRemoved.Peek() && app.reader.sameTitleDisabled.Peek() &&
			tt.HasText("移除重复标题：已保留") &&
			lay != nil && strings.HasPrefix(lay.Body, "第一章 雨夜\n")
	})
	if disabled, err := db.SameTitleDisabled(book.URL, chapter.URL); err != nil || !disabled {
		t.Fatalf("stored disabled = %v, %v; want true", disabled, err)
	}

	// Reloading the chapter reads the setting back from SQLite.
	app.reader.loadChapter(0, 0, false)
	waitUntil(t, tt, 3*time.Second, "kept after reload", func() bool {
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == raw &&
			app.reader.sameTitleDisabled.Peek() && tt.HasText("移除重复标题：已保留")
	})

	clickInReaderSettings(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "title removed again", func() bool {
		lay := app.reader.currentLayout()
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == "正文第一段。" &&
			app.reader.sameTitleRemoved.Peek() && !app.reader.sameTitleDisabled.Peek() &&
			tt.HasText("移除重复标题：已移除") &&
			lay != nil && !strings.Contains(lay.Body, "第一章 雨夜")
	})
	if disabled, err := db.SameTitleDisabled(book.URL, chapter.URL); err != nil || disabled {
		t.Fatalf("stored disabled = %v, %v; want false", disabled, err)
	}
	assertCleanTester(t, tt)
}

func TestSameTitleToggleLocalBook(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "本地标题书.txt")
	if err := os.WriteFile(path, []byte("第一章 开头\n本地正文内容。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "same-title-local.db"), nil)
	tt := myui.NewTester(app.View, 440, 800)
	t.Cleanup(tt.Close)

	app.ImportLocalFiles([]string{path})
	waitUntil(t, tt, 3*time.Second, "local imported", func() bool { return len(app.books.Peek()) == 1 })
	click(t, tt, "打开书籍:本地标题书")
	waitUntil(t, tt, 3*time.Second, "local title removed", func() bool {
		body := app.reader.chapterBody.Peek()
		return !app.reader.loading.Peek() && body == "本地正文内容。" &&
			app.reader.sameTitleRemoved.Peek() && !app.reader.sameTitleDisabled.Peek()
	})
	book := app.reader.book.Peek()
	chapter := app.reader.currentChapter()
	raw := "第一章 开头\n本地正文内容。"

	openSameTitleSettings(t, tt)
	waitUntil(t, tt, 2*time.Second, "removed label", func() bool { return tt.HasText("移除重复标题：已移除") })

	clickInReaderSettings(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "local title restored", func() bool {
		lay := app.reader.currentLayout()
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == raw &&
			!app.reader.sameTitleRemoved.Peek() && app.reader.sameTitleDisabled.Peek() &&
			tt.HasText("移除重复标题：已保留") &&
			lay != nil && strings.HasPrefix(lay.Body, "第一章 开头\n")
	})
	if disabled, err := db.SameTitleDisabled(book.URL, chapter.URL); err != nil || !disabled {
		t.Fatalf("stored disabled = %v, %v; want true", disabled, err)
	}

	app.reader.loadChapter(0, 0, false)
	waitUntil(t, tt, 3*time.Second, "local kept after reload", func() bool {
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == raw &&
			app.reader.sameTitleDisabled.Peek() && tt.HasText("移除重复标题：已保留")
	})

	clickInReaderSettings(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "local title removed again", func() bool {
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == "本地正文内容。" &&
			app.reader.sameTitleRemoved.Peek() && !app.reader.sameTitleDisabled.Peek() &&
			tt.HasText("移除重复标题：已移除")
	})
	if disabled, err := db.SameTitleDisabled(book.URL, chapter.URL); err != nil || disabled {
		t.Fatalf("stored disabled = %v, %v; want false", disabled, err)
	}
	assertCleanTester(t, tt)
}

func TestSameTitleToggleUnshelvedBookUsesMemory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "未上架书.txt")
	if err := os.WriteFile(path, []byte("第一章 开场\n未上架正文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	book, chs, err := local.Import(path)
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newTestApp(t, filepath.Join(dir, "same-title-unshelved.db"), nil)
	tt := myui.NewTester(app.View, 440, 800)
	t.Cleanup(tt.Close)

	app.openReader(book, chs, 0, 0, false)
	waitUntil(t, tt, 3*time.Second, "unshelved title removed", func() bool {
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == "未上架正文。" &&
			app.reader.sameTitleRemoved.Peek() && !app.reader.sameTitleDisabled.Peek()
	})

	openSameTitleSettings(t, tt)
	clickInReaderSettings(t, tt, "切换移除重复标题")
	waitUntil(t, tt, 3*time.Second, "unshelved title restored", func() bool {
		return !app.reader.loading.Peek() && app.reader.chapterBody.Peek() == "第一章 开场\n未上架正文。" &&
			app.reader.sameTitleDisabled.Peek() && !app.reader.sameTitleRemoved.Peek() &&
			tt.HasText("移除重复标题：已保留")
	})
	assertCleanTester(t, tt)
}
