package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// A phone keyboard keeps the word being typed open. Tapping a button must use
// it, and tapping the text box must not close the keyboard.
func TestTappedButtonKeepsUnfinishedWord(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "word.db"), nil)
	b, _, _ := importLocalBookForSearchEdit(t, app, db, "词.txt", "第一章 原文\n原文第一段，春山可望。\n原文第二段，秋水长天。\n")
	tt := myui.NewTester(app.View, 412, 800)
	t.Cleanup(tt.Close)
	c := app.uiCtx
	tap := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q among %q", label, tt.Texts())
		}
		tt.FingerDown(r.Center())
		tt.Advance(60 * time.Millisecond)
		tt.FingerUp(r.Center())
		settle(tt)
	}

	// In a dialog.
	stored, _ := db.Book(b.URL)
	app.openReaderFromShelf(stored)
	rs, st := app.reader, app.chapterEdit
	waitUntil(t, tt, 5*time.Second, "book opens", func() bool { return strings.Contains(rs.chapterBody.Peek(), "春山可望") })
	openEditDialogFromReaderMenu(t, app, tt)
	tap("章节正文编辑框")
	tt.Compose("wor", 3)
	tap("章节正文编辑框")
	if !c.FocusTakesText() {
		t.Fatal("a tap on the text box took the keyboard away")
	}
	tt.Compose("word", 4)
	tap("保存")
	waitUntil(t, tt, 5*time.Second, "edit shows", func() bool { return !st.open.Peek() && strings.Contains(rs.chapterBody.Peek(), "word") })

	// On a page.
	rs.closeReader()
	settle(tt)
	tap("底部:搜索")
	tap("搜索关键词")
	tt.Compose("title", 5)
	tap("搜索")
	if got := app.searchQuery.Peek(); got != "title" {
		t.Fatalf("search looked for %q", got)
	}

	// With no word open, a tap elsewhere puts the keyboard away as well,
	// without the system's text menu.
	tap("搜索关键词")
	if !c.FocusTakesText() {
		t.Fatal("the text box did not take the focus")
	}
	tap("搜索")
	if menu, _ := tt.EditMenu(); c.FocusTakesText() || len(menu) != 0 {
		t.Fatalf("keyboard still up %v, text menu %q", c.FocusTakesText(), menu)
	}
}

// The Search key of a phone keyboard comes with the word still open. The Tester
// keeps such a key for the input method, so this hands it to the text box.
func TestKeyboardActionKeyUsesUnfinishedWord(t *testing.T) {
	defer func(was bool) { phoneKeyboard = was }(phoneKeyboard)
	phoneKeyboard = true
	text, sent := myui.NewSignal("old "), ""
	var c *myui.Context
	var field *myui.TextInputElement
	tt := myui.NewTester(func() {
		c = myui.Current()
		field = textInput(text).OnSubmit(func() { sent = text.Peek() })
		field.Label("field")
	}, 400, 200)
	t.Cleanup(tt.Close)
	if err := tt.Focus("field"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, myui.KeyEnd)
	tt.Compose("title", 5)
	observeField(c, field.Element, field.Composing, myui.InputEvent{Kind: myui.InputKeyDown, Key: myui.KeyEnter})
	tt.Key(0, myui.KeyEnter)
	if sent != "old title" {
		t.Fatalf("submitted %q", sent)
	}
	tt.Type("!")
	if got := text.Peek(); got != "old title!" {
		t.Fatalf("typing on gives %q: the caret moved", got)
	}
}
