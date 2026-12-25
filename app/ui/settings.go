package ui

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

type settingsPage int

const (
	settingsHome settingsPage = iota
	settingsAppearance
	settingsTypography
	settingsAbout
	settingsCoverRule
	settingsAppBg
)

// appVersion is the version in mygo.json; a test keeps them the same.
const appVersion = "0.2.1"

func (a *App) openSettingsPage(page settingsPage) {
	if a.settingsPage == nil {
		return
	}
	if page != settingsHome && a.settingsSubScroll != nil {
		a.settingsSubScroll.ScrollTo(0, 0)
	}
	if page == settingsAppBg && a.appBg != nil {
		p := a.prefs.Peek()
		targetDark := p.EffectiveDark(a.systemDark.Peek())
		a.appBg.targetDark.Set(targetDark)
		a.appBg.dayColor.Set(appBgWellInitial(p, false))
		a.appBg.nightColor.Set(appBgWellInitial(p, true))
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
		return locales.ThemeModeLight()
	case ThemeModeDark:
		return locales.ThemeModeDark()
	default:
		return locales.ThemeModeSystem()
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
	return kit.IconButton(kit.ArrowLeft(), locales.SettingsBack(), kit.Ghost, func() { a.closeSettingsSubpage() })
}

func (a *App) quickThemeButton() myui.Element {
	btn := myui.ButtonBase().Label(locales.SettingsQuickTheme()).OnClick(func() {
		a.toggleDayNight()
	}).Style(
		s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40),
		s.Padding(0),
		s.Radius(kit.RadiusPill),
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
	if a.ruleSubs != nil && a.ruleSubs.manageOpen.Get() {
		a.ruleSubManageView()
		return
	}
	switch a.settingsPage.Get() {
	case settingsAppearance:
		a.settingsAppearanceView()
	case settingsTypography:
		a.settingsTypographyView()
	case settingsAbout:
		a.settingsAboutView()
	case settingsCoverRule:
		a.settingsCoverRuleView()
	case settingsAppBg:
		a.settingsAppBgView()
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
		kit.PageHeader(locales.TabSettings(), nil, nil, func() { a.quickThemeButton() })
		myui.ScrollView().TrackScroll(a.settingsScroll).Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.Padding(4, 16, 16, 16),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(760),
				s.Margin(0, s.AutoMargin),
				s.Gap(12),
			).Children(func() {
				a.settingsSection(locales.SettingsSectionReadingAppearance(), func() {
					kit.ListRowLabeled(
						kit.Palette(),
						locales.SettingsAppearance(),
						locales.SettingsAppearanceDesc(),
						func() string { return a.themeModeLabel() },
						locales.SettingsOpenAppearance(),
						func() { a.openSettingsPage(settingsAppearance) },
					)
					kit.ListRowLabeled(
						kit.Palette(),
						locales.AppBgTitle(),
						locales.AppBgDesc(),
						func() string {
							p := a.prefs.Get()
							if p.AppBgColorFor(false) != "" || p.AppBgColorFor(true) != "" ||
								p.AppBgImageLight != "" || p.AppBgImageDark != "" {
								return locales.AppBgCustom()
							}
							return locales.AppBgDefault()
						},
						locales.AppBgOpenA11y(),
						func() { a.openSettingsPage(settingsAppBg) },
					)
					kit.ListRowLabeled(
						kit.Type(),
						locales.SettingsTypography(),
						func() string {
							p := a.prefs.Get()
							mode := locales.SettingsPageModeSwipe()
							if p.ScrollMode {
								mode = locales.SettingsPageModeScroll()
							}
							return locales.SettingsTypographySummary(fmt.Sprintf("%.0f", p.FontSize), fmt.Sprintf("%.1f", p.LineHeight), mode)
						},
						nil,
						locales.SettingsOpenTypography(),
						func() { a.openSettingsPage(settingsTypography) },
					)
				})

				a.settingsSection(locales.SettingsSectionContent(), func() {
					kit.ListRowLabeled(
						kit.Wand2(),
						locales.SettingsReplace(),
						func() string {
							return locales.SettingsReplaceSummary(len(a.replace.rules.Get()))
						},
						nil,
						locales.SettingsOpenReplace(),
						func() { a.openReplaceManage() },
					)
					kit.ListRowLabeled(
						kit.Library(),
						locales.SettingsDict(),
						func() string {
							return locales.SettingsDictSummary(len(a.dictRules.rules.Get()))
						},
						nil,
						locales.SettingsOpenDict(),
						func() { a.openDictManage() },
					)
					kit.ListRowLabeled(
						kit.Globe(),
						locales.RuleSubSettingsTitle(),
						func() string {
							if a.ruleSubs == nil {
								return locales.RuleSubSettingsDesc()
							}
							return locales.RuleSubSummary(len(a.ruleSubs.rules.Get()))
						},
						nil,
						locales.RuleSubSettingsOpen(),
						func() { a.openRuleSubManage() },
					)
					kit.ListRowLabeled(
						kit.FileText(),
						locales.SettingsTxtToc(),
						func() string {
							if a.txtTocRules == nil {
								return locales.SettingsTxtTocDesc()
							}
							return locales.SettingsTxtTocSummary(len(a.txtTocRules.rules.Get()))
						},
						nil,
						locales.SettingsOpenTxtToc(),
						func() { a.openTxtTocManage() },
					)
					kit.ListRowLabeled(
						kit.Wand2(),
						locales.CoverRuleSettingsTitle(),
						locales.CoverRuleSettingsDesc(),
						func() string {
							if a.coverRuleEdit == nil {
								return ""
							}
							return a.coverRuleEdit.summary.Get()
						},
						locales.CoverRuleOpenA11y(),
						func() { a.openCoverRuleEdit() },
					)
				})

				a.settingsSection(locales.SettingsSectionShelfRecords(), func() {
					kit.ListRowLabeled(
						kit.BookMarked(),
						locales.SettingsAllBookmarks(),
						locales.SettingsAllBookmarksDesc(),
						nil,
						locales.SettingsOpenAllBookmarks(),
						func() { a.openAllBookmarks() },
					)
					kit.ListRowLabeled(
						kit.Clock(),
						locales.SettingsReadRecords(),
						locales.SettingsReadRecordsDesc(),
						nil,
						locales.SettingsOpenReadRecords(),
						func() { a.openReadRecords() },
					)
					kit.ListRowLabeled(
						kit.HardDrive(),
						locales.SettingsOfflineCache(),
						locales.SettingsOfflineCacheDesc(),
						nil,
						locales.SettingsOpenOfflineCache(),
						func() { a.cache.openScreen() },
					)
				})

				a.settingsSection(locales.SettingsSectionDataAbout(), func() {
					if a.backup != nil {
						kit.ListRowLabeled(
							kit.Cloud(),
							locales.SettingsBackup(),
							func() string {
								if a.backup.configured.Get() {
									if msg := a.backup.autoError.Get(); msg != "" {
										return locales.BackupAutoFailed(msg)
									}
									return locales.SettingsBackupConfigured(a.backup.account.Get())
								}
								return locales.SettingsBackupUnconfigured()
							},
							nil,
							locales.SettingsOpenBackup(),
							func() { a.backup.openScreen() },
						)
					}
					kit.ListRowLabeled(
						kit.Shield(),
						locales.SettingsAbout(),
						func() string {
							if v := a.update.found.Get(); v != "" {
								return locales.UpdateFound(v)
							}
							return locales.SettingsAboutDesc()
						},
						nil,
						locales.SettingsOpenAbout(),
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
			s.Padding(4, 16, 16, 16),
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
	a.settingsSubpage(locales.SettingsAppearance(), func() {
		a.settingsCard(locales.SettingsAppearanceCardTitle(), 12, func() {
			myui.Text(locales.SettingsAppearanceCardDesc()).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			modes := []string{ThemeModeSystem, ThemeModeLight, ThemeModeDark}
			sysLbl := locales.ThemeModeSystem()
			lightLbl := locales.ThemeModeLight()
			darkLbl := locales.ThemeModeDark()
			kit.SegmentedLabeled(
				[]string{sysLbl, lightLbl, darkLbl},
				[]string{
					locales.SettingsThemeModeA11y(sysLbl),
					locales.SettingsThemeModeA11y(lightLbl),
					locales.SettingsThemeModeA11y(darkLbl),
				},
				func() int { return slices.Index(modes, a.prefs.Get().ThemeMode) },
				func(i int) { a.setThemeMode(modes[i]) },
			)
			myui.Text(func() string {
				prefs := a.prefs.Get()
				systemDark := a.systemDark.Get()
				switch prefs.ThemeMode {
				case ThemeModeLight:
					return locales.SettingsThemeCurrentLight()
				case ThemeModeDark:
					return locales.SettingsThemeCurrentDark()
				default:
					if prefs.EffectiveDark(systemDark) {
						return locales.SettingsThemeCurrentSystemDark()
					}
					return locales.SettingsThemeCurrentSystemLight()
				}
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})

		a.settingsCard(locales.AppFontTitle(), 12, func() {
			myui.Text(locales.AppFontDesc()).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			kit.PlainButton("").Children(func() {
				myui.Text(func() string {
					return locales.FontCurrent(a.appFontLabel(a.prefs.Get().AppFontChoice))
				}).Style(s.SingleLine(true))
			}).Label(locales.AppFontChoose()).OnClick(func() {
				a.fonts.openAppDialog()
			}).Style(s.Width(s.Fill), s.Justify(s.Start))
		})

		a.settingsCard(locales.SettingsLanguage(), 12, func() {
			myui.Text(locales.SettingsLanguageDesc()).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			tags := []string{"", "zh-Hans", "en"}
			sysLbl := locales.LangSystem()
			zhLbl := locales.LangZhHans()
			enLbl := locales.LangEn()
			kit.SegmentedLabeled(
				[]string{sysLbl, zhLbl, enLbl},
				[]string{
					locales.SettingsLanguageA11y(sysLbl),
					locales.SettingsLanguageA11y(zhLbl),
					locales.SettingsLanguageA11y(enLbl),
				},
				func() int {
					idx := slices.Index(tags, a.chosenLocale.Get())
					if idx < 0 {
						return 0
					}
					return idx
				},
				func(i int) { a.setLocale(tags[i]) },
			)
			myui.Text(func() string {
				switch a.chosenLocale.Get() {
				case "zh-Hans":
					return locales.SettingsLangCurrentFixed(locales.LangZhHans())
				case "en":
					return locales.SettingsLangCurrentFixed(locales.LangEn())
				default:
					active := locales.LangZhHans()
					if c := myui.Current(); c != nil && normalizeChosenLocale(c.Locale()) == "en" {
						active = locales.LangEn()
					}
					return locales.SettingsLangCurrentSystem(active)
				}
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (a *App) settingsTypographyView() {
	a.settingsSubpage(locales.SettingsTypography(), func() {
		a.settingsCard(locales.SettingsCachePrefetch(), 10, func() {
			a.cache.settingsControls()
		})
		if a.cfg.CanVolumeKeyPage {
			a.settingsCard(locales.SettingsPageControl(), 10, func() {
				volSig := myui.NewSignal(a.prefs.Peek().VolumeKeyPage)
				myui.Effect(func() {
					v := a.prefs.Get().VolumeKeyPage
					if volSig.Peek() != v {
						volSig.Set(v)
					}
				})
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						myui.Text(locales.SettingsVolumeKeyPage()).Style(s.FontSize(14), s.FontWeight(s.Medium))
						myui.Text(locales.SettingsVolumeKeyPageDesc()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					})
					kit.Switch(volSig, "").Label(locales.SettingsVolumeKeyPage()).OnChange(func() {
						on := volSig.Peek()
						a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
							p.VolumeKeyPage = on
							return p
						})
					})
				})
			})
		}
		a.settingsCard(locales.SettingsReaderTypography(), 12, func() {
			myui.Text(locales.SettingsReaderTypographyDesc()).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
			a.readerTypographyControls()
		})
	})
}

func (a *App) settingsAboutView() {
	a.settingsSubpage(locales.SettingsAbout(), func() {
		a.update.settings()
		a.settingsCard(locales.SettingsDataSecurity(), 8, func() {
			if a.cfg.DBPath != "" {
				myui.Text(locales.SettingsDbPath(a.cfg.DBPath)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			if a.cfg.UserDataDir != "" {
				myui.Text(locales.SettingsDataDir(a.cfg.UserDataDir)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			myui.Text(func() string {
				return locales.ShelfSourceSummary(len(a.books.Get()), len(a.sources.Get()))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			if a.cfg.SecretsNote != nil {
				if note := a.cfg.SecretsNote(); note != "" {
					myui.Text(locales.SettingsSecretsStorage(note)).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
				}
			}
			myui.Text(locales.SettingsCertPolicy()).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		a.settingsCard(locales.SettingsAboutCard(), 6, func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				myui.Row().Style(
					s.Width(36), s.Height(36), s.MinWidth(36),
					s.Radius(kit.RadiusPill),
					s.Background(s.Palette.SurfaceHover),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
					myui.Icon(kit.BookOpen()).Style(s.Width(19), s.Height(19))
				})
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					myui.Text(locales.AppFullTitle()).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true))
					myui.Text(locales.AppVersion(appVersion)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}
