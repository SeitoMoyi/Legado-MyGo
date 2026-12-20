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

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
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
		a.Toast("请输入搜索关键词", false)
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
	a.searchKey = key
	a.searchSkipped = 0

	scope := model.ParseSearchScope(a.searchScope.Peek())
	allSearchable, err := a.cfg.Store.SearchableSources()
	if err != nil {
		a.searchStatus.Set("读取书源失败：" + err.Error())
		return
	}
	res := model.ResolveSearchScope(scope, allSearchable)
	if res.Changed {
		a.searchScope.Set(string(res.Scope))
		if err := a.cfg.Store.SetSetting(model.SearchScopeSetting, string(res.Scope)); err != nil {
			a.Toast("保存搜索范围失败："+formatError(err), true)
		}
	}
	if res.MissingSource {
		a.searchStatus.Set("当前搜索范围的已选书源不可用，请改为搜索全部书源")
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
		msg := "没有可搜索的已启用书源，请先在“书源”页导入并启用书源"
		if a.searchSkipped > 0 {
			msg = fmt.Sprintf("没有可搜索的书源（已跳过 %d 个不支持的音频/图片/下载类书源）", a.searchSkipped)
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

	status := fmt.Sprintf("共找到 %d 本", len(a.searchResults.Peek()))
	switch {
	case loading > 0:
		status = fmt.Sprintf("正在加载 %d 个书源 · 已找到 %d 本", loading, len(a.searchResults.Peek()))
	case len(errs) > 0:
		status += fmt.Sprintf(" · %d 个书源出错，滑到底部可重试", len(errs))
	case more:
		status += " · 下滑继续加载"
	default:
		status += " · 没有更多了"
	}
	if a.searchSkipped > 0 {
		status += fmt.Sprintf("（已跳过 %d 个不支持书源）", a.searchSkipped)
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
		a.showSearchState("已停止 · ")
	}
}

func (a *App) searchView() {
	var searchHeader myui.Element
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Search header
		myui.Row().Ref(&searchHeader).Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
			s.Gap(8),
		).Children(func() {
			myui.TextInput(a.searchQuery).
				Placeholder("输入书名或作者").
				OnSubmit(func() {
					searchHeader.Focus()
					a.StartSearch(a.searchQuery.Peek())
				}).
				Label("搜索关键词").
				Style(s.Grow(1), s.MinWidth(0))
			myui.Show(a.searchBusy, func() {
				myui.Button("停止").OnClick(func() { a.stopSearch() })
			}, func() {
				myui.PrimaryButton("搜索").OnClick(func() {
					searchHeader.Focus()
					a.StartSearch(a.searchQuery.Peek())
				})
			})
		})

		// Search scope bar
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(6, 16),
			s.Gap(6),
			s.Wrap(true),
			s.Align(s.Center),
		).Children(func() {
			myui.Text(func() string {
				return "范围：" + model.ParseSearchScope(a.searchScope.Get()).Description()
			}).Style(s.Grow(1), s.MinWidth(120), s.FontSize(12), s.TextColor(s.Palette.Accent))
			myui.Button("搜索范围").Label("选择搜索范围").OnClick(func() {
				a.openSearchScopeDialog()
			}).Style(s.Padding(4, 10), s.FontSize(12))
			myui.Show(func() bool {
				return !model.ParseSearchScope(a.searchScope.Get()).IsAll()
			}, func() {
				myui.Button("全部").Label("搜索全部书源").OnClick(func() {
					a.applySearchScope("", true)
				}).Style(s.Padding(4, 10), s.FontSize(12))
			})
		})

		// Recent keywords chips
		myui.Show(func() bool {
			return len(a.keywords.Get()) > 0 && len(a.searchResults.Get()) == 0 && !a.searchBusy.Get()
		}, func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(10, 16, 4, 16), s.Gap(6)).Children(func() {
				myui.Text("最近搜索").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Row().Style(s.Wrap(true), s.GapX(6), s.GapY(6)).Children(func() {
					myui.For(a.keywords, func(k string) string { return k }, func(k string) {
						kw := k
						myui.Button(kw).OnClick(func() {
							a.searchQuery.Set(kw)
							a.StartSearch(kw)
						}).Style(s.Padding(4, 10), s.FontSize(12))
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
		myui.Show(func() bool { return len(a.searchErrors.Get()) > 0 }, func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(8, 16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
				s.Gap(2),
			).Children(func() {
				myui.Text(func() string {
					errs := a.searchErrors.Get()
					if len(errs) == 0 {
						return ""
					}
					if len(errs) == 1 {
						return "提示：" + errs[0]
					}
					return fmt.Sprintf("提示：%s（另有 %d 个书源出错）", errs[0], len(errs)-1)
				}).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
		})

		// Results list
		myui.Show(func() bool { return len(a.searchResults.Get()) == 0 && !a.searchBusy.Get() }, func() {
			myui.Column().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(32),
				s.Gap(10),
			).Children(func() {
				myui.Show(func() bool {
					scope := model.ParseSearchScope(a.searchScope.Get())
					return !scope.IsAll() && a.searchKey != ""
				}, func() {
					myui.Text("当前搜索范围内没有找到书籍").Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
					myui.PrimaryButton("在全部书源中搜索").OnClick(func() {
						a.applySearchScope("", true)
					})
				}, func() {
					myui.Text("输入关键词搜索书源").Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
					myui.Button("前往书源管理").OnClick(func() {
						a.tab.Set(TabSources)
					})
				})
			})
		}, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				list := myui.List(a.searchResults, func(b *model.SearchBook) string { return b.URL }, func(sb *model.SearchBook, _ myui.ListRow) {
					a.searchResultRow(sb)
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

func (a *App) searchResultRow(sb *model.SearchBook) {
	a.bookResultRow(sb, "搜索结果:")
}
