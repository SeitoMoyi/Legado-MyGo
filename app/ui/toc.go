package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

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
) {
	reversed := myui.NewSignal(false)
	tab := myui.NewSignal(0)
	pickerOpen := myui.NewSignal(false)
	applying := myui.NewSignal(false)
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

	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	).Children(func() {
		// Header
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Wrap(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
			s.Gap(8),
		).Children(func() {
			myui.Button("返回").Label("关闭目录").OnClick(onClose)
			myui.Text(heading).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.Grow(1), s.SingleLine(true))
			myui.Text(func() string {
				return fmt.Sprintf("共 %d 章", len(chapters.Get()))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Button(func() string {
				if reversed.Get() {
					return "正序"
				}
				return "倒序"
			}).OnClick(func() {
				reversed.Update(func(v bool) bool { return !v })
			})
		})

		myui.Show(func() bool {
			b := bookSignal.Get()
			return b != nil && local.IsLocalTXT(b)
		}, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Align(s.Center),
				s.Padding(8, 14), s.Gap(8),
				s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			).Children(func() {
				myui.Button("目录规则").Label("选择TXT目录规则").Disabled(applying).OnClick(func() {
					pickerOpen.Set(true)
				})
				myui.Switch(splitOn, "长章分割").Label("切换长章分割").Disabled(applying)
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
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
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
			myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(420), s.Grow(1)).Children(func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					itemStyle := func(selected bool) s.Attr {
						if selected {
							return selectedButtonStyle()
						}
						return s.Of(s.Width(s.Fill), s.Justify(s.Start))
					}
					defaultSelected := func() bool {
						b := bookSignal.Get()
						return b == nil || b.TocURL == ""
					}
					myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						myui.Button("默认分章规则（按字数）").Label("选择目录规则:默认分章规则（按字数）").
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
						})
					})
				})
			})
		})

		myui.Show(func() bool { return bookSignal.Get() != nil }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(6, 12), s.Gap(6),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			).Children(func() {
				myui.Button("目录").Label("切换到目录").OnClick(func() { tab.Set(0) }).Style(s.Dynamic(func() s.Attr {
					if tab.Get() == 0 {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
				myui.Button("书签").Label("切换到书签").OnClick(func() { tab.Set(1) }).Style(s.Dynamic(func() s.Attr {
					if tab.Get() == 1 {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			})
		})
		myui.Show(func() bool { return cached.Get().err != "" }, func() {
			myui.Text(func() string { return cached.Get().err }).Style(
				s.Width(s.Fill), s.Padding(6, 16), s.FontSize(12), s.TextColor(s.Palette.Danger),
			)
		})

		myui.List(ordered, func(entry tocEntry) string {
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
		}).Style(s.Grow(1), s.Width(s.Fill))

		myui.Show(func() bool { return tab.Get() == 1 && bookSignal.Get() != nil }, func() {
			myui.Dynamic(func() {
				if b := bookSignal.Get(); b != nil {
					a.tocBookmarksPanel(heading, b, tab, onClose, onBookmarkJump)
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
