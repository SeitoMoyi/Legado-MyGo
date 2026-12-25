package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const shelfGridPadX float32 = 12

type shelfGridRow struct {
	Key    string
	Cols   int
	CardW  float32
	Pad    float32
	CoverW float32
	CoverH float32
	Books  []*model.Book
}

func shelfGridGap(cols int) float32 {
	switch cols {
	case 6:
		return 4
	case 5:
		return 6
	case 4:
		return 8
	default:
		return 10
	}
}

func shelfGridContentWidth(viewWidth float32) float32 {
	contentW := viewWidth - 2*shelfGridPadX
	if viewWidth >= wideBreakpoint {
		contentW -= sidebarWidth
	}
	if contentW < 120 {
		contentW = 120
	}
	return contentW
}

func shelfGridCardPad(cardW float32) float32 {
	switch {
	case cardW < 60:
		return 1
	case cardW < 76:
		return 4
	default:
		return 6
	}
}

func shelfGridMetrics(viewWidth float32, cols int) (cardW, pad, coverW, coverH float32) {
	cols = max(1, min(cols, 6))
	contentW := shelfGridContentWidth(viewWidth)
	gap := shelfGridGap(cols)
	cardW = (contentW - gap*float32(cols-1)) / float32(cols)
	if cardW < 40 {
		cardW = 40
	}
	pad = shelfGridCardPad(cardW)
	coverW = max(cardW-2*pad-2, float32(48))
	coverH = coverW * 4 / 3
	return
}

func sameBookOrder(a, b []*model.Book) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameBookGroups(a, b []*model.BookGroup) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x == nil || y == nil {
			if x != y {
				return false
			}
			continue
		}
		if x.GroupID != y.GroupID || x.GroupName != y.GroupName || x.Cover != y.Cover ||
			x.Order != y.Order || x.EnableRefresh != y.EnableRefresh || x.Show != y.Show || x.BookSort != y.BookSort {
			return false
		}
	}
	return true
}

func sameGridRows(a, b []shelfGridRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key {
			return false
		}
	}
	return true
}

func (a *App) reloadShelf() {
	if a.cfg.Store == nil {
		return
	}
	list, err := a.cfg.Store.Books()
	if err == nil {
		a.books.Set(list)
	}
}

// ImportLocalFiles imports local TXT or EPUB paths in a background goroutine.
func (a *App) ImportLocalFiles(paths []string) {
	a.ImportLocalFilesDone(paths, nil)
}

// ImportLocalFilesDone imports paths and calls done after the result has been
// posted to the UI. It lets platform entry points clear temporary de-duplication
// state after an import has really finished.
func (a *App) ImportLocalFilesDone(paths []string, done func()) {
	if len(paths) == 0 || a.cfg.Store == nil {
		if done != nil {
			done()
		}
		return
	}
	a.shelfBusy.Set(true)
	a.shelfStatus.Set(locales.ShelfImporting())
	go func() {
		var imported int
		var lastURL string
		var errs []string
		for _, p := range paths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if local.IsArchiveFile(p) {
				entries, err := local.ListArchiveBooks(p)
				if err != nil {
					errs = append(errs, locales.ShelfImportFileError(filepath.Base(p), formatError(err)))
					continue
				}
				if len(entries) == 0 {
					errs = append(errs, locales.ShelfImportFileError(filepath.Base(p), locales.ArchiveZipNoBooks()))
					continue
				}
				for _, e := range entries {
					b, err := local.ImportArchiveBook(context.Background(), a.cfg.Store, p, e.Name, a.cfg.UserDataDir)
					if err != nil {
						errs = append(errs, locales.ShelfImportFileError(e.Name, formatError(err)))
						continue
					}
					imported++
					lastURL = b.URL
				}
				continue
			}
			b, _, err := local.ImportToStorePersistent(a.cfg.Store, p, a.cfg.UserDataDir)
			if err != nil {
				errs = append(errs, locales.ShelfImportFileError(filepath.Base(p), formatError(err)))
				continue
			}
			imported++
			lastURL = b.URL
		}
		list, _ := a.cfg.Store.Books()
		a.post(func() {
			if done != nil {
				defer done()
			}
			a.finishShelfImport(list, imported, lastURL, errs)
		})
	}()
}

func (a *App) pickLocalBookFiles() {
	exts := []string{"txt", "epub", "mobi", "azw3", "azw", "zip", "rar"}
	if runtime.GOOS == "android" {
		// Android knows no type for azw3 and azw and greys them out. It gives them
		// the type of "bin", application/octet-stream.
		exts = append(exts, "bin")
	}
	go func() {
		paths, err := a.cfg.PickFiles(locales.ArchiveZipPickFilesTitle(), exts)
		if err != nil {
			if !isPickerCancel(err) {
				a.Toast(locales.ShelfPickFilesFailed(formatError(err)), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		a.post(func() {
			a.handlePickedLocalFiles(paths)
		})
	}()
}

// shelfRefreshTimeout bounds one book's chapter refresh, not the whole run.
var shelfRefreshTimeout = 45 * time.Second

func (a *App) refreshShelfTOC() {
	if a.covers != nil {
		a.covers.retryAll()
	}
	if a.shelfBusy.Peek() || a.cfg.Store == nil || a.cfg.Engine == nil {
		return
	}
	active := a.activeBookGroup()
	if !active.EnableRefresh {
		msg := locales.ShelfGroupRefreshDisabled(bookGroupLabel(active))
		a.shelfStatus.Set(msg)
		a.Toast(msg, false)
		return
	}
	groups := a.bookGroups.Peek()
	mask := customGroupMask(groups)
	groupBooks := model.FilterBooksByGroup(a.books.Peek(), active.GroupID, mask)
	var online []*model.Book
	for _, b := range groupBooks {
		if !local.IsLocal(b) && b.CanUpdate {
			online = append(online, b.Clone())
		}
	}
	if len(online) == 0 {
		msg := locales.ShelfNoUpdatableBooks()
		if active.GroupID != model.BookGroupAll {
			msg = locales.ShelfGroupNoUpdatableBooks(bookGroupLabel(active))
		}
		a.Toast(msg, false)
		return
	}
	threads := model.Clamp(a.prefs.Peek().ThreadCount, model.MinThreads, model.MaxThreads)
	a.shelfBusy.Set(true)
	a.shelfRefreshBusy.Set(true)
	a.shelfStatus.Set(locales.ShelfUpdatingCount(len(online)))
	go func() {
		const (
			tocSkipped = iota
			tocUpdated
			tocFailed
		)
		refreshOne := func(b *model.Book) int {
			oldURL := b.URL
			ctx, cancel := host.WithTimeout(context.Background(), shelfRefreshTimeout)
			ctx = host.WithSilent(ctx)
			defer cancel()
			src, err := a.cfg.Store.Source(b.Origin)
			if err != nil || src == nil {
				_ = a.cfg.Store.MarkBookUpdateError(oldURL)
				return tocFailed
			}
			chs, err := a.cfg.Engine.Toc(ctx, src, b, true)
			if err != nil || len(chs) == 0 {
				_ = a.cfg.Store.MarkBookUpdateError(oldURL)
				return tocFailed
			}
			oldTotal := b.TotalChapterNum
			b.Type &^= model.BookUpdateError
			if len(chs) > oldTotal {
				b.LatestChapterTime = time.Now().UnixMilli()
			}
			b.TotalChapterNum = len(chs)
			b.LatestChapterTitle = chs[len(chs)-1].Title
			b.LastCheckTime = time.Now().UnixMilli()
			saved, err := a.cfg.Store.SaveRefreshedBook(oldURL, b, chs)
			if err != nil {
				_ = a.cfg.Store.MarkBookUpdateError(oldURL)
				return tocFailed
			}
			if !saved { // deleted or switched source meanwhile; neither updated nor failed
				return tocSkipped
			}
			if newURL := b.URL; newURL != oldURL {
				// At once, not after the whole run: a reader closed before then
				// would save its progress under the old address.
				a.post(func() { a.moveOpenBookToNewURL(oldURL, newURL) })
			}
			return tocUpdated
		}

		jobs := make(chan *model.Book)
		var wg sync.WaitGroup
		var mu sync.Mutex
		updated, failed := 0, 0
		for i := 0; i < threads; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for b := range jobs {
					outcome := refreshOne(b)
					mu.Lock()
					switch outcome {
					case tocUpdated:
						updated++
					case tocFailed:
						failed++
					}
					mu.Unlock()
				}
			}()
		}
		for _, b := range online {
			jobs <- b
		}
		close(jobs)
		wg.Wait()

		list, _ := a.cfg.Store.Books()
		a.post(func() {
			a.shelfBusy.Set(false)
			a.shelfRefreshBusy.Set(false)
			a.books.Set(list)
			msg := locales.ShelfUpdateDone(updated)
			if failed > 0 {
				msg += locales.ShelfUpdateFailedCount(failed)
			}
			a.shelfStatus.Set(msg)
			a.Toast(msg, failed > 0)
		})
	}()
}

func (a *App) removeFromShelf(b *model.Book) {
	a.deleteBookFromShelf(b, false)
}

func (a *App) deleteBookFromShelf(b *model.Book, fromDetail bool) {
	if b == nil || a.cfg.Store == nil {
		return
	}
	if err := a.cfg.Store.DeleteBook(b.URL); err != nil {
		a.Toast(locales.ShelfRemoveFailed(formatError(err)), true)
		return
	}
	if fromDetail {
		if cur := a.detailBook.Peek(); cur != nil && cur.URL == b.URL {
			a.detailInShelf.Set(false)
			a.Toast(locales.ShelfRemoved(), false)
		} else {
			a.Toast(locales.ShelfRemovedNamed(b.Name), false)
		}
	} else {
		a.Toast(locales.ShelfRemovedNamed(b.Name), false)
	}
	a.reloadShelf()
}

func (a *App) moveShelfBook(b *model.Book, action string) {
	if b == nil || a.cfg.Store == nil {
		return
	}
	groups := a.bookGroups.Peek()
	active := activeBookGroupOf(groups, a.prefs.Peek().ActiveBookGroup)
	if model.RealBookSort(active.BookSort, a.prefs.Peek().BookshelfSort) != model.BookshelfSortManual {
		return
	}
	list := model.SortBooks(model.FilterBooksByGroup(a.books.Peek(), active.GroupID, customGroupMask(groups)), model.BookshelfSortManual)
	idx := slices.IndexFunc(list, func(x *model.Book) bool { return x != nil && x.URL == b.URL })
	if idx < 0 {
		return
	}
	urls := make([]string, len(list))
	for i, x := range list {
		urls[i] = x.URL
	}
	switch action {
	case "up":
		if idx == 0 {
			return
		}
		urls[idx], urls[idx-1] = urls[idx-1], urls[idx]
	case "down":
		if idx >= len(urls)-1 {
			return
		}
		urls[idx], urls[idx+1] = urls[idx+1], urls[idx]
	case "top":
		if idx == 0 {
			return
		}
		url := urls[idx]
		copy(urls[1:idx+1], urls[0:idx])
		urls[0] = url
	default:
		return
	}
	if err := a.cfg.Store.ReorderBooks(urls); err != nil {
		a.Toast(locales.ShelfReorderFailed(formatError(err)), true)
		return
	}
	a.reloadShelf()
}

func (a *App) shelfView() {
	c := myui.Current()
	filtered := myui.NewMemoFunc(func() []*model.Book {
		books := a.books.Get()
		groups := a.bookGroups.Get()
		p := a.prefs.Get()
		active := activeBookGroupOf(groups, p.ActiveBookGroup)
		list := model.FilterBooksByGroup(books, active.GroupID, customGroupMask(groups))
		return model.SortBooks(list, model.RealBookSort(active.BookSort, p.BookshelfSort))
	}, sameBookOrder)
	sortMode := myui.NewMemoFunc(func() int {
		groups := a.bookGroups.Get()
		p := a.prefs.Get()
		return model.RealBookSort(activeBookGroupOf(groups, p.ActiveBookGroup).BookSort, p.BookshelfSort)
	}, nil)
	isGrid := myui.NewMemoFunc(func() bool {
		return a.prefs.Get().BookshelfLayout > model.BookshelfLayoutList
	}, nil)
	visibleGroups := myui.NewMemoFunc(func() []*model.BookGroup {
		groups := a.bookGroups.Get()
		if len(groups) == 0 {
			groups = model.DefaultBookGroups()
		}
		books := a.books.Get()
		p := a.prefs.Get()
		mask := customGroupMask(groups)
		activeID := activeBookGroupOf(groups, p.ActiveBookGroup).GroupID
		out := make([]*model.BookGroup, 0, len(groups))
		for _, g := range groups {
			if g == nil {
				continue
			}
			if g.GroupID == model.BookGroupAll {
				out = append(out, g)
				continue
			}
			if !g.Show {
				continue
			}
			if g.GroupID < 0 {
				if g.GroupID == activeID || len(model.FilterBooksByGroup(books, g.GroupID, mask)) > 0 {
					out = append(out, g)
				}
				continue
			}
			out = append(out, g)
		}
		if findBookGroup(out, model.BookGroupAll) == nil {
			all := activeBookGroupOf(nil, model.BookGroupAll)
			out = append([]*model.BookGroup{all}, out...)
		}
		return out
	}, sameBookGroups)
	gridRows := myui.NewMemoFunc(func() []shelfGridRow {
		books := filtered.Get()
		layout := a.prefs.Get().BookshelfLayout
		cols := layout + 2
		if cols < 3 {
			cols = 3
		}
		if cols > 6 {
			cols = 6
		}
		width := c.Size().Get().Width
		if width <= 0 {
			width = 360
		}
		cardW, pad, coverW, coverH := shelfGridMetrics(width, cols)
		rows := make([]shelfGridRow, 0, (len(books)+cols-1)/cols)
		for i := 0; i < len(books); i += cols {
			end := min(i+cols, len(books))
			chunk := books[i:end]
			urls := make([]string, len(chunk))
			for j, b := range chunk {
				urls[j] = b.URL
			}
			key := fmt.Sprintf("%d:%.1f:%.1f:%.1f:%d:%s", cols, cardW, pad, coverW, i, strings.Join(urls, "\x00"))
			rows = append(rows, shelfGridRow{
				Key:    key,
				Cols:   cols,
				CardW:  cardW,
				Pad:    pad,
				CoverW: coverW,
				CoverH: coverH,
				Books:  chunk,
			})
		}
		return rows
	}, sameGridRows)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		kit.PageHeader(func() myui.Element {
			return myui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				myui.Text(locales.ShelfTitle()).Style(
					s.FontSize(20),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.NoShrink(true),
				)
				count := kit.Badge(func() string { return fmt.Sprintf("%d", len(filtered.Get())) }, kit.Neutral)
				count.Label(func() string { return locales.ShelfGroupCount(len(filtered.Get())) })
			})
		}, nil, nil, func() {
			wide := func() bool {
				return c.Size().Get().Width >= kit.AdaptiveBreakpoint
			}
			refreshBtn := myui.ButtonBase().Label(locales.ShelfRefreshTOC()).Disabled(a.shelfBusy).OnClick(func() {
				a.refreshShelfTOC()
			}).Style(
				kit.ButtonStyle(kit.Ghost, kit.MD),
				s.Dynamic(func() s.Attr {
					if wide() {
						return s.Of(s.MinHeight(40), s.MinWidth(40), s.Padding(0, 12), s.Gap(6))
					}
					return s.Of(s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40), s.Padding(0))
				}),
			)
			refreshBtn.Children(func() {
				myui.Show(func() bool { return a.shelfRefreshBusy.Get() }, func() {
					myui.Spinner().Label(locales.ShelfRefreshingTOC()).Style(s.Width(18), s.Height(18))
				}, func() {
					myui.Icon(kit.RefreshCw()).Style(s.Width(18), s.Height(18))
				})
				myui.Show(wide, func() {
					myui.Text(locales.ShelfRefresh()).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))
				})
			})
			importBtn := kit.AdaptiveButton(kit.Plus(), locales.ShelfImport(), locales.ShelfImportLocal(), kit.Ghost, func() {
				a.pickLocalBookFiles()
			})
			importBtn.Disabled(a.shelfBusy)
			kit.IconMenuButton(kit.MoreHorizontal(), locales.ShelfMoreOptions(), kit.Ghost, func(m *myui.Menu) {
				m.Item(locales.BookListImportMenu()).OnClick(func() { a.openBookListImport() })
				m.Item(locales.BookListExportMenu()).OnClick(func() { a.openBookListExport() })
				m.Separator()
				m.Item(locales.ShelfMenuLayoutSort()).OnClick(func() { a.shelf.layoutOpen.Set(true) })
				m.Item(locales.ShelfMenuManageGroups()).OnClick(func() { a.shelf.manageOpen.Set(true) })
				m.Separator()
				m.Item(locales.ShelfMenuOfflineCache()).OnClick(func() { a.cache.openScreen() })
				m.Item(locales.RemoteMenuOpen()).OnClick(func() { a.remote.openScreen() })
				if w := c.Size().Peek().Width; w > 0 && w < wideBreakpoint {
					m.Separator()
					m.Item(locales.ShelfMenuToggleTheme()).OnClick(func() { a.toggleDayNight() })
				}
			}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
		})

		// Single-row group tab bar; extra tabs scroll horizontally on phones.
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(2, 16, 8, 16),
			s.Gap(6),
			s.Align(s.Center),
			s.Overflow(s.ScrollX),
		).Children(func() {
			myui.For(visibleGroups, func(g *model.BookGroup) int64 { return g.GroupID }, func(g *model.BookGroup) {
				group := *g
				name := bookGroupLabel(g)
				kit.PlainButton(name).Label(locales.ShelfGroupTabA11y(name)).OnClick(func() {
					a.setActiveBookGroup(group.GroupID)
				}).Style(
					s.Padding(6, 14),
					s.FontSize(13),
					s.Radius(kit.RadiusPill),
					s.MinHeight(34),
					s.BorderWidth(0),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if a.prefs.Get().ActiveBookGroup == group.GroupID {
							return selectedButtonStyle()
						}
						return s.Of(
							s.Background(s.Palette.SurfaceHover),
							s.TextColor(s.Palette.Text),
						)
					}),
				)
			})
		})

		// Status banner
		myui.Show(func() bool { return a.shelfStatus.Get() != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(4, 8, 4, 12),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
				s.Gap(8),
				s.Align(s.Center),
			).Children(func() {
				myui.Text(a.shelfStatus).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12),
					s.TextColor(s.Palette.TextMuted),
				)
				closeBtn := kit.IconButton(kit.X(), locales.ShelfDismissStatus(), kit.Ghost, func() { a.shelfStatus.Set("") })
				closeBtn.Style(s.Width(28), s.Height(28), s.MinWidth(28), s.MinHeight(28))
			})
		})

		// Book list or empty state
		myui.Show(func() bool { return len(a.books.Get()) == 0 }, func() {
			kit.EmptyState(kit.BookOpen(), locales.ShelfEmptyTitle(), locales.ShelfEmptyDesc(), func() {
				kit.Button(locales.ShelfImportLocalBooks(), kit.Primary, kit.MD, func() {
					a.pickLocalBookFiles()
				})
			}, func() {
				kit.Button(locales.ShelfGoSearch(), kit.Ghost, kit.MD, func() {
					a.tab.Set(TabSearch)
				})
				kit.Button(locales.ShelfManageSources(), kit.Ghost, kit.MD, func() {
					a.tab.Set(TabSources)
				})
			})
		}, func() {
			myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				kit.EmptyState(kit.BookOpen(), locales.ShelfGroupEmptyTitle(), locales.ShelfGroupEmptyDesc(), func() {
					kit.Button(locales.ShelfAllBooks(), kit.Outline, kit.MD, func() {
						a.setActiveBookGroup(model.BookGroupAll)
					})
					manageBtn := kit.Button(locales.ShelfManageGroups(), kit.Outline, kit.MD, func() {
						a.shelf.manageOpen.Set(true)
					})
					manageBtn.Label(locales.ShelfManageShelfGroups())
				})
			}, func() {
				myui.Show(isGrid, func() {
					gridList := myui.List(gridRows, func(r shelfGridRow) string { return r.Key }, func(r shelfGridRow, _ myui.ListRow) {
						a.shelfGridRow(r, sortMode)
					})
					gridList.TrackScroll(a.shelfScroll)
					gridList.Style(s.Grow(1), s.Width(s.Fill), s.Padding(10, shelfGridPadX))
					myui.Watch(func() string { return a.shelfReveal.Get() }, func(url, _ string) {
						if url == "" {
							return
						}
						for i, r := range gridRows.Peek() {
							if slices.IndexFunc(r.Books, func(b *model.Book) bool { return b.URL == url }) >= 0 {
								gridList.ScrollTo(i, s.Start)
								break
							}
						}
						a.shelfReveal.Set("")
					})
				}, func() {
					list := myui.List(filtered, func(b *model.Book) string { return b.URL }, func(b *model.Book, _ myui.ListRow) {
						a.shelfBookRow(b, sortMode)
					})
					list.TrackScroll(a.shelfScroll)
					list.Style(s.Grow(1), s.Width(s.Fill), s.Padding(2, 6, 12, 6))
					// Show a book just imported: the list keeps its place as it grows.
					myui.Watch(func() string { return a.shelfReveal.Get() }, func(url, _ string) {
						if url == "" {
							return
						}
						if i := slices.IndexFunc(filtered.Peek(), func(b *model.Book) bool { return b.URL == url }); i >= 0 {
							list.ScrollTo(i, s.Start)
						}
						a.shelfReveal.Set("")
					})
				})
			})
		})
	})
}

func shelfOriginLabel(b *model.Book) string {
	originLabel := b.OriginName
	if local.IsLocal(b) {
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(b.URL), "."))
		if ext == "" {
			ext = "TXT"
		}
		originLabel = locales.ShelfOriginLocal(ext)
	}
	if originLabel == "" {
		originLabel = locales.ShelfOriginUnknown()
	}
	return originLabel
}

func shelfProgressShort(b *model.Book) string {
	if b.TotalChapterNum <= 0 {
		return locales.ShelfNotStarted()
	}
	idx := b.DurChapterIndex + 1
	if idx < 0 {
		idx = 0
	}
	if idx > b.TotalChapterNum {
		idx = b.TotalChapterNum
	}
	return locales.ShelfProgressShort(idx, b.TotalChapterNum)
}

func shelfGridBadge(b *model.Book) (string, kit.Tone, bool) {
	if b.Type&model.BookUpdateError != 0 {
		return locales.ShelfUpdateFailed(), kit.Danger, true
	}
	if local.IsLocal(b) {
		return locales.ShelfLocal(), kit.Neutral, true
	}
	return "", kit.Neutral, false
}

func (a *App) shelfManualSortControls(b *model.Book, size float32, compact bool) {
	if b == nil {
		return
	}
	up := kit.IconButton(kit.ArrowUp(), locales.ShelfMoveUpBookA11y(b.Name), kit.Ghost, func() { a.moveShelfBook(b, "up") })
	up.Style(s.Width(size), s.Height(size), s.MinWidth(size), s.MinHeight(size))
	down := kit.IconButton(kit.ArrowDown(), locales.ShelfMoveDownBookA11y(b.Name), kit.Ghost, func() { a.moveShelfBook(b, "down") })
	down.Style(s.Width(size), s.Height(size), s.MinWidth(size), s.MinHeight(size))
	top := kit.Button(locales.ShelfMoveTop(), kit.Ghost, kit.XS, func() { a.moveShelfBook(b, "top") })
	top.Label(locales.ShelfMoveTopBookA11y(b.Name))
	if compact {
		top.Style(s.Height(size), s.MinHeight(size), s.Padding(0, 5), s.FontSize(10))
	} else {
		top.Style(s.Height(size), s.MinHeight(size), s.Padding(0, 8), s.FontSize(11))
	}
}

func (a *App) shelfBookRow(b *model.Book, sortMode *myui.Memo[int]) {
	kit.SeeThrough(func() { a.shelfSwipeRow(b, sortMode) })
}

func (a *App) shelfSwipeRow(b *model.Book, sortMode *myui.Memo[int]) {
	author := bookAuthorLabel(b)
	if author == "" {
		author = locales.ShelfUnknownAuthor()
	}
	meta := author
	if b.LatestChapterTitle != "" {
		meta += locales.ShelfLatestSuffix(b.LatestChapterTitle)
	}
	progress := locales.ShelfNotStartedReading()
	if b.TotalChapterNum > 0 {
		chTitle := b.DurChapterTitle
		if chTitle == "" {
			chTitle = locales.ShelfChapterNumber(b.DurChapterIndex + 1)
		}
		progress = locales.ShelfProgressDetail(chTitle, b.DurChapterIndex+1, b.TotalChapterNum)
	}

	state := &mobile.SwipeState{}
	mobile.SwipeRow(state, mobile.SwipeOptions{
		Trailing: []mobile.SwipeAction{{
			Label:       locales.ShelfDelete(),
			Icon:        kit.Trash2(),
			Destructive: true,
			OnTap: func() {
				state.Close()
				a.askRemoveBook(b, false)
			},
		}},
	}, func() {
		card := kit.FlatRow(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				kit.BindPress(myui.Row().Label(locales.ShelfOpenBookA11y(b.Name)), func() {
					a.openReaderFromShelf(b)
				}, func() {
					a.openDetail(b, true)
				}).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Padding(9, 10),
					s.Gap(12),
					s.Align(s.Center),
					s.Reverse(true),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
					s.Pressed(s.Background(s.Palette.SurfacePressed)),
				).Children(func() {
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						myui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
							myui.Text(b.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
							if local.IsLocal(b) {
								kit.Badge(locales.ShelfLocal(), kit.Neutral)
							} else {
								kit.Badge(shelfOriginLabel(b), kit.Neutral)
							}
							if b.Type&model.BookUpdateError != 0 {
								kit.Badge(locales.ShelfUpdateFailed(), kit.Danger)
							}
						})
						myui.Text(meta).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						myui.Text(progress).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
					})
					a.bookCoverView(b, shelfCoverWidth, shelfCoverHeight, coverListMaxSide)
				})
			})
			myui.Show(func() bool { return sortMode.Get() == model.BookshelfSortManual }, func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(4, 8, 4, 12),
					s.Gap(4),
					s.Justify(s.End),
					s.Align(s.Center),
				).Children(func() {
					a.shelfManualSortControls(b, 32, false)
				})
			})
		})
		card.Style(s.Margin(0, 0, 2, 0))
	})
}

func (a *App) shelfGridRow(row shelfGridRow, sortMode *myui.Memo[int]) {
	myui.Row().Style(
		s.Width(s.Fill),
		s.Gap(shelfGridGap(row.Cols)),
		s.Align(s.Start),
		s.Margin(0, 0, 10, 0),
	).Children(func() {
		for _, b := range row.Books {
			a.shelfGridCard(b, row, sortMode)
		}
	})
}

func (a *App) shelfGridCard(b *model.Book, row shelfGridRow, sortMode *myui.Memo[int]) {
	pad := row.Pad
	if pad <= 0 {
		pad = shelfGridCardPad(row.CardW)
	}
	titleSize := 12
	if row.CardW < 68 {
		titleSize = 10
	} else if row.CardW > 112 {
		titleSize = 13
	}
	manualSize := float32(30)
	if row.CardW < 68 {
		manualSize = 24
	}

	card := kit.FlatRow(func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(pad), s.Gap(3)).Children(func() {
			kit.BindPress(myui.Column().Label(locales.ShelfOpenBookA11y(b.Name)), func() {
				a.openReaderFromShelf(b)
			}, func() {
				a.openDetail(b, true)
			}).Style(
				s.Width(s.Fill),
				s.Gap(3),
				s.Align(s.Stretch),
				s.Cursor(s.CursorPointer),
			).Children(func() {
				myui.Box().Style(
					s.Width(row.CoverW),
					s.Height(row.CoverH),
					s.AlignSelf(s.Center),
					s.NoShrink(true),
				).Children(func() {
					a.bookCoverView(b, row.CoverW, row.CoverH, coverListMaxSide)
					if label, tone, ok := shelfGridBadge(b); ok {
						myui.Box().Style(s.Position(s.Absolute), s.Left(3), s.Top(3)).Children(func() {
							badge := kit.Badge(label, tone)
							badge.Style(s.FontSize(8), s.Padding(1, 4))
						})
					}
				})
				myui.Text(b.Name).Style(
					s.Width(s.Fill),
					s.FontSize(titleSize),
					s.FontWeight(s.Semibold),
					s.MaxLines(2),
					s.LineHeight(1.15),
				)
			})
			myui.Show(func() bool { return sortMode.Get() == model.BookshelfSortManual }, func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Gap(2),
					s.Wrap(true),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					a.shelfManualSortControls(b, manualSize, true)
				})
			})
		})
	})
	card.Style(s.Width(row.CardW), s.NoShrink(true), s.AlignSelf(s.Start))
}
