package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

// sourceCandidate is a matching result from another enabled text source.
type sourceCandidate struct {
	src  *model.BookSource
	book *model.SearchBook
}

type sourceSwitchMode int

const (
	sourceSwitchBook sourceSwitchMode = iota
	sourceSwitchChapter
)

const sourceSwitchTimeout = 60 * time.Second

// sourceSwitchState holds the dialog's target book, its mode and the work
// that may still be running. The dialog never changes the book until the
// user finishes the whole flow.
type sourceSwitchState struct {
	app *App

	mode         sourceSwitchMode
	book         *model.Book
	inShelf      bool
	fromReader   bool
	fromShelf    bool
	chapterIdx   int
	chapterTitle string
	chapterTotal int

	open       *myui.Signal[bool]
	busy       *myui.Signal[bool]
	err        *myui.Signal[string]
	candidates *myui.Signal[[]*sourceCandidate]
	moving     *myui.Signal[bool] // chosen source is loading its TOC or chapter
	tocOpen    *myui.Signal[bool]
	toc        *myui.Signal[[]*model.Chapter]
	tocCand    *myui.Signal[*sourceCandidate]
	tocBook    *myui.Signal[*model.Book]
	matchIdx   *myui.Signal[int]

	cancel context.CancelFunc
	run    uint64
}

func newSourceSwitchState(a *App) *sourceSwitchState {
	return &sourceSwitchState{
		app:        a,
		open:       myui.NewSignal(false),
		busy:       myui.NewSignal(false),
		err:        myui.NewSignal(""),
		candidates: myui.NewSignalFunc([]*sourceCandidate(nil), nil),
		moving:     myui.NewSignal(false),
		tocOpen:    myui.NewSignal(false),
		toc:        myui.NewSignalFunc([]*model.Chapter(nil), nil),
		tocCand:    myui.NewSignalFunc[*sourceCandidate](nil, nil),
		tocBook:    myui.NewSignalFunc[*model.Book](nil, nil),
		matchIdx:   myui.NewSignal(-1),
	}
}

func (st *sourceSwitchState) stopWork() {
	st.run++
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

// openSourceSwitch opens whole-book source switching for the book on Detail.
func (a *App) openSourceSwitch() {
	a.openSourceSwitchFor(a.detailBook.Peek(), a.detailInShelf.Peek(), sourceSwitchBook, false, 0, "", 0)
}

func (a *App) openReaderBookSourceSwitch() {
	rs := a.reader
	book := rs.book.Peek()
	if book == nil || local.IsLocal(book) {
		return
	}
	a.openSourceSwitchFor(book.Clone(), rs.inShelf, sourceSwitchBook, true, 0, "", len(rs.chapters.Peek()))
}

func (a *App) openReaderChapterSourceSwitch() {
	rs := a.reader
	book := rs.book.Peek()
	ch := rs.currentChapter()
	if book == nil || ch == nil || local.IsLocal(book) {
		return
	}
	a.openSourceSwitchFor(book.Clone(), rs.inShelf, sourceSwitchChapter, true, ch.Index, ch.Title, len(rs.chapters.Peek()))
}

// openSourceSwitchFor searches the other enabled sources for books of the
// same name. The book stays as it is until the user finishes choosing.
func (a *App) openSourceSwitchFor(book *model.Book, inShelf bool, mode sourceSwitchMode, fromReader bool, chapterIdx int, chapterTitle string, chapterTotal int) {
	if book == nil || a.cfg.Store == nil || a.cfg.Engine == nil {
		return
	}
	st := a.sourceSwitch
	a.cancelSourceSwitch()
	st.mode = mode
	st.book = book
	st.inShelf = inShelf
	st.fromReader = fromReader
	st.fromShelf = inShelf && !fromReader && a.screen.Peek() == ScreenMain
	st.chapterIdx = chapterIdx
	st.chapterTitle = chapterTitle
	st.chapterTotal = chapterTotal
	st.err.Set("")
	st.candidates.Set(nil)
	st.tocOpen.Set(false)
	st.toc.Set(nil)
	st.tocCand.Set(nil)
	st.tocBook.Set(nil)
	st.matchIdx.Set(-1)
	st.open.Set(true)
	sources, err := a.cfg.Store.SearchableSources()
	if err != nil {
		st.err.Set(locales.SourceReadFailedPrefix() + formatError(err))
		return
	}
	var usable []*model.BookSource
	for _, src := range sources {
		if src.URL != book.Origin {
			usable = append(usable, src)
		}
	}
	if len(usable) == 0 {
		st.err.Set(locales.SourceSwitchNoOtherSources())
		return
	}

	st.busy.Set(true)
	ctx, cancel := context.WithCancel(context.Background())
	ctx = host.WithPromptScope(ctx, host.NewPromptScope())
	st.cancel = cancel
	run, name := st.run, book.Name
	engine := a.cfg.Engine
	answered, failed, firstErr := 0, 0, ""
	sem := make(chan struct{}, searchThreads)
	for _, src := range usable {
		go func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			one, done := host.WithTimeout(ctx, searchTimeout)
			found, err := engine.FindByName(one, src, name)
			done()
			<-sem
			a.post(func() {
				if run != st.run {
					return
				}
				if err != nil {
					failed++
					if firstErr == "" {
						firstErr = locales.SourceSwitchSourceError(src.Name, formatError(err))
					}
				}
				list := append([]*sourceCandidate(nil), st.candidates.Peek()...)
				for _, b := range found {
					list = append(list, &sourceCandidate{src: src, book: b})
				}
				st.candidates.Set(list)
				if answered++; answered < len(usable) {
					return
				}
				cancel()
				st.busy.Set(false)
				msg := ""
				if len(list) == 0 {
					msg = locales.SourceSwitchNotFound()
				}
				if failed > 0 {
					msg = locales.SourceSwitchFailed(failed, firstErr)
				}
				st.err.Set(msg)
			})
		}()
	}
}

// cancelSourceSwitch ends what the dialog has going on.
func (a *App) cancelSourceSwitch() {
	st := a.sourceSwitch
	if st == nil {
		return
	}
	st.stopWork()
	st.busy.Set(false)
	st.moving.Set(false)
	st.tocOpen.Set(false)
	st.toc.Set(nil)
	st.tocCand.Set(nil)
	st.tocBook.Set(nil)
	st.matchIdx.Set(-1)
}

// chooseSource picks a candidate source. In chapter mode it loads the
// candidate's TOC for the user to pick a chapter; in whole-book mode it
// replaces the book after the new TOC is here.
func (a *App) chooseSource(c *sourceCandidate) {
	if a.sourceSwitch.mode == sourceSwitchChapter {
		a.chooseChapterSource(c)
		return
	}
	st := a.sourceSwitch
	old := st.book
	if c == nil || c.book == nil || old == nil || st.moving.Peek() {
		return
	}
	st.stopWork()
	st.busy.Set(false)
	st.err.Set("")
	st.moving.Set(true)
	ctx, cancel := host.WithTimeout(context.Background(), sourceSwitchTimeout)
	st.cancel = cancel
	run := st.run
	oldSnap := old.Clone()
	oldURL := old.URL
	inShelf, fromReader := st.inShelf, st.fromReader
	engine := a.cfg.Engine
	go func() {
		defer cancel()
		book := c.book.Book()
		err := engine.Info(ctx, c.src, book, false)
		var chs []*model.Chapter
		if err == nil {
			chs, err = engine.Toc(ctx, c.src, book, false)
		}
		if err == nil && len(chs) == 0 {
			err = source.ErrNoChapters
		}
		a.post(func() {
			if run != st.run {
				return
			}
			if err == nil && fromReader {
				rs := a.reader
				cur := rs.book.Peek()
				if a.screen.Peek() != ScreenReader || !rs.open || cur == nil || cur.URL != oldURL {
					err = errors.New(locales.SourceSwitchReaderMovedBook())
				}
			}
			if err == nil {
				err = a.applyBookSwitch(oldSnap, book, chs, inShelf, fromReader)
			}
			st.moving.Set(false)
			if errors.Is(err, store.ErrDuplicateBook) {
				st.err.Set(locales.SourceSwitchDuplicateBook())
				return
			}
			if err != nil {
				st.err.Set(locales.SourceSwitchFailedPrefix() + formatError(err))
				return
			}
			st.open.Set(false)
			a.Toast(locales.SourceSwitchToasted(c.src.Name), false)
		})
	}()
}

func (a *App) applyBookSwitch(old, book *model.Book, chs []*model.Chapter, inShelf, fromReader bool) error {
	if old == nil || book == nil {
		return errors.New(locales.SourceSwitchIncompleteBook())
	}
	oldURL := old.URL
	if inShelf && a.cfg.Store != nil {
		saved, err := a.cfg.Store.Book(old.URL)
		if err != nil {
			return err
		}
		if saved != nil {
			old = saved
		}
	}
	source.MigrateBook(old, book, chs)
	if inShelf && a.cfg.Store != nil {
		if err := a.cfg.Store.SwitchBook(old.URL, book, chs); err != nil {
			return err
		}
		a.reloadShelf()
	}
	if cur := a.detailBook.Peek(); cur != nil && cur.URL == oldURL {
		a.syncDetailAfterSwitch(book, chs, inShelf)
	}
	if fromReader {
		a.openReader(book, chs, book.DurChapterIndex, book.DurChapterPos, inShelf)
	}
	return nil
}

func (a *App) syncDetailAfterSwitch(book *model.Book, chs []*model.Chapter, inShelf bool) {
	a.cancelDetailTitles()
	if a.detailCancel != nil {
		a.detailCancel()
		a.detailCancel = nil
	}
	a.detailRun++
	a.detailBusy.Set(false)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)
	a.detailBook.Set(book)
	a.detailChapters.Set(chs)
	a.detailInShelf.Set(inShelf)
	a.detailSource.Set(nil)
	if a.cfg.Store != nil {
		if src, err := a.cfg.Store.Source(book.Origin); err == nil && canLogin(src) {
			a.detailSource.Set(src)
		}
	}
}

// chooseChapterSource loads the candidate's TOC and matches the chapter being
// read in it.
func (a *App) chooseChapterSource(c *sourceCandidate) {
	st := a.sourceSwitch
	if c == nil || c.book == nil || st.book == nil || st.mode != sourceSwitchChapter || st.moving.Peek() {
		return
	}
	st.stopWork()
	st.busy.Set(false)
	st.err.Set("")
	st.moving.Set(true)
	st.tocOpen.Set(false)
	st.toc.Set(nil)
	st.tocCand.Set(nil)
	st.tocBook.Set(nil)
	st.matchIdx.Set(-1)
	ctx, cancel := host.WithTimeout(context.Background(), sourceSwitchTimeout)
	st.cancel = cancel
	run := st.run
	curIdx, curTitle, curTotal := st.chapterIdx, st.chapterTitle, st.chapterTotal
	engine := a.cfg.Engine
	go func() {
		defer cancel()
		book := c.book.Book()
		var err error
		if strings.TrimSpace(book.TocURL) == "" {
			err = engine.Info(ctx, c.src, book, false)
		}
		var toc []*model.Chapter
		if err == nil {
			toc, err = engine.Toc(ctx, c.src, book, true)
		}
		if err == nil && len(toc) == 0 {
			err = source.ErrNoChapters
		}
		matched := -1
		if err == nil {
			matched = source.MatchChapter(curIdx, curTitle, curTotal, toc)
			if matched < 0 || matched >= len(toc) {
				matched = 0
			}
		}
		a.post(func() {
			if run != st.run {
				return
			}
			st.moving.Set(false)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				st.err.Set(locales.SourceSwitchTocFailedPrefix() + formatError(err))
				return
			}
			st.tocCand.Set(c)
			st.tocBook.Set(book)
			st.toc.Set(toc)
			st.matchIdx.Set(matched)
			st.tocOpen.Set(true)
		})
	}()
}

func (a *App) backToSourceCandidates() {
	st := a.sourceSwitch
	if st == nil || st.mode != sourceSwitchChapter {
		return
	}
	st.stopWork()
	st.moving.Set(false)
	st.err.Set("")
	st.tocOpen.Set(false)
	st.toc.Set(nil)
	st.tocCand.Set(nil)
	st.tocBook.Set(nil)
	st.matchIdx.Set(-1)
}

// chooseChapterContent fetches the picked chapter from the candidate source
// and replaces the reader's current chapter text. The book and chapter list
// stay from the original source.
func (a *App) chooseChapterContent(idx int) {
	st := a.sourceSwitch
	toc := st.toc.Peek()
	cand := st.tocCand.Peek()
	candBook := st.tocBook.Peek()
	old := st.book
	if st.mode != sourceSwitchChapter || old == nil || cand == nil || cand.book == nil || candBook == nil ||
		idx < 0 || idx >= len(toc) || st.moving.Peek() {
		return
	}
	st.stopWork()
	st.err.Set("")
	st.moving.Set(true)
	ctx, cancel := host.WithTimeout(context.Background(), sourceSwitchTimeout)
	st.cancel = cancel
	run := st.run
	src := cand.src
	bookSnap := candBook.Clone()
	chSnap := toc[idx].Clone()
	nextURL := ""
	if idx+1 < len(toc) {
		nextURL = toc[idx+1].URL
	}
	bookURL := old.URL
	curIdx := st.chapterIdx
	engine := a.cfg.Engine
	go func() {
		defer cancel()
		body, err := engine.Content(ctx, src, bookSnap, chSnap, nextURL)
		if err == nil && strings.TrimSpace(body) == "" {
			err = source.ErrNoContent
		}
		a.post(func() {
			if run != st.run {
				return
			}
			if err != nil {
				st.moving.Set(false)
				if errors.Is(err, context.Canceled) {
					return
				}
				st.err.Set(locales.SourceSwitchContentFailedPrefix() + formatError(err))
				return
			}
			rs := a.reader
			curBook := rs.book.Peek()
			curCh := rs.currentChapter()
			if a.screen.Peek() != ScreenReader || !rs.open || curBook == nil || curBook.URL != bookURL ||
				curCh == nil || curCh.Index != curIdx {
				st.moving.Set(false)
				st.err.Set(locales.SourceSwitchReaderMovedChapter())
				return
			}
			if rs.inShelf && a.cfg.Store != nil {
				if saveErr := a.cfg.Store.SaveContent(curCh, body); saveErr != nil {
					st.moving.Set(false)
					st.err.Set(locales.SourceSwitchSaveCacheFailedPrefix() + formatError(saveErr))
					return
				}
			}
			if rs.loadCancel != nil {
				rs.loadCancel()
				rs.loadCancel = nil
			}
			rs.cancelPrefetch()
			rs.loadRun++
			rs.loading.Set(false)
			rs.errMsg.Set("")
			rs.certErr.Set(false)
			rs.fromCache.Set(false)
			rs.receiveRaw(body, curBook, curCh)
			st.moving.Set(false)
			st.open.Set(false)
			a.Toast(locales.SourceSwitchReplacedToast(src.Name), false)
		})
	}()
}

func (a *App) sourceSwitchDialog() {
	st := a.sourceSwitch
	// The dialog closes by its button, by Escape or by a press outside.
	myui.Watch(st.open.Get, func(open, was bool) {
		if was && !open {
			a.cancelSourceSwitch()
		}
	})
	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Label(locales.SourceSwitchTitle()).Style(s.Width(520), s.MaxWidth(s.Percent(92)), s.Gap(12))
		heading := locales.SourceSwitchTitle()
		switch st.mode {
		case sourceSwitchChapter:
			heading = locales.SourceSwitchChapterTitle()
		case sourceSwitchBook:
			heading = locales.SourceSwitchBookTitle()
		}
		title := heading
		if b := st.book; b != nil {
			if b.Author != "" {
				title = locales.SourceSwitchTitleBookAuthor(heading, b.Name, b.Author)
			} else {
				title = locales.SourceSwitchTitleBook(heading, b.Name)
			}
		}
		myui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
		if st.mode == sourceSwitchChapter {
			myui.Text(locales.SourceSwitchCurrentChapterPrefix()+st.chapterTitle).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		}

		myui.Show(func() bool { return !st.tocOpen.Get() }, func() {
			myui.Show(func() bool { return st.busy.Get() || st.moving.Get() }, func() {
				myui.Text(func() string {
					if st.moving.Get() {
						return locales.SourceSwitchLoadingToc()
					}
					return locales.SourceSwitchSearching()
				}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return st.err.Get() != "" }, func() {
				myui.Text(st.err).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
			})
			myui.List(st.candidates, func(c *sourceCandidate) string { return c.src.URL + "\n" + c.book.URL }, func(c *sourceCandidate, _ myui.ListRow) {
				myui.Row().Style(s.Width(s.Fill), s.Padding(8, 0), s.Gap(10), s.Align(s.Center)).Children(func() {
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						myui.Text(c.src.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						author := c.book.Author
						if author == "" {
							author = locales.SourceSwitchUnknownAuthor()
						}
						line := c.book.Name + " · " + author
						if c.book.LatestChapterTitle != "" {
							line += locales.SourceSwitchCandidateLatest(c.book.LatestChapterTitle)
						}
						myui.Text(line).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
					kit.PlainButton(locales.SourceSwitchUse()).Label(locales.SourceSwitchUseSourceLabelPrefix() + c.src.Name).Disabled(st.moving).OnClick(func() { a.chooseSource(c) })
				})
			}).Style(s.Width(s.Fill), s.MaxHeight(380))
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.SourceClose()).Label(locales.SourceClose()).OnClick(func() { st.open.Set(false) })
			})
		})

		myui.Show(func() bool { return st.mode == sourceSwitchChapter && st.tocOpen.Get() }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				kit.PlainButton(locales.SourceSwitchBackToList()).Label(locales.SourceSwitchBackToList()).OnClick(func() { a.backToSourceCandidates() }).Style(s.MinWidth(104))
				myui.Text(func() string {
					cand := st.tocCand.Get()
					if cand == nil || cand.src == nil {
						return ""
					}
					return locales.SourceSwitchCandidateSourcePrefix() + cand.src.Name
				}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			})
			myui.Text(func() string {
				if st.moving.Get() {
					return locales.SourceSwitchLoadingContent()
				}
				toc := st.toc.Get()
				idx := st.matchIdx.Get()
				if idx >= 0 && idx < len(toc) {
					return locales.SourceSwitchMatched(toc[idx].Title)
				}
				return locales.SourceSwitchPickChapter()
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Show(func() bool { return st.err.Get() != "" }, func() {
				myui.Text(st.err).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
			})
			list := myui.List(st.toc, func(ch *model.Chapter) string {
				return fmt.Sprintf("%d\n%s\n%s", ch.Index, ch.URL, ch.Title)
			}, func(ch *model.Chapter, _ myui.ListRow) {
				myui.Row().Label(locales.SourceSwitchSelectChapterLabelPrefix()+ch.Title).OnClick(func() {
					if st.moving.Peek() {
						return
					}
					a.chooseChapterContent(ch.Index)
				}).Style(
					s.Width(s.Fill),
					s.Padding(10, 12),
					s.Margin(0, 0, 6, 0),
					s.Gap(8),
					s.Align(s.Center),
					s.BorderWidth(1),
					s.Radius(kit.Radius2XL),
					s.Dynamic(func() s.Attr {
						if ch.Index == st.matchIdx.Get() {
							return s.Of(s.Background(s.Palette.Selection), s.BorderColor(s.Palette.Accent))
						}
						return s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border))
					}),
				).Children(func() {
					myui.Text(fmt.Sprintf("%d.", ch.Index+1)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
					myui.Text(ch.Title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(14))
					myui.Show(func() bool { return ch.Index == st.matchIdx.Get() }, func() {
						myui.Badge(locales.SourceSwitchMatchBadge())
					})
				})
			}).Style(s.Width(s.Fill), s.MaxHeight(380))
			myui.Watch(func() int {
				if !st.tocOpen.Get() {
					return -1
				}
				return st.matchIdx.Get()
			}, func(idx, _ int) {
				if idx >= 0 {
					list.ScrollTo(idx, s.Start)
				}
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.SourceClose()).Label(locales.SourceClose()).OnClick(func() { st.open.Set(false) })
			})
		})
	})
}
