package ui

import (
	"context"
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

type readerPayState struct {
	open   *myui.Signal[bool]
	busy   *myui.Signal[bool]
	src    *myui.Signal[*model.BookSource]
	srcRun uint64
	// chapter is the URL of the chapter the dialog asked about.
	chapter string
	run     uint64
	cancel  context.CancelFunc
}

func newReaderPayState() *readerPayState {
	return &readerPayState{
		open: myui.NewSignal(false),
		busy: myui.NewSignal(false),
		src:  myui.NewSignal[*model.BookSource](nil),
	}
}

func canPayChapter(b *model.Book, ch *model.Chapter, src *model.BookSource) bool {
	if b == nil || ch == nil || src == nil || local.IsLocal(b) {
		return false
	}
	if !ch.IsVip || ch.IsPay || src.Unsupported() != "" {
		return false
	}
	return strings.TrimSpace(src.ContentRule().PayAction) != ""
}

func (a *App) readerPayChapter(reactive bool) (bool, *model.Book, *model.Chapter, *model.BookSource) {
	rs := a.reader
	if rs == nil || rs.pay == nil {
		return false, nil, nil, nil
	}
	getBook := rs.book.Peek
	getChs := rs.chapters.Peek
	getIdx := rs.chapterIdx.Peek
	getSrc := rs.pay.src.Peek
	if reactive {
		getBook = rs.book.Get
		getChs = rs.chapters.Get
		getIdx = rs.chapterIdx.Get
		getSrc = rs.pay.src.Get
	}
	b := getBook()
	chs := getChs()
	idx := getIdx()
	src := getSrc()
	if b == nil || idx < 0 || idx >= len(chs) || chs[idx] == nil {
		return false, b, nil, src
	}
	ch := chs[idx]
	return canPayChapter(b, ch, src), b, ch, src
}

func (a *App) refreshReaderPaySource() {
	rs := a.reader
	if rs == nil || rs.pay == nil || a.cfg.Store == nil {
		return
	}
	st := rs.pay
	b := rs.book.Peek()
	if b == nil || local.IsLocal(b) || strings.TrimSpace(b.Origin) == "" {
		st.srcRun++
		st.src.Set(nil)
		return
	}
	origin := b.Origin
	if cur := st.src.Peek(); cur != nil && cur.URL == origin {
		return
	}
	st.srcRun++
	run := st.srcRun
	go func() {
		src, err := a.cfg.Store.Source(origin)
		a.post(func() {
			if run != st.srcRun {
				return
			}
			cur := rs.book.Peek()
			if cur == nil || cur.Origin != origin {
				return
			}
			if err != nil || src == nil {
				st.src.Set(nil)
				return
			}
			st.src.Set(src)
		})
	}()
}

func (a *App) openReaderPayDialog() {
	rs := a.reader
	if rs == nil || rs.pay == nil || rs.pay.busy.Peek() {
		return
	}
	ok, _, ch, _ := a.readerPayChapter(false)
	if !ok {
		return
	}
	rs.pay.chapter = ch.URL
	rs.noteReaderInput()
	rs.overflowOpen.Set(false)
	rs.showMenu.Set(false)
	a.refreshReaderPaySource()
	rs.pay.open.Set(true)
}

func (a *App) resetReaderPay() {
	rs := a.reader
	if rs == nil || rs.pay == nil {
		return
	}
	st := rs.pay
	st.run++
	st.srcRun++
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.busy.Set(false)
	st.open.Set(false)
	st.src.Set(nil)
}

func (a *App) closeReaderPayDialog() {
	st := a.reader.pay
	if st.busy.Peek() {
		st.run++
		if st.cancel != nil {
			st.cancel()
			st.cancel = nil
		}
		st.busy.Set(false)
	}
	st.open.Set(false)
}

func (a *App) confirmReaderPay() {
	rs := a.reader
	if rs == nil || rs.pay == nil || a.cfg.Engine == nil || a.cfg.Store == nil {
		return
	}
	st := rs.pay
	if st.busy.Peek() {
		return
	}
	b := rs.book.Peek()
	chs := rs.chapters.Peek()
	idx := rs.chapterIdx.Peek()
	if b == nil || idx < 0 || idx >= len(chs) || chs[idx] == nil {
		return
	}
	ch := chs[idx]
	src := st.src.Peek()
	if ch.URL != st.chapter || !canPayChapter(b, ch, src) {
		// The page moved to another chapter; never buy one the user was not asked about.
		st.open.Set(false)
		return
	}
	bSnap := b.Clone()
	chSnap := ch.Clone()
	inShelf := rs.inShelf
	pos := rs.charPos.Peek()

	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	st.run++
	run := st.run
	st.busy.Set(true)

	go func() {
		res, err := a.cfg.Engine.PayAction(ctx, src, bSnap, chSnap)
		if err != nil {
			a.post(func() {
				if run != st.run {
					return
				}
				st.busy.Set(false)
				if !errors.Is(err, context.Canceled) {
					a.Toast(formatError(err), true)
				}
			})
			return
		}
		s := strings.TrimSpace(res)
		switch {
		case text.IsAbsURL(s):
			a.post(func() {
				if run != st.run {
					return
				}
				st.open.Set(false)
			})
			a.Toast(locales.PayChapterOpenedPage(), true)
			if a.cfg.Engine.Host.Browser == nil {
				a.finishPayRun(run, func() { a.Toast(locales.PayChapterStillLocked(), true) })
				return
			}
			_, openErr := a.cfg.Engine.Host.Browser.OpenAwait(ctx, src.URL, s, locales.PayChapterTitle(), false)
			if ctx.Err() != nil {
				a.finishPayRun(run, nil)
				return
			}
			if openErr != nil && !errors.Is(openErr, host.ErrPromptCanceled) {
				a.post(func() {
					if run != st.run {
						return
					}
					st.busy.Set(false)
					a.Toast(formatError(openErr), true)
				})
				return
			}
			a.refreshAfterPurchase(ctx, src, bSnap, chSnap, idx, inShelf, pos, run)
		case text.IsTrue(s):
			a.refreshAfterPurchase(ctx, src, bSnap, chSnap, idx, inShelf, pos, run)
		default:
			a.post(func() {
				if run != st.run {
					return
				}
				st.busy.Set(false)
				msg := s
				if msg == "" {
					msg = "empty"
				}
				a.Toast(locales.PayChapterFailed(msg), true)
			})
		}
	}()
}

func (a *App) finishPayRun(run uint64, after func()) {
	st := a.reader.pay
	a.post(func() {
		if run != st.run {
			return
		}
		st.busy.Set(false)
		if after != nil {
			after()
		}
	})
}

func (a *App) refreshAfterPurchase(ctx context.Context, src *model.BookSource, bSnap *model.Book, chSnap *model.Chapter, oldIdx int, inShelf bool, pos int, run uint64) {
	bFresh := bSnap.Clone()
	// The detail page leaves the contents page it loaded in the book. It is
	// from before the purchase.
	bFresh.InfoHTML, bFresh.TocHTML = "", ""
	chs, err := a.cfg.Engine.Toc(ctx, src, bFresh, true)
	if err != nil {
		a.finishPayRun(run, func() {
			if !errors.Is(err, context.Canceled) {
				a.Toast(formatError(err), true)
			}
		})
		return
	}
	bFresh.TotalChapterNum = len(chs)
	if len(chs) > 0 {
		bFresh.LatestChapterTitle = chs[len(chs)-1].Title
	}
	newIdx := -1
	for i, c := range chs {
		if c != nil && c.URL == chSnap.URL {
			newIdx = i
			break
		}
	}
	if newIdx < 0 && oldIdx >= 0 && oldIdx < len(chs) {
		newIdx = oldIdx
	}
	target := chSnap
	if newIdx >= 0 {
		target = chs[newIdx]
	}
	if a.cfg.Store != nil {
		_, _ = a.cfg.Store.DeleteContent(chSnap)
		if target.URL != chSnap.URL {
			_, _ = a.cfg.Store.DeleteContent(target)
		}
		if inShelf {
			saved, saveErr := a.cfg.Store.SaveRefreshedBook(bSnap.URL, bFresh, chs)
			if saveErr != nil {
				a.finishPayRun(run, func() { a.Toast(formatError(saveErr), true) })
				return
			}
			if !saved {
				if saveErr := a.cfg.Store.ReplaceChapters(bSnap.URL, chs); saveErr != nil {
					a.finishPayRun(run, func() { a.Toast(formatError(saveErr), true) })
					return
				}
			}
		}
	}
	unlocked := !target.IsVip || target.IsPay
	a.post(func() {
		st := a.reader.pay
		if run != st.run {
			return
		}
		st.busy.Set(false)
		st.open.Set(false)
		rs := a.reader
		if rs != nil && rs.book.Peek() != nil {
			curURL := rs.book.Peek().URL
			if curURL == bSnap.URL || curURL == bFresh.URL {
				if bFresh.URL != bSnap.URL {
					a.moveOpenBookToNewURL(bSnap.URL, bFresh.URL)
				}
				rs.chapters.Set(chs)
				if newIdx >= 0 {
					rs.load(newIdx, pos, false, true)
				}
			}
		}
		if unlocked {
			a.Toast(locales.PayChapterSuccess(), false)
		} else {
			a.Toast(locales.PayChapterStillLocked(), true)
		}
	})
}

func (a *App) readerPayDialog() {
	rs := a.reader
	if rs == nil || rs.pay == nil {
		return
	}
	st := rs.pay
	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Style(s.Width(380), s.MaxWidth(s.Percent(92)))
		myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			myui.Text(locales.PayChapterTitle()).Style(s.FontSize(17), s.FontWeight(s.Semibold))
			myui.Text(func() string {
				_, _, ch, _ := a.readerPayChapter(true)
				chTitle := ""
				if ch != nil {
					chTitle = ch.Title
				}
				return locales.PayChapterConfirmBody(bookDisplayName(rs.book.Get()), chTitle)
			}).Style(s.FontSize(14), s.TextColor(s.Palette.Text))
			myui.Show(st.busy, func() {
				myui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					myui.Spinner().Label(locales.PayChapterRunning()).Style(s.Width(16), s.Height(16))
					myui.Text(locales.PayChapterRunning()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(a.closeReaderPayDialog)
				kit.PlainPrimaryButton(locales.PayChapterConfirm()).Label(locales.PayChapterConfirm()).
					Disabled(func() bool { return st.busy.Get() }).OnClick(a.confirmReaderPay)
			})
		})
	})
}

func bookDisplayName(b *model.Book) string {
	if b == nil {
		return ""
	}
	return b.Name
}
