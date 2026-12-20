package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
)

type settingsPage int

const (
	settingsHome settingsPage = iota
	settingsAppearance
	settingsTypography
	settingsAbout
)

const appVersion = "0.1.0"

func (a *App) openSettingsPage(page settingsPage) {
	if a.settingsPage == nil {
		return
	}
	if page != settingsHome && a.settingsSubScroll != nil {
		a.settingsSubScroll.ScrollTo(0, 0)
	}
	a.settingsPage.Set(page)
}

func (a *App) closeSettingsSubpage() {
	if a.settingsPage != nil {
		a.settingsPage.Set(settingsHome)
	}
}

func (a *App) themeModeLabel() string {
	switch a.prefs.Get().ThemeMode {
	case ThemeModeLight:
		return "日间"
	case ThemeModeDark:
		return "夜间"
	default:
		return "跟随系统"
	}
}

func (a *App) themeModeIcon() *myui.SVG {
	switch a.prefs.Get().ThemeMode {
	case ThemeModeLight:
		return kit.Sun()
	case ThemeModeDark:
		return kit.Moon()
	default:
		return kit.Monitor()
	}
}

func (a *App) settingsBackButton() myui.Element {
	btn := kit.Button("返回", kit.Outline, kit.SM, func() { a.closeSettingsSubpage() })
	btn.Label("返回设置")
	return btn
}

func (a *App) quickThemeButton() myui.Element {
	btn := myui.ButtonBase().Label("快速切换主题").OnClick(func() {
		a.toggleDayNight()
	}).Style(
		s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36),
		s.Padding(0),
		s.Radius(kit.RadiusMD),
		s.Background(transparentColor),
		s.TextColor(s.Palette.Text),
		s.Cursor(s.CursorPointer),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
	btn.Children(func() {
		myui.Icon(func() *myui.SVG { return a.themeModeIcon() }).Style(s.Width(17), s.Height(17))
	})
	return btn
}

func (a *App) settingsView() {
	if a.replace.manageOpen.Get() {
		a.replaceManageView()
		return
	}
	if a.bookmarks.manageOpen.Get() {
		a.allBookmarksView()
		return
	}
	if a.dictRules.manageOpen.Get() {
		a.dictRuleManageView()
		return
	}
	if a.txtTocRules != nil && a.txtTocRules.manageOpen.Get() {
		a.txtTocRuleManageView()
		return
	}
	switch a.settingsPage.Get() {
	case settingsAppearance:
		a.settingsAppearanceView()
	case settingsTypography:
		a.settingsTypographyView()
	case settingsAbout:
		a.settingsAboutView()
	default:
		a.settingsHomeView()
	}
}

func (a *App) settingsSection(title string, rows func()) {
	myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		myui.Text(title).Style(
			s.FontSize(12),
			s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted),
			s.Padding(0, 4),
			s.SingleLine(true),
		)
		kit.Card(false, func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(4)).Children(rows)
		})
	})
}

func (a *App) settingsHomeView() {
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		kit.PageHeader("设置", nil, nil, func() { a.quickThemeButton() })
		myui.ScrollView().TrackScroll(a.settingsScroll).Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.Padding(12, 16),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(760),
				s.Margin(0, s.AutoMargin),
				s.Gap(12),
			).Children(func() {
				a.settingsSection("阅读与外观", func() {
					kit.ListRowLabeled(
						kit.Palette(),
						"外观与主题",
						"应用外观 · 日夜模式",
						func() string { return a.themeModeLabel() },
						"打开外观与主题",
						func() { a.openSettingsPage(settingsAppearance) },
					)
					kit.ListRowLabeled(
						kit.Type(),
						"默认阅读排版",
						func() string {
							p := a.prefs.Get()
							mode := "左右翻页"
							if p.ScrollMode {
								mode = "连续滚动"
							}
							return fmt.Sprintf("字号 %.0f · 行距 %.1f · %s", p.FontSize, p.LineHeight, mode)
						},
						nil,
						"打开默认阅读排版",
						func() { a.openSettingsPage(settingsTypography) },
					)
				})

				a.settingsSection("内容处理", func() {
					kit.ListRowLabeled(
						kit.Wand2(),
						"替换净化",
						func() string {
							return fmt.Sprintf("净化正文与标题 · %d 条规则", len(a.replace.rules.Get()))
						},
						nil,
						"打开替换净化管理",
						func() { a.openReplaceManage() },
					)
					kit.ListRowLabeled(
						kit.Library(),
						"字典规则",
						func() string {
							return fmt.Sprintf("查词词典 · %d 条规则", len(a.dictRules.rules.Get()))
						},
						nil,
						"打开字典规则管理",
						func() { a.openDictManage() },
					)
					kit.ListRowLabeled(
						kit.FileText(),
						func() string {
							if a.txtTocRules == nil {
								return "TXT 目录规则"
							}
							return fmt.Sprintf("TXT 目录规则 · %d 条规则", len(a.txtTocRules.rules.Get()))
						},
						"本地 TXT 章节标题识别",
						nil,
						"打开TXT目录规则管理",
						func() { a.openTxtTocManage() },
					)
				})

				a.settingsSection("书架与记录", func() {
					kit.ListRowLabeled(
						kit.BookMarked(),
						"全部书签",
						"跨书搜索与导出",
						nil,
						"打开全部书签",
						func() { a.openAllBookmarks() },
					)
					kit.ListRowLabeled(
						kit.Clock(),
						"阅读记录",
						"查看各本书的阅读时长与最近阅读日期",
						nil,
						"打开阅读记录",
						func() { a.openReadRecords() },
					)
					kit.ListRowLabeled(
						kit.HardDrive(),
						"离线缓存",
						"章节下载与缓存管理",
						nil,
						"打开离线缓存管理",
						func() { a.cache.openScreen() },
					)
				})

				a.settingsSection("备份与同步", func() {
					if a.backup != nil {
						kit.ListRowLabeled(
							kit.Cloud(),
							"WebDAV 备份与同步",
							func() string {
								if a.backup.configured.Get() {
									return "WebDAV 已配置 · " + a.backup.account.Get()
								}
								return "WebDAV 未配置 · 支持备份恢复与阅读进度同步"
							},
							nil,
							"打开备份与恢复",
							func() { a.backup.openScreen() },
						)
					}
				})

				a.settingsSection("关于与数据安全", func() {
					kit.ListRowLabeled(
						kit.Shield(),
						"关于与数据安全",
						"数据目录、安全说明与版本信息",
						nil,
						"打开关于与数据安全",
						func() { a.openSettingsPage(settingsAbout) },
					)
				})
			})
		})
	})
}

func (a *App) settingsSubpage(title string, content func()) {
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeSettingsSubpage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeSettingsSubpage() })
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		kit.PageHeader(title, nil, func() { a.settingsBackButton() }, nil)
		myui.ScrollView().TrackScroll(a.settingsSubScroll).Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.Padding(14, 16),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(760),
				s.Margin(0, s.AutoMargin),
				s.Gap(12),
			).Children(content)
		})
	})
}

func (a *App) settingsCard(title string, gap float32, children func()) myui.Element {
	return kit.Card(false, func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(gap)).Children(func() {
			if title != "" {
				myui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true))
			}
			children()
		})
	})
}

func (a *App) settingsAppearanceView() {
	a.settingsSubpage("外观与主题", func() {
		a.settingsCard("应用外观 · 日夜模式", 12, func() {
			myui.Text("选择整个应用的日间或夜间外观；跟随系统会随设备外观自动切换。").Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				for _, item := range []struct {
					mode  string
					label string
				}{
					{ThemeModeSystem, "跟随系统"},
					{ThemeModeLight, "日间"},
					{ThemeModeDark, "夜间"},
				} {
					mode, label := item.mode, item.label
					myui.Button(label).Label("主题模式:"+label).OnClick(func() {
						a.setThemeMode(mode)
					}).Style(
						s.Grow(1),
						s.MinWidth(84),
						kit.ButtonStyle(kit.Outline, kit.MD),
						s.Dynamic(func() s.Attr {
							if a.prefs.Get().ThemeMode == mode {
								return selectedButtonStyle()
							}
							return s.Of()
						}),
					)
				}
			})
			myui.Text(func() string {
				prefs := a.prefs.Get()
				systemDark := a.systemDark.Get()
				switch prefs.ThemeMode {
				case ThemeModeLight:
					return "当前：固定日间"
				case ThemeModeDark:
					return "当前：固定夜间"
				default:
					if prefs.EffectiveDark(systemDark) {
						return "当前：跟随系统（夜间），设备切换外观时自动调整"
					}
					return "当前：跟随系统（日间），设备切换外观时自动调整"
				}
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})

		a.settingsCard("快捷切换", 10, func() {
			myui.Text("设置页右上角的图标按钮可在日间与夜间之间快速切换。").Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				kit.IconButton(kit.Sun(), "切换到日间", kit.Outline, func() { a.setThemeMode(ThemeModeLight) })
				kit.IconButton(kit.Moon(), "切换到夜间", kit.Outline, func() { a.setThemeMode(ThemeModeDark) })
				kit.IconButton(kit.Monitor(), "跟随系统外观", kit.Outline, func() { a.setThemeMode(ThemeModeSystem) })
			})
		})
	})
}

func (a *App) settingsTypographyView() {
	a.settingsSubpage("默认阅读排版", func() {
		a.settingsCard("缓存与预读", 10, func() {
			a.cache.settingsControls()
		})
		a.settingsCard("阅读排版", 12, func() {
			myui.Text("以下设置会作为新打开章节的默认排版，并可在阅读器内随时调整。").Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			a.readerTypographyControls(false)
		})
	})
}

func (a *App) settingsAboutView() {
	a.settingsSubpage("关于与数据安全", func() {
		a.settingsCard("数据与安全", 8, func() {
			if a.cfg.DBPath != "" {
				myui.Text("数据库位置："+a.cfg.DBPath).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			if a.cfg.UserDataDir != "" {
				myui.Text("数据目录："+a.cfg.UserDataDir).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			myui.Text(func() string {
				return fmt.Sprintf("书架 %d 本 · 书源 %d 个", len(a.books.Get()), len(a.sources.Get()))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			if a.cfg.SecretsNote != nil {
				if note := a.cfg.SecretsNote(); note != "" {
					myui.Text("凭据存储："+note).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
				}
			}
			myui.Text("HTTPS 坏证书默认拦截，可在书籍详情中针对单个书源放行。").Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		a.settingsCard("关于", 6, func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				myui.Row().Style(
					s.Width(36), s.Height(36), s.MinWidth(36),
					s.Radius(kit.RadiusMD),
					s.Background(s.Palette.SurfaceHover),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					myui.Icon(kit.BookOpen()).Style(s.Width(19), s.Height(19))
				})
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					myui.Text("Legado MyGo 阅读器").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true))
					myui.Text("版本 "+appVersion).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}
