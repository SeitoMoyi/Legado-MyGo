package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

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

// StartSearch searches across all enabled, supported sources without blocking the UI.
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
		a.searchStatus.Set(msg)
		return
	}

	_ = a.cfg.Store.AddKeyword(key)
	a.reloadKeywords()

	// A broad query can span many API pages. Keep enough time for the pages
	// while still allowing the user to stop the search from the UI.
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	a.searchCancel = cancel
	a.searchBusy.Set(true)
	a.searchResults.Set(nil)
	a.searchErrors.Set(nil)
	a.searchStatus.Set(fmt.Sprintf("正在搜索 %d 个书源...", len(searchable)))

	go func() {
		defer cancel()
		var (
			mu      sync.Mutex
			results []*model.SearchBook
			errs    []string
			seen    = map[string]bool{}
			doneCnt int
		)
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup

		for _, src := range searchable {
			src := src
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-sem }()

				found, err := searchAllPages(ctx, a.cfg.Engine, src, key)
				mu.Lock()
				doneCnt++
				if err != nil {
					if ctx.Err() == nil {
						errs = append(errs, fmt.Sprintf("[%s] %s", src.Name, formatError(err)))
					}
				} else {
					for _, item := range found {
						if item == nil || item.URL == "" || seen[item.URL] {
							continue
						}
						seen[item.URL] = true
						results = append(results, item)
					}
				}
				snapRes := append([]*model.SearchBook(nil), results...)
				snapErr := append([]string(nil), errs...)
				curDone := doneCnt
				mu.Unlock()

				a.post(func() {
					a.searchResults.Set(snapRes)
					a.searchErrors.Set(snapErr)
					a.searchStatus.Set(fmt.Sprintf("搜索进度 %d/%d · 已找到 %d 本", curDone, len(searchable), len(snapRes)))
				})
			}()
		}
		wg.Wait()

		mu.Lock()
		finalRes := append([]*model.SearchBook(nil), results...)
		finalErrs := append([]string(nil), errs...)
		mu.Unlock()

		if len(finalRes) > 0 {
			_ = a.cfg.Store.SaveSearchBooks(finalRes...)
		}

		a.post(func() {
			a.searchBusy.Set(false)
			a.searchResults.Set(finalRes)
			a.searchErrors.Set(finalErrs)
			summary := fmt.Sprintf("搜索完成：共找到 %d 本", len(finalRes))
			if unsupportedCount > 0 {
				summary += fmt.Sprintf("（已自动跳过 %d 个不支持书源）", unsupportedCount)
			}
			if len(finalErrs) > 0 {
				summary += fmt.Sprintf(" · %d 个书源出错", len(finalErrs))
			}
			a.searchStatus.Set(summary)
		})
	}()
}

func (a *App) stopSearch() {
	if a.searchCancel != nil {
		a.searchCancel()
		a.searchCancel = nil
	}
	a.searchBusy.Set(false)
}

const (
	searchPageBatch = 4
	searchMaxPages  = 200
)

// searchAllPages keeps asking a source until it returns an empty page. Pages
// are fetched in small batches so broad searches do not take several minutes
// when a source has hundreds of pages. The result order remains page order.
func searchAllPages(ctx context.Context, eng *source.Engine, src *model.BookSource, key string) ([]*model.SearchBook, error) {
	var all []*model.SearchBook
	seen := make(map[string]bool)
	for first := 1; first <= searchMaxPages; first += searchPageBatch {
		count := searchPageBatch
		if left := searchMaxPages - first + 1; left < count {
			count = left
		}
		pages := make([][]*model.SearchBook, count)
		errs := make([]error, count)
		var wg sync.WaitGroup
		for i := 0; i < count; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				pages[i], errs[i] = eng.Search(ctx, src, key, first+i)
			}()
		}
		wg.Wait()
		for i := 0; i < count; i++ {
			if errs[i] != nil {
				if ctx.Err() != nil {
					return all, ctx.Err()
				}
				return all, errs[i]
			}
			if len(pages[i]) == 0 {
				return all, nil
			}
			for _, item := range pages[i] {
				if item == nil || item.URL == "" || seen[item.URL] {
					continue
				}
				seen[item.URL] = true
				all = append(all, item)
			}
		}
	}
	return all, nil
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
			myui.List(a.searchResults, func(b *model.SearchBook) string { return b.URL }, func(sb *model.SearchBook, _ myui.ListRow) {
				a.searchResultRow(sb)
			}).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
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
