package ui

import (
	"context"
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

const (
	exploreTimeout   = 30 * time.Second
	exploreAllGroups = "全部分组"
)

type exploreState struct {
	nameFilter   *myui.Signal[string]
	groupFilter  *myui.Signal[string]
	expanded     *myui.Signal[string]
	kinds        *myui.Signal[map[string]*exploreKindsEntry]
	sourceScroll *myui.ScrollState
	kindRun      uint64
	results      *exploreResultsState
}

type exploreKindsEntry struct {
	kinds   []source.ExploreKind
	loading bool
	loaded  bool
	err     string
	run     uint64
	cancel  context.CancelFunc
}

type exploreResultsState struct {
	open    *myui.Signal[bool]
	books   *myui.Signal[[]*model.SearchBook]
	loading *myui.Signal[bool]
	done    *myui.Signal[bool]
	err     *myui.Signal[string]
	scroll  *myui.ScrollState
	page    int
	src     *model.BookSource
	kind    source.ExploreKind
	seen    map[string]bool
	run     uint64
	cancel  context.CancelFunc
}

func newExploreState() *exploreState {
	return &exploreState{
		nameFilter:   myui.NewSignal(""),
		groupFilter:  myui.NewSignal(exploreAllGroups),
		expanded:     myui.NewSignal(""),
		kinds:        myui.NewSignalFunc(map[string]*exploreKindsEntry{}, nil),
		sourceScroll: myui.NewScrollState(),
		results: &exploreResultsState{
			open:    myui.NewSignal(false),
			books:   myui.NewSignalFunc([]*model.SearchBook(nil), nil),
			loading: myui.NewSignal(false),
			done:    myui.NewSignal(false),
			err:     myui.NewSignal(""),
			scroll:  myui.NewScrollState(),
		},
	}
}

func exploreEligible(src *model.BookSource) bool {
	return src != nil && src.Enabled && src.EnabledExplore && src.Unsupported() == "" && strings.TrimSpace(src.ExploreURL) != ""
}

func sourceInGroup(src *model.BookSource, group string) bool {
	return group == "" || group == exploreAllGroups || src.HasSourceGroup(group)
}

func exploreKindsKey(src *model.BookSource) string {
	return src.URL + "\x00" + src.ExploreURL
}

func (a *App) exploreView() {
	myui.Dynamic(func() {
		if a.explore.results.open.Get() {
			a.exploreResultsView()
			return
		}
		a.exploreSourcesView()
	})
}

func (a *App) exploreSourcesView() {
	eligible := myui.NewMemoFunc(func() []*model.BookSource {
		var out []*model.BookSource
		for _, src := range a.sources.Get() {
			if exploreEligible(src) {
				out = append(out, src)
			}
		}
		return out
	}, nil)
	groups := myui.NewMemoFunc(func() []string {
		out := []string{exploreAllGroups}
		seen := map[string]bool{exploreAllGroups: true}
		for _, src := range eligible.Get() {
			for _, g := range src.SourceGroups() {
				if !seen[g] {
					seen[g] = true
					out = append(out, g)
				}
			}
		}
		return out
	}, nil)
	filtered := myui.NewMemoFunc(func() []*model.BookSource {
		name := strings.ToLower(strings.TrimSpace(a.explore.nameFilter.Get()))
		group := a.explore.groupFilter.Get()
		var out []*model.BookSource
		for _, src := range eligible.Get() {
			if name != "" && !strings.Contains(strings.ToLower(src.Name), name) {
				continue
			}
			if !sourceInGroup(src, group) {
				continue
			}
			out = append(out, src)
		}
		return out
	}, nil)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		kit.PageHeader(
			locales.ExploreTitle(),
			func() string { return locales.ExploreSourceCount(len(filtered.Get())) },
			nil,
			func() {
				kit.AdaptiveButton(kit.RefreshCw(), locales.ExploreRefresh(), locales.ExploreRefresh(), kit.Ghost, func() {
					a.refreshExploreSources()
				})
			},
		)

		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Padding(10, 16, 6, 16), s.Gap(8)).Children(func() {
			myui.TextInput(a.explore.nameFilter).
				Placeholder(locales.ExploreFilterNamePlaceholder()).
				Label(locales.ExploreFilterNameLabel()).
				Style(kit.SearchField(), s.Grow(1), s.MinWidth(150))
			myui.Show(func() bool { return len(groups.Get()) > 1 }, func() {
				myui.SelectNamed(a.explore.groupFilter, groups, func(v string) string {
					if v == exploreAllGroups {
						return locales.ExploreAllGroups()
					}
					return v
				}).
					Label(locales.ExploreFilterGroupLabel()).
					Style(s.Width(150))
			})
		})

		myui.Show(func() bool { return len(eligible.Get()) == 0 }, func() {
			kit.EmptyState(
				kit.Compass(),
				locales.ExploreNoSourcesTitle(),
				locales.ExploreNoSourcesDesc(),
				func() {
					kit.Button(locales.ExploreManageSources(), kit.Primary, kit.MD, func() {
						a.tab.Set(TabSources)
					})
				},
			)
		}, func() {
			myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				kit.EmptyState(
					kit.Search(),
					locales.ExploreNoMatchTitle(),
					locales.ExploreNoMatchDesc(),
					func() {
						kit.Button(locales.ExploreClearFilter(), kit.Outline, kit.SM, func() {
							a.explore.nameFilter.Set("")
							a.explore.groupFilter.Set(exploreAllGroups)
						})
					},
				)
			}, func() {
				list := myui.List(filtered, func(src *model.BookSource) string { return src.URL }, func(src *model.BookSource, _ myui.ListRow) {
					a.exploreSourceRow(src)
				})
				list.TrackScroll(a.explore.sourceScroll).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
			})
		})
	})
}

func (a *App) exploreSourceRow(src *model.BookSource) {
	item := src
	expanded := func() bool { return a.explore.expanded.Get() == item.URL }
	myui.Column().Style(s.Width(s.Fill), s.Margin(0, 0, 8, 0)).Children(func() {
		kit.Card(false, func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				toggle := myui.ButtonBase().Label(locales.ExploreSourceA11y(item.Name)).OnClick(func() {
					a.toggleExploreSource(item)
				}).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Padding(12, 12),
					s.Gap(8),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Background(transparentColor),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
					s.Pressed(s.Background(s.Palette.SurfacePressed)),
				)
				toggle.Children(func() {
					myui.Box().Label(func() string {
						if expanded() {
							return locales.ExploreSourceExpandedA11y(item.Name)
						}
						return locales.ExploreSourceCollapsedA11y(item.Name)
					}).Style(
						s.Width(18),
						s.Height(18),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
						myui.Icon(func() *myui.SVG {
							if expanded() {
								return kit.ChevronDown()
							}
							return kit.ChevronRight()
						}).Style(s.Width(17), s.Height(17), s.TextColor(s.Palette.TextMuted))
					})
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						myui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
							myui.Text(item.Name).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true))
							if item.Group != "" {
								kit.Badge(item.Group, kit.Neutral)
							}
						})
					})
				})
				menu := kit.WithMenu(kit.IconButton(kit.MoreHorizontal(), locales.ExploreSourceMenuA11y(item.Name), kit.Ghost, nil), func(m *myui.Menu) {
					m.Item(locales.SourceEditMenu()).OnClick(func() { a.openSourceEditByURL(item.URL) })
					m.Item(locales.ExploreMenuRefreshKinds()).OnClick(func() { a.refreshExploreKinds(item) })
					m.Item(locales.ExploreMenuMoveTop()).OnClick(func() { a.moveExploreSourceToTop(item) })
					if canLogin(item) {
						m.Item(locales.ExploreMenuLogin()).OnClick(func() {
							a.startLogin(item, func() {
								a.explore.expanded.Set(item.URL)
								a.loadExploreKinds(item, true)
							})
						})
					}
					if strings.TrimSpace(item.SearchURL) != "" {
						m.Item(locales.ExploreMenuSearchOnly()).OnClick(func() { a.openExploreSearch(item) })
					}
				})
				menu.Label(locales.ExploreSourceMenuA11y(item.Name)).Tooltip(locales.ExploreMenuTooltip()).Style(s.NoShrink(true), s.Margin(0, 8, 0, 0))
			})
			myui.Show(expanded, func() {
				a.exploreKindsPanel(item)
			})
		})
	})
}

func (a *App) exploreKindsPanel(src *model.BookSource) {
	myui.Dynamic(func() {
		key := exploreKindsKey(src)
		entry := a.explore.kinds.Get()[key]
		var kinds []source.ExploreKind
		loading, loaded, errMsg := false, false, ""
		if entry != nil {
			kinds, loading, loaded, errMsg = entry.kinds, entry.loading, entry.loaded, entry.err
		}
		myui.Column().Style(s.Width(s.Fill), s.Padding(0, 12, 12, 12), s.Gap(8)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				myui.Text(func() string {
					switch {
					case loading:
						return locales.ExploreLoadingKinds()
					case loaded:
						return locales.ExploreKindsCount(len(kinds))
					default:
						return locales.ExploreKindsTitle()
					}
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1))
				if loading {
					myui.Spinner().Label(locales.ExploreLoadingKindsA11y())
				}
			})
			if errMsg != "" {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, 10),
					s.Background(s.Palette.Background),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Danger),
					s.Radius(kit.RadiusXL),
					s.Gap(8),
					s.Align(s.Center),
				).Children(func() {
					myui.Text(locales.ExploreLoadKindsFailed(errMsg)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.Danger))
					kit.Button(locales.ExploreRetry(), kit.Outline, kit.XS, func() { a.loadExploreKinds(src, true) })
				})
			}
			if loaded && len(kinds) == 0 {
				myui.Text(locales.ExploreNoKinds()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			if len(kinds) > 0 {
				a.exploreKindsFlow(src, kinds)
			}
		})
	})
}

func (a *App) exploreKindsFlow(src *model.BookSource, kinds []source.ExploreKind) {
	myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Start), s.GapX(6), s.GapY(6)).Children(func() {
		for i, kind := range kinds {
			if kind.Style != nil && kind.Style.LayoutWrapBefore && i > 0 {
				myui.Box().Style(s.Width(s.Percent(100)), s.Height(0))
			}
			attrs := []s.Attr{
				s.MinHeight(36),
				s.Padding(6, 10),
				s.Radius(kit.RadiusPill),
				s.FontSize(13),
				s.FontWeight(s.Medium),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.SingleLine(true),
			}
			var widthAttr s.Attr
			hasWidth := false
			if kind.Style != nil {
				if pct := kind.Style.LayoutFlexBasisPercent; pct > 0 && pct <= 1 {
					width := pct * 100
					if width < 100 {
						width -= 2 // leave room for the gap between wrapped controls
					}
					widthAttr = s.Width(s.Percent(max(width, float32(5))))
					hasWidth = true
					attrs = append(attrs, widthAttr)
					if pct < 0.3 {
						// Narrow grid cells still keep comfortable height and padding.
						attrs = append(attrs, s.Padding(6, 8), s.FontSize(12))
					}
				}
			}
			if strings.TrimSpace(kind.URL) == "" {
				if strings.TrimSpace(kind.Title) == "" {
					if hasWidth {
						myui.Box().Style(widthAttr, s.Height(1))
					}
					continue
				}
				attrs = append(attrs, s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				myui.Text(kind.Title).Style(attrs...)
				continue
			}
			k := kind
			title := strings.TrimSpace(k.Title)
			if title == "" {
				title = locales.ExploreUntitled()
			}
			buttonAttrs := append(attrs,
				s.Cursor(s.CursorPointer),
				s.Background(s.Palette.Surface),
				s.TextColor(s.Palette.Text),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Overflow(s.Clip),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)
			kit.PlainButton(title).Label(locales.ExploreKindA11y(title)).OnClick(func() {
				a.openExploreKind(src, k)
			}).Style(buttonAttrs...)
		}
	})
}

func (a *App) toggleExploreSource(src *model.BookSource) {
	if a.explore.expanded.Peek() == src.URL {
		a.explore.expanded.Set("")
		return
	}
	a.explore.expanded.Set(src.URL)
	a.loadExploreKinds(src, false)
}

func (a *App) refreshExploreKinds(src *model.BookSource) {
	a.explore.expanded.Set(src.URL)
	a.loadExploreKinds(src, true)
}

func (a *App) refreshExploreSources() {
	a.reloadSources()
	if expanded := strings.TrimSpace(a.explore.expanded.Peek()); expanded != "" {
		for _, src := range a.sources.Peek() {
			if src != nil && src.URL == expanded {
				a.loadExploreKinds(src, true)
				break
			}
		}
	}
	a.Toast(locales.ExploreSourcesRefreshed(), false)
}

func (a *App) loadExploreKinds(src *model.BookSource, refresh bool) {
	if src == nil || a.cfg.Engine == nil {
		return
	}
	key := exploreKindsKey(src)
	entries := a.explore.kinds.Peek()
	old := entries[key]
	if !refresh && old != nil && (old.loading || old.loaded || old.err != "") {
		return
	}
	if old != nil && old.cancel != nil {
		old.cancel()
	}

	a.explore.kindRun++
	run := a.explore.kindRun
	ctx, cancel := host.WithTimeout(context.Background(), exploreTimeout)
	next := &exploreKindsEntry{loading: true, run: run, cancel: cancel}
	if refresh && old != nil {
		next.kinds = append([]source.ExploreKind(nil), old.kinds...)
		next.loaded = old.loaded
	}
	updated := make(map[string]*exploreKindsEntry, len(entries)+1)
	for k, v := range entries {
		updated[k] = v
	}
	updated[key] = next
	a.explore.kinds.Set(updated)

	go func() {
		list, err := a.cfg.Engine.ExploreKinds(ctx, src, refresh)
		cancel()
		a.post(func() {
			current := a.explore.kinds.Peek()
			cur := current[key]
			if cur == nil || cur.run != run {
				return
			}
			done := &exploreKindsEntry{kinds: cur.kinds, loaded: cur.loaded, run: run}
			if err != nil {
				done.err = formatError(err)
			} else {
				done.kinds = list
				done.loaded = true
			}
			cloned := make(map[string]*exploreKindsEntry, len(current))
			for k, v := range current {
				cloned[k] = v
			}
			cloned[key] = done
			a.explore.kinds.Set(cloned)
		})
	}()
}

func (a *App) moveExploreSourceToTop(src *model.BookSource) {
	if src == nil || a.cfg.Store == nil {
		return
	}
	go func() {
		err := a.cfg.Store.MoveSources([]string{src.URL}, true)
		a.post(func() {
			if err != nil {
				a.Toast(locales.ExplorePinFailed(formatError(err)), true)
				return
			}
			a.reloadSources()
			a.Toast(locales.ExplorePinned(src.Name), false)
		})
	}()
}

func (a *App) openExploreSearch(src *model.BookSource) {
	if src == nil || strings.TrimSpace(src.SearchURL) == "" {
		return
	}
	a.cancelSearch()
	a.searchResults.Set(nil)
	a.searchErrors.Set(nil)
	a.searchErrDismiss.Set(false)
	a.searchErrorsOpen.Set(false)
	a.searchPickOpen.Set(false)
	a.searchStatus.Set("")
	a.searchCanLoadMore.Set(false)
	a.searchFollows.Set(false)
	a.searchKey = ""
	a.applySearchScope(string(model.SourceSearchScope(src)), false)
	a.tab.Set(TabSearch)
}

func (a *App) openExploreKind(src *model.BookSource, kind source.ExploreKind) {
	if src == nil || strings.TrimSpace(kind.URL) == "" {
		return
	}
	if a.covers != nil {
		a.covers.retryAll()
	}
	r := a.explore.results
	a.cancelExploreResults()
	r.src = src
	r.kind = kind
	r.page = 1
	r.seen = map[string]bool{}
	r.books.Set(nil)
	r.loading.Set(false)
	r.done.Set(false)
	r.err.Set("")
	r.open.Set(true)
	r.scroll.ScrollTo(0, 0)
	a.loadMoreExploreResults()
}

func (a *App) closeExploreResults() {
	a.cancelExploreResults()
	a.explore.results.open.Set(false)
}

func (a *App) cancelExploreResults() {
	r := a.explore.results
	r.run++
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.loading.Set(false)
}

func (a *App) retryExploreResults() {
	r := a.explore.results
	if r.err.Peek() == "" {
		return
	}
	if a.covers != nil {
		a.covers.retryAll()
	}
	r.err.Set("")
	a.loadMoreExploreResults()
}

func (a *App) loadMoreExploreResults() {
	r := a.explore.results
	if !r.open.Peek() || r.src == nil || r.loading.Peek() || r.done.Peek() || r.err.Peek() != "" {
		return
	}
	if a.cfg.Engine == nil {
		r.err.Set(locales.ExploreEngineUnavailable())
		return
	}
	r.loading.Set(true)
	ctx, cancel := host.WithTimeout(context.Background(), exploreTimeout)
	r.cancel = cancel
	run, src, kind, page := r.run, r.src, r.kind, r.page
	go func() {
		list, err := a.cfg.Engine.Explore(ctx, src, kind.URL, page)
		if err == nil && ctx.Err() == nil && len(list) > 0 && a.cfg.Store != nil {
			_ = a.cfg.Store.SaveSearchBooks(list...)
		}
		cancel()
		a.post(func() {
			if run != r.run {
				return
			}
			r.loading.Set(false)
			r.cancel = nil
			if err != nil {
				r.err.Set(formatError(err))
				return
			}
			books := r.books.Peek()
			fresh := false
			for _, book := range list {
				if book == nil || book.URL == "" || r.seen[book.URL] {
					continue
				}
				r.seen[book.URL] = true
				fresh = true
				books = append(books, book)
			}
			if !fresh {
				r.done.Set(true)
				return
			}
			r.page = page + 1
			r.books.Set(books)
		})
	}()
}

func (a *App) exploreResultsView() {
	r := a.explore.results
	myui.Shortcut(0, myui.KeyEscape, a.closeExploreResults)
	myui.Shortcut(0, myui.KeyBack, a.closeExploreResults)
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		kindTitle := strings.TrimSpace(r.kind.Title)
		if kindTitle == "" {
			kindTitle = locales.ExploreUntitled()
		}
		title := locales.ExploreTitle()
		if r.src != nil {
			title = r.src.Name + " · " + kindTitle
		}
		kit.PageHeader(
			title,
			nil,
			func() {
				kit.IconButton(kit.ArrowLeft(), locales.ExploreBack(), kit.Ghost, a.closeExploreResults)
			},
			nil,
		)

		myui.Show(func() bool { return r.err.Get() != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(8, 16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Danger),
				s.Gap(8),
				s.Align(s.Center),
			).Children(func() {
				myui.Text(func() string { return locales.ExploreLoadFailed(r.err.Get()) }).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.Danger))
				kit.Button(locales.ExploreRetry(), kit.Outline, kit.XS, a.retryExploreResults)
			})
		})

		myui.Show(func() bool { return len(r.books.Get()) == 0 && r.loading.Get() }, func() {
			myui.Column().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(32),
				s.Gap(12),
			).Children(func() {
				myui.Spinner().Label(locales.ExploreLoadingBooksA11y())
				myui.Text(locales.ExploreLoadingBooks()).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			})
		})

		myui.Show(func() bool {
			return len(r.books.Get()) == 0 && !r.loading.Get() && r.err.Get() == "" && r.done.Get()
		}, func() {
			kit.EmptyState(
				kit.Compass(),
				locales.ExploreNoBooksTitle(),
				locales.ExploreNoBooksDesc(),
				nil,
			)
		})

		myui.Show(func() bool { return len(r.books.Get()) > 0 }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				list := myui.List(r.books, func(b *model.SearchBook) string { return b.URL }, func(b *model.SearchBook, _ myui.ListRow) {
					a.bookResultRow(b, locales.ExploreBookA11yPrefix())
				})
				list.NearEnd(3).EndReached(func(int) { a.loadMoreExploreResults() })
				list.TrackScroll(r.scroll).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
				myui.Show(func() bool {
					return r.loading.Get() || r.done.Get()
				}, func() {
					myui.Row().Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Justify(s.Center),
						s.Align(s.Center),
						s.Padding(10, 16),
						s.Gap(8),
					).Children(func() {
						myui.Show(r.loading, func() {
							myui.Spinner().Label(locales.ExploreLoadingMoreBooksA11y())
							myui.Text(func() string {
								return locales.ExploreLoadingPage(r.page)
							}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						}, func() {
							myui.Text(func() string {
								return locales.ExploreLoadedDone(len(r.books.Get()))
							}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						})
					})
				})
				myui.AfterFrame(func() {
					if !r.loading.Peek() && !r.done.Peek() && r.err.Peek() == "" && list.AtEnd() {
						a.loadMoreExploreResults()
					}
				})
			})
		})
	})
}
