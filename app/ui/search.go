package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/locales"
)

func (a *App) reloadKeywords() {
	if a.cfg.Store == nil {
		return
	}
	list, err := a.cfg.Store.Keywords()
	if err == nil {
		if len(list) > 12 {
			list = list[:12]
		}
		a.keywords.Set(list)
	}
}

func (a *App) deleteKeyword(word string) {
	if a.cfg.Store == nil {
		return
	}
	if err := a.cfg.Store.DeleteKeyword(word); err != nil {
		a.Toast(locales.SearchDeleteHistoryFailed(formatError(err)), true)
		return
	}
	a.reloadKeywords()
}

func (a *App) clearKeywords() {
	if a.cfg.Store == nil {
		return
	}
	if err := a.cfg.Store.ClearKeywords(); err != nil {
		a.Toast(locales.SearchClearHistoryFailed(formatError(err)), true)
		return
	}
	a.reloadKeywords()
	a.searchClearOpen.Set(false)
}

func (a *App) toggleSearchAggregate() {
	a.searchAggregate.Set(!a.searchAggregate.Peek())
	if a.searchScroll != nil {
		a.searchScroll.ScrollTo(0, 0)
	}
}

func (a *App) openSearchSourcePicker(items []*model.SearchBook) {
	if len(items) == 0 {
		return
	}
	a.searchPickItems = append([]*model.SearchBook(nil), items...)
	a.searchPickName = items[0].Name
	a.searchPickOpen.Set(true)
}

const (
	searchThreads = 4
	searchTimeout = 30 * time.Second // for one page of one source
)

// searchSourceState tracks one source's next page in the current search. Only
// the UI thread touches it.
type searchSourceState struct {
	src      *model.BookSource
	nextPage int
	loading  bool
	done     bool
	err      string // why nextPage did not load
	seen     map[string]bool
}

func (st *searchSourceState) idle() bool { return !st.done && !st.loading }

// StartSearch loads only the first page from every source. Later pages are
// requested by loadMoreSearch so a broad query stays responsive.
func (a *App) StartSearch(rawKey string) {
	key := strings.TrimSpace(rawKey)
	if key == "" {
		a.Toast(locales.SearchEmptyKeyword(), false)
		return
	}
	if a.cfg.Store == nil || a.cfg.Engine == nil {
		return
	}
	if a.covers != nil {
		a.covers.retryAll()
	}
	a.cancelSearch()
	a.searchSources = nil
	a.searchSeen = map[string]bool{}
	a.searchPrompts = host.NewPromptScope()
	a.searchResults.Set(nil)
	a.searchErrors.Set(nil)
	a.searchCanLoadMore.Set(false)
	a.searchFollows.Set(false)
	a.searchErrDismiss.Set(false)
	a.searchErrorsOpen.Set(false)
	a.searchPickOpen.Set(false)
	a.searchKey = key
	a.searchSkipped = 0

	scope := model.ParseSearchScope(a.searchScope.Peek())
	allSearchable, err := a.cfg.Store.SearchableSources()
	if err != nil {
		a.searchStatus.Set(locales.SearchLoadSourcesFailed(formatError(err)))
		return
	}
	res := model.ResolveSearchScope(scope, allSearchable)
	if res.Changed {
		a.searchScope.Set(string(res.Scope))
		if err := a.cfg.Store.SetSetting(model.SearchScopeSetting, string(res.Scope)); err != nil {
			a.Toast(locales.SearchSaveScopeFailed(formatError(err)), true)
		}
	}
	if res.MissingSource {
		a.searchStatus.Set(locales.SearchScopeSourceMissing())
		return
	}
	searchable := res.Sources
	if res.Scope.IsAll() {
		allSources, _ := a.cfg.Store.Sources()
		for _, src := range allSources {
			if src.Unsupported() != "" {
				a.searchSkipped++
			}
		}
	}
	if len(searchable) == 0 {
		msg := locales.SearchNoSearchableSources()
		if a.searchSkipped > 0 {
			msg = locales.SearchNoSearchableSourcesSkipped(a.searchSkipped)
		}
		a.searchStatus.Set(msg)
		return
	}

	_ = a.cfg.Store.AddKeyword(key)
	a.reloadKeywords()
	for _, src := range searchable {
		a.searchSources = append(a.searchSources, &searchSourceState{src: src, nextPage: 1, seen: map[string]bool{}})
	}
	a.loadMoreSearch()
}

// loadMoreSearch asks every source that has more for its next page. Sources
// go on by themselves: one that is slow to answer does not hold the others.
func (a *App) loadMoreSearch() {
	if a.searchCtx == nil { // a new search, or going on after a stop
		ctx, cancel := context.WithCancel(context.Background())
		ctx = host.WithPromptScope(ctx, a.searchPrompts)
		a.searchCancel = cancel
		a.searchCtx, a.searchSlots = ctx, make(chan struct{}, searchThreads)
	}
	ctx, slots, run, key := a.searchCtx, a.searchSlots, a.searchRun, a.searchKey
	for _, st := range a.searchSources {
		if !st.idle() {
			continue
		}
		st.loading, st.err = true, ""
		src, page := st.src, st.nextPage
		go func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			one, done := host.WithTimeout(ctx, searchTimeout)
			found, err := a.cfg.Engine.Search(one, src, key, page)
			done()
			<-slots
			if err == nil && ctx.Err() == nil && len(found) > 0 {
				_ = a.cfg.Store.SaveSearchBooks(found...)
			}
			a.post(func() {
				if run != a.searchRun { // stopped, or another search since
					return
				}
				st.loading = false
				a.takeSearchPage(st, page, found, err)
				if a.searchWantMore && st.err == "" && !st.done {
					a.searchWantMore = false
					a.loadMoreSearch()
					return
				}
				a.showSearchState("")
			})
		}()
	}
	a.showSearchState("")
}

// searchEndReached is for the user scrolling to the last results. If all the
// sources are busy, the next page follows the first answer: the list tells of
// its end only once.
func (a *App) searchEndReached() {
	for _, st := range a.searchSources {
		if st.idle() {
			a.loadMoreSearch()
			return
		}
	}
	a.searchWantMore = a.searchBusy.Peek()
}

// takeSearchPage adds what one source answered. After an error the source
// keeps its place, so loading more asks for the same page again.
func (a *App) takeSearchPage(st *searchSourceState, page int, found []*model.SearchBook, err error) {
	if err != nil {
		var status *source.StatusError
		if page > 1 && errors.As(err, &status) && status.Code == http.StatusNotFound {
			st.done = true // how some sites answer for the page after the last
			return
		}
		st.err = fmt.Sprintf("[%s] %s", st.src.Name, formatError(err))
		return
	}
	results := a.searchResults.Peek()
	fresh := false
	for _, item := range found {
		if item == nil || item.URL == "" || st.seen[item.URL] {
			continue
		}
		st.seen[item.URL] = true
		fresh = true
		if !a.searchSeen[item.URL] {
			a.searchSeen[item.URL] = true
			results = append(results, item)
		}
	}
	// A source without pages answers with the same books for each.
	if !fresh {
		st.done = true
		return
	}
	st.nextPage = page + 1
	a.searchResults.Set(results)
}

// showSearchState tells how far the sources are, after what.
func (a *App) showSearchState(what string) {
	loading, more, follows := 0, false, false
	var errs []string
	for _, st := range a.searchSources {
		if st.loading {
			loading++
		}
		if st.err != "" {
			errs = append(errs, st.err)
		}
		more = more || st.idle()
		follows = follows || st.idle() && st.err == "" // an error waits for the user
	}
	a.searchFollows.Set(follows && a.searchCtx != nil)
	a.searchBusy.Set(loading > 0)
	a.searchCanLoadMore.Set(more)
	a.searchErrors.Set(errs)

	status := locales.SearchStatusFound(len(a.searchResults.Peek()))
	switch {
	case loading > 0:
		status = locales.SearchStatusLoading(loading, len(a.searchResults.Peek()))
	case len(errs) > 0:
		status += locales.SearchStatusErrors(len(errs))
	case more:
		status += locales.SearchStatusMore()
	default:
		status += locales.SearchStatusDone()
	}
	if a.searchSkipped > 0 {
		status += locales.SearchStatusSkipped(a.searchSkipped)
	}
	a.searchStatus.Set(what + status)
}

// cancelSearch ends the pages being loaded; their answers are dropped.
func (a *App) cancelSearch() {
	a.searchRun++
	a.searchWantMore = false
	if a.searchCancel != nil {
		a.searchCancel()
	}
	a.searchCancel, a.searchCtx = nil, nil
	for _, st := range a.searchSources {
		st.loading = false
	}
	a.searchBusy.Set(false)
}

func (a *App) stopSearch() {
	if a.searchBusy.Peek() {
		a.cancelSearch()
		a.showSearchState(locales.SearchStatusStopped())
	}
}

func (a *App) searchScopeDescription() string {
	scope := model.ParseSearchScope(a.searchScope.Get())
	if scope.IsAll() {
		return locales.SearchScopeAll()
	}
	if scope.IsSource() {
		name := scope.SourceName()
		if name == "" {
			name = scope.SourceURL()
		}
		return locales.SearchScopeSource(name)
	}
	return locales.SearchScopeGroups(strings.Join(scope.Groups(), locales.SearchScopeGroupSeparator()))
}

func (a *App) searchView() {
	var searchHeader myui.Element
	items := myui.NewMemoFunc(func() []searchResultItem {
		return groupSearchResults(a.searchResults.Get(), a.searchAggregate.Get())
	}, nil)
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Search header
		myui.Row().Ref(&searchHeader).Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(func() s.Color { return kit.BarColor() }),
			s.Padding(10, 16),
			s.Gap(8),
			s.Align(s.Center),
		).Children(func() {
			myui.Row().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(40),
				s.Padding(0, 4, 0, 10),
				s.Gap(2),
				s.Align(s.Center),
				s.Background(s.Palette.Background),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(kit.RadiusPill),
				s.FocusWithin(s.BorderColor(s.Palette.Accent)),
			).Children(func() {
				myui.Icon(kit.Search()).Style(
					s.Width(16),
					s.Height(16),
					s.TextColor(s.Palette.TextMuted),
					s.NoShrink(true),
					s.Margin(0, 4, 0, 0),
				)
				textInput(a.searchQuery).
					Placeholder(locales.SearchPlaceholder()).
					OnSubmit(func() {
						searchHeader.Focus()
						a.StartSearch(a.searchQuery.Peek())
					}).
					Label(locales.SearchKeywordLabel()).
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.MinHeight(36),
						s.Padding(6, 0),
						s.BorderWidth(0),
						s.Background(transparentColor),
						s.Radius(0),
					)
				myui.Show(func() bool { return a.searchQuery.Get() != "" }, func() {
					kit.IconButton(kit.X(), locales.SearchClearKeyword(), kit.Ghost, func() {
						a.searchQuery.Set("")
					})
				})
			})
			myui.Show(a.searchBusy, func() {
				kit.AdaptiveButton(kit.X(), locales.SearchStop(), locales.SearchStop(), kit.Outline, func() {
					a.stopSearch()
				})
			}, func() {
				kit.AdaptiveButton(kit.Search(), locales.SearchSearch(), locales.SearchSearch(), kit.Primary, func() {
					searchHeader.Focus()
					a.StartSearch(a.searchQuery.Peek())
				})
			})
		})

		// Search scope bar
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(func() s.Color { return kit.BarColor() }),
			s.Padding(0, 8),
			s.Gap(4),
			s.Align(s.Center),
		).Children(func() {
			scopeBtn := myui.ButtonBase().Label(locales.SearchScopeButtonLabel()).OnClick(func() {
				a.openSearchScopeDialog()
			}).Style(
				kit.ButtonStyle(kit.Ghost, kit.SM),
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(36),
				s.Padding(4, 8),
				s.Gap(6),
				s.Justify(s.Start),
			)
			scopeBtn.Children(func() {
				myui.Icon(kit.Filter()).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(s.Palette.Accent),
					s.NoShrink(true),
				)
				myui.Text(func() string {
					return locales.SearchScopeBar(a.searchScopeDescription())
				}).Style(
					s.FontSize(12),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
					s.MinWidth(0),
					s.Grow(1),
				)
			})
			myui.Show(func() bool {
				return !model.ParseSearchScope(a.searchScope.Get()).IsAll()
			}, func() {
				kit.IconButton(kit.X(), locales.SearchSearchAllSourcesA11y(), kit.Ghost, func() {
					a.applySearchScope("", true)
				})
			})
			toggle := myui.ButtonBase().Label(locales.SearchAggregate()).OnClick(func() {
				a.toggleSearchAggregate()
			}).Style(
				kit.ButtonStyle(kit.Ghost, kit.SM),
				s.MinHeight(36),
				s.Padding(4, 8),
				s.Gap(5),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if a.searchAggregate.Get() {
						return s.Of(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Accent))
					}
					return s.Of(s.Background(transparentColor), s.TextColor(s.Palette.TextMuted))
				}),
			)
			toggle.Children(func() {
				myui.Box().Style(
					s.Width(7),
					s.Height(7),
					s.Radius(kit.RadiusPill),
					s.Dynamic(func() s.Attr {
						if a.searchAggregate.Get() {
							return s.Of(s.Background(s.Palette.Accent))
						}
						return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.BorderStrong))
					}),
				)
				myui.Text(locales.SearchAggregate()).Style(s.FontSize(12))
			})
		})

		// Recent keywords chips
		myui.Show(func() bool {
			return len(a.keywords.Get()) > 0 && len(a.searchResults.Get()) == 0 && !a.searchBusy.Get()
		}, func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(10, 16, 4, 16), s.Gap(8)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Text(locales.SearchRecent()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1))
					kit.Button(locales.SearchClearHistory(), kit.Ghost, kit.XS, func() {
						a.searchClearOpen.Set(true)
					})
				})
				myui.Row().Style(s.Wrap(true), s.GapX(6), s.GapY(6)).Children(func() {
					myui.For(a.keywords, func(k string) string { return k }, func(k string) {
						kw := k
						myui.Row().Style(
							s.Background(s.Palette.SurfaceHover),
							s.Radius(kit.RadiusPill),
							s.Align(s.Center),
							s.Overflow(s.Clip),
						).Children(func() {
							myui.ButtonBase().Label(kw).OnClick(func() {
								a.searchQuery.Set(kw)
								a.StartSearch(kw)
							}).Style(
								s.MinHeight(34),
								s.Padding(4, 10),
								s.FontSize(12),
								s.Cursor(s.CursorPointer),
								s.Justify(s.Center),
								s.SingleLine(true),
								s.Hover(s.Background(s.Palette.SurfaceHover)),
							).Children(func() {
								myui.Text(kw)
							})
							myui.ButtonBase().Label(locales.SearchDeleteHistoryA11y(kw)).OnClick(func() {
								a.deleteKeyword(kw)
							}).Style(
								s.Width(32),
								s.Height(34),
								s.MinWidth(32),
								s.MinHeight(34),
								s.Padding(0),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.TextColor(s.Palette.TextMuted),
								s.Hover(s.Background(s.Palette.SurfaceHover)),
								s.Pressed(s.Background(s.Palette.SurfacePressed)),
							).Children(func() {
								myui.Icon(kit.X()).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted))
							})
						})
					})
				})
			})
		})

		// Status bar
		myui.Show(func() bool { return a.searchStatus.Get() != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(8, 16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				myui.Text(a.searchStatus).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})

		// Error summary banner (clearly explains offline/timeout/cert issues)
		myui.Show(func() bool {
			return len(a.searchErrors.Get()) > 0 && !a.searchErrDismiss.Get()
		}, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(8, 16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
				s.Gap(6),
				s.Align(s.Center),
			).Children(func() {
				myui.Row().OnClick(func() {
					a.searchErrorsOpen.Set(true)
				}).Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					myui.Text(func() string {
						errs := a.searchErrors.Get()
						if len(errs) == 0 {
							return ""
						}
						if len(errs) == 1 {
							return locales.SearchHintSingle(errs[0])
						}
						return locales.SearchHintMore(errs[0], len(errs)-1)
					}).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.MaxLines(2))
				})
				kit.Button(locales.SearchViewAllErrors(), kit.Ghost, kit.XS, func() {
					a.searchErrorsOpen.Set(true)
				})
				closeBtn := kit.IconButton(kit.X(), locales.SearchDismissErrors(), kit.Ghost, func() {
					a.searchErrDismiss.Set(true)
				})
				closeBtn.Style(s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36))
			})
		})

		// Loading state before the first results arrive
		myui.Show(func() bool {
			return len(a.searchResults.Get()) == 0 && a.searchBusy.Get()
		}, func() {
			myui.Column().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(32),
				s.Gap(12),
			).Children(func() {
				myui.Spinner().Label(locales.SearchLoadingSourcesA11y())
				myui.Text(locales.SearchLoadingSources()).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			})
		})

		// Empty states
		myui.Show(func() bool {
			return len(a.searchResults.Get()) == 0 && !a.searchBusy.Get()
		}, func() {
			myui.Show(func() bool {
				scope := model.ParseSearchScope(a.searchScope.Get())
				return !scope.IsAll() && a.searchKey != ""
			}, func() {
				kit.EmptyState(kit.Search(), locales.SearchNoResultsInScope(), locales.SearchNoResultsInScopeDesc(), func() {
					kit.Button(locales.SearchSearchAllSources(), kit.Primary, kit.SM, func() {
						a.applySearchScope("", true)
					})
				})
			}, func() {
				kit.EmptyState(kit.Search(), locales.SearchEmptyPromptTitle(), locales.SearchEmptyPromptDesc(), func() {
					kit.Button(locales.SearchGoSources(), kit.Outline, kit.SM, func() {
						a.tab.Set(TabSources)
					})
				})
			})
		})

		// Results list
		myui.Show(func() bool { return len(a.searchResults.Get()) > 0 }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				list := myui.List(items, func(item searchResultItem) string { return item.key }, func(item searchResultItem, _ myui.ListRow) {
					a.searchResultRow(item)
				}).NearEnd(3).EndReached(func(int) { a.searchEndReached() })
				list.TrackScroll(a.searchScroll)
				list.Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
				// Results too few to scroll never reach their end that way, so
				// pages follow until they fill the list.
				myui.AfterFrame(func() {
					if a.searchFollows.Peek() && list.AtEnd() {
						a.loadMoreSearch()
					}
				})
			})
		})
	})
}

type searchResultItem struct {
	key     string
	book    *model.SearchBook
	sources []*model.SearchBook
}

func normalizeSearchText(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func searchSourceKey(sb *model.SearchBook) string {
	if sb == nil {
		return ""
	}
	if sb.Origin != "" {
		return sb.Origin
	}
	if sb.OriginName != "" {
		return "name:" + sb.OriginName
	}
	return "url:" + sb.URL
}

func groupSearchResults(results []*model.SearchBook, aggregate bool) []searchResultItem {
	if !aggregate {
		out := make([]searchResultItem, 0, len(results))
		for i, sb := range results {
			if sb == nil {
				continue
			}
			key := sb.URL
			if key == "" {
				key = fmt.Sprintf("%s\x00%s\x00%d", normalizeSearchText(sb.Name), normalizeSearchText(sb.Author), i)
			}
			out = append(out, searchResultItem{key: key, book: sb, sources: []*model.SearchBook{sb}})
		}
		return out
	}
	index := make(map[string]int)
	seenSource := make(map[int]map[string]bool)
	out := make([]searchResultItem, 0, len(results))
	for _, sb := range results {
		if sb == nil {
			continue
		}
		key := normalizeSearchText(sb.Name) + "\x00" + normalizeSearchText(sb.Author)
		if i, ok := index[key]; ok {
			sk := searchSourceKey(sb)
			if seenSource[i] == nil || !seenSource[i][sk] {
				if seenSource[i] == nil {
					seenSource[i] = map[string]bool{}
				}
				seenSource[i][sk] = true
				out[i].sources = append(out[i].sources, sb)
			}
			continue
		}
		i := len(out)
		index[key] = i
		seenSource[i] = map[string]bool{}
		seenSource[i][searchSourceKey(sb)] = true
		out = append(out, searchResultItem{key: key, book: sb, sources: []*model.SearchBook{sb}})
	}
	return out
}

func (a *App) searchResultRow(item searchResultItem) {
	if item.book == nil {
		return
	}
	if len(item.sources) <= 1 {
		a.bookResultRow(item.book, locales.SearchResultA11yPrefix())
		return
	}
	a.bookResultCard(item.book, locales.SearchResultA11yPrefix()+item.book.Name, locales.SearchFromSources(len(item.sources)), func() {
		a.openSearchSourcePicker(item.sources)
	})
}

func (a *App) searchSourcePickerView() {
	if a.searchPickOpen == nil {
		return
	}
	kit.CompactSheet(a.searchPickOpen, 0.72, func() {
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Text(locales.SearchPickSourceTitle()).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.SingleLine(true))
				if a.searchPickName != "" {
					myui.Text(a.searchPickName).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
			})
			closeBtn := kit.IconButton(kit.X(), locales.SearchCloseSourcePicker(), kit.Ghost, func() {
				a.searchPickOpen.Set(false)
			})
			closeBtn.Style(s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36))
		})
		if len(a.searchPickItems) == 0 {
			myui.Text(locales.SearchNoSources()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			return
		}
		myui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for _, sb := range a.searchPickItems {
					item := sb
					if item == nil {
						continue
					}
					name := strings.TrimSpace(item.OriginName)
					if name == "" {
						name = locales.SearchUnknownSource()
					}
					latest := strings.TrimSpace(item.LatestChapterTitle)
					if latest == "" {
						latest = locales.SearchNoLatestChapter()
					} else {
						latest = locales.SearchLatestChapter(latest)
					}
					kit.ClickableRow(locales.SearchPickSourceA11y(name), func() {
						a.searchPickOpen.Set(false)
						a.openDetail(item.Book(), false)
					}, func() {
						myui.Row().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10), s.Align(s.Center)).Children(func() {
							myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
								myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
									myui.Text(name).Style(
										s.FontSize(14),
										s.FontWeight(s.Medium),
										s.SingleLine(true),
										s.MinWidth(0),
										s.Grow(1),
									)
									myui.Icon(kit.ChevronRight()).Style(
										s.Width(16),
										s.Height(16),
										s.TextColor(s.Palette.TextMuted),
										s.NoShrink(true),
									)
								})
								myui.Text(latest).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							})
						})
					})
				}
			})
		})
	})
}

func (a *App) searchErrorDialogView() {
	if a.searchErrorsOpen == nil {
		return
	}
	myui.Dialog(a.searchErrorsOpen, func(panel myui.Element) {
		panel.Style(s.Radius(kit.RadiusSheet))
		panel.Style(
			s.Width(460),
			s.MaxWidth(s.Percent(92)),
			s.MaxHeight(s.Percent(82)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.Text(locales.SearchErrorDialogTitle()).Style(s.Grow(1), s.FontSize(17), s.FontWeight(s.Bold))
			closeBtn := kit.IconButton(kit.X(), locales.SearchCloseErrorDetails(), kit.Ghost, func() {
				a.searchErrorsOpen.Set(false)
			})
			closeBtn.Style(s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36))
		})
		myui.Text(func() string {
			return locales.SearchSourcesFailedCount(len(a.searchErrors.Get()))
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(340)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				myui.For(a.searchErrors, func(errText string) string { return errText }, func(errText string) {
					myui.Text(errText).Style(
						s.Width(s.Fill),
						s.Padding(8, 10),
						s.Background(s.Palette.Background),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.Radius(kit.RadiusXL),
						s.FontSize(12),
						s.TextColor(s.Palette.Danger),
					)
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.Button(locales.SearchClose(), kit.Outline, kit.SM, func() {
				a.searchErrorsOpen.Set(false)
			})
		})
	})
}

func (a *App) searchClearHistoryDialog() {
	if a.searchClearOpen == nil {
		return
	}
	kit.AlertDialog(
		a.searchClearOpen,
		locales.SearchClearHistoryTitle(),
		locales.SearchClearHistoryBody(),
		locales.SearchClear(),
		true,
		func() { a.clearKeywords() },
	)
}
