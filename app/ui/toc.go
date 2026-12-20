package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

func tocIconButton(icon *myui.SVG, label string, active func() bool, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40),
		s.Padding(0), s.Radius(10), s.Background(s.Transparent),
		s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(
					s.Background(s.Palette.SurfaceHover),
					s.TextColor(s.Palette.Accent),
					s.Hover(s.Background(s.Palette.SurfacePressed)),
				)
			}
			return s.Of(
				s.TextColor(s.Palette.Text),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)
		}),
	)
	el.Children(func() {
		myui.Icon(icon).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.TextColor(s.Palette.Accent)
			}
			return s.TextColor(s.Palette.Text)
		}))
	})
	return el
}

func tocCompactButton(label string, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.MinHeight(34), s.Padding(6, 10), s.Radius(8),
		s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
		s.SingleLine(true), s.FontSize(12),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
	el.Children(func() { myui.Text(label).Style(s.FontSize(12)) })
	return el
}

func (a *App) tocPanelView(
	heading string,
	chapters *myui.Signal[[]*model.Chapter],
	titles *myui.Signal[map[string]string],
	currentIdx func() int,
	onClose func(),
	onSelect func(ch *model.Chapter),
	bookSignal *myui.Signal[*model.Book],
	onBookmarkJump func(*model.Bookmark),
	onReparsed func(book *model.Book, chs []*model.Chapter),
	beforeReparse func(book *model.Book),
	drawer bool,
) {
	reversed := myui.NewSignal(false)
	tab := myui.NewSignal(0)
	query := myui.NewSignal("")
	pickerOpen := myui.NewSignal(false)
	txtMenuOpen := myui.NewSignal(false)
	applying := myui.NewSignal(false)
	scrollRequest := myui.NewSignal(1)
	splitInitial := false
	if b := bookSignal.Peek(); b != nil {
		splitInitial = b.SplitLongChapter()
	}
	splitOn := myui.NewSignalFunc(splitInitial, nil)
	savedSplit := splitInitial
	curIdx := func() int {
		if currentIdx == nil {
			return -1
		}
		return currentIdx()
	}
	applyBook := func(mutate func(*model.Book), revert func()) {
		if applying.Peek() {
			return
		}
		b := bookSignal.Peek()
		if b == nil {
			return
		}
		snap := cloneBook(b)
		if beforeReparse != nil {
			beforeReparse(snap)
		}
		mutate(snap)
		applying.Set(true)
		go func() {
			chs, err := local.ReparseTXTChapters(a.cfg.Store, snap)
			a.post(func() {
				applying.Set(false)
				if err != nil {
					if revert != nil {
						revert()
					}
					a.Toast("重新分章失败："+formatError(err), true)
					return
				}
				if onReparsed != nil {
					onReparsed(snap, chs)
				}
				if len(chs) == 0 {
					a.Toast("没有匹配到章节，请调整目录规则", true)
				} else {
					a.Toast(fmt.Sprintf("已重新分章，共 %d 章", len(chs)), false)
				}
			})
		}()
	}
	myui.Watch(func() bool { return splitOn.Get() }, func(on, _ bool) {
		if applying.Peek() || on == savedSplit {
			return
		}
		prev := savedSplit
		savedSplit = on
		applyBook(func(b *model.Book) {
			b.SetSplitLongChapter(on)
		}, func() {
			savedSplit = prev
			splitOn.Set(prev)
		})
	})
	selectRule := func(tocRule string) {
		pickerOpen.Set(false)
		if applying.Peek() {
			return
		}
		b := bookSignal.Peek()
		if b == nil {
			return
		}
		if b.TocURL == tocRule {
			return
		}
		applyBook(func(b *model.Book) {
			b.TocURL = tocRule
		}, nil)
	}

	type cacheState struct {
		urls map[string]bool
		err  string
	}
	cached := myui.NewMemoFunc(func() cacheState {
		_ = a.cache.revision.Get()
		chs := chapters.Get()
		if len(chs) == 0 || chs[0] == nil || chs[0].BookURL == "" {
			return cacheState{}
		}
		if a.cfg.Store == nil {
			return cacheState{}
		}
		urls, err := a.cfg.Store.CachedChapterURLs(chs[0].BookURL)
		if err != nil {
			return cacheState{err: "读取缓存状态失败：" + err.Error()}
		}
		return cacheState{urls: urls}
	}, nil)
	type tocEntry struct {
		chapter *model.Chapter
		title   string
	}

	ordered := myui.NewMemoFunc(func() []tocEntry {
		src := chapters.Get()
		display := map[string]string(nil)
		if titles != nil {
			display = titles.Get()
		}
		out := make([]tocEntry, len(src))
		for i := range src {
			idx := i
			if reversed.Get() {
				idx = len(src) - 1 - i
			}
			ch := src[idx]
			title := ch.Title
			if t := display[chapterTitleKey(ch)]; t != "" {
				title = t
			}
			out[i] = tocEntry{chapter: ch, title: title}
		}
		return out
	}, nil)

	entries := myui.NewMemoFunc(func() []tocEntry {
		all := ordered.Get()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		if q == "" {
			return all
		}
		out := make([]tocEntry, 0, len(all))
		for _, entry := range all {
			if strings.Contains(strings.ToLower(entry.title), q) ||
				(entry.chapter != nil && strings.Contains(strings.ToLower(entry.chapter.Title), q)) {
				out = append(out, entry)
			}
		}
		return out
	}, nil)

	var listRef *myui.ListElement[tocEntry, string]
	myui.Watch(func() string {
		return fmt.Sprintf("%d|%s|%t|%d|%d", tab.Get(), strings.TrimSpace(query.Get()), reversed.Get(), len(chapters.Get()), curIdx())
	}, func(now, was string) {
		if now != was {
			scrollRequest.Update(func(v int) int { return v + 1 })
		}
	})
	myui.AfterFrame(func() {
		if scrollRequest.Peek() == 0 {
			return
		}
		if strings.TrimSpace(query.Peek()) != "" {
			scrollRequest.Set(0)
			return
		}
		if tab.Peek() != 0 || listRef == nil || !listRef.Valid() {
			return
		}
		target := -1
		cur := curIdx()
		for i, entry := range entries.Peek() {
			if entry.chapter != nil && entry.chapter.Index == cur {
				target = i
				break
			}
		}
		if target >= 0 {
			listRef.ScrollTo(target, s.Start)
		}
		scrollRequest.Set(0)
	})

	rootStyle := []s.Attr{
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	}
	if drawer {
		rootStyle = append(rootStyle,
			s.Width(360),
			s.MaxWidth(s.Percent(88)),
			s.BorderWidth(0, 1, 0, 0),
			s.BorderColor(s.Palette.Border),
			s.Shadow(s.BoxShadow{X: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.24)}),
		)
	} else {
		rootStyle = append(rootStyle, s.Width(s.Fill))
	}
	root := myui.Column().Label("目录面板")
	root.Style(rootStyle...)
	root.Children(func() {
		// Unified header: back, 目录/书签 switch, reverse order and TXT options.
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.MinHeight(52),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(6, 8),
			s.Gap(4),
			s.Align(s.Center),
		).Children(func() {
			kit.IconButton(kit.ArrowLeft(), "关闭目录", kit.Ghost, onClose)
			if bookSignal != nil {
				myui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					kit.Segmented([]string{"目录", "书签"}, tab, func(i int) {
						tab.Set(i)
						txtMenuOpen.Set(false)
						if i == 0 {
							scrollRequest.Update(func(v int) int { return v + 1 })
						}
					})
				})
			} else {
				myui.Text(heading).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			}
			tocIconButton(kit.ArrowUpDown(), "倒序", reversed.Get, func() {
				reversed.Update(func(v bool) bool { return !v })
			})
			myui.Show(func() bool {
				b := bookSignal.Get()
				return b != nil && local.IsLocalTXT(b)
			}, func() {
				tocIconButton(kit.MoreHorizontal(), "TXT目录选项", txtMenuOpen.Get, func() {
					txtMenuOpen.Update(func(v bool) bool { return !v })
				})
			})
		})

		myui.Show(func() bool {
			if !txtMenuOpen.Get() {
				return false
			}
			b := bookSignal.Get()
			return b != nil && local.IsLocalTXT(b)
		}, func() {
			myui.Column().Label("TXT目录选项菜单").Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(6, 10), s.Gap(2),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			).Children(func() {
				selectBtn := myui.ButtonBase().Label("选择目录规则").Disabled(applying).OnClick(func() {
					txtMenuOpen.Set(false)
					pickerOpen.Set(true)
				}).Style(
					s.Width(s.Fill), s.MinHeight(38), s.Padding(8, 10), s.Radius(8),
					s.Background(s.Transparent), s.Justify(s.Start), s.Align(s.Center),
					s.Cursor(s.CursorPointer), s.SingleLine(true), s.FontSize(13),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
					s.Pressed(s.Background(s.Palette.SurfacePressed)),
				)
				selectBtn.Children(func() { myui.Text("选择目录规则").Style(s.FontSize(13), s.TextColor(s.Palette.Text)) })
				splitBtn := myui.ButtonBase().Label("切换长章分割").Disabled(applying).OnClick(func() {
					splitOn.Update(func(v bool) bool { return !v })
				}).Style(
					s.Width(s.Fill), s.MinHeight(38), s.Padding(8, 10), s.Radius(8),
					s.Background(s.Transparent), s.Align(s.Center), s.Gap(8),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
					s.Pressed(s.Background(s.Palette.SurfacePressed)),
				)
				splitBtn.Children(func() {
					myui.Text("长章分割").Style(s.FontSize(13), s.TextColor(s.Palette.Text), s.Grow(1))
					myui.Text(func() string {
						if splitOn.Get() {
							return "已开启"
						}
						return "已关闭"
					}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
		})

		keyboardDialog(pickerOpen, func(panel myui.Element) {
			panel.Label("选择TXT目录规则").Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
				myui.Text("选择TXT目录规则").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				myui.Button("管理规则").Label("管理TXT目录规则").OnClick(func() {
					pickerOpen.Set(false)
					a.manageTxtTocFromTOC()
				})
				myui.Button("关闭").OnClick(func() { pickerOpen.Set(false) })
			})
			myui.Text("选择后会按该规则重新分章，当前阅读进度会尽量保留。").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Show(applying, func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					myui.Spinner().Label("正在重新分章")
					myui.Text("正在重新分章...").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
			itemStyle := func(selected bool) s.Attr {
				if selected {
					return s.Of(selectedButtonStyle(), s.Width(s.Fill), s.Justify(s.Start))
				}
				return s.Of(s.Width(s.Fill), s.Justify(s.Start))
			}
			defaultSelected := func() bool {
				b := bookSignal.Get()
				return b == nil || b.TocURL == ""
			}
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Button("默认分章规则（按字数）").Label("选择目录规则:默认分章规则（按字数）").
					Disabled(applying).
					Style(s.Dynamic(func() s.Attr { return itemStyle(defaultSelected()) })).
					OnClick(func() { selectRule("") })
				myui.Show(defaultSelected, func() { myui.Badge("当前") })
			})
			myui.Show(func() bool { return a.txtTocRules != nil }, func() {
				myui.List(a.txtTocRules.rules, func(r *model.TxtTocRule) string {
					return fmt.Sprintf("%d", r.ID)
				}, func(r *model.TxtTocRule, _ myui.ListRow) {
					rule := r
					selected := func() bool {
						b := bookSignal.Get()
						return b != nil && b.TocURL != "" && b.TocURL == rule.Rule
					}
					myui.Column().Style(
						s.Width(s.Fill), s.Padding(8, 10), s.Gap(4),
						s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8),
					).Children(func() {
						myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
							myui.Button(rule.Name).Label("选择目录规则:" + rule.Name).
								Disabled(applying).
								Style(s.Dynamic(func() s.Attr { return itemStyle(selected()) })).
								OnClick(func() { selectRule(rule.Rule) })
							myui.Show(func() bool { return !rule.Enable }, func() { myui.Badge("已停用") })
							myui.Show(selected, func() { myui.Badge("当前") })
						})
						ruleText := rule.Rule
						if ruleText == "" {
							ruleText = "（空规则，按字数分章）"
						}
						myui.Text(ruleText).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
				}).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MaxHeight(420))
			})
		})

		myui.Show(func() bool { return tab.Get() == 0 }, func() {
			// Chapter search and locate-current controls.
			myui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 10), s.Gap(6), s.Align(s.Center),
			).Children(func() {
				myui.TextInput(query).Placeholder("搜索章节名").Label("搜索章节名").Style(s.Grow(1), s.MinWidth(0))
				myui.Show(func() bool { return query.Get() != "" }, func() {
					kit.IconButton(kit.X(), "清除章节搜索", kit.Ghost, func() { query.Set("") })
				})
				tocCompactButton("定位当前章", func() {
					query.Set("")
					scrollRequest.Update(func(v int) int { return v + 1 })
				})
			})
			myui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 12, 6, 12), s.Gap(8), s.Align(s.Center),
			).Children(func() {
				myui.Show(func() bool {
					b := bookSignal.Get()
					return b != nil && local.IsLocalTXT(b)
				}, func() {
					myui.Text(func() string {
						b := bookSignal.Get()
						if b == nil {
							return ""
						}
						if b.TocURL == "" {
							return "当前：默认分章规则（按字数）"
						}
						if a.txtTocRules != nil {
							for _, r := range a.txtTocRules.rules.Get() {
								if r != nil && r.Rule == b.TocURL {
									return "当前：" + r.Name
								}
							}
						}
						return "当前：自定义规则"
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				})
				myui.Show(applying, func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						myui.Spinner().Label("正在重新分章")
						myui.Text("正在重新分章...").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
				})
				myui.Text(func() string {
					return fmt.Sprintf("共 %d 章", len(chapters.Get()))
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			})
			myui.Show(func() bool { return cached.Get().err != "" }, func() {
				myui.Text(func() string { return cached.Get().err }).Style(
					s.Width(s.Fill), s.Padding(6, 16), s.FontSize(12), s.TextColor(s.Palette.Danger),
				)
			})
			myui.Show(func() bool { return len(entries.Get()) == 0 && strings.TrimSpace(query.Get()) != "" }, func() {
				myui.Text("没有匹配的章节").Style(
					s.Width(s.Fill), s.Padding(16), s.FontSize(13), s.TextColor(s.Palette.TextMuted),
				)
			})

			listRef = myui.List(entries, func(entry tocEntry) string {
				return fmt.Sprintf("%d:%s", entry.chapter.Index, entry.chapter.URL)
			}, func(entry tocEntry, _ myui.ListRow) {
				item := entry.chapter
				displayTitle := entry.title
				myui.Row().Label("章节:"+displayTitle).OnClick(func() {
					onSelect(item)
				}).Style(
					s.Width(s.Fill),
					s.Padding(12, 16),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(s.Palette.Border),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						if item.Index == curIdx() {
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
						s.FontSize(14),
						s.Dynamic(func() s.Attr {
							if item.Index == curIdx() {
								return s.Of(s.TextColor(s.Palette.Accent), s.FontWeight(s.Semibold))
							}
							return s.TextColor(s.Palette.Text)
						}),
					)
					myui.Show(func() bool { return cached.Get().urls[item.URL] }, func() {
						myui.Badge("已缓存")
					})
				})
			}).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
		})

		myui.Show(func() bool { return tab.Get() == 1 && bookSignal.Get() != nil }, func() {
			myui.Dynamic(func() {
				if b := bookSignal.Get(); b != nil {
					a.tocBookmarksView(b, func(bm *model.Bookmark) {
						onClose()
						if onBookmarkJump != nil {
							onBookmarkJump(bm)
						}
					})
				}
			})
		})
	})
}

func (a *App) manageTxtTocFromTOC() {
	if a.reader != nil && a.reader.open {
		a.reader.closeReader()
	} else if a.screen.Peek() == ScreenDetail {
		a.cancelDetail()
		a.screen.Set(ScreenMain)
	}
	a.tab.Set(TabSettings)
	a.openTxtTocManage()
}
