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
	books := a.books.Peek()
	var online []*model.Book
	for _, b := range books {
		if !local.IsLocal(b) && b.CanUpdate {
			online = append(online, b)
		}
	}
	if len(online) == 0 {
		a.Toast("书架上没有可更新的在线书籍", false)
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
				failed++
				continue
			}
			chs, err := a.cfg.Engine.Toc(ctx, src, b, true)
			if err != nil || len(chs) == 0 {
				failed++
				continue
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

func (a *App) shelfView() {
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Top header bar
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
			s.Gap(8),
			s.Wrap(true),
		).Children(func() {
			myui.Text("书架").Style(s.FontSize(18), s.FontWeight(s.Bold))
			myui.Text(func() string {
				return fmt.Sprintf("(%d)", len(a.books.Get()))
			}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			myui.Spacer()
			myui.Button("离线缓存").Label("打开离线缓存管理").OnClick(func() {
				a.cache.openScreen()
			})
			myui.Button("刷新目录").Disabled(a.shelfBusy).OnClick(func() {
				a.refreshShelfTOC()
			})
			myui.PrimaryButton("导入本地").Disabled(a.shelfBusy).OnClick(func() {
				a.pickLocalBookFiles()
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
			list := myui.List(a.books, func(b *model.Book) string { return b.URL }, func(b *model.Book, _ myui.ListRow) {
				a.shelfBookRow(b)
			}).Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 16))
			// Show a book just imported: the list keeps its place as it grows.
			myui.Watch(func() string { return a.shelfReveal.Get() }, func(url, _ string) {
				if url == "" {
					return
				}
				if i := slices.IndexFunc(a.books.Peek(), func(b *model.Book) bool { return b.URL == url }); i >= 0 {
					list.ScrollTo(i, s.Start)
				}
				a.shelfReveal.Set("")
			})
		})
	})
}

func (a *App) shelfBookRow(b *model.Book) {
	originLabel := b.OriginName
	if local.IsLocal(b) {
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(b.URL), "."))
		if ext == "" {
			ext = "TXT"
		}
		originLabel = "本地 " + ext
	}
	progress := "未开始阅读"
	if b.TotalChapterNum > 0 {
		chTitle := b.DurChapterTitle
		if chTitle == "" {
			chTitle = fmt.Sprintf("第 %d 章", b.DurChapterIndex+1)
		}
		progress = fmt.Sprintf("读至：%s (%d/%d章)", chTitle, b.DurChapterIndex+1, b.TotalChapterNum)
	}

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
		action := s.Of(s.Padding(5, 10), s.FontSize(12))
		myui.Column().Style(s.Gap(6), s.NoShrink(true)).Children(func() {
			myui.Button("详情").Label("详情:" + b.Name).OnClick(func() {
				a.openDetail(b, true)
			}).Style(action)
			myui.Button("移出").Label("移出:" + b.Name).OnClick(func() {
				a.removeFromShelf(b)
			}).Style(action)
		})
	})
}
