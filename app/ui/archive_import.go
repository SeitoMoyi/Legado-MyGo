package ui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

type zipImportState struct {
	open    *myui.Signal[bool]
	loading *myui.Signal[bool]
	zipName *myui.Signal[string]
	entries *myui.Signal[[]local.ZipBookEntry]
	listErr *myui.Signal[string]

	zipPath string // UI goroutine only
	run     int    // UI goroutine only; drops late listing results
}

func (a *App) zipImportUI() *zipImportState {
	st := a.shelf
	if st.zipImport == nil {
		st.zipImport = &zipImportState{
			open:    myui.NewSignal(false),
			loading: myui.NewSignal(false),
			zipName: myui.NewSignal(""),
			entries: myui.NewSignalFunc[[]local.ZipBookEntry](nil, slices.Equal),
			listErr: myui.NewSignal(""),
		}
	}
	return st.zipImport
}

// handlePickedLocalFiles runs on the UI goroutine after the file picker returns.
// A single picked ZIP opens an entry chooser; multi-selections import directly.
func (a *App) handlePickedLocalFiles(paths []string) {
	if len(paths) == 1 && strings.EqualFold(filepath.Ext(strings.TrimSpace(paths[0])), ".zip") {
		a.openZipBookChooser(strings.TrimSpace(paths[0]))
		return
	}
	a.ImportLocalFiles(paths)
}

func (a *App) openZipBookChooser(zipPath string) {
	if a.cfg.Store == nil || zipPath == "" {
		return
	}
	st := a.zipImportUI()
	st.zipPath = zipPath
	st.run++
	run := st.run
	st.zipName.Set(filepath.Base(zipPath))
	st.entries.Set(nil)
	st.listErr.Set("")
	st.loading.Set(true)
	st.open.Set(true)

	go func() {
		entries, err := local.ListZipBookEntries(zipPath)
		a.post(func() {
			if st.run != run || !st.open.Peek() {
				return
			}
			st.loading.Set(false)
			switch {
			case err != nil:
				st.listErr.Set(formatError(err))
			case len(entries) == 0:
				st.open.Set(false)
				msg := locales.ArchiveZipNoBooks()
				a.shelfStatus.Set(msg)
				a.Toast(msg, true)
			case len(entries) == 1:
				st.open.Set(false)
				a.importZipSelection(zipPath, []string{entries[0].Name})
			default:
				st.entries.Set(entries)
			}
		})
	}()
}

func (a *App) importZipSelection(zipPath string, names []string) {
	if len(names) == 0 || a.cfg.Store == nil {
		return
	}
	a.shelfBusy.Set(true)
	a.shelfStatus.Set(locales.ShelfImporting())
	go func() {
		var imported int
		var lastURL string
		var errs []string
		for _, name := range names {
			b, err := local.ImportZipEntryToStore(context.Background(), a.cfg.Store, zipPath, name, a.cfg.UserDataDir)
			if err != nil {
				errs = append(errs, locales.ShelfImportFileError(name, formatError(err)))
				continue
			}
			imported++
			lastURL = b.URL
		}
		list, _ := a.cfg.Store.Books()
		a.post(func() { a.finishShelfImport(list, imported, lastURL, errs) })
	}()
}

// finishShelfImport applies background import results on the UI goroutine.
func (a *App) finishShelfImport(list []*model.Book, imported int, lastURL string, errs []string) {
	a.shelfBusy.Set(false)
	a.books.Set(list)
	a.shelfReveal.Set(lastURL)
	if imported > 0 && len(errs) == 0 {
		msg := locales.ShelfImportedCount(imported)
		a.shelfStatus.Set(msg)
		a.Toast(msg, false)
	} else if imported > 0 {
		msg := locales.ShelfImportedPartial(imported, len(errs), errs[0])
		a.shelfStatus.Set(msg)
		a.Toast(msg, true)
	} else if len(errs) > 0 {
		msg := locales.ShelfImportFailed(errs[0])
		a.shelfStatus.Set(msg)
		a.Toast(msg, true)
	} else {
		a.shelfStatus.Set("")
	}
}

func (a *App) zipImportDialog() {
	st := a.zipImportUI()
	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Label(locales.ArchiveZipChooseTitle()).Style(
			s.Width(440),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text(locales.ArchiveZipChooseTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return locales.ArchiveZipChooseBody(st.zipName.Get())
		}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(320)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				myui.Dynamic(func() {
					switch {
					case st.loading.Get():
						myui.Text(locales.ArchiveZipLoading()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
					case st.listErr.Get() != "":
						myui.Text(st.listErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
					default:
						for _, entry := range st.entries.Get() {
							name := entry.Name
							kit.PlainButton(name).Label(locales.ArchiveZipEntryA11y(name)).OnClick(func() {
								st.run++
								st.open.Set(false)
								a.importZipSelection(st.zipPath, []string{name})
							}).Style(s.Width(s.Fill))
						}
					}
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(func() {
				st.run++
				st.open.Set(false)
			})
		})
	})
}
