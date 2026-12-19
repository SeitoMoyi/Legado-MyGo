package ui

import (
	"testing"
	"time"
)

// A chapter read from the cache opens without the loading view, so the title
// above the text and the one in the menu have to follow the chapter.
func TestChapterTitleFollowsCachedChapter(t *testing.T) {
	app, tt := openOnlineReader(t, "")
	rs := app.reader
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = true; return p })
	chs := rs.chapters.Peek()
	for _, ch := range chs[:2] {
		if err := app.cfg.Store.SaveContent(ch, "缓存的正文，雨落在青石板上。"); err != nil {
			t.Fatal(err)
		}
	}
	rs.nextChapter()
	waitUntil(t, tt, 3*time.Second, "chapter 2", func() bool { return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek() })
	settle(tt)
	for _, menu := range []bool{false, true} {
		rs.prevChapter(false)
		settle(tt)
		rs.showMenu.Set(menu)
		settle(tt)
		rs.nextChapter()
		settle(tt)
		if tt.HasText(chs[0].Title) || !tt.HasText(chs[1].Title) {
			t.Errorf("menu %v: the title still names %q, reading %q", menu, chs[0].Title, chs[1].Title)
		}
	}
	assertCleanTester(t, tt)
}

// A long source name must not squeeze out the name of the book.
func TestBookNameBesideLongSourceName(t *testing.T) {
	app, tt := openOnlineReader(t, "")
	app.reader.closeReader()
	b := cloneBook(app.books.Peek()[0])
	b.OriginName = "八轮测试书源名称比较长的一个"
	app.books.Set(append(app.books.Peek()[:0:0], b))
	app.screen.Set(ScreenMain)
	app.tab.Set(TabShelf)
	for _, w := range []float32{1000, 411, 360} {
		tt.Resize(w, 760)
		settle(tt)
		r, ok := tt.Find(b.Name)
		if !ok {
			t.Fatalf("width %v: no book name", w)
		}
		if r.W < 75 {
			t.Errorf("width %v: the name of the book has %v", w, r.W)
		}
	}
}
