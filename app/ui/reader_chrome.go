package ui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
	"legado-mygo/locales"
)

func readerThemeGet(a *App) ReaderTheme {
	return a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get())
}

func readerPanelButtonStyle(rt ReaderTheme, selected bool) s.Attr {
	base := s.Of(
		s.MinHeight(kit.ControlHeight), s.Padding(4, 10), s.Radius(kit.RadiusPill), s.FontSize(13),
		s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
		s.SingleLine(true),
	)
	if selected {
		return s.Of(base, s.Background(rt.FG), s.TextColor(rt.BG))
	}
	return s.Of(
		base, s.Background(rt.FG.Alpha(0.06)), s.TextColor(rt.FG),
		s.Hover(s.Background(rt.FG.Alpha(0.10))), s.Pressed(s.Background(rt.FG.Alpha(0.14))),
	)
}

func (a *App) readerActionButton(icon func() *myui.SVG, label string, active func() bool, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(48), s.Padding(4, 4), s.Radius(kit.RadiusXL),
		s.Direction(s.Vertical), s.Gap(4), s.Align(s.Center), s.Justify(s.Center),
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
		s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40), s.Padding(0), s.Radius(kit.RadiusPill),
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
		s.Width(s.Fill), s.MinHeight(38), s.Padding(8, 10), s.Radius(kit.RadiusXL),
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
	c := myui.Current()
	rs := a.reader
	bar := myui.Row().Label(locales.ReaderTopBarLabel()).Style(
		s.Position(s.Absolute), s.ZIndex(10),
		s.Gap(6), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			in := c.SafeArea().Get()
			return s.Of(
				s.Top(-in.Top), s.Left(-in.Left), s.Right(-in.Right),
				s.Padding(4+in.Top, 8+in.Right, 4, 8+in.Left),
				s.Background(rt.BarBG), s.TextColor(rt.FG),
			)
		}),
	)
	bar.Children(func() {
		a.readerTopIconButton(kit.ArrowLeft(), locales.ReaderBackToShelf(), nil, func() {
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
			a.readerTopIconButton(kit.RefreshCw(), locales.ReaderRefreshChapter(), func() bool { return rs.loading.Get() }, func() {
				rs.refreshChapter()
			})
		}
		a.readerTopIconButton(kit.MoreHorizontal(), locales.ReaderMoreOptions(), nil, func() {
			rs.noteReaderInput()
			if !rs.overflowOpen.Peek() {
				a.refreshReaderPaySource()
			}
			rs.overflowOpen.Update(func(v bool) bool { return !v })
		})
	})
	return bar
}

func (a *App) readerOverflowMenu() myui.Element {
	c := myui.Current()
	rs := a.reader
	menu := myui.Column().Label(locales.ReaderMoreOptionsMenuLabel()).Style(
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
				s.Radius(kit.Radius2XL),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.24)}),
			)
		}),
	)
	closeMenu := func() {
		rs.overflowOpen.Set(false)
		rs.showMenu.Set(false)
	}
	menu.Children(func() {
		myui.Show(func() bool {
			ok, _, _, _ := a.readerPayChapter(true)
			return ok
		}, func() {
			a.readerOverflowItem(locales.PayChapterMenu(), a.openReaderPayDialog)
		})
		if b := rs.book.Peek(); b != nil && !local.IsLocal(b) {
			a.readerOverflowItem(locales.ReaderSingleChapterSource(), func() {
				rs.noteReaderInput()
				closeMenu()
				a.openReaderChapterSourceSwitch()
			})
			a.readerOverflowItem(locales.SourceEditMenu(), func() {
				origin := b.Origin
				rs.noteReaderInput()
				closeMenu()
				a.openSourceEditByURL(origin)
			})
		}
		a.readerOverflowItem(locales.BookmarkAdd(), func() {
			rs.noteReaderInput()
			closeMenu()
			a.openBookmarkEditorAt(rs.charPos.Peek(), "")
		})
		a.readerOverflowItem(locales.ContentSearchTitle(), func() {
			rs.noteReaderInput()
			closeMenu()
			a.openContentSearch("", false)
		})
		a.readerOverflowItem(locales.ChapterEditTitle(), func() {
			rs.noteReaderInput()
			closeMenu()
			a.openChapterEdit()
		})
		el := myui.ButtonBase().Label(locales.ReaderToggleSameTitle()).OnClick(func() {
			rs.noteReaderInput()
			a.toggleReaderSameTitle()
		}).Style(
			s.Width(s.Fill), s.MinHeight(38), s.Padding(8, 10), s.Radius(kit.RadiusXL),
			s.Justify(s.Start), s.Align(s.Center), s.Background(s.Transparent),
			s.Cursor(s.CursorPointer), s.SingleLine(true), s.FontSize(13),
			s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
		)
		el.Children(func() {
			myui.Text(func() string {
				if rs.sameTitleDisabled.Get() {
					return locales.ReaderSameTitleKept()
				}
				if rs.sameTitleRemoved.Get() {
					return locales.ReaderSameTitleRemoved()
				}
				return locales.ReaderSameTitleNotFound()
			}).Style(s.FontSize(13))
		})
		if b := rs.book.Peek(); rs.inShelf && b != nil && a.backup != nil && a.backup.isWebDAVConfigured() {
			a.readerOverflowItem(locales.SyncPullCloudProgress(), func() {
				rs.noteReaderInput()
				closeMenu()
				a.progressSync.pullManual()
			})
			a.readerOverflowItem(locales.SyncPushCurrentProgress(), func() {
				rs.noteReaderInput()
				closeMenu()
				a.progressSync.pushManual()
			})
		}
		a.readerOverflowItem(locales.ReaderBookDetail(), func() {
			rs.noteReaderInput()
			inShelf := rs.inShelf
			b := rs.book.Peek()
			rs.closeReader()
			if b != nil {
				a.openDetail(b.Clone(), inShelf)
			}
		})
	})
	return menu
}

// readerStep builds a stepper changing one reader preference.
func (a *App) readerStep(label, decLabel, incLabel, format string, get func(ReaderPrefs) float32, change func(p *ReaderPrefs, dir float32)) myui.Element {
	move := func(dir float32) func() {
		return func() {
			a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { change(&p, dir); return p })
		}
	}
	return kit.Stepper(label, decLabel, incLabel, func() string {
		return fmt.Sprintf(format, get(a.prefs.Get()))
	}, move(-1), move(1))
}

func roundTenth(v float32) float32 {
	r := float32(math.Round(float64(v)*10) / 10)
	if r == 0 {
		return 0 // no "-0.0"
	}
	return r
}

// readerTypographyGrid holds the text size and spacing controls in two even
// columns. The reader panel and the settings page share it.
func (a *App) readerTypographyGrid(pageLabel, scrollLabel string) myui.Element {
	row := func(children func()) {
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(children)
	}
	half := func(children func()) {
		myui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(children)
	}
	return myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		row(func() {
			a.readerStep(locales.ReaderFontSize(), locales.ReaderDecreaseFontSize(), locales.ReaderIncreaseFontSize(), "%.0f",
				func(p ReaderPrefs) float32 { return p.FontSize },
				func(p *ReaderPrefs, dir float32) { p.FontSize += dir })
			a.readerStep(locales.ReaderLetterSpacing(), locales.ReaderDecreaseLetterSpacing(), locales.ReaderIncreaseLetterSpacing(), "%.1f",
				func(p ReaderPrefs) float32 { return p.LetterSpacing },
				func(p *ReaderPrefs, dir float32) { p.LetterSpacing = roundTenth(p.LetterSpacing + 0.2*dir) })
		})
		row(func() {
			a.readerStep(locales.ReaderLineHeight(), locales.ReaderDecreaseLineHeight(), locales.ReaderIncreaseLineHeight(), "%.1f",
				func(p ReaderPrefs) float32 { return p.LineHeight },
				func(p *ReaderPrefs, dir float32) { p.LineHeight = roundTenth(p.LineHeight + 0.1*dir) })
			a.readerStep(locales.ReaderParaGap(), locales.ReaderDecreaseParaGap(), locales.ReaderIncreaseParaGap(), "%.0f",
				func(p ReaderPrefs) float32 { return p.ParaGap },
				func(p *ReaderPrefs, dir float32) { p.ParaGap += 2 * dir })
		})
		row(func() {
			a.readerStep(locales.ReaderSideMargin(), locales.ReaderDecreaseSideMargin(), locales.ReaderIncreaseSideMargin(), "%.0f",
				func(p ReaderPrefs) float32 { return p.MarginX },
				func(p *ReaderPrefs, dir float32) { p.MarginX += 4 * dir })
			a.readerStep(locales.ReaderVerticalMargin(), locales.ReaderDecreaseVerticalMargin(), locales.ReaderIncreaseVerticalMargin(), "%.0f",
				func(p ReaderPrefs) float32 { return p.MarginY },
				func(p *ReaderPrefs, dir float32) { p.MarginY += 4 * dir })
		})
		row(func() {
			half(func() {
				kit.SegmentedLabeled([]string{locales.ReaderFontWeightNormal(), locales.ReaderFontWeightBold()}, []string{locales.ReaderFontWeightNormalA11y(), locales.ReaderFontWeightBoldA11y()}, func() int {
					if a.prefs.Get().FontBold {
						return 1
					}
					return 0
				}, func(i int) {
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontBold = i == 1; return p })
				})
			})
			half(func() {
				kit.SegmentedLabeled([]string{locales.ReaderPageModeSwipeShort(), locales.ReaderPageModeScrollShort()}, []string{pageLabel, scrollLabel}, func() int {
					if a.prefs.Get().ScrollMode {
						return 1
					}
					return 0
				}, func(i int) {
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = i == 1; return p })
				})
			})
		})
		row(func() {
			myui.Text(locales.ReaderPageAnim()).Style(s.FontSize(13), s.NoShrink(true))
			myui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				modes := []int{pageAnimCover, pageAnimSlide, pageAnimNone}
				kit.SegmentedLabeled(
					[]string{locales.ReaderPageAnimCover(), locales.ReaderPageAnimSlide(), locales.ReaderPageAnimNone()},
					[]string{locales.ReaderPageAnimCoverA11y(), locales.ReaderPageAnimSlideA11y(), locales.ReaderPageAnimNoneA11y()},
					func() int {
						mode := a.prefs.Get().pageAnimMode()
						for i, m := range modes {
							if m == mode {
								return i
							}
						}
						return 0
					}, func(i int) {
						a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.PageAnim = modes[i]; return p })
					})
			})
		})
	})
}

func (a *App) readerDoublePageControl() myui.Element {
	col := myui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(4, 0))
	col.Children(func() {
		myui.Text(locales.RlDoubleLabel()).Style(s.FontSize(13))
		kit.SegmentedLabeled(
			[]string{locales.RlDoubleOff(), locales.RlDoubleAlways(), locales.RlDoubleLandscape(), locales.RlDoubleTablet()},
			[]string{locales.RlDoubleOffA11y(), locales.RlDoubleAlwaysA11y(), locales.RlDoubleLandscapeA11y(), locales.RlDoubleTabletA11y()},
			func() int {
				switch a.prefs.Get().DoublePage {
				case "1":
					return 1
				case "2":
					return 2
				case "3":
					return 3
				default:
					return 0
				}
			}, func(i int) {
				vals := []string{"0", "1", "2", "3"}
				if i < 0 || i >= len(vals) {
					return
				}
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.DoublePage = vals[i]; return p })
			})
	})
	return col
}

// readerThemeSwatches shows each reading theme in its own colors, the one in
// use ringed. In the reader it ends with the follow-system choice.
func (a *App) readerThemeSwatches(withSystem bool) myui.Element {
	base := s.Of(
		s.Grow(1), s.Basis(96), s.MinWidth(88), s.MinHeight(kit.ControlHeight), s.Padding(4, 6),
		s.Radius(kit.RadiusPill), s.SingleLine(true), s.Cursor(s.CursorPointer),
		s.BorderWidth(2),
	)
	current := func() ReaderTheme { return readerThemeGet(a) }
	return myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
		for _, theme := range ReaderThemes {
			theme := theme
			myui.ButtonBase().Label(locales.ReaderThemeA11y(theme.DisplayLabel())).OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.ThemeID = theme.ID
					if isNightThemeID(theme.ID) {
						p.DarkTheme = theme.ID
					} else {
						p.LightTheme = theme.ID
					}
					return p
				})
			}).Style(
				base, s.Dynamic(func() s.Attr {
					rt := a.prefs.Get().readerThemeByID(theme.ID)
					border := rt.Muted.Alpha(0.25)
					if current().ID == theme.ID {
						border = s.Palette.Accent
					}
					return s.Of(s.Background(rt.BG), s.TextColor(rt.FG), s.BorderColor(border))
				}),
			).Children(func() { myui.Text(theme.DisplayLabel()).Style(s.FontSize(12)) })
		}
		if withSystem {
			myui.ButtonBase().Label(locales.ReaderThemeA11y(locales.ThemeModeSystem())).OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.ThemeID = ThemeModeSystem
					return p
				})
			}).Style(base, s.Dynamic(func() s.Attr {
				mode := a.prefs.Get().ThemeID
				if mode == "" || mode == ThemeModeSystem {
					return s.Of(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText), s.BorderColor(s.Palette.Accent))
				}
				return s.Of(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text), s.BorderColor(s.Transparent))
			})).Children(func() { myui.Text(locales.ThemeModeSystem()).Style(s.FontSize(12)) })
		}
	})
}

func (a *App) readerAppearanceTab() myui.Element {
	col := myui.Column().Style(s.Width(s.Fill), s.Gap(8))
	col.Children(func() {
		a.readerThemeSwatches(true)
		a.readerFontChips()
		myui.ButtonBase().Label(locales.TapzoneCustomZones()).OnClick(func() {
			a.openTapZoneDialog()
		}).Style(s.Dynamic(func() s.Attr {
			return s.Of(
				readerPanelButtonStyle(readerThemeGet(a), false),
				s.Width(s.Fill), s.Padding(4, 14), s.Justify(s.Start),
			)
		})).Children(func() {
			myui.Text(locales.TapzoneCustomZones()).Style(s.Grow(1), s.FontSize(13))
			myui.Icon(kit.ChevronRight()).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
		})
		a.readerDoublePageControl()
		a.readerBgControls()
		a.readerCustomColorsEntry()
	})
	return col
}

// readerPanelTabs is the text tabs of the reader settings: the one shown is
// darker and underlined.
func (a *App) readerPanelTabs() {
	rs := a.reader
	for i, name := range []string{locales.ReaderPanelTabTypography(), locales.ReaderPanelTabAppearance(), locales.ReaderPanelTabPurify()} {
		active := func() bool { return rs.configTab.Get() == i }
		myui.ButtonBase().Label(name).OnClick(func() {
			rs.noteReaderInput()
			rs.configTab.Set(i)
			if i == 1 && a.fonts != nil && !a.fonts.loaded && !a.fonts.busy.Peek() {
				a.refreshFontsAsync(nil, "")
			}
		}).Style(
			s.Height(kit.ControlHeight), s.Padding(4, 14), s.Radius(kit.RadiusPill),
			s.Direction(s.Vertical), s.Gap(3), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(s.Palette.SurfaceHover)),
		).Children(func() {
			myui.Text(name).Style(s.FontSize(15), s.SingleLine(true), s.Dynamic(func() s.Attr {
				if active() {
					return s.Of(s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				}
				return s.Of(s.FontWeight(s.Regular), s.TextColor(s.Palette.TextMuted))
			}))
			myui.Box().Style(s.Width(16), s.Height(3), s.Radius(kit.RadiusPill), s.Dynamic(func() s.Attr {
				if active() {
					return s.Background(s.Palette.Accent)
				}
				return s.Background(s.Transparent)
			}))
		})
	}
}

// readerPanelHeight is the height of the reader settings above the system bar.
// It is the same on every tab, so that the tabs stay put under the finger. On
// very low windows the tab's content scrolls.
func readerPanelHeight(windowHeight float32) float32 {
	const full = 8 + kit.ControlHeight + 6 + 5*kit.ControlHeight + 4*8 + 14
	if windowHeight <= 0 {
		return full
	}
	return min(full, windowHeight*0.6)
}

func (a *App) readerCompactSettings() myui.Element {
	c := myui.Current()
	rs := a.reader
	panel := myui.Column().Label(locales.ReaderSettingsPanelLabel()).Style(
		s.Position(s.Absolute), s.ZIndex(10), s.Gap(6),
		s.Radius(kit.RadiusSheet, kit.RadiusSheet, 0, 0),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			in := c.SafeArea().Get()
			return s.Of(
				// The panel's color goes on under the system's gesture bar.
				s.Bottom(-in.Bottom), s.Left(-in.Left), s.Right(-in.Right),
				s.Height(readerPanelHeight(c.Size().Get().Height)+in.Bottom),
				s.Padding(8, 14+in.Right, 14+in.Bottom, 14+in.Left),
				s.Background(rt.BarBG), s.TextColor(rt.FG),
			)
		}),
	)
	panel.Children(func() {
		// On wide windows the controls stay together in the middle.
		column := s.Of(s.Width(s.Fill), s.MaxWidth(640), s.AlignSelf(s.Center))
		myui.Row().Style(column, s.NoShrink(true), s.Align(s.Center)).Children(func() {
			a.readerPanelTabs()
			myui.Spacer()
			a.readerTopIconButton(kit.ChevronDown(), locales.ReaderCollapseSettings(), nil, func() {
				rs.noteReaderInput()
				rs.showConfig.Set(false)
			})
		})
		myui.ScrollView().Style(column, s.Grow(1), s.MinHeight(0)).Children(func() {
			myui.Dynamic(func() {
				switch rs.configTab.Get() {
				case 1:
					a.readerAppearanceTab()
				case 2:
					a.readerPurifyTab()
				default:
					a.readerTypographyGrid(locales.ReaderPageModeSwipeShort(), locales.ReaderPageModeScrollShort())
				}
			})
		})
	})
	return panel
}

func (a *App) readerBottomBar(sliderVal *myui.Signal[float64], dragging *myui.Signal[bool]) myui.Element {
	c := myui.Current()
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
	bar := myui.Column().Label(locales.ReaderBottomBarLabel()).Style(
		s.Position(s.Absolute), s.ZIndex(10), s.Gap(4),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			in := c.SafeArea().Get()
			return s.Of(
				s.Bottom(-in.Bottom), s.Left(-in.Left), s.Right(-in.Right),
				s.Padding(6, 10+in.Right, 8+in.Bottom, 10+in.Left),
				s.Background(rt.BarBG), s.TextColor(rt.FG),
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
					return locales.ReaderChapterPreview(idx+1, len(chs), title)
				}).Label(locales.ReaderChapterPreviewLabel()).Style(
					s.FontSize(12), s.SingleLine(true), s.MaxWidth(s.Percent(92)),
					s.Padding(6, 12), s.Radius(kit.RadiusPill),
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
			prev := myui.ButtonBase().Label(locales.ReaderPrevChapter()).Disabled(func() bool { return rs.chapterIdx.Get() <= 0 }).
				OnClick(func() { rs.prevChapter(false) }).Style(
				s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36), s.Padding(0),
				s.Radius(kit.RadiusPill), s.Background(s.Transparent), s.Cursor(s.CursorPointer),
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
				// The box hides the tick marks under the track.
				track := myui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(21), s.Overflow(s.Clip))
				track.Children(func() {
					myui.StepSlider(sliderVal, 0, maxIdx, 1).Label(locales.ReaderChapterProgressLabel()).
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
					}).Style(s.Width(s.Fill))
				})
			})
			next := myui.ButtonBase().Label(locales.ReaderNextChapter()).Disabled(func() bool {
				return rs.chapterIdx.Get()+1 >= len(rs.chapters.Get())
			}).OnClick(func() { rs.nextChapter() }).Style(
				s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36), s.Padding(0),
				s.Radius(kit.RadiusPill), s.Background(s.Transparent), s.Cursor(s.CursorPointer),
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
			a.readerActionButton(kit.List, locales.ReaderToc(), nil, func() {
				rs.noteReaderInput()
				rs.showMenu.Set(false)
				rs.showTOC.Set(true)
			})
			a.readerActionButton(func() *myui.SVG {
				if readerThemeGet(a).Dark {
					return kit.Sun()
				}
				return kit.Moon()
			}, locales.ReaderDayNight(), nil, func() {
				rs.noteReaderInput()
				a.toggleReaderTheme()
			})
			a.readerActionButton(kit.Type, locales.ReaderPanelTabTypography(), func() bool {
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
			a.readerActionButton(kit.Sparkles, locales.ReaderPanelTabPurify(), func() bool {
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
			a.readerActionButton(kit.Clock, locales.RlAutoRead(), nil, func() {
				rs.startAutoRead()
			})
		})
	})
	return bar
}
