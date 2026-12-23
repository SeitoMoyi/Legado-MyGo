package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const chapterEditTimeout = 35 * time.Second

type chapterEditState struct {
	app *App

	open        *myui.Signal[bool]
	loading     *myui.Signal[bool]
	busy        *myui.Signal[bool]
	err         *myui.Signal[string]
	text        *myui.Signal[string]
	discardOpen *myui.Signal[bool]

	initial    string
	bookURL    string
	chapterURL string
	chapterIdx int
	run        uint64
	cancel     context.CancelFunc
	allowClose bool
}

func newChapterEditState(a *App) *chapterEditState {
	return &chapterEditState{
		app:         a,
		open:        myui.NewSignal(false),
		loading:     myui.NewSignal(false),
		busy:        myui.NewSignal(false),
		err:         myui.NewSignal(""),
		text:        myui.NewSignal(""),
		discardOpen: myui.NewSignal(false),
	}
}

func (st *chapterEditState) dirty() bool {
	// Must not check st.open: during Escape/backdrop dismissal open is already false.
	return !st.loading.Peek() && st.text.Peek() != st.initial
}

func (st *chapterEditState) stopWork() {
	st.run++
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

func (st *chapterEditState) beginWork() (context.Context, uint64, context.CancelFunc) {
	if st.cancel != nil {
		st.cancel()
	}
	st.run++
	ctx, cancel := context.WithTimeout(context.Background(), chapterEditTimeout)
	st.cancel = cancel
	return ctx, st.run, cancel
}

func (st *chapterEditState) findChapter() *model.Chapter {
	chs := st.app.reader.chapters.Peek()
	for i := range chs {
		if chs[i] != nil && chs[i].URL == st.chapterURL {
			return chs[i]
		}
	}
	return nil
}

func (a *App) openChapterEdit() {
	if a.chapterEdit == nil {
		return
	}
	rs := a.reader
	book := rs.book.Peek()
	ch := rs.currentChapter()
	if book == nil || ch == nil {
		return
	}
	st := a.chapterEdit
	st.stopWork()
	st.bookURL = book.URL
	st.chapterURL = ch.URL
	st.chapterIdx = rs.chapterIdx.Peek()
	st.initial = ""
	st.allowClose = false
	st.text.Set("")
	st.err.Set("")
	if !rs.inShelf {
		st.err.Set(locales.ChapterEditNeedsShelf()) // before typing, not at Save
	}
	st.discardOpen.Set(false)
	st.loading.Set(true)
	st.busy.Set(false)
	st.open.Set(true)
	rs.showMenu.Set(false)
	rs.overflowOpen.Set(false)
	rs.showConfig.Set(false)
	rs.clearSelection()

	bookSnap, chSnap := book.Clone(), ch.Clone()
	nextURL := ""
	if chs := rs.chapters.Peek(); st.chapterIdx+1 >= 0 && st.chapterIdx+1 < len(chs) {
		nextURL = chs[st.chapterIdx+1].URL
	}
	ctx, run, cancel := st.beginWork()
	go func() {
		defer cancel()
		raw, err := st.loadEditRaw(ctx, bookSnap, chSnap, nextURL)
		a.post(func() {
			if run != st.run || !st.open.Peek() || st.chapterURL != chSnap.URL {
				return
			}
			st.loading.Set(false)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					st.err.Set(locales.ChapterEditLoadFailed(formatError(err)))
				}
				return
			}
			st.text.Set(raw)
			st.initial = raw
		})
	}()
}

func (st *chapterEditState) loadEditRaw(ctx context.Context, book *model.Book, ch *model.Chapter, nextURL string) (string, error) {
	if store := st.app.cfg.Store; store != nil {
		if text, ok, err := store.Content(ch); err == nil && ok {
			return text, nil
		}
	}
	if local.IsLocal(book) {
		return local.Content(book, ch)
	}
	return fetchChapterRaw(ctx, st.app, book, ch, nextURL)
}

func fetchChapterRaw(ctx context.Context, a *App, book *model.Book, ch *model.Chapter, nextURL string) (string, error) {
	if a.cfg.Engine == nil {
		return "", errors.New(locales.ReaderEngineNotReady())
	}
	if a.cfg.Store == nil {
		return "", errors.New(locales.ReaderSourceNotFound())
	}
	src, err := a.cfg.Store.Source(book.Origin)
	if err != nil {
		return "", err
	}
	if src == nil {
		return "", errors.New(locales.ReaderSourceNotFound())
	}
	return a.cfg.Engine.Content(ctx, src, book.Clone(), ch.Clone(), nextURL)
}

func (st *chapterEditState) requestClose() {
	if st.busy.Peek() {
		return
	}
	if st.dirty() {
		st.discardOpen.Set(true)
		return
	}
	st.closeNow()
}

func (st *chapterEditState) closeNow() {
	st.stopWork()
	st.allowClose = true
	st.discardOpen.Set(false)
	st.open.Set(false)
}

func (st *chapterEditState) discardAndClose() {
	st.text.Set(st.initial)
	st.closeNow()
}

func (st *chapterEditState) save() {
	if st.loading.Peek() || st.busy.Peek() {
		return
	}
	text := st.text.Peek()
	if strings.TrimSpace(text) == "" {
		st.app.Toast(locales.ChapterEditEmptyToast(), true)
		return
	}
	ch := st.findChapter()
	book := st.app.reader.book.Peek()
	store := st.app.cfg.Store
	if ch == nil || book == nil || store == nil {
		st.err.Set(locales.ChapterEditSaveFailed(locales.ReaderEngineNotReady()))
		return
	}
	if !st.app.reader.inShelf {
		st.err.Set(locales.ChapterEditNeedsShelf())
		return
	}
	chSnap := ch.Clone()
	bookURL, chapterURL, chIdx := st.bookURL, st.chapterURL, st.chapterIdx
	st.busy.Set(true)
	st.err.Set("")
	_, run, cancel := st.beginWork()
	go func() {
		defer cancel()
		err := store.SaveEditedContent(chSnap, text)
		st.app.post(func() {
			if run != st.run {
				return
			}
			st.busy.Set(false)
			if err != nil {
				st.err.Set(locales.ChapterEditSaveFailed(formatError(err)))
				return
			}
			st.initial = text
			st.app.applySavedChapterBody(bookURL, chapterURL, chIdx, text)
			st.closeNow()
		})
	}()
}

func (st *chapterEditState) resetToOriginal() {
	if st.loading.Peek() || st.busy.Peek() {
		return
	}
	ch := st.findChapter()
	book := st.app.reader.book.Peek()
	store := st.app.cfg.Store
	if ch == nil || book == nil || store == nil {
		return
	}
	bookSnap, chSnap := book.Clone(), ch.Clone()
	bookURL, chapterURL, chIdx := st.bookURL, st.chapterURL, st.chapterIdx
	isLocal := local.IsLocal(book)
	inShelf := st.app.reader.inShelf
	nextURL := ""
	if chs := st.app.reader.chapters.Peek(); st.chapterIdx >= 0 && st.chapterIdx+1 < len(chs) {
		nextURL = chs[st.chapterIdx+1].URL
	}
	st.busy.Set(true)
	st.err.Set("")
	ctx, run, cancel := st.beginWork()
	go func() {
		defer cancel()
		var raw string
		var err error
		if isLocal {
			raw, err = local.Content(bookSnap, chSnap)
		} else {
			raw, err = fetchChapterRaw(ctx, st.app, bookSnap, chSnap, nextURL)
		}
		if err == nil && strings.TrimSpace(raw) == "" {
			err = errors.New(locales.ChapterEditEmptyOriginal())
		}
		if err == nil && inShelf {
			if isLocal {
				_, err = store.DeleteContent(chSnap)
			} else {
				err = store.SaveEditedContent(chSnap, raw)
			}
		}
		st.app.post(func() {
			if run != st.run {
				return
			}
			st.busy.Set(false)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					st.err.Set(locales.ChapterEditResetFailed(formatError(err)))
				}
				return
			}
			st.text.Set(raw)
			st.initial = raw
			st.app.applySavedChapterBody(bookURL, chapterURL, chIdx, raw)
			st.app.Toast(locales.ChapterEditResetDone(), false)
		})
	}()
}

func (st *chapterEditState) copyAll() {
	ch := st.findChapter()
	title := ""
	if ch != nil {
		title = ch.Title
	}
	text := st.text.Peek()
	if st.app.cfg.Clipboard != nil {
		st.app.cfg.Clipboard(title + "\n" + text)
	}
	st.app.Toast(locales.ChapterEditCopied(), false)
}

// applySavedChapterBody updates the open reader from the new raw body without
// refetching it, remapping the reading position from the previous display text.
func (a *App) applySavedChapterBody(bookURL, chapterURL string, chapterIdx int, raw string) {
	rs := a.reader
	b := rs.book.Peek()
	if !rs.open || b == nil || b.URL != bookURL || rs.chapterIdx.Peek() != chapterIdx {
		return
	}
	ch := rs.currentChapter()
	if ch == nil || ch.URL != chapterURL {
		return
	}
	if rs.loadCancel != nil {
		rs.loadCancel()
		rs.loadCancel = nil
	}
	rs.cancelPrefetch()
	rs.loadRun++
	rs.loading.Set(false)
	rs.content.rawBody = raw
	rs.reprocessCurrent()
}

func (a *App) chapterEditDialogs() {
	st := a.chapterEdit
	if st == nil {
		return
	}
	myui.Watch(func() bool { return st.open.Get() }, func(open, was bool) {
		if was && !open {
			if st.allowClose || !st.dirty() {
				st.allowClose = false
				st.stopWork()
				return
			}
			st.open.Set(true)
			st.discardOpen.Set(true)
		}
	})

	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Label(locales.ChapterEditTitle()).Style(
			s.Width(680), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)),
			s.Gap(8), s.Padding(14),
		)
		panel.Children(func() {
			chTitle := ""
			if ch := st.findChapter(); ch != nil {
				chTitle = ch.Title
			}
			myui.Text(chTitle).Label(locales.ChapterEditTitle()).Style(s.FontSize(15), s.SingleLine(true))
			myui.Show(st.loading, func() {
				myui.Row().Label(locales.ChapterEditLoading()).Style(s.Gap(8), s.Align(s.Center), s.Padding(12)).Children(func() {
					myui.Spinner().Label(locales.ChapterEditLoading())
					myui.Text(locales.ChapterEditLoading()).Style(s.FontSize(13))
				})
			}, func() {
				textArea(st.text).Placeholder(locales.ChapterEditFieldLabel()).Lines(6, 18).
					Label(locales.ChapterEditFieldLabel()).Style(s.Width(s.Fill))
			})
			myui.Show(func() bool { return st.err.Get() != "" }, func() {
				myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			row := myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.End), s.Gap(6))
			row.Children(func() {
				kit.PlainPrimaryButton(locales.ChapterEditSave()).Label(locales.ChapterEditSave()).
					Disabled(func() bool { return st.loading.Get() || st.busy.Get() }).OnClick(st.save)
				kit.PlainButton(locales.ChapterEditReset()).Label(locales.ChapterEditReset()).
					Disabled(func() bool { return st.loading.Get() || st.busy.Get() }).OnClick(st.resetToOriginal)
				kit.PlainButton(locales.ChapterEditCopyAll()).Label(locales.ChapterEditCopyAll()).
					Disabled(func() bool { return st.loading.Get() || st.busy.Get() }).OnClick(st.copyAll)
				kit.PlainButton(locales.ChapterEditCancel()).Label(locales.ChapterEditCancel()).
					Disabled(func() bool { return st.busy.Get() }).OnClick(st.requestClose)
			})
		})
	})

	myui.AlertDialog(st.discardOpen,
		locales.ChapterEditDiscardTitle(),
		locales.ChapterEditDiscardMessage(),
		myui.AlertButton{Label: locales.ChapterEditKeepEditing()},
		myui.AlertButton{Label: locales.ChapterEditDiscardConfirm(), Destructive: true, OnClick: st.discardAndClose},
	)
}
