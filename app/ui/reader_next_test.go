package ui

import (
	"bytes"
	"context"
	"image"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// openAtChapterEnd opens the first chapter's last spread, and returns pictures
// of it and of the next chapter's first spread.
func openAtChapterEnd(t *testing.T, prefsFn func(*ReaderPrefs), w, h float32) (app *App, tt *myui.Tester, last, first *image.RGBA) {
	t.Helper()
	app, tt = openLayoutReader(t, prefsFn, w, h, nil)
	rs := app.reader
	tt.Advance(5 * time.Second) // the import message goes away
	rs.loadChapter(1, 0, false)
	waitUntil(t, tt, 5*time.Second, "second chapter", func() bool { return !rs.loading.Peek() })
	settle(tt)
	first = tt.Image()
	rs.loadChapter(0, 0, true)
	waitUntil(t, tt, 5*time.Second, "end of the first chapter", func() bool {
		return !rs.loading.Peek() && rs.pageIdx.Peek() > 0
	})
	settle(tt)
	return app, tt, tt.Image(), first
}

func sameRows(a, b *image.RGBA, y0, y1 int) bool {
	return bytes.Equal(a.Pix[y0*a.Stride:y1*a.Stride], b.Pix[y0*b.Stride:y1*b.Stride])
}

// At the end of a chapter the sweep uncovers the next chapter's first page, and
// that page is then the one being read.
func TestAutoReadSweepUncoversNextChapter(t *testing.T) {
	for _, c := range []struct {
		name string
		w, h float32
		fn   func(*ReaderPrefs)
	}{
		{"single", 420, 820, nil},
		{"double", 1000, 700, func(p *ReaderPrefs) { p.DoublePage = "1" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			app, tt, last, first := openAtChapterEnd(t, func(p *ReaderPrefs) {
				p.AutoReadSpeed = 10
				if c.fn != nil {
					c.fn(p)
				}
			}, c.w, c.h)
			rs := app.reader
			rs.startAutoRead()
			rs.hideAutoPanel()
			waitUntil(t, tt, 5*time.Second, "next chapter ready", func() bool { return rs.shownNextChapter() != nil })
			for rs.auto.progress.Peek() < 0.4 {
				tt.Advance(100 * time.Millisecond)
			}
			got := tt.Image()
			size := got.Bounds().Size()
			line, foot := int(rs.auto.progress.Peek()*float64(size.Y)), size.Y*24/25
			if sameRows(last, first, 0, line-3) {
				t.Fatal("the two pages look the same, so the test shows nothing")
			}
			if !sameRows(got, first, 0, line-3) {
				t.Error("above the line is not the next chapter's first page")
			}
			if !sameRows(got, last, line+4, foot) {
				t.Error("below the line is not the last page")
			}

			for i := 0; rs.chapterIdx.Peek() == 0; i++ {
				if i > 2000 {
					t.Fatal("the next chapter never opened")
				}
				tt.Advance(autoReadTick)
			}
			if rs.loading.Peek() || rs.pageIdx.Peek() != 0 || rs.auto.progress.Peek() > 0.05 {
				t.Fatalf("loading %v, page %d, progress %.2f", rs.loading.Peek(), rs.pageIdx.Peek(), rs.auto.progress.Peek())
			}
			if got := tt.Image(); !sameRows(got, first, size.Y/10, foot) {
				t.Error("the next chapter did not open at the page uncovered")
			}
			if !rs.auto.running.Peek() {
				t.Error("auto reading stopped")
			}
			assertCleanTester(t, tt)
		})
	}
}

// A next chapter that is slow to come holds the last page without a line over
// it; one that failed lets the page's time run out and then shows its error.
func TestAutoReadWaitsForNextChapter(t *testing.T) {
	app, tt, last, _ := openAtChapterEnd(t, func(p *ReaderPrefs) { p.AutoReadSpeed = 2 }, 420, 820)
	rs := app.reader
	_, cancel := context.WithCancel(context.Background())
	slow := &nextChapter{bookURL: rs.book.Peek().URL, idx: 1, ch: rs.chapters.Peek()[1].Clone(), cancel: cancel}
	rs.next = slow
	rs.startAutoRead()
	rs.hideAutoPanel()
	same := func(when string) {
		t.Helper()
		if got := tt.Image(); !bytes.Equal(got.Pix, last.Pix) {
			t.Errorf("%s: the last page changed", when)
		}
	}
	for range 5 {
		tt.Advance(time.Second)
	}
	if rs.chapterIdx.Peek() != 0 || rs.auto.progress.Peek() != 0 {
		t.Fatalf("did not wait: chapter %d, progress %.2f", rs.chapterIdx.Peek(), rs.auto.progress.Peek())
	}
	same("waiting")

	slow.done, slow.failed = true, true
	tt.Advance(time.Second)
	if p := rs.auto.progress.Peek(); p <= 0 || rs.chapterIdx.Peek() != 0 {
		t.Fatalf("after a failure: chapter %d, progress %.2f", rs.chapterIdx.Peek(), p)
	}
	same("after a failure")
	waitUntil(t, tt, 5*time.Second, "chapter opened the usual way", func() bool {
		tt.Advance(200 * time.Millisecond)
		return rs.chapterIdx.Peek() == 1 && !rs.loading.Peek()
	})
	assertCleanTester(t, tt)
}

// The prepared chapter follows the window's size and goes when its text would
// come out differently, or when auto reading stops.
func TestNextChapterStaysCurrent(t *testing.T) {
	app, tt, _, _ := openAtChapterEnd(t, nil, 420, 820)
	rs := app.reader
	rs.startAutoRead()
	waitUntil(t, tt, 5*time.Second, "next chapter ready", func() bool { return rs.shownNextChapter() != nil })
	before := rs.next.lay
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontSize += 6; return p })
	settle(tt)
	if rs.next == nil || rs.next.lay == before {
		t.Error("a new font size kept the old pages")
	}
	old := rs.next
	rs.reprocessCurrent()
	if rs.next == old {
		t.Error("new text rules kept the old text")
	}
	rs.stopAutoRead()
	if rs.next != nil {
		t.Error("stopping kept the next chapter")
	}
	assertCleanTester(t, tt)
}
