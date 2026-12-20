package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

type shelfGridRow struct {
	Key    string
	Cols   int
	CardW  float32
	CoverW float32
	CoverH float32
	Books  []*model.Book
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
	a.shelfStatus.Set("正在导入本地书籍...")
	go func() {
		var imported int
		var lastURL string
		var errs []string
		for _, p := range paths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			b, _, err := local.ImportToStorePersistent(a.cfg.Store, p, a.cfg.UserDataDir)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s：%s", filepath.Base(p), err.Error()))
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
			a.shelfBusy.Set(false)
			a.books.Set(list)
			a.shelfReveal.Set(lastURL)
			if imported > 0 && len(errs) == 0 {
				msg := fmt.Sprintf("已导入 %d 本本地书籍", imported)
				a.shelfStatus.Set(msg)
				a.Toast(msg, false)
			} else if imported > 0 {
				msg := fmt.Sprintf("已导入 %d 本，%d 本失败：%s", imported, len(errs), errs[0])
				a.shelfStatus.Set(msg)
				a.Toast(msg, true)
			} else if len(errs) > 0 {
				msg := "导入失败：" + errs[0]
				a.shelfStatus.Set(msg)
				a.Toast(msg, true)
			} else {
				a.shelfStatus.Set("")
			}
		})
	}()
}

func (a *App) pickLocalBookFiles() {
	go func() {
		paths, err := a.cfg.PickFiles("选择本地 TXT 或 EPUB 书籍", []string{"txt", "epub"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast("无法打开文件选择器："+err.Error(), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		a.post(func() {
			a.ImportLocalFiles(paths)
		})
	}()
}

func (a *App) refreshShelfTOC() {
	if a.covers != nil {
		a.covers.retryAll()
	}
	if a.shelfBusy.Peek() || a.cfg.Store == nil || a.cfg.Engine == nil {
		return
	}
	active := a.activeBookGroup()
	if !active.EnableRefresh {
		msg := fmt.Sprintf("当前分组「%s」已关闭目录刷新", active.GroupName)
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
			online = append(online, cloneBook(b))
		}
	}
	if len(online) == 0 {
		msg := "书架上没有可更新的在线书籍"
		if active.GroupID != model.BookGroupAll {
			msg = fmt.Sprintf("分组「%s」中没有可更新的在线书籍", active.GroupName)
		}
		a.Toast(msg, false)
		return
	}
	a.shelfBusy.Set(true)
	a.shelfStatus.Set(fmt.Sprintf("正在更新 %d 本书目录...", len(online)))
	go func() {
		updated, failed := 0, 0
		ctx, cancel := host.WithTimeout(context.Background(), 45*time.Second)
		ctx = host.WithSilent(ctx)
		defer cancel()
		for _, b := range online {
			src, err := a.cfg.Store.Source(b.Origin)
			if err != nil || src == nil {
				b.Type |= model.BookUpdateError
				_ = a.cfg.Store.SaveBook(b)
				failed++
				continue
			}
			chs, err := a.cfg.Engine.Toc(ctx, src, b, true)
			if err != nil || len(chs) == 0 {
				b.Type |= model.BookUpdateError
				_ = a.cfg.Store.SaveBook(b)
				failed++
				continue
			}
			oldTotal := b.TotalChapterNum
			b.Type &^= model.BookUpdateError
			if len(chs) > oldTotal {
				b.LatestChapterTime = time.Now().UnixMilli()
			}
			b.TotalChapterNum = len(chs)
			b.LatestChapterTitle = chs[len(chs)-1].Title
			b.LastCheckTime = time.Now().UnixMilli()
			_ = a.cfg.Store.SaveBook(b)
			_ = a.cfg.Store.ReplaceChapters(b.URL, chs)
			updated++
		}
		list, _ := a.cfg.Store.Books()
		a.post(func() {
			a.shelfBusy.Set(false)
			a.books.Set(list)
			msg := fmt.Sprintf("目录更新完成：成功 %d 本", updated)
			if failed > 0 {
				msg += fmt.Sprintf("，失败 %d 本", failed)
			}
			a.shelfStatus.Set(msg)
			a.Toast(msg, failed > 0)
		})
	}()
}

func (a *App) removeFromShelf(b *model.Book) {
	if b == nil || a.cfg.Store == nil {
		return
	}
	if err := a.cfg.Store.DeleteBook(b.URL); err != nil {
		a.Toast("移出书架失败："+err.Error(), true)
		return
	}
	a.reloadShelf()
	a.Toast("已移出书架："+b.Name, false)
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
		a.Toast("保存书籍排序失败："+err.Error(), true)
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
		contentW := width - 32
		if width >= 720 {
			contentW -= sidebarWidth
		}
		if contentW < 120 {
			contentW = 120
		}
		gap := float32(10)
		cardW := (contentW - gap*float32(cols-1)) / float32(cols)
		if cardW < 40 {
			cardW = 40
		}
		coverH := cardW * 4 / 3
		rows := make([]shelfGridRow, 0, (len(books)+cols-1)/cols)
		for i := 0; i < len(books); i += cols {
			end := min(i+cols, len(books))
			chunk := books[i:end]
			urls := make([]string, len(chunk))
			for j, b := range chunk {
				urls[j] = b.URL
			}
			key := fmt.Sprintf("%d:%.1f:%d:%s", cols, cardW, i, strings.Join(urls, "\x00"))
			rows = append(rows, shelfGridRow{
				Key:    key,
				Cols:   cols,
				CardW:  cardW,
				CoverW: cardW,
				CoverH: coverH,
				Books:  chunk,
			})
		}
		return rows
	}, sameGridRows)

	compact := s.Of(s.Padding(5, 10), s.FontSize(12))
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Top header bar
		myui.Column().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(10, 14),
			s.Gap(8),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Text("书架").Style(s.FontSize(18), s.FontWeight(s.Bold))
				myui.Text(func() string {
					return fmt.Sprintf("(%d)", len(a.books.Get()))
				}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				myui.Spacer()
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				myui.Button("布局/排序").Label("书架布局与排序").Style(compact).OnClick(func() {
					a.shelf.layoutOpen.Set(true)
				})
				myui.Button("管理分组").Label("管理书架分组").Style(compact).OnClick(func() {
					a.shelf.manageOpen.Set(true)
				})
				myui.Button("离线缓存").Label("打开离线缓存管理").Style(compact).OnClick(func() {
					a.cache.openScreen()
				})
				myui.Button("刷新目录").Style(compact).Disabled(a.shelfBusy).OnClick(func() {
					a.refreshShelfTOC()
				})
				myui.PrimaryButton("导入本地").Style(compact).Disabled(a.shelfBusy).OnClick(func() {
					a.pickLocalBookFiles()
				})
			})
		})

		// Group tab bar
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(8, 14),
			s.Gap(6),
			s.Wrap(true),
		).Children(func() {
			myui.For(visibleGroups, func(g *model.BookGroup) int64 { return g.GroupID }, func(g *model.BookGroup) {
				group := *g
				myui.Button(group.GroupName).Label("书架分组:"+group.GroupName).OnClick(func() {
					a.setActiveBookGroup(group.GroupID)
				}).Style(
					s.Padding(5, 10),
					s.FontSize(12),
					s.Radius(14),
					s.Dynamic(func() s.Attr {
						if a.prefs.Get().ActiveBookGroup == group.GroupID {
							return selectedButtonStyle()
						}
						return s.Of(
							s.Background(s.Palette.Background),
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
				s.Padding(8, 16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				myui.Text(a.shelfStatus).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})

		// Book list or empty state
		myui.Show(func() bool { return len(a.books.Get()) == 0 }, func() {
			myui.Column().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(32),
				s.Gap(12),
			).Children(func() {
				myui.Text("书架还是空的").Style(s.FontSize(18), s.FontWeight(s.Semibold))
				myui.Text("可以导入本地 TXT / EPUB 书籍，或导入书源后搜索网络小说。").Style(
					s.FontSize(13),
					s.TextColor(s.Palette.TextMuted),
				)
				myui.Row().Style(s.Gap(10), s.Padding(8, 0, 0, 0)).Children(func() {
					myui.PrimaryButton("导入本地书籍").OnClick(func() {
						a.pickLocalBookFiles()
					})
					myui.Button("去搜索").OnClick(func() {
						a.tab.Set(TabSearch)
					})
					myui.Button("管理书源").OnClick(func() {
						a.tab.Set(TabSources)
					})
				})
			})
		}, func() {
			myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				myui.Column().Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(32),
					s.Gap(12),
				).Children(func() {
					myui.Text("这个分组还没有书").Style(s.FontSize(18), s.FontWeight(s.Semibold))
					myui.Text("可以在书籍详情中设置分组，或切换到其他分组。").Style(
						s.FontSize(13),
						s.TextColor(s.Palette.TextMuted),
					)
					myui.Row().Style(s.Gap(10), s.Wrap(true)).Children(func() {
						myui.Button("全部书籍").OnClick(func() {
							a.setActiveBookGroup(model.BookGroupAll)
						})
						myui.Button("管理分组").Label("管理书架分组").OnClick(func() {
							a.shelf.manageOpen.Set(true)
						})
					})
				})
			}, func() {
				myui.Show(isGrid, func() {
					myui.List(gridRows, func(r shelfGridRow) string { return r.Key }, func(r shelfGridRow, _ myui.ListRow) {
						a.shelfGridRow(r, sortMode)
					}).TrackScroll(a.shelfScroll).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
				}, func() {
					list := myui.List(filtered, func(b *model.Book) string { return b.URL }, func(b *model.Book, _ myui.ListRow) {
						a.shelfBookRow(b, sortMode)
					})
					list.TrackScroll(a.shelfScroll)
					list.Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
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
		originLabel = "本地 " + ext
	}
	if originLabel == "" {
		originLabel = "未知来源"
	}
	return originLabel
}

func shelfProgressShort(b *model.Book) string {
	if b.TotalChapterNum <= 0 {
		return "未开始"
	}
	idx := b.DurChapterIndex + 1
	if idx < 0 {
		idx = 0
	}
	if idx > b.TotalChapterNum {
		idx = b.TotalChapterNum
	}
	return fmt.Sprintf("读至 %d/%d章", idx, b.TotalChapterNum)
}

func (a *App) shelfBookRow(b *model.Book, sortMode *myui.Memo[int]) {
	originLabel := shelfOriginLabel(b)
	progress := "未开始阅读"
	if b.TotalChapterNum > 0 {
		chTitle := b.DurChapterTitle
		if chTitle == "" {
			chTitle = fmt.Sprintf("第 %d 章", b.DurChapterIndex+1)
		}
		progress = fmt.Sprintf("读至：%s (%d/%d章)", chTitle, b.DurChapterIndex+1, b.TotalChapterNum)
	}
	action := s.Of(s.Padding(4, 8), s.FontSize(11))

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Margin(0, 0, 8, 0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(10),
		s.Gap(8),
		s.Align(s.Center),
	).Children(func() {
		// The cover and metadata open the reader directly; row actions stay
		// outside this target so their clicks do not bubble into it.
		myui.Row().Label("打开书籍:"+b.Name).OnClick(func() {
			a.openReaderFromShelf(b)
		}).Style(s.Grow(1), s.MinWidth(0), s.Gap(10), s.Align(s.Start), s.Reverse(true)).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				myui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					myui.Text(b.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.SingleLine(true))
					myui.Badge(originLabel)
				})
				meta := b.Author
				if meta == "" {
					meta = "未知作者"
				}
				if b.LatestChapterTitle != "" {
					meta += " · 最新：" + b.LatestChapterTitle
				}
				myui.Text(meta).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				myui.Text(progress).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
			})
			a.bookCoverView(b, shelfCoverWidth, shelfCoverHeight, coverListMaxSide)
		})

		// One above the other, they leave a phone's width to the text.
		myui.Column().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
			myui.Button("详情").Label("详情:" + b.Name).OnClick(func() {
				a.openDetail(b, true)
			}).Style(action)
			myui.Button("分组").Label("分组:" + b.Name).OnClick(func() {
				a.openBookGroupAssignFor(b)
			}).Style(action)
			myui.Button("移出").Label("移出:" + b.Name).OnClick(func() {
				a.removeFromShelf(b)
			}).Style(action)
			myui.Show(func() bool { return sortMode.Get() == model.BookshelfSortManual }, func() {
				myui.Column().Style(s.Gap(4)).Children(func() {
					myui.Button("上移").Label("上移书籍:" + b.Name).Style(action).OnClick(func() { a.moveShelfBook(b, "up") })
					myui.Button("下移").Label("下移书籍:" + b.Name).Style(action).OnClick(func() { a.moveShelfBook(b, "down") })
					myui.Button("置顶").Label("置顶书籍:" + b.Name).Style(action).OnClick(func() { a.moveShelfBook(b, "top") })
				})
			})
		})
	})
}

func (a *App) shelfGridRow(row shelfGridRow, sortMode *myui.Memo[int]) {
	myui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start), s.Margin(0, 0, 10, 0)).Children(func() {
		for _, b := range row.Books {
			a.shelfGridCard(b, row, sortMode)
		}
	})
}

func (a *App) shelfGridCard(b *model.Book, row shelfGridRow, sortMode *myui.Memo[int]) {
	pad := float32(6)
	titleSize := 12
	if row.CardW < 68 {
		pad = 4
		titleSize = 10
	} else if row.CardW > 112 {
		titleSize = 13
	}
	small := 10
	action := s.Of(s.Padding(2, 5), s.FontSize(10))
	myui.Column().Style(
		s.Width(row.CardW),
		s.NoShrink(true),
		s.Padding(pad),
		s.Gap(4),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(8),
	).Children(func() {
		myui.Column().Label("打开书籍:"+b.Name).OnClick(func() {
			a.openReaderFromShelf(b)
		}).Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
			a.bookCoverView(b, row.CoverW, row.CoverH, coverListMaxSide)
			myui.Text(b.Name).Style(
				s.FontSize(titleSize),
				s.FontWeight(s.Semibold),
				s.MaxLines(2),
				s.LineHeight(1.15),
			)
			author := b.Author
			if author == "" {
				author = "未知作者"
			}
			myui.Text(author).Style(s.FontSize(small), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			myui.Row().Style(s.Wrap(true), s.Gap(3), s.Align(s.Center)).Children(func() {
				myui.Badge(shelfOriginLabel(b))
			})
			myui.Text(shelfProgressShort(b)).Style(s.FontSize(small), s.TextColor(s.Palette.Accent), s.SingleLine(true))
		})
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(3)).Children(func() {
			myui.Button("详情").Label("详情:" + b.Name).Style(action).OnClick(func() {
				a.openDetail(b, true)
			})
			myui.Button("分组").Label("分组:" + b.Name).Style(action).OnClick(func() {
				a.openBookGroupAssignFor(b)
			})
			myui.Button("移出").Label("移出:" + b.Name).Style(action).OnClick(func() {
				a.removeFromShelf(b)
			})
		})
		myui.Show(func() bool { return sortMode.Get() == model.BookshelfSortManual }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(3)).Children(func() {
				myui.Button("上移").Label("上移书籍:" + b.Name).Style(action).OnClick(func() { a.moveShelfBook(b, "up") })
				myui.Button("下移").Label("下移书籍:" + b.Name).Style(action).OnClick(func() { a.moveShelfBook(b, "down") })
				myui.Button("置顶").Label("置顶书籍:" + b.Name).Style(action).OnClick(func() { a.moveShelfBook(b, "top") })
			})
		})
	})
}
