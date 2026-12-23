package ui

import (
	"image"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// Readings are drawn above their characters in both reading modes, and are not
// part of the text that is copied, looked up and bookmarked.
func TestReadingsAreDrawnAboveTheText(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "ruby.db"), nil)
	book := &model.Book{
		URL: "https://example.test/ruby", Origin: "https://example.test", Name: "ふりがな",
		Author: "作者", Type: model.BookText, CanUpdate: true,
	}
	chapter := &model.Chapter{BookURL: book.URL, URL: "/c1", Title: "一", Index: 0}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceChapters(book.URL, []*model.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	raw := "最初の行。\n「ねえ" + text.MarkRuby("凪", "なぎ") + text.MarkRuby("都", "と") + "。あなたは知ってる？」\n最後の行。"
	if err := db.SaveContent(chapter, raw); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)
	click(t, tt, "打开书籍:ふりがな")
	const want = "最初の行。\n「ねえ凪都。あなたは知ってる？」\n最後の行。"
	waitUntil(t, tt, 3*time.Second, "reader", func() bool { return app.reader.chapterBody.Peek() == want })
	settle(tt)

	// inked counts the pixels of a reading that differ from the background.
	inked := func(m typeset.RubyMark, x, y float32) int {
		img := tt.Image()
		box := image.Rect(int(x+m.X), int(y+m.Y), int(x+m.X+m.Layout.Width), int(y+m.Y+m.Layout.Height)).Intersect(img.Bounds())
		bg, n := img.RGBAAt(2, img.Bounds().Dy()/2), 0
		for py := box.Min.Y; py < box.Max.Y; py++ {
			for px := box.Min.X; px < box.Max.X; px++ {
				if img.RGBAAt(px, py) != bg {
					n++
				}
			}
		}
		return n
	}
	check := func(mode string, lines []typeset.Line, x, y float32) {
		t.Helper()
		drawn := ""
		for _, l := range lines {
			for _, m := range l.Ruby {
				drawn += string(m.Layout.Runes) + " "
				if n := inked(m, x, y+l.Y); n < 10 {
					t.Errorf("%s: reading %q left %d pixels", mode, string(m.Layout.Runes), n)
				}
			}
		}
		if strings.TrimSpace(drawn) != "なぎ と" {
			t.Errorf("%s: readings = %q", mode, drawn)
		}
	}
	prefs := app.prefs.Peek()
	check("pages", app.reader.currentLayout().Pages[0].Lines, prefs.MarginX, prefs.MarginY+26)

	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = true; return p })
	settle(tt)
	area, ok := tt.Find("滚动内容区")
	if !ok {
		t.Fatal("no scroll area")
	}
	check("scroll", app.reader.currentLayout().ScrollLines, area.X, area.Y)
	assertCleanTester(t, tt)
}
