package ui

import (
	"context"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

type bookListState struct {
	exportOpen  *myui.Signal[bool]
	exportScope *myui.Signal[int]

	importOpen  *myui.Signal[bool]
	phase       *myui.Signal[int] // 0 input, 1 confirm group, 2 running/result
	input       *myui.Signal[string]
	err         *myui.Signal[string]
	parsing     *myui.Signal[bool]
	groupMask   *myui.Signal[int64]
	running     *myui.Signal[bool]
	progress    *myui.Signal[bookListProgress]
	missesText  *myui.Signal[string]
	missCount   *myui.Signal[int]
	entries     []BookListEntry
	parseSkip   int
	missesRaw   string
	cancel      context.CancelFunc
	run         int
	cancelledUI bool
}

func newBookListState() *bookListState {
	return &bookListState{
		exportOpen:  myui.NewSignal(false),
		exportScope: myui.NewSignal(0),
		importOpen:  myui.NewSignal(false),
		phase:       myui.NewSignal(0),
		input:       myui.NewSignal(""),
		err:         myui.NewSignal(""),
		parsing:     myui.NewSignal(false),
		groupMask:   myui.NewSignal(int64(0)),
		running:     myui.NewSignal(false),
		progress:    myui.NewSignalFunc(bookListProgress{}, nil),
		missesText:  myui.NewSignal(""),
		missCount:   myui.NewSignal(0),
	}
}

func (a *App) initBookList() {
	a.bookList = newBookListState()
}

func (st *bookListState) exportAllEnabled() bool { return st.exportScope.Peek() == 1 }

func (a *App) openBookListExport() {
	if a.bookList == nil {
		return
	}
	a.bookList.exportOpen.Set(true)
}

func (a *App) openBookListImport() {
	st := a.bookList
	if st == nil {
		return
	}
	if st.running.Peek() {
		st.importOpen.Set(true)
		return
	}
	st.phase.Set(0)
	st.err.Set("")
	st.parsing.Set(false)
	defaultGroup := int64(0)
	if active := a.activeBookGroup(); active != nil && active.GroupID > 0 {
		defaultGroup = active.GroupID
	}
	st.groupMask.Set(defaultGroup)
	st.importOpen.Set(true)
}

func (a *App) closeBookListImport() {
	st := a.bookList
	if st == nil {
		return
	}
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.importOpen.Set(false)
}

func (a *App) SaveOnCloseBookList() {
	if a.bookList != nil && a.bookList.cancel != nil {
		a.bookList.cancel()
		a.bookList.cancel = nil
	}
}

func (a *App) exportBookListScope(all bool) []*model.Book {
	books := a.books.Peek()
	groups := a.bookGroups.Peek()
	mask := customGroupMask(groups)
	if all {
		return model.FilterBooksByGroup(books, model.BookGroupAll, mask)
	}
	active := a.activeBookGroup()
	if active == nil || active.GroupID == model.BookGroupAll {
		return model.FilterBooksByGroup(books, model.BookGroupAll, mask)
	}
	return model.FilterBooksByGroup(books, active.GroupID, mask)
}

func (a *App) exportBookListToFile() {
	st := a.bookList
	all := st.exportAllEnabled()
	books := a.exportBookListScope(all)
	data, err := encodeBookListJSON(books)
	if err != nil {
		a.Toast(locales.BookListExportFailed(formatError(err)), true)
		return
	}
	count := len(books)
	go func() {
		_, serr := a.cfg.SaveFile("bookshelf.json", data)
		if serr != nil {
			a.Toast(locales.BookListExportFailed(formatError(serr)), true)
			return
		}
		a.post(func() { st.exportOpen.Set(false) })
		a.Toast(locales.BookListExported(count), false)
	}()
}

func (a *App) exportBookListToClipboard() {
	st := a.bookList
	books := a.exportBookListScope(st.exportScope.Peek() == 1)
	data, err := encodeBookListJSON(books)
	if err != nil {
		a.Toast(locales.BookListExportFailed(formatError(err)), true)
		return
	}
	a.cfg.Clipboard(string(data))
	st.exportOpen.Set(false)
	a.Toast(locales.BookListCopied(len(books)), false)
}

func (a *App) pickBookListFile() {
	st := a.bookList
	if st.parsing.Peek() {
		return
	}
	go func() {
		paths, err := a.cfg.PickFiles(locales.BookListPickTitle(), []string{"json", "txt"})
		if err != nil {
			if !isPickerCancel(err) {
				msg := locales.BookListReadFileFailed(formatError(err))
				a.post(func() { st.err.Set(msg) })
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		info, err := os.Stat(paths[0])
		if err != nil || info.Size() > maxImportBytes {
			msg := locales.BookListReadFileFailed(formatError(err))
			if err == nil {
				msg = locales.ImportNetTooLarge()
			}
			a.post(func() { st.err.Set(msg) })
			return
		}
		raw, err := os.ReadFile(paths[0])
		if err != nil {
			msg := locales.BookListReadFileFailed(formatError(err))
			a.post(func() { st.err.Set(msg) })
			return
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
		a.post(func() {
			st.input.Set(text)
			st.err.Set("")
		})
	}()
}

func (a *App) parseBookListInput() {
	st := a.bookList
	raw := strings.TrimSpace(st.input.Peek())
	if raw == "" {
		st.err.Set(locales.BookListEmpty())
		return
	}
	st.err.Set("")
	st.parsing.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), importTimeout)
		defer cancel()
		entries, skipped, err := loadBookListInput(ctx, raw)
		a.post(func() {
			st.parsing.Set(false)
			if st.importOpen.Peek() == false && st.phase.Peek() == 0 {
				// Dialog was closed; do not surprise the user with a reopened phase.
				return
			}
			if err != nil {
				st.err.Set(formatError(err))
				return
			}
			st.entries = entries
			st.parseSkip = skipped
			st.err.Set("")
			st.phase.Set(1)
		})
	}()
}

func (a *App) startBookListImport() {
	st := a.bookList
	if st.running.Peek() {
		return
	}
	if a.cfg.Store == nil || a.cfg.Engine == nil {
		st.err.Set(locales.BookListLoadError(locales.RuleSubErrNoDB()))
		return
	}
	entries := append([]BookListEntry(nil), st.entries...)
	group := st.groupMask.Peek()
	threads := a.prefs.Peek().ThreadCount

	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	st.run++
	run := st.run
	st.err.Set("")
	st.running.Set(true)
	st.progress.Set(bookListProgress{Total: len(entries)})
	st.missesText.Set("")
	st.missCount.Set(0)
	st.missesRaw = ""
	st.phase.Set(2)

	go func() {
		final := runBookListImport(ctx, a.cfg.Store, a.cfg.Engine, entries, group, threads, bookListSourceTimeout, func(p bookListProgress) {
			a.post(func() {
				if run != st.run {
					return
				}
				st.progress.Set(p)
			})
		})
		cancel()
		a.post(func() {
			if run != st.run {
				return
			}
			st.running.Set(false)
			st.cancel = nil
			st.progress.Set(final)
			if final.LoadErr != "" {
				st.err.Set(final.LoadErr)
				st.phase.Set(1)
				return
			}
			lines := make([]string, 0, len(final.Misses))
			rawLines := make([]string, 0, len(final.Misses))
			for _, m := range final.Misses {
				if m.Author != "" {
					lines = append(lines, locales.BookListMissLine(m.Name, m.Author))
					rawLines = append(rawLines, m.Name+" "+m.Author)
				} else {
					lines = append(lines, locales.BookListMissNoAuthor(m.Name))
					rawLines = append(rawLines, m.Name)
				}
			}
			st.missesRaw = strings.Join(rawLines, "\n")
			st.missesText.Set(strings.Join(lines, "\n"))
			st.missCount.Set(len(final.Misses))
			a.reloadShelf()
		})
	}()
}

func (a *App) bookListDialogs() {
	st := a.bookList
	if st == nil {
		return
	}

	keyboardDialog(st.exportOpen, func(panel myui.Element) {
		panel.Label(locales.BookListExportTitle()).Style(s.Width(460), s.MaxWidth(s.Percent(94)), s.Gap(12))
		myui.Text(locales.BookListExportTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.BookListExportDesc()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		kit.SegmentedLabeled(
			[]string{locales.BookListExportScopeCurrent(), locales.BookListExportScopeAll()},
			[]string{locales.BookListExportScopeCurrent(), locales.BookListExportScopeAll()},
			st.exportScope, func(i int) { st.exportScope.Set(i) },
		)
		myui.Text(func() string {
			return locales.BookListExportCount(len(a.exportBookListScope(st.exportScope.Get() == 1)))
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { st.exportOpen.Set(false) })
			kit.PlainButton(locales.BookListExportCopy()).OnClick(func() { a.exportBookListToClipboard() })
			kit.PlainPrimaryButton(locales.BookListExportSave()).Label(locales.BookListExportSaveLabel()).OnClick(func() { a.exportBookListToFile() })
		})
	})

	keyboardDialog(st.importOpen, func(panel myui.Element) {
		// Closing the dialog while a run is active cancels the background work.
		myui.Effect(func() {
			if !st.importOpen.Get() {
				if st.cancel != nil {
					st.cancel()
					st.cancel = nil
				}
			}
		})
		panel.Label(locales.BookListImportTitle()).Style(s.Width(540), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(90)), s.Gap(10))
		myui.Text(func() string {
			switch st.phase.Get() {
			case 2:
				p := st.progress.Get()
				if p.Finished {
					if p.Cancelled {
						return locales.BookListCancelledTitle()
					}
					return locales.BookListDoneTitle()
				}
			}
			return locales.BookListImportTitle()
		}).Style(s.FontSize(17), s.FontWeight(s.Bold))

		myui.Show(func() bool { return st.phase.Get() == 0 }, func() {
			myui.Text(locales.BookListImportHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.TextArea(st.input).Placeholder(locales.BookListInputPlaceholder()).Lines(5, 10).Label(locales.BookListInputLabel()).Style(s.Width(s.Fill))
			myui.Show(func() bool { return st.err.Get() != "" }, func() {
				myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			myui.Show(st.parsing, func() {
				myui.Text(locales.BookListParsing()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
				kit.PlainButton(locales.KitCancel()).OnClick(func() { a.closeBookListImport() })
				kit.PlainButton(locales.BookListReadFile()).Disabled(st.parsing).OnClick(func() { a.pickBookListFile() })
				kit.PlainPrimaryButton(locales.BookListParseButton()).Label(locales.BookListParseLabel()).Disabled(st.parsing).OnClick(func() { a.parseBookListInput() })
			})
		})

		myui.Show(func() bool { return st.phase.Get() == 1 }, func() {
			myui.Text(func() string {
				msg := locales.BookListParsedSummary(len(st.entries))
				if st.parseSkip > 0 {
					msg += locales.BookListSkippedItems(st.parseSkip)
				}
				return msg
			}).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			myui.Text(locales.BookListGroupLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				options := []struct {
					id    int64
					label string
				}{{id: 0, label: locales.BookListGroupNone()}}
				for _, g := range a.bookGroups.Peek() {
					if g != nil && g.GroupID > 0 {
						options = append(options, struct {
							id    int64
							label string
						}{id: g.GroupID, label: bookGroupLabel(g)})
					}
				}
				for _, opt := range options {
					o := opt
					kit.Button(o.label, kit.Outline, kit.SM, func() { st.groupMask.Set(o.id) }).
						Label(locales.BookListGroupOptionLabel(o.label))
				}
			})
			myui.Show(func() bool { return st.err.Get() != "" }, func() {
				myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
				kit.PlainButton(locales.BookListBackInput()).OnClick(func() { st.phase.Set(0) })
				kit.PlainPrimaryButton(locales.BookListStartButton()).Label(locales.BookListStartLabel()).OnClick(func() { a.startBookListImport() })
			})
		})

		myui.Show(func() bool { return st.phase.Get() == 2 }, func() {
			myui.Text(func() string {
				cur := st.progress.Get()
				return locales.BookListProgress(cur.Done, cur.Total, cur.Added, cur.Skipped, cur.Missed)
			}).Style(s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Text(func() string {
				cur := st.progress.Get()
				if cur.Failed > 0 {
					return locales.BookListSummary(cur.Total, cur.Added, cur.Skipped, cur.Missed) + locales.BookListFailedSummary(cur.Failed)
				}
				return locales.BookListSummary(cur.Total, cur.Added, cur.Skipped, cur.Missed)
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Show(func() bool { return st.progress.Get().LastName != "" }, func() {
				myui.Text(func() string { return locales.BookListRecentBook(st.progress.Get().LastName) }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return !st.progress.Get().Finished }, func() {
				myui.Text(locales.BookListRunningHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return st.missCount.Get() > 0 }, func() {
				myui.Text(func() string { return locales.BookListMissTitle(st.missCount.Get()) }).Style(s.FontSize(13), s.FontWeight(s.Semibold))
				myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(200)).Children(func() {
					myui.Text(st.missesText).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
				myui.Show(func() bool { return st.progress.Get().Finished }, func() {
					myui.Show(func() bool { return st.missCount.Get() > 0 }, func() {
						kit.PlainButton(locales.BookListCopyMiss()).OnClick(func() {
							if st.missesRaw != "" {
								a.cfg.Clipboard(st.missesRaw)
								a.Toast(locales.BookListMissCopied(st.missCount.Peek()), false)
							}
						})
					})
					kit.PlainPrimaryButton(locales.BookListClose()).Label(locales.BookListCloseLabel()).OnClick(func() { st.importOpen.Set(false) })
				}, func() {
					kit.PlainButton(locales.BookListCancelButton()).OnClick(func() {
						if st.cancel != nil {
							st.cancel()
						}
					})
				})
			})
		})
	})
}
