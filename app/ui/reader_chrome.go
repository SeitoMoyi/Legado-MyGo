package ui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
)

func readerThemeGet(a *App) ReaderTheme {
	return a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get())
}

func readerPanelButtonStyle(rt ReaderTheme, selected bool) s.Attr {
	base := s.Of(
		s.MinHeight(30), s.Padding(4, 8), s.Radius(8), s.FontSize(12),
		s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
		s.SingleLine(true),
	)
	if selected {
		return s.Of(base, s.Background(rt.FG), s.TextColor(rt.BG), s.BorderWidth(1), s.BorderColor(rt.FG))
	}
	return s.Of(
		base, s.Background(rt.BG), s.TextColor(rt.FG),
		s.BorderWidth(1), s.BorderColor(rt.Muted.Alpha(0.35)),
	)
}

func (a *App) readerActionButton(icon func() *myui.SVG, label string, active func() bool, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(48), s.Padding(4, 4), s.Radius(10),
		s.Gap(3), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Background(s.Transparent),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			if active != nil && active() {
				return s.Of(s.TextColor(rt.FG), s.Background(rt.FG.Alpha(0.08)))
			}
			return s.Of(s.TextColor(rt.FG), s.Hover(s.Background(rt.FG.Alpha(0.07))), s.Pressed(s.Background(rt.FG.Alpha(0.12))))
		}),
	)
	el.Children(func() {
		myui.Dynamic(func() {
			myui.Icon(icon()).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
				return s.TextColor(readerThemeGet(a).FG)
			}))
		})
		myui.Text(label).Style(s.FontSize(11), s.SingleLine(true), s.Dynamic(func() s.Attr {
			return s.TextColor(readerThemeGet(a).Muted)
		}))
	})
	return el
}

func (a *App) readerTopIconButton(icon *myui.SVG, label string, disabled func() bool, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40), s.Padding(0), s.Radius(10),
		s.Background(s.Transparent), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			return s.Of(
				s.TextColor(rt.FG),
				s.Hover(s.Background(rt.FG.Alpha(0.08))),
				s.Pressed(s.Background(rt.FG.Alpha(0.14))),
			)
		}),
	)
	if disabled != nil {
		el.Disabled(disabled)
	}
	el.Children(func() {
		myui.Icon(icon).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
			return s.TextColor(readerThemeGet(a).FG)
		}))
	})
	return el
}

func (a *App) readerOverflowItem(label string, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(s.Fill), s.MinHeight(38), s.Padding(8, 10), s.Radius(8),
		s.Justify(s.Start), s.Align(s.Center), s.Background(s.Transparent),
		s.Cursor(s.CursorPointer), s.SingleLine(true), s.FontSize(13),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			return s.Of(
				s.TextColor(rt.FG),
				s.Hover(s.Background(rt.FG.Alpha(0.08))),
				s.Pressed(s.Background(rt.FG.Alpha(0.14))),
			)
		}),
	)
	el.Children(func() { myui.Text(label).Style(s.FontSize(13)) })
	return el
}

func (a *App) readerTopBar() myui.Element {
	rs := a.reader
	bar := myui.Row().Label("阅读顶部栏").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(10),
		s.Width(s.Fill), s.MinHeight(48), s.Padding(4, 8), s.Gap(6), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			return s.Of(
				s.Background(rt.BarBG), s.TextColor(rt.FG),
				s.BorderColor(rt.Muted.Alpha(0.28)),
			)
		}),
	)
	bar.Children(func() {
		a.readerTopIconButton(kit.ArrowLeft(), "返回书架", nil, func() {
			rs.closeReader()
		})
		myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
			myui.Text(func() string {
				if b := rs.book.Get(); b != nil {
					return b.Name
				}
				return ""
			}).Style(
				s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true),
				s.MaxWidth(s.Percent(44)), s.MinWidth(0),
				s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
			)
			myui.Text(rs.chapterTitle).Style(
				s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).Muted) }),
			)
		})
		if !local.IsLocal(rs.book.Peek()) {
			a.readerTopIconButton(kit.RefreshCw(), "刷新本章", func() bool { return rs.loading.Get() }, func() {
				rs.refreshChapter()
			})
		}
		a.readerTopIconButton(kit.MoreHorizontal(), "阅读更多选项", nil, func() {
			rs.noteReaderInput()
			rs.overflowOpen.Update(func(v bool) bool { return !v })
		})
	})
	return bar
}

func (a *App) readerOverflowMenu() myui.Element {
	c := myui.Current()
	rs := a.reader
	menu := myui.Column().Label("阅读更多选项菜单").Style(
		s.Position(s.Absolute), s.Top(52), s.Right(8), s.ZIndex(20),
		s.Dynamic(func() s.Attr {
			w := float32(220)
			if c != nil {
				if vw := c.Size().Get().Width - 24; vw > 0 && vw < w {
					w = vw
				}
			}
			rt := readerThemeGet(a)
			return s.Of(
				s.Width(w), s.Padding(6), s.Gap(2),
				s.Background(rt.BarBG), s.TextColor(rt.FG),
				s.BorderWidth(1), s.BorderColor(rt.Muted.Alpha(0.38)),
				s.Radius(12),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.24)}),
			)
		}),
	)
	closeMenu := func() {
		rs.overflowOpen.Set(false)
		rs.showMenu.Set(false)
	}
	menu.Children(func() {
		if b := rs.book.Peek(); b != nil && !local.IsLocal(b) {
			a.readerOverflowItem("单章换源", func() {
				rs.noteReaderInput()
				closeMenu()
				a.openReaderChapterSourceSwitch()
			})
		}
		a.readerOverflowItem("添加书签", func() {
			rs.noteReaderInput()
			closeMenu()
			a.openBookmarkEditorAt(rs.charPos.Peek(), "")
		})
		el := myui.ButtonBase().Label("切换移除重复标题").OnClick(func() {
			rs.noteReaderInput()
			a.toggleReaderSameTitle()
		}).Style(
			s.Width(s.Fill), s.MinHeight(38), s.Padding(8, 10), s.Radius(8),
			s.Justify(s.Start), s.Align(s.Center), s.Background(s.Transparent),
			s.Cursor(s.CursorPointer), s.SingleLine(true), s.FontSize(13),
			s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
		)
		el.Children(func() {
			myui.Text(func() string {
				if rs.sameTitleDisabled.Get() {
					return "移除重复标题：已保留"
				}
				if rs.sameTitleRemoved.Get() {
					return "移除重复标题：已移除"
				}
				return "移除重复标题：未找到"
			}).Style(s.FontSize(13))
		})
		if b := rs.book.Peek(); rs.inShelf && b != nil && a.backup != nil && a.backup.isWebDAVConfigured() {
			a.readerOverflowItem("拉取云端进度", func() {
				rs.noteReaderInput()
				closeMenu()
				a.progressSync.pullManual()
			})
			a.readerOverflowItem("上传当前进度", func() {
				rs.noteReaderInput()
				closeMenu()
				a.progressSync.pushManual()
			})
		}
		a.readerOverflowItem("书籍详情", func() {
			rs.noteReaderInput()
			inShelf := rs.inShelf
			b := rs.book.Peek()
			rs.closeReader()
			if b != nil {
				a.openDetail(cloneBook(b), inShelf)
			}
		})
	})
	return menu
}

func (a *App) readerStepper(
	label, decLabel, incLabel string,
	value func() string,
	onDec, onInc func(),
) myui.Element {
	row := myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center))
	step := func(text, a11y string, fn func()) myui.Element {
		el := myui.ButtonBase().Label(a11y).OnClick(fn).Style(
			s.Width(28), s.Height(28), s.MinWidth(28), s.MinHeight(28), s.Padding(0),
			s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.FontSize(14),
			s.Dynamic(func() s.Attr {
				rt := readerThemeGet(a)
				return s.Of(
					s.Background(rt.BG), s.TextColor(rt.FG),
					s.BorderWidth(1), s.BorderColor(rt.Muted.Alpha(0.35)),
					s.Hover(s.Background(rt.FG.Alpha(0.08))),
				)
			}),
		)
		el.Children(func() { myui.Text(text).Style(s.FontSize(14), s.FontWeight(s.Semibold)) })
		return el
	}
	row.Children(func() {
		myui.Text(label).Style(
			s.Width(48), s.MinWidth(48), s.FontSize(11), s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).Muted) }),
		)
		step("−", decLabel, onDec)
		myui.Text(value).Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.FontSize(12),
			s.FontWeight(s.Semibold), s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
		)
		step("+", incLabel, onInc)
	})
	return row
}

func (a *App) readerTypographyTab() myui.Element {
	col := myui.Column().Style(s.Width(s.Fill), s.Gap(8))
	col.Children(func() {
		// Row 1: 字号 + 字重
		r1 := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
		r1.Children(func() {
			a.readerStepper("字号", "减小字号", "增大字号", func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().FontSize)
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontSize -= 1; return p })
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontSize += 1; return p })
			})
			weight := myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center))
			weight.Children(func() {
				myui.Text("字重").Style(
					s.Width(48), s.MinWidth(48), s.FontSize(11), s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).Muted) }),
				)
				weightOption := func(label, a11y string, bold bool) myui.Element {
					el := myui.ButtonBase().Label(a11y).OnClick(func() {
						a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontBold = bold; return p })
					}).Style(s.Grow(1), s.MinWidth(0), s.Padding(2, 3), s.FontSize(11))
					el.Children(func() { myui.Text(label).Style(s.FontSize(11)) })
					el.Style(s.Dynamic(func() s.Attr {
						rt := readerThemeGet(a)
						compact := readerPanelButtonStyle(rt, a.prefs.Get().FontBold == bold)
						return s.Of(compact, s.Grow(1), s.MinWidth(0), s.MinHeight(28), s.Padding(2, 3), s.FontSize(11))
					}))
					return el
				}
				weightOption("标准", "字重:普通", false)
				weightOption("加粗", "字重:加粗", true)
			})
		})

		// Row 2: 行距 + 段距
		r2 := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
		r2.Children(func() {
			a.readerStepper("行距", "减小行距", "增大行距", func() string {
				return fmt.Sprintf("%.1f", a.prefs.Get().LineHeight)
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LineHeight = float32(math.Round(float64(p.LineHeight-0.1)*10) / 10)
					return p
				})
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LineHeight = float32(math.Round(float64(p.LineHeight+0.1)*10) / 10)
					return p
				})
			})
			a.readerStepper("段距", "减小段距", "增大段距", func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().ParaGap)
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ParaGap -= 2; return p })
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ParaGap += 2; return p })
			})
		})

		// Row 3: 左右边距 + 上下边距
		r3 := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
		r3.Children(func() {
			a.readerStepper("左右边距", "减小边距", "增大边距", func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().MarginX)
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginX -= 4; return p })
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginX += 4; return p })
			})
			a.readerStepper("上下边距", "减小上下边距", "增大上下边距", func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().MarginY)
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginY -= 4; return p })
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginY += 4; return p })
			})
		})

		// Row 4: 字距 + 翻页
		r4 := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
		r4.Children(func() {
			a.readerStepper("字距", "减小字间距", "增大字间距", func() string {
				return fmt.Sprintf("%.1f", a.prefs.Get().LetterSpacing)
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LetterSpacing = float32(math.Round(float64(p.LetterSpacing-0.2)*10) / 10)
					return p
				})
			}, func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LetterSpacing = float32(math.Round(float64(p.LetterSpacing+0.2)*10) / 10)
					return p
				})
			})
			flip := myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Center))
			flip.Children(func() {
				myui.Text("翻页").Style(
					s.Width(48), s.MinWidth(48), s.FontSize(11), s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).Muted) }),
				)
				modeOption := func(label string, scroll bool) {
					el := myui.ButtonBase().Label(label).OnClick(func() {
						a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = scroll; return p })
					}).Style(s.Grow(1), s.MinWidth(0))
					el.Children(func() { myui.Text(label).Style(s.FontSize(11), s.SingleLine(true)) })
					el.Style(s.Dynamic(func() s.Attr {
						rt := readerThemeGet(a)
						compact := readerPanelButtonStyle(rt, a.prefs.Get().ScrollMode == scroll)
						return s.Of(compact, s.Grow(1), s.MinWidth(0), s.MinHeight(28), s.Padding(2, 3), s.FontSize(11))
					}))
				}
				modeOption("翻页", false)
				modeOption("滚动", true)
			})
		})
	})
	return col
}

func (a *App) readerAppearanceTab() myui.Element {
	col := myui.Column().Style(s.Width(s.Fill), s.Gap(8))
	col.Children(func() {
		swatches := myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center))
		swatches.Children(func() {
			for _, th := range ReaderThemes {
				theme := th
				el := myui.ButtonBase().Label("配色:"+theme.Label).OnClick(func() {
					a.clearRawThemeMode()
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
						p.ThemeID = theme.ID
						if theme.Dark {
							p.ThemeMode = ThemeModeDark
						} else {
							p.ThemeMode = ThemeModeLight
							p.LightTheme = theme.ID
						}
						return p
					})
				}).Style(
					s.MinHeight(30), s.Padding(4, 7), s.Radius(12), s.FontSize(11),
					s.SingleLine(true), s.NoShrink(true), s.Cursor(s.CursorPointer),
					s.Background(theme.BG), s.TextColor(theme.FG),
					s.BorderWidth(2),
					s.Dynamic(func() s.Attr {
						if a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get()).ID == theme.ID {
							return s.BorderColor(a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get()).FG)
						}
						return s.BorderColor(theme.Muted.Alpha(0.4))
					}),
				)
				el.Children(func() { myui.Text(theme.Label).Style(s.FontSize(11)) })
			}
			system := myui.ButtonBase().Label("配色:跟随系统").OnClick(func() {
				a.setThemeMode(ThemeModeSystem)
			}).Style(s.MinHeight(30), s.Padding(4, 7), s.Radius(12), s.FontSize(11), s.SingleLine(true), s.NoShrink(true))
			system.Children(func() { myui.Text("跟随系统").Style(s.FontSize(11)) })
			system.Style(s.Dynamic(func() s.Attr {
				rt := readerThemeGet(a)
				compact := readerPanelButtonStyle(rt, a.prefs.Get().ThemeMode == ThemeModeSystem)
				return s.Of(compact, s.MinHeight(30), s.Padding(4, 7), s.Radius(12), s.FontSize(11), s.NoShrink(true))
			}))
		})
		a.readerFontChips()
		custom := myui.ButtonBase().Label("自定义点击区域").OnClick(func() {
			a.openTapZoneDialog()
		}).Style(s.Width(s.Fill), s.MinHeight(32), s.Padding(4, 8), s.Radius(8), s.FontSize(12), s.Justify(s.Start))
		custom.Children(func() { myui.Text("自定义点击区域").Style(s.FontSize(12)) })
		custom.Style(s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			return s.Of(
				readerPanelButtonStyle(rt, false),
				s.Width(s.Fill), s.MinHeight(32), s.Padding(4, 8), s.Radius(8),
				s.FontSize(12), s.Justify(s.Start),
			)
		}))
	})
	return col
}

func (a *App) readerCompactSettings() myui.Element {
	c := myui.Current()
	rs := a.reader
	panel := myui.Column().Label("阅读设置面板").Style(
		s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
		s.Width(s.Fill), s.Padding(8, 14, 12), s.Gap(8),
		s.Radius(20, 20, 0, 0),
		s.BorderWidth(1, 0, 0, 0),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			h := float32(800)
			if c != nil {
				if vh := c.Size().Get().Height; vh > 0 {
					h = vh
				}
			}
			return s.Of(
				s.MaxHeight(min(h*0.38, 320)),
				s.Background(rt.BarBG), s.TextColor(rt.FG),
				s.BorderColor(rt.Muted.Alpha(0.35)),
			)
		}),
	)
	panel.Children(func() {
		header := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
		header.Children(func() {
			segWrap := myui.Box().Style(s.Grow(1), s.MinWidth(0))
			segWrap.Children(func() {
				kit.Segmented([]string{"排版", "外观", "净化"}, rs.configTab, func(i int) {
					rs.configTab.Set(i)
					if i == 1 && a.fonts != nil && !a.fonts.loaded && !a.fonts.busy.Peek() {
						a.refreshFontsAsync(nil, "")
					}
				}).Style(s.Width(s.Fill))
			})
			el := myui.ButtonBase().Label("收起阅读设置").OnClick(func() {
				rs.noteReaderInput()
				rs.showConfig.Set(false)
			}).Style(
				s.Width(34), s.Height(34), s.MinWidth(34), s.MinHeight(34), s.Padding(0),
				s.Radius(9), s.Background(s.Transparent), s.Cursor(s.CursorPointer),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).Muted) }),
			)
			el.Children(func() {
				myui.Icon(kit.ChevronDown()).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
					return s.TextColor(readerThemeGet(a).Muted)
				}))
			})
		})
		myui.Show(func() bool { return rs.configTab.Get() == 0 }, func() {
			a.readerTypographyTab()
		})
		myui.Show(func() bool { return rs.configTab.Get() == 1 }, func() {
			a.readerAppearanceTab()
		})
		myui.Show(func() bool { return rs.configTab.Get() == 2 }, func() {
			a.readerPurifyTab()
		})
	})
	return panel
}

func (a *App) readerBottomBar(sliderVal *myui.Signal[float64], dragging *myui.Signal[bool]) myui.Element {
	rs := a.reader
	commit := func(target int) {
		chs := rs.chapters.Peek()
		if len(chs) == 0 {
			return
		}
		target = min(max(target, 0), len(chs)-1)
		if target == rs.chapterIdx.Peek() {
			return
		}
		rs.noteReaderInput()
		rs.loadChapter(target, 0, false)
	}
	bar := myui.Column().Label("阅读底部栏").Style(
		s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
		s.Width(s.Fill), s.Padding(6, 10, 8), s.Gap(4),
		s.BorderWidth(1, 0, 0, 0),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			return s.Of(
				s.Background(rt.BarBG), s.TextColor(rt.FG),
				s.BorderColor(rt.Muted.Alpha(0.28)),
			)
		}),
	)
	bar.Children(func() {
		// Floating scrubber preview pill above the bar.
		myui.Show(dragging, func() {
			pill := myui.Row().Style(
				s.Position(s.Absolute), s.Top(-42), s.Left(0), s.Right(0), s.ZIndex(15),
				s.Justify(s.Center),
			)
			pill.Children(func() {
				myui.Text(func() string {
					chs := rs.chapters.Get()
					if len(chs) == 0 {
						return ""
					}
					idx := min(max(int(math.Round(sliderVal.Get())), 0), len(chs)-1)
					title := chs[idx].Title
					if titles := rs.content.titles.Get(); titles != nil {
						if t := titles[chapterTitleKey(chs[idx])]; t != "" {
							title = t
						}
					}
					return fmt.Sprintf("第 %d/%d 章 · %s", idx+1, len(chs), title)
				}).Label("章节预览").Style(
					s.FontSize(12), s.SingleLine(true), s.MaxWidth(s.Percent(92)),
					s.Padding(6, 12), s.Radius(16),
					s.BorderWidth(1),
					s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, 0.22)}),
					s.Dynamic(func() s.Attr {
						rt := readerThemeGet(a)
						return s.Of(
							s.Background(rt.BarBG), s.TextColor(rt.FG),
							s.BorderColor(rt.Muted.Alpha(0.35)),
						)
					}),
				)
			})
		})

		// Row 1: live chapter scrubber.
		row1 := myui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center))
		row1.Children(func() {
			prev := myui.ButtonBase().Label("上一章").Disabled(func() bool { return rs.chapterIdx.Get() <= 0 }).
				OnClick(func() { rs.prevChapter(false) }).Style(
				s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36), s.Padding(0),
				s.Radius(9), s.Background(s.Transparent), s.Cursor(s.CursorPointer),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
			)
			prev.Children(func() {
				myui.Icon(kit.ChevronLeft()).Style(s.Width(20), s.Height(20), s.Dynamic(func() s.Attr {
					return s.TextColor(readerThemeGet(a).FG)
				}))
			})
			myui.Dynamic(func() {
				maxIdx := float64(max(len(rs.chapters.Get())-1, 0))
				myui.StepSlider(sliderVal, 0, maxIdx, 1).Label("章节进度").
					Disabled(func() bool { return len(rs.chapters.Get()) <= 1 }).
					OnPress(func(down bool) {
						if down {
							dragging.Set(true)
							return
						}
						if dragging.Peek() {
							dragging.Set(false)
							commit(int(math.Round(sliderVal.Peek())))
						}
					}).OnChange(func() {
					rs.noteReaderInput()
					if !dragging.Peek() {
						commit(int(math.Round(sliderVal.Peek())))
					}
				}).Style(s.Grow(1), s.MinWidth(0))
			})
			next := myui.ButtonBase().Label("下一章").Disabled(func() bool {
				return rs.chapterIdx.Get()+1 >= len(rs.chapters.Get())
			}).OnClick(func() { rs.nextChapter() }).Style(
				s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36), s.Padding(0),
				s.Radius(9), s.Background(s.Transparent), s.Cursor(s.CursorPointer),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
			)
			next.Children(func() {
				myui.Icon(kit.ChevronRight()).Style(s.Width(20), s.Height(20), s.Dynamic(func() s.Attr {
					return s.TextColor(readerThemeGet(a).FG)
				}))
			})
		})

		// Row 2: four primary actions.
		row2 := myui.Row().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Center))
		row2.Children(func() {
			a.readerActionButton(kit.List, "目录", nil, func() {
				rs.noteReaderInput()
				rs.showMenu.Set(false)
				rs.showTOC.Set(true)
			})
			a.readerActionButton(func() *myui.SVG {
				if a.prefs.Get().EffectiveDark(a.systemDark.Get()) {
					return kit.Sun()
				}
				return kit.Moon()
			}, "日夜", nil, func() {
				rs.noteReaderInput()
				a.toggleDayNight()
			})
			a.readerActionButton(kit.Type, "排版", func() bool {
				return rs.showConfig.Get() && rs.configTab.Get() == 0
			}, func() {
				rs.noteReaderInput()
				if rs.showConfig.Peek() && rs.configTab.Peek() == 0 {
					rs.showConfig.Set(false)
					return
				}
				rs.configTab.Set(0)
				rs.showConfig.Set(true)
			})
			a.readerActionButton(kit.Sparkles, "净化", func() bool {
				return rs.showConfig.Get() && rs.configTab.Get() == 2
			}, func() {
				rs.noteReaderInput()
				if rs.showConfig.Peek() && rs.configTab.Peek() == 2 {
					rs.showConfig.Set(false)
					return
				}
				rs.configTab.Set(2)
				rs.showConfig.Set(true)
			})
		})
	})
	return bar
}
