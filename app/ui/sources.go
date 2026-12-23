package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func (a *App) reloadSources() {
	if a.cfg.Store == nil {
		return
	}
	list, err := a.cfg.Store.Sources()
	if err == nil {
		a.sources.Set(list)
	} else {
		a.sourcesStatus.Set(locales.SourceReadFailedPrefix() + formatError(err))
	}
}

// importSourcesToStore parses and persists sources without touching UI signals (safe from any goroutine).
func (a *App) importSourcesToStore(raw string) (imported, unsupported int, err error) {
	if a.cfg.Store == nil {
		return 0, 0, fmt.Errorf("%s", locales.SourceDBNotReady())
	}
	list, err := model.ParseSources(raw)
	if err != nil {
		return 0, 0, fmt.Errorf("%s%w", locales.SourceParseJSONFailedPrefix(), err)
	}
	if len(list) == 0 {
		return 0, 0, fmt.Errorf("%s", locales.SourceNoValid())
	}
	for _, src := range list {
		if src.Unsupported() != "" {
			unsupported++
		}
	}
	if err := a.cfg.Store.SaveSources(list...); err != nil {
		return 0, 0, fmt.Errorf("%s%w", locales.SourceSaveFailedPrefix(), err)
	}
	return len(list), unsupported, nil
}

// ImportSourcesJSON parses and saves Android Legado book source JSON on the UI thread.
func (a *App) ImportSourcesJSON(raw string) (imported, unsupported int, err error) {
	imported, unsupported, err = a.importSourcesToStore(raw)
	if err == nil {
		a.reloadSources()
	}
	return imported, unsupported, err
}

func (a *App) sourcesView() {
	filtered := myui.NewMemoFunc(a.filteredSources, nil)
	savedSort := a.sourceManage.sortBy.Peek() + "|" + fmt.Sprint(a.sourceManage.sortAsc.Peek())
	myui.Watch(func() string {
		return a.sourceManage.sortBy.Get() + "|" + fmt.Sprint(a.sourceManage.sortAsc.Get())
	}, func(now, _ string) {
		if now == savedSort {
			return
		}
		savedSort = now
		a.saveSourceSort()
	})
	clearSelection := func(now, was string) {
		if now != was {
			a.sourceManage.selection.Clear()
		}
	}
	myui.Watch(a.sourceFilter.Get, clearSelection)
	myui.Watch(a.sourceManage.quick.Get, clearSelection)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.sourcesHeader()
		a.sourceSearchBar()
		a.sourceSelectionBar()
		a.sourceCheckBar()

		myui.Show(func() bool { return strings.TrimSpace(a.sourcesStatus.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Gap(8),
				s.Padding(2, 16, 6, 16),
			).Children(func() {
				myui.Text(a.sourcesStatus).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12),
					s.TextColor(s.Palette.TextMuted),
				)
				smallIconButton(kit.X(), locales.SourceDismissNotice(), func() {
					a.sourcesStatus.Set("")
				})
			})
		})

		myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
			myui.Show(func() bool { return len(a.sources.Get()) == 0 }, func() {
				kit.EmptyState(kit.Layers(), locales.SourceEmptyTitle(), locales.SourceEmptyDesc(), func() {
					kit.Button(locales.SourceImportTitle(), kit.Primary, kit.MD, func() { a.openSourceImport("") })
				}, func() {
					kit.Button(locales.SourceImportFromFile(), kit.Ghost, kit.MD, func() { a.pickSourceFiles() })
					kit.Button(locales.SourceImportQR(), kit.Ghost, kit.MD, func() { a.startSourceQRImport() })
				})
			}, func() {
				kit.EmptyState(kit.Search(), locales.SourceNoMatchTitle(), locales.SourceNoMatchDesc(), func() {
					kit.Button(locales.SourceClearFilter(), kit.Outline, kit.MD, func() {
						a.clearSourceSearchAndFilter()
					})
				})
			})
		}, func() {
			myui.List(filtered, func(src *model.BookSource) string { return src.URL }, func(src *model.BookSource, row myui.ListRow) {
				a.sourceRow(src, row)
			}).TrackScroll(a.sourcesScroll).Style(s.Grow(1), s.Width(s.Fill), s.Padding(0, 6, 12, 6))
		})
	})

	a.sourceImportDialog()
	a.sourceManageDialogs()
}

func (a *App) sourcesHeader() {
	m := a.sourceManage
	kit.PageHeader(func() myui.Element {
		return myui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0), s.NoShrink(true)).Children(func() {
			myui.Text(locales.TabSources()).Style(s.FontSize(20), s.FontWeight(s.Semibold), s.SingleLine(true))
			myui.Dynamic(func() {
				all := a.sources.Get()
				enabled := 0
				for _, src := range all {
					if src.Enabled && src.Unsupported() == "" {
						enabled++
					}
				}
				kit.Badge(fmt.Sprintf("%d/%d", enabled, len(all)), kit.Neutral)
			})
		})
	}, nil, nil, func() {
		kit.AdaptiveButton(kit.Plus(), locales.SourceImportShort(), locales.SourceImportTitle(), kit.Ghost, func() {
			a.openSourceImport("")
		})
		more := kit.IconButton(kit.MoreHorizontal(), locales.SourceMoreOptions(), kit.Ghost, nil)
		kit.WithMenu(more, func(menu *myui.Menu) {
			menu.Item(locales.SourceEditNewTitle()).OnClick(func() { a.openNewSourceEdit() })
			menu.Item(locales.SourceImportFromFile()).OnClick(func() { a.pickSourceFiles() })
			menu.Item(locales.SourceImportQR()).OnClick(func() { a.startSourceQRImport() })
			menu.Separator()
			menu.Item(locales.SourceSortFilterTitle()).OnClick(func() { m.sortFilterOpen.Set(true) })
			menu.Item(locales.SourceGroupsTitle()).OnClick(func() { a.openGroupManager() })
			menu.Separator()
			menu.Item(locales.SourceCheckVisible()).Disabled(a.sourceCheck.running.Peek()).OnClick(func() {
				a.openSourceCheckPrompt(a.filteredSources())
			})
			menu.Item(locales.SourceCheckSettings()).OnClick(func() { a.openSourceCheckConfig(false) })
			menu.Item(locales.SourceMultiSelect()).Checked(m.selectMode.Peek()).OnClick(func() {
				if m.selectMode.Peek() {
					a.leaveSelectionMode()
				} else {
					a.enterSelectionMode()
				}
			})
			menu.Separator()
			menu.Item(locales.SourceExportAll()).Disabled(len(a.sources.Peek()) == 0).OnClick(func() {
				m.exportAllOpen.Set(true)
			})
		}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
	})
}

func (a *App) sourceSearchBar() {
	m := a.sourceManage
	myui.Row().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Wrap(true),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(4, 16, 8, 16),
	).Children(func() {
		myui.Row().Style(
			s.Grow(1),
			s.MinWidth(150),
			s.MaxWidth(480),
			s.Align(s.Center),
			s.Gap(4),
		).Children(func() {
			myui.TextInput(a.sourceFilter).
				Placeholder(locales.SourceFilterPlaceholder()).
				Label(locales.SourceFilterLabel()).
				Style(kit.SearchField(), s.Grow(1), s.MinWidth(0))
			myui.Show(func() bool { return a.sourceFilter.Get() != "" }, func() {
				smallIconButton(kit.X(), locales.SourceClearSearch(), func() {
					a.sourceFilter.Set("")
				})
			})
		})
		myui.Show(func() bool { return a.sourceFilterActive() }, func() {
			myui.ButtonBase().Label(locales.SourceFilterAdjust()).OnClick(func() {
				m.sortFilterOpen.Set(true)
			}).Style(
				s.MinHeight(32),
				s.Padding(4, 10),
				s.Gap(4),
				s.Radius(kit.RadiusPill),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Background(transparentColor),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				myui.Icon(kit.Filter()).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string { return a.sourceFilterSummary() }).Style(
					s.FontSize(12),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
		})
	})
}

func (a *App) sourceSelectionBar() {
	m := a.sourceManage
	myui.Show(func() bool { return m.selectMode.Get() }, func() {
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Wrap(true),
			s.Align(s.Center),
			s.Gap(8),
			s.Padding(2, 16, 8, 16),
		).Children(func() {
			myui.Text(func() string {
				return locales.SourceSelectedCount(a.selectedVisibleCount())
			}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true), s.NoShrink(true))
			myui.Spacer()
			kit.Button(locales.SourceSelectAll(), kit.Outline, kit.XS, func() { a.selectAllVisible() })
			kit.Button(locales.SourceInvertSelection(), kit.Outline, kit.XS, func() { a.invertVisibleSelection() })
			batch := kit.Button(locales.SourceBatchActions(), kit.Outline, kit.XS, nil)
			kit.WithMenu(batch, func(menu *myui.Menu) {
				empty := m.selection.PeekLen() == 0
				disabled := m.busy.Peek() || empty
				menu.Item(locales.SourceBatchEnable()).Disabled(disabled).OnClick(func() { a.batchSetEnabled(true) })
				menu.Item(locales.SourceBatchDisable()).Disabled(disabled).OnClick(func() { a.batchSetEnabled(false) })
				menu.Item(locales.SourceBatchEnableExplore()).Disabled(disabled).OnClick(func() { a.batchSetExplore(true) })
				menu.Item(locales.SourceBatchDisableExplore()).Disabled(disabled).OnClick(func() { a.batchSetExplore(false) })
				menu.Separator()
				menu.Item(locales.SourceBatchAddGroup()).Disabled(disabled).OnClick(func() { a.openSelectionAddGroup() })
				menu.Item(locales.SourceBatchRemoveGroup()).Disabled(disabled).OnClick(func() { a.openSelectionRemoveGroup() })
				menu.Separator()
				menu.Item(locales.SourceBatchMoveTop()).Disabled(disabled).OnClick(func() { a.batchMove(true) })
				menu.Item(locales.SourceBatchMoveBottom()).Disabled(disabled).OnClick(func() { a.batchMove(false) })
				menu.Separator()
				menu.Item(locales.SourceCheckSelected()).Disabled(disabled || a.sourceCheck.running.Peek()).OnClick(func() {
					a.openSourceCheckPrompt(a.selectedVisibleSources())
				})
				menu.Item(locales.SourceExportClipboard()).Disabled(disabled).OnClick(func() { a.copySelectedSources() })
				menu.Item(locales.SourceExportFile()).Disabled(disabled).OnClick(func() { a.saveSelectedSources() })
				menu.Separator()
				menu.Item(locales.SourceBatchDelete()).Danger().Disabled(disabled).OnClick(func() { m.deleteOpen.Set(true) })
			}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
			kit.Button(locales.SourceDone(), kit.Primary, kit.XS, func() { a.leaveSelectionMode() })
		})
	})
}

func smallIconButton(icon *myui.SVG, label string, onClick func()) myui.Element {
	return myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(28),
		s.Height(28),
		s.MinWidth(28),
		s.MinHeight(28),
		s.Padding(0),
		s.Background(transparentColor),
		s.Radius(kit.RadiusPill),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(func() {
		myui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.TextMuted))
	})
}

// narrowList returns whether the main area is too narrow for a row to hold a
// name beside its controls. Bindings reading it follow the window.
func narrowList() func() bool {
	c := myui.Current()
	return func() bool {
		w := c.Size().Get().Width
		if w >= wideBreakpoint {
			w -= sidebarWidth
		}
		return w < 560
	}
}

func sourceMainInfo(item *model.BookSource, unsup string, loggedIn bool) myui.Element {
	return myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
		myui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			myui.Text(item.Name).Style(
				s.FontSize(15),
				s.FontWeight(s.Semibold),
				s.SingleLine(true),
				s.MinWidth(0),
			)
			for _, group := range model.SplitSourceGroups(item.Group) {
				kit.Badge(group, kit.Neutral)
			}
			if unsup != "" {
				kit.Badge(locales.SourceUnsupportedPrefix()+unsup, kit.Warning)
			}
			if item.AllowBadCert {
				kit.Badge(locales.SourceTrustedCert(), kit.Warning)
			}
			if loggedIn {
				kit.Badge(locales.SourceLoginSaved(), kit.Success)
			}
			if unsup == "" && !item.EnabledExplore {
				kit.Badge(locales.SourceExploreDisabledBadge(), kit.Neutral)
			}
		})
		myui.Text(item.URL).Style(
			s.FontSize(12),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
			s.MinWidth(0),
		)
	})
}

func (a *App) sourceRow(src *model.BookSource, row myui.ListRow) {
	item := src
	unsup := item.Unsupported()
	enabledSig := myui.NewSignal(item.Enabled)
	loggedIn := a.cfg.Engine != nil && a.cfg.Engine.LoginSaved(item)
	m := a.sourceManage

	selectionIndicator := func() myui.Element {
		return myui.Row().Style(
			s.Width(22),
			s.Height(22),
			s.MinWidth(22),
			s.Radius(kit.RadiusPill),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if m.selection.Has(item.URL) {
					return s.Of(s.Background(s.Palette.Accent), s.BorderWidth(1), s.BorderColor(s.Palette.Accent))
				}
				return s.Of(s.Background(transparentColor), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
			}),
		).Children(func() {
			myui.Show(func() bool { return m.selection.Has(item.URL) }, func() {
				myui.Icon(kit.Check()).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.AccentText))
			})
		})
	}

	myui.Show(func() bool { return m.selectMode.Get() }, func() {
		card := kit.FlatRow(func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(10, 2, 10, 10), s.Gap(10), s.Align(s.Center)).Children(func() {
				sourceMainInfo(item, unsup, loggedIn)
				selectionIndicator()
			})
		})
		card.Style(
			s.Margin(0, 0, 8, 0),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
			s.Pressed(s.Background(s.Palette.SurfacePressed)),
			s.Dynamic(func() s.Attr {
				if m.selection.Has(item.URL) {
					return s.Background(s.Palette.Selection)
				}
				return s.Background(transparentColor)
			}),
		).Label(locales.SourceSelectLabelPrefix() + item.Name).
			Role(myui.RoleCheckBox).
			Focusable().
			Checked(func() bool { return m.selection.Has(item.URL) }).
			OnClick(func() {
				if m.selectMode.Peek() {
					m.selection.Toggle(item.URL)
				}
			})
	}, func() {
		card := kit.FlatRow(func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(10, 2, 10, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
				sourceMainInfo(item, unsup, loggedIn)
				myui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					if unsup == "" {
						kit.Switch(enabledSig, locales.SourceEnableShort()).Label(locales.SourceEnableLabel()).Tooltip(locales.SourceEnableLabel())
						// Watch also runs as the row is made, so compare with what is
						// stored before saving.
						saved := item.Enabled
						myui.Watch(func() bool { return enabledSig.Get() }, func(on, _ bool) {
							if on == saved || a.cfg.Store == nil {
								return
							}
							if err := a.cfg.Store.SetSourceEnabled(item.URL, on); err != nil {
								enabledSig.Set(saved)
								a.Toast(locales.SourceSaveStateFailedPrefix()+formatError(err), true)
								return
							}
							saved = on
							a.reloadSources()
						})
					}
					more := kit.IconButton(kit.MoreHorizontal(), locales.SourceActionsLabelPrefix()+item.Name, kit.Ghost, nil)
					kit.WithMenu(more, func(menu *myui.Menu) {
						disabled := m.busy.Peek()
						menu.Item(locales.ActionEdit()).OnClick(func() { a.openExistingSourceEdit(item) })
						hasItem := true
						if unsup == "" {
							hasItem = true
							if item.EnabledExplore {
								menu.Item(locales.SourceDisableExplore()).Disabled(disabled).OnClick(func() {
									a.setSourceExploreEnabled(item, false)
								})
							} else {
								menu.Item(locales.SourceEnableExplore()).Disabled(disabled).OnClick(func() {
									a.setSourceExploreEnabled(item, true)
								})
							}
							if canLogin(item) {
								menu.Item(locales.SourceLoginAction()).OnClick(func() { a.startLogin(item, nil) })
								if loggedIn {
									menu.Item(locales.SourceLogoutAction()).OnClick(func() { a.logout(item) })
								}
							}
							menu.Item(locales.SourceDebugMenu()).Disabled(a.sourceDebug.busy.Peek()).OnClick(func() {
								a.openSourceDebug(item)
							})
							certLabel := locales.SourceTrustCert()
							if item.AllowBadCert {
								certLabel = locales.SourceUntrustCert()
							}
							menu.Item(certLabel).OnClick(func() {
								if a.cfg.Store == nil {
									return
								}
								if err := a.cfg.Store.SetAllowBadCert(item.URL, !item.AllowBadCert); err != nil {
									a.Toast(locales.SourceSaveCertFailedPrefix()+formatError(err), true)
									return
								}
								a.reloadSources()
								a.Toast(func() string {
									if item.AllowBadCert {
										return locales.SourceCertUntrustedToast()
									}
									return locales.SourceCertTrustedToast()
								}(), false)
							})
						}
						if m.sortBy.Peek() == "manual" {
							if hasItem {
								menu.Separator()
							}
							hasItem = true
							pos := row.Index()
							count := len(a.filteredSources())
							menu.Item(locales.ActionMoveUp()).Disabled(disabled || pos == 0).OnClick(func() {
								a.moveSourceInView(item.URL, -1, false, false)
							})
							menu.Item(locales.ActionMoveTop()).Disabled(disabled || pos == 0).OnClick(func() {
								a.moveSourceInView(item.URL, 0, true, false)
							})
							menu.Item(locales.ActionMoveDown()).Disabled(disabled || pos >= count-1).OnClick(func() {
								a.moveSourceInView(item.URL, 1, false, false)
							})
							menu.Item(locales.ActionMoveBottom()).Disabled(disabled || pos >= count-1).OnClick(func() {
								a.moveSourceInView(item.URL, 0, false, true)
							})
						}
						if hasItem {
							menu.Separator()
						}
						menu.Item(locales.SourceExportJSON()).OnClick(func() { a.exportSingleSource(item) })
						menu.Item(locales.SourceDeleteTitle()).Danger().Disabled(disabled).OnClick(func() {
							a.requestDeleteSource(item)
						})
					}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
				})
			})
		})
		card.Style(
			s.Margin(0, 0, 8, 0),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
			s.Pressed(s.Background(s.Palette.SurfacePressed)),
		)
	})
}
