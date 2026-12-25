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
	corenet "legado-mygo/core/net"
	"legado-mygo/locales"
)

func (a *App) openDetail(b *model.Book, fromShelf bool) {
	if b == nil {
		return
	}
	a.cancelDetail()
	a.prevTab = a.tab.Peek()
	a.fromShelf = fromShelf
	a.detailShowTOC.Set(false)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)

	// Check if already on shelf (by URL or by name+author).
	inShelf := false
	bookCopy := b.Clone()
	if a.cfg.Store != nil {
		if saved, err := a.cfg.Store.Book(b.URL); err == nil && saved != nil {
			bookCopy = saved.Clone()
			inShelf = true
		} else if saved, err := a.cfg.Store.BookByName(b.Name, b.Author); err == nil && saved != nil {
			bookCopy = saved.Clone()
			inShelf = true
		}
	}
	a.detailBook.Set(bookCopy)
	a.detailInShelf.Set(inShelf)
	a.detailSource.Set(nil)
	if a.cfg.Store != nil && !local.IsLocal(bookCopy) {
		if src, err := a.cfg.Store.Source(bookCopy.Origin); err == nil && canLogin(src) {
			a.detailSource.Set(src)
		}
	}

	// Load existing cached chapters right away if available.
	var cachedChs []*model.Chapter
	if a.cfg.Store != nil {
		cachedChs, _ = a.cfg.Store.Chapters(bookCopy.URL)
	}
	a.detailChapters.Set(cachedChs)
	a.screen.Set(ScreenDetail)

	a.loadDetailAsync(bookCopy, len(cachedChs) > 0)
	a.loadDetailReadTime(bookCopy.Name)
}

func (a *App) cancelDetail() {
	a.cancelDetailTitles()
	a.resetWebFileForDetail()
	if a.detailCancel != nil {
		a.detailCancel()
		a.detailCancel = nil
	}
	a.detailRun++
	a.cancelSourceSwitch()
	a.sourceSwitchOpen.Set(false)
	a.detailBusy.Set(false)
	if a.changeCover != nil && a.changeCover.open.Peek() {
		a.closeChangeCover()
	}
}

func (a *App) loadDetailAsync(b *model.Book, hasCached bool) {
	if b == nil {
		return
	}
	a.cancelDetail()
	ctx, cancel := host.WithTimeout(context.Background(), bookLoadTimeout)
	a.detailCancel = cancel
	a.detailBusy.Set(true)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)
	if len(a.detailChapters.Peek()) > 0 {
		a.refreshDetailTitles()
	}

	run := a.detailRun
	runPreUpdateJS := a.detailInShelf.Peek()
	post := func(fn func()) {
		a.post(func() {
			if run == a.detailRun { // else another book shows by now
				fn()
			}
		})
	}
	bookSnap := b.Clone()
	oldURL := bookSnap.URL
	go func() {
		defer cancel()

		if local.IsLocal(bookSnap) {
			chs, err := local.Chapters(bookSnap)
			if err == nil {
				bookSnap.TotalChapterNum = len(chs)
				if len(chs) > 0 {
					bookSnap.LatestChapterTitle = chs[len(chs)-1].Title
				}
			}
			apply := func(savedInShelf bool, saveErr error) {
				a.detailBusy.Set(false)
				if err != nil {
					a.detailErr.Set(locales.DetailReadLocalTocFailed(formatError(err)))
					return
				}
				a.detailBook.Set(bookSnap)
				a.detailChapters.Set(chs)
				a.refreshDetailTitles()
				if saveErr != nil {
					a.detailErr.Set(locales.DetailSaveFailed(formatError(saveErr)))
				}
				if savedInShelf {
					a.reloadShelf()
				}
			}
			post(func() {
				// Read detailInShelf on the UI goroutine after loading. When not
				// on the shelf, apply chapters in the same callback as the check
				// so an add-to-shelf tap right after cannot save an empty list.
				if err != nil || a.cfg.Store == nil || !a.detailInShelf.Peek() {
					apply(false, nil)
					return
				}
				go func() {
					saved, saveErr := a.cfg.Store.SaveRefreshedBook(oldURL, bookSnap, chs)
					post(func() {
						if !saved && saveErr == nil {
							a.detailInShelf.Set(false)
						}
						apply(saved, saveErr)
					})
				}()
			})
			return
		}

		if a.cfg.Store == nil || a.cfg.Engine == nil {
			post(func() {
				a.detailBusy.Set(false)
			})
			return
		}
		src, err := a.cfg.Store.Source(bookSnap.Origin)
		if err != nil || src == nil {
			post(func() {
				a.detailBusy.Set(false)
				if !hasCached {
					a.detailErr.Set(locales.DetailSourceNotFound())
				}
			})
			return
		}

		infoErr := a.cfg.Engine.Info(ctx, src, bookSnap, false)
		isWebFile := bookSnap.Type&model.BookWebFile != 0
		var chs []*model.Chapter
		var tocErr error
		if infoErr == nil && !isWebFile {
			// Android runs preUpdateJs here for a book on the shelf; it may change bookSnap.URL.
			chs, tocErr = a.cfg.Engine.Toc(ctx, src, bookSnap, runPreUpdateJS)
		}
		if err := infoErr; err == nil {
			err = tocErr
			if err != nil {
				infoErr = err
			}
		}
		if infoErr == nil {
			bookSnap.TotalChapterNum = len(chs)
			if len(chs) > 0 {
				bookSnap.LatestChapterTitle = chs[len(chs)-1].Title
			}
		}

		post(func() {
			// Whether to save is decided after the network work, from the shelf
			// signal on the UI goroutine. Not-saved branch updates detailChapters
			// before returning to the event loop so a later add sees them.
			if infoErr != nil || !a.detailInShelf.Peek() {
				a.detailBusy.Set(false)
				if infoErr != nil {
					if errors.Is(infoErr, context.Canceled) {
						return
					}
					a.detailCertErr.Set(errors.Is(infoErr, corenet.ErrCertificate))
					if hasCached {
						a.detailErr.Set(locales.DetailOfflineCacheShown(formatError(infoErr)))
					} else {
						a.detailErr.Set(locales.DetailFetchInfoFailed(formatError(infoErr)))
					}
					return
				}
				a.detailBook.Set(bookSnap)
				a.detailChapters.Set(chs)
				a.refreshDetailTitles()
				if isWebFile {
					a.startWebFileResolve(bookSnap)
				}
				return
			}
			go func() {
				savedInShelf, saveErr := a.cfg.Store.SaveRefreshedBook(oldURL, bookSnap, chs)
				if savedInShelf && bookSnap.URL != oldURL {
					// Also when the page was left meanwhile: the reader may be open.
					a.post(func() { a.moveOpenBookToNewURL(oldURL, bookSnap.URL) })
				}
				post(func() {
					a.detailBusy.Set(false)
					if !savedInShelf && saveErr == nil {
						a.detailInShelf.Set(false)
					}
					a.detailBook.Set(bookSnap)
					a.detailChapters.Set(chs)
					a.refreshDetailTitles()
					if isWebFile {
						a.startWebFileResolve(bookSnap)
					}
					if saveErr != nil {
						a.detailErr.Set(locales.DetailSaveFailed(formatError(saveErr)))
					}
					a.reloadShelf()
				})
			}()
		})
	}()
}

// moveOpenBookToNewURL re-points an open reader and an open detail page of
// oldURL to newURL (and their chapters' BookURL) on the UI goroutine, then saves
// the reader's current position once so position writes made between the DB key
// move and this callback are not lost.
func (a *App) moveOpenBookToNewURL(oldURL, newURL string) {
	if oldURL == "" || newURL == "" || oldURL == newURL {
		return
	}
	withBookURL := func(list []*model.Chapter) []*model.Chapter {
		out := make([]*model.Chapter, len(list))
		for i, ch := range list {
			if ch != nil {
				cp := ch.Clone()
				cp.BookURL = newURL
				out[i] = cp
			}
		}
		return out
	}
	if cur := a.detailBook.Peek(); cur != nil && cur.URL == oldURL {
		moved := cur.Clone()
		moved.URL = newURL
		a.detailBook.Set(moved)
		a.detailChapters.Set(withBookURL(a.detailChapters.Peek()))
	}
	rs := a.reader
	if rs == nil {
		return
	}
	if rb := rs.book.Peek(); rb != nil && rb.URL == oldURL {
		moved := rb.Clone()
		moved.URL = newURL
		rs.book.Set(moved)
		rs.chapters.Set(withBookURL(rs.chapters.Peek()))
		rs.persistProgress()
	}
}

func (a *App) applyDetailTXTTocReparsed(book *model.Book, chs []*model.Chapter) {
	if book == nil || a.screen.Peek() != ScreenDetail {
		return
	}
	cur := a.detailBook.Peek()
	if cur == nil || cur.URL != book.URL {
		return
	}
	a.detailBook.Set(book.Clone())
	a.detailChapters.Set(chs)
	if len(chs) == 0 {
		a.detailErr.Set(locales.DetailNoChaptersMatched())
	} else {
		a.detailErr.Set("")
	}
	a.refreshDetailTitles()
	if a.detailInShelf.Peek() {
		a.reloadShelf()
	}
}

// keepProgress gives b the reading progress on the shelf, which may be newer
// than b. Used only by detailView's TXT reparse callback before ReparseTXTChapters
// writes a full-row SaveBook of its clone.
func (a *App) keepProgress(b *model.Book) {
	saved, err := a.cfg.Store.Book(b.URL)
	if err != nil || saved == nil {
		return
	}
	b.DurChapterIndex, b.DurChapterPos = saved.DurChapterIndex, saved.DurChapterPos
	b.DurChapterTitle, b.DurChapterTime = saved.DurChapterTitle, saved.DurChapterTime
}

func (a *App) trustDetailCertAndRetry() {
	b := a.detailBook.Peek()
	if b == nil || a.cfg.Store == nil {
		return
	}
	if err := a.cfg.Store.SetAllowBadCert(b.Origin, true); err != nil {
		a.Toast(locales.DetailCertSaveFailed(formatError(err)), true)
		return
	}
	a.reloadSources()
	a.Toast(locales.DetailCertAllowedRetry(), false)
	a.loadDetailAsync(b, len(a.detailChapters.Peek()) > 0)
}

func (a *App) toggleDetailShelf() {
	b := a.detailBook.Peek()
	if b == nil || a.cfg.Store == nil {
		return
	}
	if a.detailInShelf.Peek() {
		a.askDetailRemoveFromShelf(b)
		return
	}
	if isWebFileBook(b) {
		a.openWebFileChoices(false, false)
		return
	}

	chs := a.detailChapters.Peek()
	b.TotalChapterNum = len(chs)
	if len(chs) > 0 {
		b.LatestChapterTitle = chs[len(chs)-1].Title
		if b.DurChapterTitle == "" {
			b.DurChapterTitle = chs[0].Title
		}
	}
	b.DurChapterTime = time.Now().UnixMilli()
	if err := a.cfg.Store.SaveBook(b); err != nil {
		a.Toast(locales.DetailAddShelfFailed(formatError(err)), true)
		return
	}
	if len(chs) > 0 {
		_ = a.cfg.Store.ReplaceChapters(b.URL, chs)
	}
	a.detailInShelf.Set(true)
	a.reloadShelf()
	a.Toast(locales.DetailAddedShelf(b.Name), false)
}

const (
	detailWideWidth float32 = 840
	wideBreakpoint          = 720
	bookLoadTimeout         = 35 * time.Second
)

func (a *App) refreshDetail() {
	b := a.detailBook.Peek()
	if b == nil || a.detailBusy.Peek() {
		return
	}
	if a.covers != nil {
		a.covers.retryBook(b)
	}
	a.loadDetailAsync(b, len(a.detailChapters.Peek()) > 0)
}

func (a *App) loginDetailSource() {
	src := a.detailSource.Peek()
	if src == nil {
		return
	}
	a.startLogin(src, func() {
		a.loadDetailAsync(a.detailBook.Peek(), len(a.detailChapters.Peek()) > 0)
	})
}

func (a *App) cacheDetailBook() {
	if a.cache == nil {
		return
	}
	if b := a.detailBook.Peek(); b != nil {
		a.cache.openBookDownload(b)
	}
}

func detailStarted(b *model.Book) bool {
	return b != nil && (b.DurChapterIndex > 0 || b.DurChapterPos > 0)
}

func detailDisplayTitle(titles map[string]string, ch *model.Chapter) string {
	if ch == nil {
		return ""
	}
	if titles != nil {
		if t := titles[chapterTitleKey(ch)]; t != "" {
			return t
		}
	}
	return ch.Title
}

func detailMetaLine(b *model.Book) string {
	if b == nil {
		return ""
	}
	var parts []string
	author := strings.TrimSpace(bookAuthorLabel(b))
	if author == "" {
		author = locales.DetailUnknownAuthor()
	}
	parts = append(parts, locales.DetailAuthor(author))
	if !local.IsLocal(b) && strings.TrimSpace(b.OriginName) != "" {
		parts = append(parts, locales.DetailOrigin(b.OriginName))
	}
	if strings.TrimSpace(b.Kind) != "" {
		parts = append(parts, b.Kind)
	}
	if strings.TrimSpace(b.WordCount) != "" {
		parts = append(parts, b.WordCount)
	}
	return strings.Join(parts, " · ")
}

func (a *App) detailView() {
	c := myui.Current()
	detailBack := func() {
		if a.sourceSwitchOpen.Peek() {
			a.sourceSwitchOpen.Set(false)
			return
		}
		if a.detailShowTOC.Peek() {
			a.detailShowTOC.Set(false)
			return
		}
		a.cancelDetail()
		a.screen.Set(ScreenMain)
	}
	myui.Shortcut(0, myui.KeyEscape, detailBack)
	myui.Shortcut(0, myui.KeyBack, detailBack)
	myui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		myui.Show(a.detailShowTOC, func() {
			b := a.detailBook.Peek()
			title := locales.DetailTocTitle()
			if b != nil {
				title = locales.DetailTocTitleNamed(b.Name)
			}
			a.tocPanelView(title, a.detailChapters, a.detailTitles, func() int {
				if cur := a.detailBook.Peek(); cur != nil {
					return cur.DurChapterIndex
				}
				return 0
			}, func() {
				a.detailShowTOC.Set(false)
			}, func(ch *model.Chapter) {
				a.detailShowTOC.Set(false)
				if cur := a.detailBook.Peek(); cur != nil {
					a.openReader(cur, a.detailChapters.Peek(), ch.Index, 0, a.detailInShelf.Peek())
				}
			}, a.detailBook, func(bm *model.Bookmark) {
				if cur := a.detailBook.Peek(); cur != nil {
					a.openReader(cur, a.detailChapters.Peek(), bm.ChapterIndex, bm.ChapterPos, a.detailInShelf.Peek())
					a.reader.jumpToBookmark(bm)
				}
			}, func(book *model.Book, chs []*model.Chapter) {
				a.applyDetailTXTTocReparsed(book, chs)
			}, func(snap *model.Book) {
				if a.cfg.Store != nil {
					a.keepProgress(snap)
				}
			}, false)
		}, func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.Background(func() s.Color { return kit.PageBackground() }),
			).Children(func() {
				a.detailHeader()
				wide := func() bool {
					return c.Size().Get().Width >= detailWideWidth
				}
				myui.Show(wide, func() {
					a.detailWideLayout()
				}, func() {
					a.detailMobileLayout()
				})
			})
		})
	})
}

func (a *App) detailHeader() {
	kit.PageHeader(func() string {
		if b := a.detailBook.Get(); b != nil && strings.TrimSpace(b.Name) != "" {
			return b.Name
		}
		return locales.DetailHeaderFallback()
	}, nil, func() {
		kit.IconButton(kit.ArrowLeft(), locales.DetailBack(), kit.Ghost, func() {
			a.cancelDetail()
			a.screen.Set(ScreenMain)
		})
	}, func() {
		refreshBtn := myui.ButtonBase().Label(locales.DetailRefresh()).Disabled(func() bool {
			return a.detailBusy.Get()
		}).OnClick(func() {
			a.refreshDetail()
		}).Style(
			kit.ButtonStyle(kit.Ghost, kit.MD),
			s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40), s.Padding(0),
		)
		refreshBtn.Children(func() {
			myui.Show(func() bool { return a.detailBusy.Get() }, func() {
				myui.Spinner().Label(locales.DetailRefreshing()).Style(s.Width(18), s.Height(18))
			}, func() {
				myui.Icon(kit.RefreshCw()).Style(s.Width(18), s.Height(18))
			})
		})
		kit.IconMenuButton(kit.MoreHorizontal(), locales.DetailMoreOptions(), kit.Ghost, func(m *myui.Menu) {
			b := a.detailBook.Peek()
			online := b != nil && !local.IsLocal(b)
			inShelf := a.detailInShelf.Peek()
			if online {
				m.Item(locales.DetailMenuSwitchSource()).OnClick(func() {
					a.openSourceSwitch()
				})
				m.Item(locales.SourceEditMenu()).OnClick(func() {
					a.openSourceEditByURL(b.Origin)
				})
			}
			if online && inShelf && !isWebFileBook(b) {
				m.Item(locales.DetailMenuOfflineCache()).OnClick(func() {
					a.cacheDetailBook()
				})
			}
			if inShelf {
				m.Item(locales.DetailMenuSetGroups()).OnClick(func() {
					a.openBookGroupPicker(a.detailBook.Peek())
				})
			}
			if b != nil && a.export != nil {
				m.Item(locales.ExportBookMenu()).OnClick(func() {
					a.export.openForBook(b)
				})
			}
			if b != nil {
				m.Item(locales.ChangeCoverTitle()).OnClick(func() {
					a.openChangeCover()
				})
			}
			if a.detailSource.Peek() != nil {
				m.Item(locales.DetailMenuLoginSource()).OnClick(func() {
					a.loginDetailSource()
				})
			}
			if a.remote != nil {
				a.remote.detailRemoteMenuItems(m)
			}
			if inShelf {
				m.Separator()
				m.Item(locales.DetailMenuRemoveShelf()).Danger().OnClick(func() {
					if cur := a.detailBook.Peek(); cur != nil {
						a.askDetailRemoveFromShelf(cur)
					}
				})
			}
		}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
	}).Style(s.NoShrink(true))
}

func (a *App) detailLoadingView() {
	myui.Column().Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(12),
		s.Padding(24, 16),
	).Children(func() {
		myui.Spinner().Label(locales.DetailLoading())
		myui.Text(locales.DetailLoadingEllipsis()).Style(
			s.FontSize(13),
			s.TextColor(s.Palette.TextMuted),
			s.TextAlign(s.Center),
		)
	})
}

func (a *App) detailErrorBanner() {
	myui.Show(func() bool { return a.detailErr.Get() != "" }, func() {
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Background(s.Palette.Surface),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Danger),
			s.Radius(kit.Radius2XL),
			s.Gap(8),
		).Children(func() {
			myui.Text(func() string { return a.detailErr.Get() }).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.Danger),
			)
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				kit.Button(locales.DetailRetry(), kit.Outline, kit.SM, func() { a.refreshDetail() })
				myui.Show(func() bool { return a.detailCertErr.Get() }, func() {
					kit.Button(locales.DetailTrustCertRetry(), kit.Primary, kit.SM, func() {
						a.trustDetailCertAndRetry()
					})
				})
			})
		})
	})
}

func (a *App) detailShelfButton(variant kit.ButtonVariant) myui.Element {
	label := func() string {
		if a.detailInShelf.Get() {
			return locales.DetailRemoveShelf()
		}
		if isWebFileBook(a.detailBook.Get()) {
			return locales.WebFileDownloadShelf()
		}
		return locales.DetailAddShelf()
	}
	return kit.PlainButton(label).OnClick(func() {
		a.toggleDetailShelf()
	}).Style(kit.ButtonStyle(variant, kit.MD))
}

func (a *App) detailReadButton() myui.Element {
	label := func() string {
		b := a.detailBook.Get()
		if isWebFileBook(b) {
			return locales.WebFileDownloadRead()
		}
		if b != nil && detailStarted(b) {
			return locales.DetailContinueReading()
		}
		return locales.DetailStartReading()
	}
	disabled := func() bool {
		if isWebFileBook(a.detailBook.Get()) {
			return a.webFile != nil && a.webFile.downloading.Get()
		}
		return len(a.detailChapters.Get()) == 0
	}
	return kit.PlainButton(label).Disabled(disabled).OnClick(func() {
		b := a.detailBook.Peek()
		if isWebFileBook(b) {
			a.openWebFileChoices(true, false)
			return
		}
		chs := a.detailChapters.Peek()
		if b != nil && len(chs) > 0 {
			a.openReader(b, chs, b.DurChapterIndex, b.DurChapterPos, a.detailInShelf.Peek())
		}
	}).Style(kit.ButtonStyle(kit.Primary, kit.MD))
}

func (a *App) detailHeroCard(showActions bool) {
	kit.Card(false, func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(12)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start)).Children(func() {
				a.dynamicCoverView(func() *model.Book {
					return a.detailBook.Get()
				}, detailCoverWidth, detailCoverHeight, coverDetailMaxSide)
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(7)).Children(func() {
					myui.Text(func() string {
						if cur := a.detailBook.Get(); cur != nil {
							return cur.Name
						}
						return ""
					}).Label(func() string {
						cur := a.detailBook.Get()
						if cur == nil {
							return locales.DetailTitleA11yPrefix()
						}
						return locales.DetailTitleA11y(cur.Name)
					}).Style(
						s.FontSize(20),
						s.FontWeight(s.Bold),
						s.TextColor(s.Palette.Text),
						s.LineHeight(1.25),
					)
					myui.Text(func() string {
						return detailMetaLine(a.detailBook.Get())
					}).Style(
						s.FontSize(12),
						s.TextColor(s.Palette.TextMuted),
						s.LineHeight(1.4),
					)
					a.detailBadges()
					myui.Text(func() string {
						chs := a.detailChapters.Get()
						cur := a.detailBook.Get()
						if len(chs) > 0 {
							return locales.DetailLatest(detailDisplayTitle(a.detailTitles.Get(), chs[len(chs)-1]))
						}
						if cur != nil && cur.LatestChapterTitle != "" {
							return locales.DetailLatest(cur.LatestChapterTitle)
						}
						if a.detailBusy.Get() && len(chs) == 0 {
							return locales.DetailLoadingEllipsis()
						}
						return locales.DetailNoTocInfo()
					}).Style(
						s.FontSize(13),
						s.TextColor(s.Palette.Accent),
						s.LineHeight(1.4),
					)
				})
			})
			if showActions {
				myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					a.detailShelfButton(kit.Outline).Style(s.NoShrink(true))
					a.detailReadButton().Style(s.Grow(1), s.MinWidth(0))
				})
			}
		})
	})
}

func (a *App) detailBadges() {
	myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
		myui.Show(func() bool { return a.detailBook.Get() != nil }, func() {
			kit.Badge(func() string {
				if b := a.detailBook.Get(); b != nil {
					return shelfOriginLabel(b)
				}
				return ""
			}, kit.Neutral)
		})
		myui.Show(a.detailInShelf, func() {
			kit.Badge(locales.DetailInShelf(), kit.Success)
		}, func() {
			kit.Badge(locales.DetailNotInShelf(), kit.Neutral)
		})
		myui.Show(func() bool { return len(a.detailChapters.Get()) > 0 }, func() {
			kit.Badge(func() string {
				return locales.DetailChapterCount(len(a.detailChapters.Get()))
			}, kit.Accent)
		})
		myui.Show(func() bool { return a.detailReadTime.Get() > 0 }, func() {
			kit.Badge(func() string {
				return locales.DetailReadDuration(formatReadDuration(a.detailReadTime.Get()))
			}, kit.Accent)
		})
		myui.Show(a.detailInShelf, func() {
			myui.Dynamic(func() {
				cur := a.detailBook.Get()
				if cur == nil {
					return
				}
				groups := a.bookGroups.Get()
				var assigned []*model.BookGroup
				for _, g := range groups {
					if g != nil && g.GroupID > 0 && cur.Group&g.GroupID != 0 {
						assigned = append(assigned, g)
					}
				}
				myui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					if len(assigned) == 0 {
						kit.Badge(locales.DetailUngrouped(), kit.Neutral)
						return
					}
					for _, g := range assigned {
						kit.Badge(g.GroupName, kit.Neutral)
					}
				})
			})
		})
	})
}

func (a *App) detailIntroCard() {
	kit.Card(false, func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(8)).Children(func() {
			myui.Text(locales.DetailSummary()).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			myui.Text(func() string {
				if b := a.detailBook.Get(); b != nil && strings.TrimSpace(b.Intro) != "" {
					return strings.TrimSpace(b.Intro)
				}
				return locales.DetailNoSummary()
			}).Style(
				s.FontSize(14),
				s.LineHeight(1.65),
				s.Dynamic(func() s.Attr {
					if b := a.detailBook.Get(); b != nil && strings.TrimSpace(b.Intro) != "" {
						return s.TextColor(s.Palette.Text)
					}
					return s.TextColor(s.Palette.TextMuted)
				}),
			)
		})
	})
}

func (a *App) detailDirectoryPreviewCard() {
	kit.Card(false, func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(8)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Text(locales.DetailTocTitle()).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1))
			})
			myui.Show(func() bool { return detailStarted(a.detailBook.Get()) }, func() {
				myui.Text(func() string {
					cur := a.detailBook.Get()
					if !detailStarted(cur) {
						return ""
					}
					chs := a.detailChapters.Get()
					idx := cur.DurChapterIndex
					title := cur.DurChapterTitle
					if idx >= 0 && idx < len(chs) {
						title = detailDisplayTitle(a.detailTitles.Get(), chs[idx])
					}
					if title == "" {
						return locales.DetailCurrentChapter(idx + 1)
					}
					return locales.DetailCurrentChapterWithTitle(idx+1, title)
				}).Style(s.FontSize(13), s.TextColor(s.Palette.Accent), s.SingleLine(true))
			})
			myui.Show(func() bool { return len(a.detailChapters.Get()) > 0 }, func() {
				myui.Dynamic(func() {
					n := len(a.detailChapters.Get())
					label := locales.DetailViewFullToc(n)
					kit.ListRowLabeled(kit.List(), label, locales.DetailAllChaptersSubtitle(), nil, label, func() {
						a.detailShowTOC.Set(true)
					})
				})
			})
			myui.Show(func() bool {
				return len(a.detailChapters.Get()) == 0 && !a.detailBusy.Get()
			}, func() {
				myui.Text(locales.DetailEmptyToc()).Style(
					s.FontSize(13),
					s.TextColor(s.Palette.TextMuted),
				)
			})
		})
	})
}

func (a *App) detailMobileLayout() {
	loading := func() bool {
		return a.detailBusy.Get() && len(a.detailChapters.Get()) == 0
	}
	myui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		myui.Show(loading, func() {
			a.detailLoadingView()
		}, func() {
			myui.ScrollView().
				Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
					s.Padding(12),
					s.Gap(12),
				).Children(func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					a.detailErrorBanner()
					a.detailHeroCard(false)
					a.detailIntroCard()
					myui.Show(func() bool { return isWebFileBook(a.detailBook.Get()) }, func() {
						a.detailWebFilePanel()
					}, func() {
						a.detailDirectoryPreviewCard()
					})
				})
			})
		})
		a.detailStickyBar()
	})
}

func (a *App) detailStickyBar() {
	myui.Row().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.Padding(10, 14),
		s.Gap(10),
		s.Align(s.Center),
	).Children(func() {
		kit.BottomBarEdge()
		a.detailShelfButton(kit.Outline).Style(s.NoShrink(true))
		a.detailReadButton().Style(s.Grow(1), s.MinWidth(0))
	})
}

func (a *App) detailWideLayout() {
	myui.Row().Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinHeight(0),
		s.Align(s.Stretch),
	).Children(func() {
		myui.Column().Style(
			s.Width(360),
			s.NoShrink(true),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Overflow(s.Clip),
			s.BorderWidth(0, 1, 0, 0),
			s.BorderColor(s.Palette.Border),
		).Children(func() {
			myui.ScrollView().
				Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
					s.Padding(14, 16, 14, 12),
					s.Gap(12),
				).Children(func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					a.detailErrorBanner()
					a.detailHeroCard(true)
					a.detailIntroCard()
				})
			})
		})
		myui.Column().Style(
			s.Grow(1),
			s.Height(s.Fill),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Padding(14, 12, 16, 14),
		).Children(func() {
			myui.Show(func() bool { return isWebFileBook(a.detailBook.Get()) }, func() {
				a.detailWebFilePanel()
			}, func() {
				a.detailDirectoryPanel()
			})
		})
	})
}

type detailTOCEntry struct {
	chapter *model.Chapter
	title   string
}

func sameDetailTOCEntries(a, b []detailTOCEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].chapter != b[i].chapter || a[i].title != b[i].title {
			return false
		}
	}
	return true
}

func (a *App) detailDirectoryPanel() {
	reversed := myui.NewSignal(false)
	filter := myui.NewSignal("")
	entries := myui.NewMemoFunc(func() []detailTOCEntry {
		src := a.detailChapters.Get()
		titles := a.detailTitles.Get()
		q := strings.ToLower(strings.TrimSpace(filter.Get()))
		rev := reversed.Get()
		out := make([]detailTOCEntry, 0, len(src))
		for i := range src {
			idx := i
			if rev {
				idx = len(src) - 1 - i
			}
			ch := src[idx]
			if ch == nil {
				continue
			}
			title := detailDisplayTitle(titles, ch)
			if q != "" && !strings.Contains(strings.ToLower(title), q) &&
				!strings.Contains(strings.ToLower(ch.Title), q) {
				continue
			}
			out = append(out, detailTOCEntry{chapter: ch, title: title})
		}
		return out
	}, sameDetailTOCEntries)

	kit.Card(false, func() {
		myui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Grow(1),
			s.MinHeight(0),
		).Children(func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(12, 14),
				s.Gap(8),
				s.Align(s.Center),
				s.Wrap(true),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				myui.Text(func() string {
					return locales.DetailWideTocTitle(len(a.detailChapters.Get()))
				}).Style(
					s.FontSize(16),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Grow(1),
					s.MinWidth(0),
				)
				kit.PlainButton(func() string {
					if reversed.Get() {
						return locales.DetailAscending()
					}
					return locales.DetailDescending()
				}).OnClick(func() {
					reversed.Update(func(v bool) bool { return !v })
				}).Style(kit.ButtonStyle(kit.Ghost, kit.SM))
				kit.PlainButton(func() string {
					return locales.DetailViewFullToc(len(a.detailChapters.Get()))
				}).Disabled(func() bool {
					return len(a.detailChapters.Get()) == 0
				}).OnClick(func() {
					a.detailShowTOC.Set(true)
				}).Style(kit.ButtonStyle(kit.Outline, kit.SM))
			})
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(8, 14),
				s.Gap(6),
				s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				textInput(filter).
					Search().
					Placeholder(locales.DetailSearchPlaceholder()).
					Label(locales.DetailSearchLabel()).
					Style(s.Grow(1), s.MinWidth(0))
				myui.Show(func() bool { return strings.TrimSpace(filter.Get()) != "" }, func() {
					smallIconButton(kit.X(), locales.DetailClearSearch(), func() {
						filter.Set("")
					})
				})
			})
			myui.Show(func() bool {
				return a.detailBusy.Get() && len(a.detailChapters.Get()) == 0
			}, func() {
				a.detailLoadingView()
			}, func() {
				myui.Show(func() bool { return len(entries.Get()) == 0 }, func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Grow(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(8),
						s.Padding(24, 16),
					).Children(func() {
						myui.Text(func() string {
							if len(a.detailChapters.Get()) == 0 {
								return locales.DetailNoTocInfo()
							}
							return locales.DetailNoMatchingChapters()
						}).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextAlign(s.Center))
						myui.Text(func() string {
							if len(a.detailChapters.Get()) == 0 {
								return locales.DetailRefreshOrCheckRules()
							}
							return locales.DetailTryAnotherKeyword()
						}).Style(
							s.FontSize(13),
							s.TextColor(s.Palette.TextMuted),
							s.TextAlign(s.Center),
						)
					})
				}, func() {
					list := myui.List(entries, func(entry detailTOCEntry) string {
						return fmt.Sprintf("%d:%s", entry.chapter.Index, entry.chapter.URL)
					}, func(entry detailTOCEntry, _ myui.ListRow) {
						item := entry.chapter
						displayTitle := entry.title
						myui.Row().Label(locales.DetailChapterA11y(displayTitle)).OnClick(func() {
							cur := a.detailBook.Peek()
							if cur != nil {
								a.openReader(cur, a.detailChapters.Peek(), item.Index, 0, a.detailInShelf.Peek())
							}
						}).Style(
							s.Width(s.Fill),
							s.Padding(10, 14),
							s.BorderWidth(0, 0, 1, 0),
							s.BorderColor(s.Palette.Border),
							s.Gap(8),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.Palette.SurfaceHover)),
							s.Pressed(s.Background(s.Palette.SurfacePressed)),
							s.Dynamic(func() s.Attr {
								cur := a.detailBook.Get()
								if cur != nil && cur.DurChapterIndex == item.Index {
									return s.Background(s.Palette.Selection)
								}
								return s.Background(s.Transparent)
							}),
						).Children(func() {
							myui.Text(fmt.Sprintf("%d.", item.Index+1)).Style(
								s.FontSize(12),
								s.TextColor(s.Palette.TextMuted),
								s.NoShrink(true),
							)
							myui.Text(displayTitle).Style(
								s.Grow(1),
								s.SingleLine(true),
								s.MinWidth(0),
								s.FontSize(14),
								s.Dynamic(func() s.Attr {
									cur := a.detailBook.Get()
									if cur != nil && cur.DurChapterIndex == item.Index {
										return s.Of(s.TextColor(s.Palette.Accent), s.FontWeight(s.Semibold))
									}
									return s.TextColor(s.Palette.Text)
								}),
							)
							myui.Show(func() bool {
								list := a.detailChapters.Get()
								for i := range list {
									if list[i] != nil && list[i].URL == item.URL {
										return list[i].IsVip && !list[i].IsPay
									}
								}
								return false
							}, func() {
								myui.Badge(locales.PayChapterLockedBadge())
							})
						})
					})
					list.Style(
						s.Grow(1),
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.MinHeight(0),
					)
				})
			})
		})
	}).Style(s.Grow(1), s.Height(s.Fill), s.MinHeight(0))
}
