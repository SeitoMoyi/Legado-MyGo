package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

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
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// Header
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(12, 16),
		).Children(func() {
			myui.Text("设置").Style(s.FontSize(18), s.FontWeight(s.Bold))
		})

		myui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(16), s.Gap(14)).Children(func() {
			// Reading records card
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(10),
			).Children(func() {
				myui.Text("阅读记录").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
					myui.Text("查看各本书的阅读时长与最近阅读日期").Style(
						s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
					myui.Button("查看阅读记录").Label("打开阅读记录").OnClick(func() {
						a.openReadRecords()
					})
				})
			})

			if a.backup != nil {
				a.backup.settingsCard()
			}

			// Content processing rules
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(10),
			).Children(func() {
				myui.Text("内容处理").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10)).Children(func() {
					myui.Text(func() string {
						return fmt.Sprintf("替换净化 · %d 条规则", len(a.replace.rules.Get()))
					}).Style(s.FontSize(14))
					myui.Button("替换净化").Label("打开替换净化管理").OnClick(func() {
						a.openReplaceManage()
					})
				})
				myui.Divider()
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10)).Children(func() {
					myui.Text("全部书签 · 跨书搜索与导出").Style(s.FontSize(14))
					myui.Button("全部书签").Label("打开全部书签").OnClick(func() {
						a.openAllBookmarks()
					})
				})
				myui.Divider()
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10)).Children(func() {
					myui.Text(func() string {
						return fmt.Sprintf("字典 · %d 条规则", len(a.dictRules.rules.Get()))
					}).Style(s.FontSize(14))
					myui.Button("字典规则").Label("打开字典规则管理").OnClick(func() {
						a.openDictManage()
					})
				})
				myui.Divider()
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
					myui.Text(func() string {
						if a.txtTocRules == nil {
							return "TXT 目录规则"
						}
						return fmt.Sprintf("TXT 目录规则 · %d 条规则", len(a.txtTocRules.rules.Get()))
					}).Style(s.FontSize(14))
					myui.Button("TXT 目录规则").Label("打开TXT目录规则管理").OnClick(func() {
						a.openTxtTocManage()
					})
				})
			})

			// Appearance & Reading Defaults card
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(12),
			).Children(func() {
				myui.Text("阅读与外观").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				myui.Text("应用外观 · 日夜模式").Style(s.FontSize(14), s.FontWeight(s.Semibold))
				myui.Row().Style(s.Width(s.Fill), s.MaxWidth(420), s.Wrap(true), s.Gap(8)).Children(func() {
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
				myui.Divider()
				a.readerTypographyControls(false)
				myui.Divider()
				a.cache.settingsControls()
			})

			// Storage & Diagnostics card
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(720),
				s.Margin(0, s.AutoMargin),
				s.Padding(16),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Radius(12),
				s.Gap(8),
			).Children(func() {
				myui.Text("数据与安全").Style(s.FontSize(16), s.FontWeight(s.Semibold))
				if a.cfg.DBPath != "" {
					myui.Text("数据库位置："+a.cfg.DBPath).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				}
				myui.Text(func() string {
					return fmt.Sprintf("书架 %d 本 · 书源 %d 个", len(a.books.Get()), len(a.sources.Get()))
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Button("离线缓存").Label("打开离线缓存管理").OnClick(func() {
					a.cache.openScreen()
				})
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
		})
	})
}
