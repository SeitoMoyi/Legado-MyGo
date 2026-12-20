package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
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
	searchScope  *myui.Signal[*model.BookSource]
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
		searchScope: myui.NewSignalFunc[*model.BookSource](nil, nil),
	}
}

func exploreEligible(src *model.BookSource) bool {
	return src != nil && src.Enabled && src.EnabledExplore && src.Unsupported() == "" && strings.TrimSpace(src.ExploreURL) != ""
}

func exploreGroupNames(group string) []string {
	parts := strings.FieldsFunc(group, func(r rune) bool {
		return r == ',' || r == ';' || r == '，' || r == '；'
	})
	var out []string
	seen := map[string]bool{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" && !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	return out
}

func sourceInGroup(src *model.BookSource, group string) bool {
	if group == "" || group == exploreAllGroups {
		return true
	}
	for _, g := range exploreGroupNames(src.Group) {
		if g == group {
			return true
		}
	}
	return false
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
			for _, g := range exploreGroupNames(src.Group) {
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
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
			s.Gap(8),
		).Children(func() {
			myui.Text("发现").Style(s.FontSize(18), s.FontWeight(s.Bold), s.SingleLine(true), s.NoShrink(true))
			myui.Text(func() string { return fmt.Sprintf("%d 个书源", len(filtered.Get())) }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})

		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Padding(10, 16, 6, 16), s.Gap(8)).Children(func() {
			myui.TextInput(a.explore.nameFilter).
				Placeholder("按名称筛选发现书源").
				Label("筛选发现书源").
				Style(s.Grow(1), s.MinWidth(150))
			myui.Show(func() bool { return len(groups.Get()) > 1 }, func() {
				myui.Select(a.explore.groupFilter, groups).
					Label("按分组筛选").
					Style(s.Width(150))
			})
		})

		myui.Show(func() bool { return len(eligible.Get()) == 0 }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(32), s.Gap(10)).Children(func() {
				myui.Text("没有可用的发现书源").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.Text("请在书源管理中导入并启用文本书源，并填写发现地址（exploreUrl）。").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				myui.PrimaryButton("管理书源").OnClick(func() { a.tab.Set(TabSources) })
			})
		}, func() {
			myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(32), s.Gap(10)).Children(func() {
					myui.Text("没有符合条件的书源").Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Text("请调整名称或分组筛选。").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
					myui.Button("清除筛选").OnClick(func() {
						a.explore.nameFilter.Set("")
						a.explore.groupFilter.Set(exploreAllGroups)
					})
				})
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
	myui.Column().Style(
		s.Width(s.Fill),
		s.Margin(0, 0, 8, 0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(10),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			myui.Column().
				Label("发现书源:"+item.Name).
				OnClick(func() { a.toggleExploreSource(item) }).
				Style(s.Grow(1), s.MinWidth(0), s.Padding(12, 12), s.Gap(4)).Children(func() {
				myui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					myui.Text(item.Name).Style(s.FontSize(15), s.FontWeight(s.Semibold))
					if item.Group != "" {
						myui.Badge(item.Group)
					}
				})
				myui.Text(func() string {
					if a.explore.expanded.Get() == item.URL {
						return "已展开 · 点击收起"
					}
					return "点击查看发现分类"
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.PopoverMenuButton("更多", func(m *myui.Menu) {
				m.Item("刷新分类").OnClick(func() { a.refreshExploreKinds(item) })
				m.Item("置顶").OnClick(func() { a.moveExploreSourceToTop(item) })
				if canLogin(item) {
					m.Item("登录").OnClick(func() {
						a.startLogin(item, func() {
							a.explore.expanded.Set(item.URL)
							a.loadExploreKinds(item, true)
						})
					})
				}
				if strings.TrimSpace(item.SearchURL) != "" {
					m.Item("仅搜此书源").OnClick(func() { a.openExploreSearch(item) })
				}
			}).Label("书源菜单:"+item.Name).Tooltip("书源操作").Style(s.NoShrink(true), s.Margin(0, 8, 0, 0))
		})

		myui.Show(func() bool { return a.explore.expanded.Get() == item.URL }, func() {
			a.exploreKindsPanel(item)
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
						return "正在加载发现分类..."
					case loaded:
						return fmt.Sprintf("发现分类（%d）", len(kinds))
					default:
						return "发现分类"
					}
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1))
				myui.Button("刷新分类").Disabled(loading).OnClick(func() {
					a.loadExploreKinds(src, true)
				}).Style(s.Padding(4, 10), s.FontSize(12))
			})
			if errMsg != "" {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, 10),
					s.Background(s.Palette.Background),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Danger),
					s.Radius(8),
					s.Gap(8),
				).Children(func() {
					myui.Text("加载发现分类失败："+errMsg).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.Danger))
					myui.Button("重试").OnClick(func() { a.loadExploreKinds(src, true) }).Style(s.Padding(4, 10), s.FontSize(12))
				})
			}
			if loaded && len(kinds) == 0 {
				myui.Text("该书源没有发现分类").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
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
			attrs := []s.Attr{s.Padding(6, 12), s.Radius(8), s.FontSize(13)}
			if kind.Style != nil {
				if pct := kind.Style.LayoutFlexBasisPercent; pct > 0 && pct <= 1 {
					width := pct * 100
					if width < 100 {
						width -= 2 // leave room for the gap between wrapped controls
					}
					attrs = append(attrs, s.Width(s.Percent(max(width, float32(5)))))
				}
			}
			if strings.TrimSpace(kind.URL) == "" {
				if strings.TrimSpace(kind.Title) == "" {
					if kind.Style != nil && kind.Style.LayoutFlexBasisPercent > 0 && kind.Style.LayoutFlexBasisPercent <= 1 {
						myui.Box().Style(attrs...).Style(s.Height(1))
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
				title = "未命名"
			}
			myui.Button(title).Label("发现分类:" + title).OnClick(func() {
				a.openExploreKind(src, k)
			}).Style(attrs...)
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
	ctx, cancel := context.WithTimeout(context.Background(), exploreTimeout)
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
		err := a.cfg.Store.MoveSourceToTop(src.URL)
		a.post(func() {
			if err != nil {
				a.Toast("置顶书源失败："+formatError(err), true)
				return
			}
			a.reloadSources()
			a.Toast("已置顶："+src.Name, false)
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
	a.searchStatus.Set("")
	a.explore.searchScope.Set(src)
	a.tab.Set(TabSearch)
}

func (a *App) openExploreKind(src *model.BookSource, kind source.ExploreKind) {
	if src == nil || strings.TrimSpace(kind.URL) == "" {
		return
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
	r.err.Set("")
	a.loadMoreExploreResults()
}

func (a *App) loadMoreExploreResults() {
	r := a.explore.results
	if !r.open.Peek() || r.src == nil || r.loading.Peek() || r.done.Peek() || r.err.Peek() != "" {
		return
	}
	if a.cfg.Engine == nil {
		r.err.Set("发现引擎不可用")
		return
	}
	r.loading.Set(true)
	ctx, cancel := context.WithTimeout(context.Background(), exploreTimeout)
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
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
			s.Gap(10),
		).Children(func() {
			myui.Button("返回").OnClick(a.closeExploreResults)
			kindTitle := strings.TrimSpace(r.kind.Title)
			if kindTitle == "" {
				kindTitle = "未命名"
			}
			title := "发现"
			if r.src != nil {
				title = r.src.Name + " · " + kindTitle
			}
			myui.Text(func() string { return title }).Style(s.Grow(1), s.MinWidth(0), s.FontSize(17), s.FontWeight(s.Semibold), s.SingleLine(true))
		})

		myui.Show(func() bool { return r.err.Get() != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(8, 16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Danger),
				s.Gap(8),
			).Children(func() {
				myui.Text(func() string { return "加载失败：" + r.err.Get() }).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.Danger))
				myui.Button("重试").OnClick(a.retryExploreResults)
			})
		})

		myui.Show(func() bool { return len(r.books.Get()) == 0 && r.loading.Get() }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(32)).Children(func() {
				myui.Text("正在加载发现书籍...").Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			})
		})

		myui.Show(func() bool {
			return len(r.books.Get()) == 0 && !r.loading.Get() && r.err.Get() == "" && r.done.Get()
		}, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(32)).Children(func() {
				myui.Text("该分类没有书籍").Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
			})
		})

		myui.Show(func() bool { return len(r.books.Get()) > 0 }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				list := myui.List(r.books, func(b *model.SearchBook) string { return b.URL }, func(b *model.SearchBook, _ myui.ListRow) {
					a.bookResultRow(b, "发现书籍:")
				})
				list.NearEnd(3).EndReached(func(int) { a.loadMoreExploreResults() })
				list.TrackScroll(r.scroll).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
				myui.Text(func() string {
					n := len(r.books.Get())
					switch {
					case r.loading.Get():
						return fmt.Sprintf("已加载 %d 本 · 正在加载第 %d 页...", n, r.page)
					case r.done.Get():
						return fmt.Sprintf("已加载 %d 本 · 没有更多了", n)
					case r.err.Get() != "":
						return fmt.Sprintf("已加载 %d 本 · 加载失败，可重试", n)
					default:
						return fmt.Sprintf("已加载 %d 本 · 继续下滑加载", n)
					}
				}).Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 16), s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))
				myui.AfterFrame(func() {
					if !r.loading.Peek() && !r.done.Peek() && r.err.Peek() == "" && list.AtEnd() {
						a.loadMoreExploreResults()
					}
				})
			})
		})
	})
}
