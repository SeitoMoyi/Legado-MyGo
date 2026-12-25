package ui

import (
	"context"
	"strings"

	"legado-mygo/app/typeset"
	"legado-mygo/core/content"
	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

// nextChapter is the chapter after the one being read, made ready before the
// reader gets there: auto reading uncovers its first page over the last page of
// this chapter. UI goroutine only.
type nextChapter struct {
	bookURL string
	idx     int
	ch      *model.Chapter
	cancel  context.CancelFunc

	done   bool // the text came, or failed
	failed bool
	raw    string
	cached bool
	res    content.Result
	lay    *typeset.ChapterLayout
}

func (n *nextChapter) title() string {
	if n.res.Title != "" {
		return n.res.Title
	}
	return n.ch.Title
}

// follows reports whether n is still the chapter after the one being read.
func (n *nextChapter) follows(rs *readerState) bool {
	chs, book, idx := rs.chapters.Peek(), rs.book.Peek(), rs.chapterIdx.Peek()+1
	return book != nil && book.URL == n.bookURL && n.idx == idx && idx < len(chs) &&
		chs[idx] != nil && chs[idx].URL == n.ch.URL
}

func (rs *readerState) dropNextChapter() {
	if n := rs.next; n != nil {
		rs.next = nil
		n.cancel()
	}
}

// shownNextChapter is the next chapter if it is ready to show.
func (rs *readerState) shownNextChapter() *nextChapter {
	n := rs.next
	if n == nil || !n.done || n.failed || n.lay == nil || len(n.lay.Pages) == 0 || !n.follows(rs) {
		return nil
	}
	return n
}

// readyNextChapter gets the next chapter ready from the spread before the last
// one on. It reports false while the last spread must wait for it. A chapter
// that failed does not hold the page: opening it tries again and shows why.
func (rs *readerState) readyNextChapter() bool {
	lay := rs.currentLayout()
	if lay == nil {
		return true
	}
	left := len(lay.Pages) - 1 - rs.alignSpreadIndex(rs.pageIdx.Peek())
	if left >= 2*rs.spreadStep() {
		return true
	}
	chs, book, idx := rs.chapters.Peek(), rs.book.Peek(), rs.chapterIdx.Peek()+1
	if book == nil || idx >= len(chs) || chs[idx] == nil {
		return true
	}
	if n := rs.next; n == nil || !n.follows(rs) {
		rs.prepareChapter(book, chs, idx)
	}
	return left >= rs.spreadStep() || rs.next.done
}

func (rs *readerState) prepareChapter(book *model.Book, chs []*model.Chapter, idx int) {
	rs.dropNextChapter()
	ctx, cancel := host.WithTimeout(context.Background(), bookLoadTimeout)
	n := &nextChapter{bookURL: book.URL, idx: idx, ch: chs[idx].Clone(), cancel: cancel}
	rs.next = n
	bookSnap, chSnap := book.Clone(), chs[idx].Clone()
	nextURL := ""
	if idx+1 < len(chs) {
		nextURL = chs[idx+1].URL
	}
	converter := rs.app.prefs.Peek().ChineseConverter
	keepSameTitle := rs.sameTitleDisabledFor(bookSnap, chSnap)
	go func() {
		defer cancel()
		var (
			raw     string
			cached  bool
			saveErr error
			err     error
			res     content.Result
		)
		if st := rs.app.cfg.Store; st != nil {
			if text, ok, cerr := st.Content(chSnap); cerr == nil && ok && strings.TrimSpace(text) != "" {
				raw, cached = text, true
			}
		}
		if !cached {
			raw, saveErr, err = rs.fetchChapter(ctx, bookSnap, chSnap, nextURL)
		}
		if err == nil {
			res, err = rs.processText(ctx, raw, bookSnap, chSnap, converter, keepSameTitle)
		}
		rs.app.post(func() {
			if rs.next != n {
				return
			}
			n.done, n.failed = true, err != nil
			n.raw, n.cached, n.res = raw, cached, res
			if saveErr != nil {
				rs.app.Toast(locales.ReaderCacheWriteFailed(formatError(saveErr)), true)
			}
			rs.layoutNextChapter()
		})
	}()
}

// layoutNextChapter lays the next chapter out as the one being read is.
func (rs *readerState) layoutNextChapter() {
	n, k := rs.next, rs.laidFor
	if n == nil || !n.done || n.failed || k.w < 120 || k.h < 120 {
		return
	}
	n.lay, _ = rs.layoutText(n.title(), n.res.Text, n.res.Ruby, float32(k.w), float32(k.h), k.prefs)
}

// autoRevealChapter returns the next chapter while auto reading uncovers its
// first spread, and how much of the view's height that covers.
func (rs *readerState) autoRevealChapter(lay *typeset.ChapterLayout, viewH float32) (*nextChapter, float32) {
	next, h := rs.autoReveal(lay, viewH)
	if h <= 0 || next < len(lay.Pages) {
		return nil, 0
	}
	return rs.shownNextChapter(), h
}
