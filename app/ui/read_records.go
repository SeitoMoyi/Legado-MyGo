package ui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/backup"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

const readRecordSortKey = backup.SettingReadRecordSort

type readRecordState struct {
	query       *myui.Signal[string]
	sortMode    *myui.Signal[int]
	enabled     *myui.Signal[bool]
	records     *myui.Signal[[]store.ReadRecord]
	total       *myui.Signal[int64]
	bookCount   *myui.Signal[int]
	busy        *myui.Signal[bool]
	errMsg      *myui.Signal[string]
	deleteName  *myui.Signal[string]
	clearPrompt *myui.Signal[bool]

	run uint64
}

func loadReadRecordSort(db *store.Store) int {
	if db != nil {
		if raw, ok, err := db.Setting(readRecordSortKey); err == nil && ok {
			if mode, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && mode >= 0 && mode <= 2 {
				return mode
			}
		}
	}
	return 0
}

func newReadRecordState(db *store.Store) *readRecordState {
	enabled := true
	sortMode := loadReadRecordSort(db)
	if db != nil {
		if raw, ok, err := db.Setting(readRecordEnabledKey); err == nil {
			enabled = parseReadRecordEnabled(raw, ok)
		}
	}
	return &readRecordState{
		query:       myui.NewSignal(""),
		sortMode:    myui.NewSignal(sortMode),
		enabled:     myui.NewSignal(enabled),
		records:     myui.NewSignalFunc([]store.ReadRecord(nil), nil),
		total:       myui.NewSignal(int64(0)),
		bookCount:   myui.NewSignal(0),
		busy:        myui.NewSignal(false),
		errMsg:      myui.NewSignal(""),
		deleteName:  myui.NewSignal(""),
		clearPrompt: myui.NewSignal(false),
	}
}

func (a *App) openReadRecords() {
	if a.readRecords == nil {
		return
	}
	a.readRecords.query.Set("")
	a.readRecords.errMsg.Set("")
	a.readRecords.deleteName.Set("")
	a.readRecords.clearPrompt.Set(false)
	if a.settingsPage != nil {
		a.settingsPage.Set(settingsHome)
	}
	a.screen.Set(ScreenReadRecords)
	a.reloadReadRecords()
}

func (a *App) closeReadRecords() {
	if a.readRecords != nil {
		a.readRecords.run++
		a.readRecords.deleteName.Set("")
		a.readRecords.clearPrompt.Set(false)
		a.readRecords.busy.Set(false)
	}
	if a.settingsPage != nil {
		a.settingsPage.Set(settingsHome)
	}
	a.screen.Set(ScreenMain)
}

func (a *App) reloadReadRecords() {
	if a.readRecords == nil || a.cfg.Store == nil {
		return
	}
	state := a.readRecords
	state.run++
	run := state.run
	query := strings.TrimSpace(state.query.Peek())
	state.busy.Set(true)
	state.errMsg.Set("")
	go func() {
		all, errAll := a.cfg.Store.ReadRecords("")
		total, errTotal := a.cfg.Store.ReadRecordsTotal()
		filtered := all
		var errSearch error
		if errAll == nil && query != "" {
			filtered, errSearch = a.cfg.Store.ReadRecords(query)
		}
		err := errAll
		if err == nil {
			err = errTotal
		}
		if err == nil {
			err = errSearch
		}
		a.post(func() {
			if run != state.run {
				return
			}
			state.busy.Set(false)
			if err != nil {
				state.errMsg.Set(locales.RecordLoadFailed(formatError(err)))
				return
			}
			state.records.Set(filtered)
			state.total.Set(total)
			state.bookCount.Set(len(all))
		})
	}()
}

func sortReadRecords(records []store.ReadRecord, mode int) []store.ReadRecord {
	out := append([]store.ReadRecord(nil), records...)
	collator := collate.New(language.SimplifiedChinese)
	byName := func(i, j int) int {
		return collator.CompareString(out[i].BookName, out[j].BookName)
	}
	switch mode {
	case 1:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].ReadTime != out[j].ReadTime {
				return out[i].ReadTime > out[j].ReadTime
			}
			return byName(i, j) < 0
		})
	case 2:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].LastRead != out[j].LastRead {
				return out[i].LastRead > out[j].LastRead
			}
			return byName(i, j) < 0
		})
	default:
		sort.SliceStable(out, func(i, j int) bool { return byName(i, j) < 0 })
	}
	return out
}

func (a *App) setReadRecordSort(mode int) {
	if mode < 0 || mode > 2 || a.readRecords == nil {
		return
	}
	if a.cfg.Store != nil {
		if err := a.cfg.Store.SetSetting(readRecordSortKey, strconv.Itoa(mode)); err != nil {
			a.Toast(locales.RecordSaveSortFailed(formatError(err)), true)
			return
		}
	}
	a.readRecords.sortMode.Set(mode)
}

func (a *App) setReadRecordEnabled(enabled bool) bool {
	if a.readRecords == nil {
		return false
	}
	if a.cfg.Store == nil {
		a.Toast(locales.RecordDbNotReady(), true)
		return false
	}
	if err := a.cfg.Store.SetSetting(readRecordEnabledKey, strconv.FormatBool(enabled)); err != nil {
		a.Toast(locales.RecordSaveEnabledFailed(formatError(err)), true)
		return false
	}
	a.readRecords.enabled.Set(enabled)
	if a.readTime != nil {
		a.readTime.setEnabled(enabled)
	}
	return true
}

func (a *App) deleteReadRecord(bookName string) {
	if a.cfg.Store == nil || a.readRecords == nil {
		return
	}
	state := a.readRecords
	state.deleteName.Set("")
	state.busy.Set(true)
	go func() {
		err := a.cfg.Store.DeleteReadRecord(bookName)
		a.post(func() {
			state.busy.Set(false)
			if err != nil {
				state.errMsg.Set(locales.RecordDeleteFailed(formatError(err)))
				a.Toast(state.errMsg.Peek(), true)
				return
			}
			a.Toast(locales.RecordDeleted(bookName), false)
			a.reloadReadRecords()
		})
	}()
}

func (a *App) clearReadRecords() {
	if a.cfg.Store == nil || a.readRecords == nil {
		return
	}
	state := a.readRecords
	state.clearPrompt.Set(false)
	state.busy.Set(true)
	go func() {
		err := a.cfg.Store.ClearReadRecords()
		a.post(func() {
			state.busy.Set(false)
			if err != nil {
				state.errMsg.Set(locales.RecordClearFailed(formatError(err)))
				a.Toast(state.errMsg.Peek(), true)
				return
			}
			a.Toast(locales.RecordCleared(), false)
			a.reloadReadRecords()
		})
	}()
}

func (a *App) openReadRecord(bookName string) {
	if a.cfg.Store == nil {
		return
	}
	go func() {
		books, err := a.cfg.Store.Books()
		a.post(func() {
			if err != nil {
				if a.readRecords != nil {
					a.readRecords.errMsg.Set(locales.RecordFindShelfBookFailed(formatError(err)))
				}
				a.Toast(locales.RecordFindShelfBookFailed(formatError(err)), true)
				return
			}
			for _, book := range books {
				if book.Name == bookName {
					a.openReaderFromShelf(book)
					return
				}
			}
			a.closeReadRecords()
			a.tab.Set(TabSearch)
			a.applySearchScope("", false)
			a.searchQuery.Set(bookName)
			a.StartSearch(bookName)
		})
	}()
}

func (a *App) readRecordsView() {
	state := a.readRecords
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeReadRecords() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeReadRecords() })
	myui.Watch(func() string { return state.query.Get() }, func(query, previous string) {
		if query != previous {
			a.reloadReadRecords()
		}
	})

	sorted := myui.NewMemoFunc(func() []store.ReadRecord {
		return sortReadRecords(state.records.Get(), state.sortMode.Get())
	}, nil)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.RecordTitle(), nil, locales.RecordBack(), func() { a.closeReadRecords() }, func() {
			kit.Button(locales.RecordClearAll(), kit.Ghost, kit.SM, func() { state.clearPrompt.Set(true) }).
				Label(locales.RecordClearAllA11y()).Disabled(func() bool {
				return state.total.Get() == 0 || state.busy.Get()
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(16), s.Gap(12)).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(760),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(kit.Radius2XL),
				s.Gap(10),
			).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
					myui.Text(func() string {
						return locales.RecordTotalTime(formatReadDuration(state.total.Get()))
					}).Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Text(func() string {
						return locales.RecordBookCount(state.bookCount.Get())
					}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})

				saved := state.enabled.Peek()
				kit.Switch(state.enabled, locales.RecordTrackEnabled())
				myui.Watch(func() bool { return state.enabled.Get() }, func(enabled, _ bool) {
					if enabled == saved {
						return
					}
					if !a.setReadRecordEnabled(enabled) {
						state.enabled.Set(saved)
						return
					}
					saved = enabled
				})

				myui.TextInput(state.query).Placeholder(locales.RecordSearchPlaceholder()).Label(locales.RecordSearchLabel()).Style(kit.SearchField(), s.Width(s.Fill))
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					myui.Text(locales.RecordSort()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
					for _, item := range []struct {
						mode  int
						label string
					}{
						{0, locales.RecordSortName()},
						{1, locales.RecordSortDuration()},
						{2, locales.RecordSortRecent()},
					} {
						mode := item.mode
						kit.PlainButton(item.label).OnClick(func() { a.setReadRecordSort(mode) }).Style(s.Dynamic(func() s.Attr {
							if state.sortMode.Get() == mode {
								return selectedButtonStyle()
							}
							return s.Of()
						}))
					}
				})
			})

			myui.Show(func() bool { return state.errMsg.Get() != "" }, func() {
				myui.Text(state.errMsg).Style(
					s.Width(s.Fill),
					s.MaxWidth(760),
					s.Margin(0, s.AutoMargin),
					s.Padding(10, 12),
					s.Background(s.Palette.Surface),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Danger),
					s.Radius(kit.Radius2XL),
					s.FontSize(13),
					s.TextColor(s.Palette.Danger),
				)
			})

			myui.Show(func() bool { return state.busy.Get() && len(state.records.Get()) == 0 }, func() {
				myui.Text(locales.RecordLoading()).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			}, func() {
				myui.Show(func() bool { return len(sorted.Get()) == 0 }, func() {
					myui.Show(func() bool { return strings.TrimSpace(state.query.Get()) != "" }, func() {
						myui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
							myui.Text(locales.RecordNoMatch()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
							myui.Text(locales.RecordNoMatchDesc()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
						})
					}, func() {
						myui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
							myui.Text(locales.RecordEmpty()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
							myui.Text(locales.RecordEmptyDesc()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
						})
					})
				}, func() {
					myui.List(sorted, func(record store.ReadRecord) string { return record.BookName }, func(record store.ReadRecord, _ myui.ListRow) {
						a.readRecordRow(record)
					}).Style(s.Grow(1), s.Width(s.Fill), s.MaxWidth(760), s.Margin(0, s.AutoMargin))
				})
			})
		})
	})

	myui.DialogFor(state.deleteName, func(bookName string, panel myui.Element) {
		panel.Label(locales.RecordDeleteDialogTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.RecordDeleteDialogTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.RecordDeleteDialogBody(bookName)).Style(s.FontSize(14))
		myui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.RecordCancel()).OnClick(func() { state.deleteName.Set("") })
			kit.PlainPrimaryButton(locales.RecordConfirmDelete()).Label(locales.RecordDeleteConfirmA11y()).OnClick(func() { a.deleteReadRecord(bookName) })
		})
	})
	keyboardDialog(state.clearPrompt, func(panel myui.Element) {
		panel.Label(locales.RecordClearAllA11y()).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.RecordClearDialogTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.RecordClearDialogBody()).Style(s.FontSize(14))
		myui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.RecordCancel()).OnClick(func() { state.clearPrompt.Set(false) })
			kit.PlainPrimaryButton(locales.RecordConfirmClear()).Label(locales.RecordClearConfirmA11y()).OnClick(func() { a.clearReadRecords() })
		})
	})
}

func (a *App) readRecordRow(record store.ReadRecord) {
	myui.Column().Label(locales.RecordRowA11y(record.BookName)).OnClick(func() { a.openReadRecord(record.BookName) }).Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Margin(0, 0, 8, 0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(kit.Radius2XL),
		s.Gap(6),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			myui.Text(record.BookName).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
			kit.PlainButton(locales.RecordDelete()).Label(locales.RecordDeleteA11y(record.BookName)).OnClick(func() {
				a.readRecords.deleteName.Set(record.BookName)
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(14), s.GapY(4)).Children(func() {
			myui.Text(locales.RecordReadDuration(formatReadDuration(record.ReadTime))).Style(s.FontSize(13), s.TextColor(s.Palette.Accent))
			if record.LastRead > 0 {
				myui.Text(locales.RecordLastRead(time.UnixMilli(record.LastRead).In(time.Local).Format("2006-01-02"))).Style(
					s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
		})
	})
}
