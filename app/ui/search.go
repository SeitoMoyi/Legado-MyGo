package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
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

// searchSourceState tracks one source's next page in the current search.
type searchSourceState struct {
	src      *model.BookSource
	nextPage int
	done     bool
}

type searchPageResult struct {
	state *searchSourceState
	page  int
	found []*model.SearchBook
	err   error
}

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
	a.stopSearch()

	allSources, _ := a.cfg.Store.Sources()
	searchable, err := a.cfg.Store.SearchableSources()
	if err != nil {
		a.searchStatus.Set("读取书源失败：" + err.Error())
		return
	}
	unsupportedCount := 0
	for _, src := range allSources {
		if src.Unsupported() != "" {
			unsupportedCount++
		}
	}
	if len(searchable) == 0 {
		msg := "没有可搜索的已启用书源，请先在“书源”页导入并启用书源"
		if unsupportedCount > 0 {
			msg = fmt.Sprintf("没有可搜索的书源（已跳过 %d 个不支持的音频/图片/下载类书源）", unsupportedCount)
		}
		a.searchResults.Set(nil)
		a.searchErrors.Set(nil)
		a.searchCanLoadMore.Set(false)
		a.searchStatus.Set(msg)
		return
	}

	_ = a.cfg.Store.AddKeyword(key)
	a.reloadKeywords()
	a.searchGeneration++
	a.searchSources = make([]*searchSourceState, 0, len(searchable))
	for _, src := range searchable {
		a.searchSources = append(a.searchSources, &searchSourceState{src: src, nextPage: 1})
	}
	a.searchSeen = make(map[string]bool)
	a.searchResults.Set(nil)
	a.searchBusy.Set(true)
	a.searchCanLoadMore.Set(true)
	a.searchErrors.Set(nil)
	a.searchStatus.Set(fmt.Sprintf("正在加载第 1 页（%d 个书源）...", len(searchable)))
	a.runSearchPage(key, 1, unsupportedCount, a.searchGeneration)
}

func (a *App) runSearchPage(key string, page int, unsupportedCount int, generation uint64) {
	if a.cfg.Engine == nil || a.searchBusy.Peek() && page > 1 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	a.searchCancel = cancel
	a.searchBusy.Set(true)
	states := append([]*searchSourceState(nil), a.searchSources...)
	go func() {
		defer cancel()
		sem := make(chan struct{}, 4)
		results := make(chan searchPageResult, len(states))
		var wg sync.WaitGroup
		for _, state := range states {
			if state.done {
				continue
			}
			state := state
			requested := state.nextPage
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					results <- searchPageResult{state: state, page: requested, err: ctx.Err()}
					return
				}
				defer func() { <-sem }()
				found, err := a.cfg.Engine.Search(ctx, state.src, key, requested)
				results <- searchPageResult{state: state, page: requested, found: found, err: err}
			}()
		}
		wg.Wait()
		close(results)
		var pageResults []searchPageResult
		for result := range results {
			pageResults = append(pageResults, result)
		}
		a.post(func() {
			if generation != a.searchGeneration {
				return
			}
			var newErrors []string
			for _, result := range pageResults {
				if result.err != nil {
					if !errors.Is(result.err, context.Canceled) && !errors.Is(result.err, context.DeadlineExceeded) {
						newErrors = append(newErrors, fmt.Sprintf("[%s] %s", result.state.src.Name, formatError(result.err)))
					}
					result.state.done = true
					continue
				}
				if len(result.found) == 0 {
					result.state.done = true
					continue
				}
				result.state.nextPage = result.page + 1
				for _, item := range result.found {
					if item == nil || item.URL == "" || a.searchSeen[item.URL] {
						continue
					}
					a.searchSeen[item.URL] = true
					a.searchResults.Set(append(a.searchResults.Peek(), item))
				}
			}
			errs := append([]string(nil), a.searchErrors.Peek()...)
			errs = append(errs, newErrors...)
			a.searchErrors.Set(errs)
			a.searchBusy.Set(false)
			more := false
			for _, state := range a.searchSources {
				if !state.done {
					more = true
					break
				}
			}
			a.searchCanLoadMore.Set(more)
			count := len(a.searchResults.Peek())
			status := fmt.Sprintf("已加载第 %d 页 · 共找到 %d 本", page, count)
			if more {
				status += " · 可继续加载"
			}
			if unsupportedCount > 0 {
				status += fmt.Sprintf("（已跳过 %d 个不支持书源）", unsupportedCount)
			}
			a.searchStatus.Set(status)
			if count > 0 {
				_ = a.cfg.Store.SaveSearchBooks(a.searchResults.Peek()...)
			}
		})
	}()
}

func (a *App) loadMoreSearch() {
	if a.searchBusy.Peek() || !a.searchCanLoadMore.Peek() {
		return
	}
	key := strings.TrimSpace(a.searchQuery.Peek())
	if key == "" {
		return
	}
	page := 1
	for _, state := range a.searchSources {
		if state.nextPage > page {
			page = state.nextPage
		}
	}
	a.searchStatus.Set(fmt.Sprintf("正在加载第 %d 页...", page))
	a.runSearchPage(key, page, 0, a.searchGeneration)
}

func (a *App) stopSearch() {
	if a.searchCancel != nil {
		a.searchCancel()
		a.searchCancel = nil
	}
	a.searchBusy.Set(false)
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
				myui.Text("输入关键词搜索书源").Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
				myui.Button("前往书源管理").OnClick(func() {
					a.tab.Set(TabSources)
				})
			})
		}, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				myui.List(a.searchResults, func(b *model.SearchBook) string { return b.URL }, func(sb *model.SearchBook, _ myui.ListRow) {
					a.searchResultRow(sb)
				}).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
				myui.Show(a.searchCanLoadMore, func() {
					myui.PrimaryButton(func() string {
						if a.searchBusy.Get() {
							return "正在加载下一页…"
						}
						return "加载更多"
					}).Disabled(a.searchBusy).OnClick(func() { a.loadMoreSearch() }).Style(s.Margin(12, 16), s.Width(s.Fill))
				})
			})
		})
	})
}

func (a *App) searchResultRow(sb *model.SearchBook) {
	myui.Column().Label("搜索结果:"+sb.Name).OnClick(func() {
		a.openDetail(sb.Book(), false)
	}).Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Margin(0, 0, 8, 0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(10),
		s.Gap(4),
	).Children(func() {
		myui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			myui.Text(sb.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.SingleLine(true))
			if sb.OriginName != "" {
				myui.Badge(sb.OriginName)
			}
		})
		meta := sb.Author
		if meta == "" {
			meta = "未知作者"
		}
		if sb.Kind != "" {
			meta += " · " + sb.Kind
		}
		if sb.WordCount != "" {
			meta += " · " + sb.WordCount
		}
		myui.Text(meta).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		if sb.LatestChapterTitle != "" {
			myui.Text("最新："+sb.LatestChapterTitle).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
		}
		if intro := strings.TrimSpace(sb.Intro); intro != "" {
			myui.Text(intro).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
		}
	})
}
