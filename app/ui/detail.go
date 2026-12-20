package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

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
			post(func() { a.detailBusy.Set(false) })
			return
		}
		src, err := a.cfg.Store.Source(bookSnap.Origin)
		if err != nil || src == nil {
			post(func() {
				a.detailBusy.Set(false)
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
		if err := a.cfg.Store.DeleteBook(b.URL); err != nil {
			a.Toast("移出书架失败："+err.Error(), true)
			return
		}
		a.detailInShelf.Set(false)
		a.reloadShelf()
		a.Toast("已移出书架", false)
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

func (a *App) detailView() {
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
			})
		}, func() {
			myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				// Top bar
				myui.Row().Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Background(s.Palette.Surface),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(s.Palette.Border),
					s.Padding(12, 16),
					s.Gap(10),
				).Children(func() {
					myui.Button("返回").OnClick(func() {
						a.cancelDetail()
						a.screen.Set(ScreenMain)
					})
					myui.Text("书籍详情").Style(s.FontSize(17), s.FontWeight(s.Semibold))
					myui.Spacer()
					myui.Show(func() bool { return a.detailSource.Get() != nil }, func() {
						myui.Button("登录").Label("登录此书源").OnClick(func() {
							a.startLogin(a.detailSource.Peek(), func() {
								a.loadDetailAsync(a.detailBook.Peek(), len(a.detailChapters.Peek()) > 0)
							})
						})
					})
					myui.Show(func() bool { b := a.detailBook.Get(); return b != nil && !local.IsLocal(b) }, func() {
						myui.Button("换源").OnClick(func() { a.openSourceSwitch() })
					})
					myui.Button("刷新").Disabled(a.detailBusy).OnClick(func() {
						if a.covers != nil {
							a.covers.retryBook(a.detailBook.Peek())
						}
						a.loadDetailAsync(a.detailBook.Peek(), len(a.detailChapters.Peek()) > 0)
					})
				})

				myui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
					// Book header card
					myui.Column().Style(
						s.Width(s.Fill),
						s.MaxWidth(760),
						s.Margin(0, s.AutoMargin),
						s.Padding(16),
						s.Background(s.Palette.Surface),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.Radius(12),
						s.Gap(8),
					).Children(func() {
						myui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start), s.Reverse(true)).Children(func() {
							myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
								myui.Text(func() string {
									if b := a.detailBook.Get(); b != nil {
										return b.Name
									}
									return ""
								}).Style(s.FontSize(22), s.FontWeight(s.Bold))

								myui.Text(func() string {
									b := a.detailBook.Get()
									if b == nil {
										return ""
									}
									var parts []string
									if b.Author != "" {
										parts = append(parts, "作者："+b.Author)
									}
									if b.OriginName != "" {
										parts = append(parts, "来源："+b.OriginName)
									}
									if b.Kind != "" {
										parts = append(parts, b.Kind)
									}
									if b.WordCount != "" {
										parts = append(parts, b.WordCount)
									}
									return strings.Join(parts, " · ")
								}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))

								myui.Dynamic(func() {
									b := a.detailBook.Get()
									if b == nil || !a.detailInShelf.Get() {
										return
									}
									var assigned []*model.BookGroup
									for _, g := range a.bookGroups.Get() {
										if g != nil && g.GroupID > 0 && b.Group&g.GroupID != 0 {
											assigned = append(assigned, g)
										}
									}
									myui.Row().Style(s.Wrap(true), s.Gap(5), s.Align(s.Center)).Children(func() {
										myui.Text("分组：").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
										if len(assigned) == 0 {
											myui.Text("未分组").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
											return
										}
										for _, g := range assigned {
											myui.Badge(g.GroupName)
										}
									})
								})
								myui.Show(func() bool { return a.detailReadTime.Get() > 0 }, func() {
									myui.Text(func() string {
										return "已读 " + formatReadDuration(a.detailReadTime.Get())
									}).Style(s.FontSize(13), s.TextColor(s.Palette.Accent))
								})

								myui.Text(func() string {
									chs := a.detailChapters.Get()
									b := a.detailBook.Get()
									if a.detailBusy.Get() && len(chs) == 0 {
										return "正在加载详情与目录..."
									}
									if len(chs) > 0 {
										latest := chs[len(chs)-1].Title
										return fmt.Sprintf("共 %d 章 · 最新：%s", len(chs), latest)
									}
									if b != nil && b.LatestChapterTitle != "" {
										return "最新：" + b.LatestChapterTitle
									}
									return "暂无目录信息"
								}).Style(s.FontSize(13), s.TextColor(s.Palette.Accent))
							})
							a.dynamicCoverView(func() *model.Book {
								return a.detailBook.Get()
							}, detailCoverWidth, detailCoverHeight, coverDetailMaxSide)
						})

						// Error banner with retry / trust cert action
						myui.Show(func() bool { return a.detailErr.Get() != "" }, func() {
							myui.Column().Style(
								s.Width(s.Fill),
								s.Padding(10, 12),
								s.Background(s.Palette.Background),
								s.BorderWidth(1),
								s.BorderColor(s.Palette.Danger),
								s.Radius(8),
								s.Gap(8),
							).Children(func() {
								myui.Text(a.detailErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
								myui.Row().Style(s.Gap(8)).Children(func() {
									myui.Button("重试").OnClick(func() {
										if a.covers != nil {
											a.covers.retryBook(a.detailBook.Peek())
										}
										a.loadDetailAsync(a.detailBook.Peek(), len(a.detailChapters.Peek()) > 0)
									})
									myui.Show(a.detailCertErr, func() {
										myui.PrimaryButton("信任此书源证书并重试").OnClick(func() {
											a.trustDetailCertAndRetry()
										})
									})
								})
							})
						})

						// Action buttons
						myui.Row().Style(s.Wrap(true), s.Gap(8), s.Padding(6, 0, 0, 0)).Children(func() {
							myui.PrimaryButton(func() string {
								if b := a.detailBook.Get(); b != nil && (b.DurChapterIndex > 0 || b.DurChapterPos > 0) {
									return "继续阅读"
								}
								return "开始阅读"
							}).Disabled(func() bool {
								return len(a.detailChapters.Get()) == 0
							}).OnClick(func() {
								b := a.detailBook.Peek()
								chs := a.detailChapters.Peek()
								if b != nil && len(chs) > 0 {
									a.openReader(b, chs, b.DurChapterIndex, b.DurChapterPos, a.detailInShelf.Peek())
								}
							})

							myui.Button(func() string {
								if a.detailInShelf.Get() {
									return "移出书架"
								}
								return "加入书架"
							}).OnClick(func() {
								a.toggleDetailShelf()
							})

							myui.Show(a.detailInShelf, func() {
								myui.Button("分组").Label("设置书籍分组").OnClick(func() {
									a.openBookGroupAssign()
								})
							})

							myui.Button(func() string {
								return fmt.Sprintf("查看目录 (%d)", len(a.detailChapters.Get()))
							}).Disabled(func() bool {
								return len(a.detailChapters.Get()) == 0
							}).OnClick(func() {
								a.detailShowTOC.Set(true)
							})

							myui.Show(func() bool {
								b := a.detailBook.Get()
								return b != nil && a.detailInShelf.Get() && !local.IsLocal(b) && len(a.detailChapters.Get()) > 0
							}, func() {
								myui.Button("离线缓存").Label("缓存这本书").OnClick(func() {
									b := a.detailBook.Peek()
									chs := a.detailChapters.Peek()
									if b != nil && len(chs) > 0 {
										a.cache.openChoices(b.URL, b.Name, b.DurChapterIndex, len(chs))
									}
								})
							})
						})
					})

					// Book intro card
					myui.Column().Style(
						s.Width(s.Fill),
						s.MaxWidth(760),
						s.Margin(0, s.AutoMargin),
						s.Padding(16),
						s.Background(s.Palette.Surface),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.Radius(12),
						s.Gap(6),
					).Children(func() {
						myui.Text("简介").Style(s.FontSize(15), s.FontWeight(s.Semibold))
						myui.Text(func() string {
							if b := a.detailBook.Get(); b != nil && strings.TrimSpace(b.Intro) != "" {
								return strings.TrimSpace(b.Intro)
							}
							return "暂无简介"
						}).Style(s.FontSize(14), s.LineHeight(1.65), s.TextColor(s.Palette.TextMuted))
					})
				})
			})
		})
	})
}
