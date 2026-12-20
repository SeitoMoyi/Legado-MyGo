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
)

func (a *App) openDetail(b *model.Book, fromShelf bool) {
	if b == nil {
		return
	}
	a.cancelDetail()
	a.detailRefreshBusy.Set(false)
	a.prevTab = a.tab.Peek()
	a.fromShelf = fromShelf
	a.detailShowTOC.Set(false)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)

	// Check if already on shelf (by URL or by name+author).
	inShelf := false
	bookCopy := cloneBook(b)
	if a.cfg.Store != nil {
		if saved, err := a.cfg.Store.Book(b.URL); err == nil && saved != nil {
			bookCopy = cloneBook(saved)
			inShelf = true
		} else if saved, err := a.cfg.Store.BookByName(b.Name, b.Author); err == nil && saved != nil {
			bookCopy = cloneBook(saved)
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
	if a.detailCancel != nil {
		a.detailCancel()
		a.detailCancel = nil
	}
	a.detailRun++
	a.cancelSourceSwitch()
	a.sourceSwitchOpen.Set(false)
	a.detailBusy.Set(false)
}

func (a *App) loadDetailAsync(b *model.Book, hasCached bool) {
	if b == nil {
		return
	}
	a.cancelDetail()
	ctx, cancel := host.WithTimeout(context.Background(), 35*time.Second)
	a.detailCancel = cancel
	a.detailBusy.Set(true)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)
	if len(a.detailChapters.Peek()) > 0 {
		a.refreshDetailTitles()
	}

	run := a.detailRun
	post := func(fn func()) {
		a.post(func() {
			if run == a.detailRun { // else another book shows by now
				fn()
			}
		})
	}
	bookSnap := cloneBook(b)
	go func() {
		defer cancel()

		if local.IsLocal(bookSnap) {
			chs, err := local.Chapters(bookSnap)
			post(func() {
				a.detailBusy.Set(false)
				a.detailRefreshBusy.Set(false)
				if err != nil {
					a.detailErr.Set("读取本地目录失败：" + formatError(err))
					return
				}
				bookSnap.TotalChapterNum = len(chs)
				if len(chs) > 0 {
					bookSnap.LatestChapterTitle = chs[len(chs)-1].Title
				}
				a.detailBook.Set(bookSnap)
				a.detailChapters.Set(chs)
				a.refreshDetailTitles()
				if a.detailInShelf.Peek() && a.cfg.Store != nil {
					a.keepProgress(bookSnap)
					_ = a.cfg.Store.SaveBook(bookSnap)
					_ = a.cfg.Store.ReplaceChapters(bookSnap.URL, chs)
					a.reloadShelf()
				}
			})
			return
		}

		if a.cfg.Store == nil || a.cfg.Engine == nil {
			post(func() {
				a.detailBusy.Set(false)
				a.detailRefreshBusy.Set(false)
			})
			return
		}
		src, err := a.cfg.Store.Source(bookSnap.Origin)
		if err != nil || src == nil {
			post(func() {
				a.detailBusy.Set(false)
				a.detailRefreshBusy.Set(false)
				if !hasCached {
					a.detailErr.Set("找不到对应书源，无法在线获取详情和目录")
				}
			})
			return
		}

		infoErr := a.cfg.Engine.Info(ctx, src, bookSnap, false)
		var chs []*model.Chapter
		var tocErr error
		if infoErr == nil {
			chs, tocErr = a.cfg.Engine.Toc(ctx, src, bookSnap, false)
		}
		if err := infoErr; err == nil {
			err = tocErr
			if err != nil {
				infoErr = err
			}
		}

		post(func() {
			a.detailBusy.Set(false)
			a.detailRefreshBusy.Set(false)
			if infoErr != nil {
				if errors.Is(infoErr, context.Canceled) {
					return
				}
				a.detailCertErr.Set(errors.Is(infoErr, corenet.ErrCertificate))
				if hasCached {
					a.detailErr.Set("离线或更新失败（已显示缓存目录）：" + formatError(infoErr))
				} else {
					a.detailErr.Set("获取书籍信息失败：" + formatError(infoErr))
				}
				return
			}
			bookSnap.TotalChapterNum = len(chs)
			if len(chs) > 0 {
				bookSnap.LatestChapterTitle = chs[len(chs)-1].Title
			}
			if a.detailInShelf.Peek() {
				a.keepProgress(bookSnap)
			}
			a.detailBook.Set(bookSnap)
			a.detailChapters.Set(chs)
			a.refreshDetailTitles()
			if a.detailInShelf.Peek() {
				_ = a.cfg.Store.SaveBook(bookSnap)
				_ = a.cfg.Store.ReplaceChapters(bookSnap.URL, chs)
				a.reloadShelf()
			}
		})
	}()
}

func (a *App) applyDetailTXTTocReparsed(book *model.Book, chs []*model.Chapter) {
	if book == nil || a.screen.Peek() != ScreenDetail {
		return
	}
	cur := a.detailBook.Peek()
	if cur == nil || cur.URL != book.URL {
		return
	}
	a.detailBook.Set(cloneBook(book))
	a.detailChapters.Set(chs)
	if len(chs) == 0 {
		a.detailErr.Set("没有匹配到章节，请调整目录规则")
	} else {
		a.detailErr.Set("")
	}
	a.refreshDetailTitles()
	if a.detailInShelf.Peek() {
		a.reloadShelf()
	}
}

// keepProgress gives b the reading progress on the shelf, which may be newer
// than b: the book can be read while its details load.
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
		a.Toast("保存证书设置失败："+err.Error(), true)
		return
	}
	a.reloadSources()
	a.Toast("已允许此书源的非可信证书，正在重试", false)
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
		a.Toast("加入书架失败："+err.Error(), true)
		return
	}
	if len(chs) > 0 {
		_ = a.cfg.Store.ReplaceChapters(b.URL, chs)
	}
	a.detailInShelf.Set(true)
	a.reloadShelf()
	a.Toast("已加入书架："+b.Name, false)
}

const detailWideWidth float32 = 840

func (a *App) refreshDetail() {
	b := a.detailBook.Peek()
	if b == nil || a.detailBusy.Peek() {
		a.detailRefreshBusy.Set(false)
		return
	}
	if a.covers != nil {
		a.covers.retryBook(b)
	}
	a.loadDetailAsync(b, len(a.detailChapters.Peek()) > 0)
}

func (a *App) pullRefreshDetail() {
	b := a.detailBook.Peek()
	if b == nil || local.IsLocal(b) || a.detailBusy.Peek() {
		a.detailRefreshBusy.Set(false)
		return
	}
	a.refreshDetail()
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
	author := strings.TrimSpace(b.Author)
	if author == "" {
		author = "未知作者"
	}
	parts = append(parts, "作者："+author)
	if !local.IsLocal(b) && strings.TrimSpace(b.OriginName) != "" {
		parts = append(parts, "来源："+b.OriginName)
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
			title := "目录"
			if b != nil {
				title = b.Name + " · 目录"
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
				s.Background(s.Palette.Background),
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
		return "书籍详情"
	}, nil, func() {
		kit.IconButton(kit.ArrowLeft(), "返回", kit.Ghost, func() {
			a.cancelDetail()
			a.screen.Set(ScreenMain)
		})
	}, func() {
		kit.IconMenuButton(kit.MoreHorizontal(), "详情更多选项", kit.Ghost, func(m *myui.Menu) {
			b := a.detailBook.Peek()
			online := b != nil && !local.IsLocal(b)
			inShelf := a.detailInShelf.Peek()
			m.Item("刷新详情").Disabled(a.detailBusy.Peek()).OnClick(func() {
				a.refreshDetail()
			})
			if online {
				m.Item("整书换源").OnClick(func() {
					a.openSourceSwitch()
				})
			}
			if online && inShelf {
				m.Item("离线缓存").OnClick(func() {
					a.cacheDetailBook()
				})
			}
			if inShelf {
				m.Item("设置分组").OnClick(func() {
					a.openBookGroupPicker(a.detailBook.Peek())
				})
			}
			if a.detailSource.Peek() != nil {
				m.Item("登录书源").OnClick(func() {
					a.loginDetailSource()
				})
			}
			if inShelf {
				m.Separator()
				m.Item("移出书架").Danger().OnClick(func() {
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
		myui.Spinner().Label("正在加载目录与简介")
		myui.Text("正在加载目录与简介...").Style(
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
				kit.Button("重试", kit.Outline, kit.SM, func() { a.refreshDetail() })
				myui.Show(func() bool { return a.detailCertErr.Get() }, func() {
					kit.Button("信任此书源证书并重试", kit.Primary, kit.SM, func() {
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
			return "移出书架"
		}
		return "加入书架"
	}
	return kit.PlainButton(label).OnClick(func() {
		a.toggleDetailShelf()
	}).Style(kit.ButtonStyle(variant, kit.MD))
}

func (a *App) detailReadButton() myui.Element {
	label := func() string {
		if b := a.detailBook.Get(); b != nil && detailStarted(b) {
			return "继续阅读"
		}
		return "开始阅读"
	}
	disabled := func() bool {
		return len(a.detailChapters.Get()) == 0
	}
	return kit.PlainButton(label).Disabled(disabled).OnClick(func() {
		b := a.detailBook.Peek()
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
							return "详情标题:"
						}
						return "详情标题:" + cur.Name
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
							return "最新：" + detailDisplayTitle(a.detailTitles.Get(), chs[len(chs)-1])
						}
						if cur != nil && cur.LatestChapterTitle != "" {
							return "最新：" + cur.LatestChapterTitle
						}
						if a.detailBusy.Get() && len(chs) == 0 {
							return "正在加载目录与简介..."
						}
						return "暂无目录信息"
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
			kit.Badge("已在书架", kit.Success)
		}, func() {
			kit.Badge("未加入书架", kit.Neutral)
		})
		myui.Show(func() bool { return len(a.detailChapters.Get()) > 0 }, func() {
			kit.Badge(func() string {
				return fmt.Sprintf("共 %d 章", len(a.detailChapters.Get()))
			}, kit.Accent)
		})
		myui.Show(func() bool { return a.detailReadTime.Get() > 0 }, func() {
			kit.Badge(func() string {
				return "已读 " + formatReadDuration(a.detailReadTime.Get())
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
						kit.Badge("未分组", kit.Neutral)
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
			myui.Text("简介").Style(s.FontSize(15), s.FontWeight(s.Semibold))
			myui.Text(func() string {
				if b := a.detailBook.Get(); b != nil && strings.TrimSpace(b.Intro) != "" {
					return strings.TrimSpace(b.Intro)
				}
				return "暂无简介"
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
				myui.Text("目录").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1))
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
						return fmt.Sprintf("当前读到：第 %d 章", idx+1)
					}
					return fmt.Sprintf("当前读到：第 %d 章 · %s", idx+1, title)
				}).Style(s.FontSize(13), s.TextColor(s.Palette.Accent), s.SingleLine(true))
			})
			myui.Show(func() bool { return len(a.detailChapters.Get()) > 0 }, func() {
				myui.Dynamic(func() {
					n := len(a.detailChapters.Get())
					label := fmt.Sprintf("查看完整目录 (%d 章)", n)
					kit.ListRowLabeled(kit.List(), label, "全部章节与目录规则", nil, label, func() {
						a.detailShowTOC.Set(true)
					})
				})
			})
			myui.Show(func() bool {
				return len(a.detailChapters.Get()) == 0 && !a.detailBusy.Get()
			}, func() {
				myui.Text("暂无目录信息，可尝试刷新详情。").Style(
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
			mobileScroll := myui.NewScrollState()
			sv := myui.ScrollView().TrackScroll(mobileScroll).
				Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
					s.Padding(12),
					s.Gap(12),
				)
			kit.PullToRefresh(sv, mobileScroll, a.detailRefreshBusy, a.pullRefreshDetail).
				Children(func() {
					myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
						a.detailErrorBanner()
						a.detailHeroCard(false)
						a.detailIntroCard()
						a.detailDirectoryPreviewCard()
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
			wideScroll := myui.NewScrollState()
			sv := myui.ScrollView().TrackScroll(wideScroll).
				Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
					s.Padding(14, 16, 14, 12),
					s.Gap(12),
				)
			kit.PullToRefresh(sv, wideScroll, a.detailRefreshBusy, a.pullRefreshDetail).
				Children(func() {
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
			a.detailDirectoryPanel()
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
					return fmt.Sprintf("目录 (%d 章)", len(a.detailChapters.Get()))
				}).Style(
					s.FontSize(16),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Grow(1),
					s.MinWidth(0),
				)
				kit.PlainButton(func() string {
					if reversed.Get() {
						return "正序"
					}
					return "倒序"
				}).OnClick(func() {
					reversed.Update(func(v bool) bool { return !v })
				}).Style(kit.ButtonStyle(kit.Ghost, kit.SM))
				kit.PlainButton(func() string {
					return fmt.Sprintf("查看完整目录 (%d 章)", len(a.detailChapters.Get()))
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
				myui.TextInput(filter).
					Search().
					Placeholder("搜索章节标题").
					Label("搜索章节").
					Style(s.Grow(1), s.MinWidth(0))
				myui.Show(func() bool { return strings.TrimSpace(filter.Get()) != "" }, func() {
					smallIconButton(kit.X(), "清除章节搜索", func() {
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
								return "暂无目录信息"
							}
							return "没有匹配的章节"
						}).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextAlign(s.Center))
						myui.Text(func() string {
							if len(a.detailChapters.Get()) == 0 {
								return "可尝试刷新详情，或检查书源与目录规则。"
							}
							return "换一个关键词，或清除搜索后查看全部章节。"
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
						myui.Row().Label("章节:"+displayTitle).OnClick(func() {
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
