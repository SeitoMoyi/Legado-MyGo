package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
)

func (a *App) reloadSources() {
	if a.cfg.Store == nil {
		return
	}
	list, err := a.cfg.Store.Sources()
	if err == nil {
		a.sources.Set(list)
	} else {
		a.sourcesStatus.Set("读取书源失败：" + err.Error())
	}
}

// importSourcesToStore parses and persists sources without touching UI signals (safe from any goroutine).
func (a *App) importSourcesToStore(raw string) (imported, unsupported int, err error) {
	if a.cfg.Store == nil {
		return 0, 0, fmt.Errorf("数据库未初始化")
	}
	list, err := model.ParseSources(raw)
	if err != nil {
		return 0, 0, fmt.Errorf("解析书源 JSON 失败：%w", err)
	}
	if len(list) == 0 {
		return 0, 0, fmt.Errorf("未发现有效书源")
	}
	for _, src := range list {
		if src.Unsupported() != "" {
			unsupported++
		}
	}
	if err := a.cfg.Store.SaveSources(list...); err != nil {
		return 0, 0, fmt.Errorf("保存书源失败：%w", err)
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
				smallIconButton(kit.X(), "关闭提示", func() {
					a.sourcesStatus.Set("")
				})
			})
		})

		myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
			myui.Show(func() bool { return len(a.sources.Get()) == 0 }, func() {
				kit.EmptyState(kit.Layers(), "还没有书源", "支持导入安卓 Legado 格式的 JSON 文件、网址、JSON 文本或二维码。", func() {
					kit.Button("导入书源", kit.Primary, kit.MD, func() { a.openSourceImport("") })
					kit.Button("从文件导入", kit.Outline, kit.MD, func() { a.pickSourceFiles() })
					kit.Button("二维码导入", kit.Outline, kit.MD, func() { a.startSourceQRImport() })
				})
			}, func() {
				kit.EmptyState(kit.Search(), "没有匹配的书源", "换一个关键词、筛选条件或分组试试。", func() {
					kit.Button("清除筛选", kit.Outline, kit.MD, func() {
						a.clearSourceSearchAndFilter()
					})
				})
			})
		}, func() {
			myui.List(filtered, func(src *model.BookSource) string { return src.URL }, func(src *model.BookSource, row myui.ListRow) {
				a.sourceRow(src, row)
			}).TrackScroll(a.sourcesScroll).Style(s.Grow(1), s.Width(s.Fill), s.Padding(6, 16, 12, 16))
		})
	})

	a.sourceImportDialog()
	a.sourceManageDialogs()
}

func (a *App) sourcesHeader() {
	m := a.sourceManage
	kit.PageHeader("", nil, func() {
		myui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0), s.NoShrink(true)).Children(func() {
			myui.Text("书源").Style(s.FontSize(18), s.FontWeight(s.Semibold), s.SingleLine(true))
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
	}, func() {
		kit.AdaptiveButton(kit.Plus(), "导入", "导入书源", kit.Primary, func() {
			a.openSourceImport("")
		})
		more := kit.IconButton(kit.MoreHorizontal(), "书源更多选项", kit.Ghost, nil)
		more.PopoverMenuButton(func(menu *myui.Menu) {
			menu.Item("从文件导入").OnClick(func() { a.pickSourceFiles() })
			menu.Item("二维码导入").OnClick(func() { a.startSourceQRImport() })
			menu.Separator()
			menu.Item("排序与筛选").OnClick(func() { m.sortFilterOpen.Set(true) })
			menu.Item("分组管理").OnClick(func() { a.openGroupManager() })
			menu.Item("多选管理").Checked(m.selectMode.Peek()).OnClick(func() {
				if m.selectMode.Peek() {
					a.leaveSelectionMode()
				} else {
					a.enterSelectionMode()
				}
			})
			menu.Separator()
			menu.Item("导出全部书源").Disabled(len(a.sources.Peek()) == 0).OnClick(func() {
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
		s.Padding(2, 16, 6, 16),
	).Children(func() {
		myui.Row().Style(
			s.Grow(1),
			s.MinWidth(150),
			s.MaxWidth(480),
			s.Align(s.Center),
			s.Gap(4),
		).Children(func() {
			myui.TextInput(a.sourceFilter).
				Placeholder("按名称、分组、网址或备注筛选书源").
				Label("筛选书源").
				Style(s.Grow(1), s.MinWidth(0))
			myui.Show(func() bool { return a.sourceFilter.Get() != "" }, func() {
				smallIconButton(kit.X(), "清除搜索", func() {
					a.sourceFilter.Set("")
				})
			})
		})
		myui.Show(func() bool { return a.sourceFilterActive() }, func() {
			myui.ButtonBase().Label("调整排序与筛选").OnClick(func() {
				m.sortFilterOpen.Set(true)
			}).Style(
				s.MinHeight(32),
				s.Padding(4, 10),
				s.Gap(4),
				s.Radius(999),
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
				return fmt.Sprintf("已选 %d 项", a.selectedVisibleCount())
			}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true), s.NoShrink(true))
			myui.Spacer()
			kit.Button("全选", kit.Outline, kit.XS, func() { a.selectAllVisible() })
			kit.Button("反选", kit.Outline, kit.XS, func() { a.invertVisibleSelection() })
			batch := kit.Button("批量操作", kit.Outline, kit.XS, nil)
			batch.PopoverMenuButton(func(menu *myui.Menu) {
				empty := m.selection.PeekLen() == 0
				disabled := m.busy.Peek() || empty
				menu.Item("启用所选").Disabled(disabled).OnClick(func() { a.batchSetEnabled(true) })
				menu.Item("停用所选").Disabled(disabled).OnClick(func() { a.batchSetEnabled(false) })
				menu.Item("启用所选发现").Disabled(disabled).OnClick(func() { a.batchSetExplore(true) })
				menu.Item("停用所选发现").Disabled(disabled).OnClick(func() { a.batchSetExplore(false) })
				menu.Separator()
				menu.Item("加入分组…").Disabled(disabled).OnClick(func() { a.openSelectionAddGroup() })
				menu.Item("移出分组…").Disabled(disabled).OnClick(func() { a.openSelectionRemoveGroup() })
				menu.Separator()
				menu.Item("移到顶部").Disabled(disabled).OnClick(func() { a.batchMove(true) })
				menu.Item("移到底部").Disabled(disabled).OnClick(func() { a.batchMove(false) })
				menu.Separator()
				menu.Item("导出到剪贴板").Disabled(disabled).OnClick(func() { a.copySelectedSources() })
				menu.Item("导出到文件").Disabled(disabled).OnClick(func() { a.saveSelectedSources() })
				menu.Separator()
				menu.Item("删除所选…").Danger().Disabled(disabled).OnClick(func() { m.deleteOpen.Set(true) })
			}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
			kit.Button("完成", kit.Primary, kit.XS, func() { a.leaveSelectionMode() })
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
		s.Radius(kit.RadiusSM),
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
		if w >= 720 {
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
				kit.Badge("不支持："+unsup, kit.Warning)
			}
			if item.AllowBadCert {
				kit.Badge("已信任非可信证书", kit.Warning)
			}
			if loggedIn {
				kit.Badge("已保存登录信息", kit.Success)
			}
			if unsup == "" && !item.EnabledExplore {
				kit.Badge("发现已停用", kit.Neutral)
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
			s.Radius(999),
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
		card := kit.Card(false, func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(12, 12), s.Gap(10), s.Align(s.Center)).Children(func() {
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
					return s.Of(s.Background(s.Palette.Selection), s.BorderColor(s.Palette.Accent))
				}
				return s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border))
			}),
		).Label("选择书源:" + item.Name).
			Role(myui.RoleCheckBox).
			Focusable().
			Checked(func() bool { return m.selection.Has(item.URL) }).
			OnClick(func() {
				if m.selectMode.Peek() {
					m.selection.Toggle(item.URL)
				}
			})
	}, func() {
		card := kit.Card(false, func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(12, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
				sourceMainInfo(item, unsup, loggedIn)
				myui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					if unsup == "" {
						myui.Switch(enabledSig, "启用").Label("启用书源").Tooltip("启用书源")
						// Watch also runs as the row is made, so compare with what is
						// stored before saving.
						saved := item.Enabled
						myui.Watch(func() bool { return enabledSig.Get() }, func(on, _ bool) {
							if on == saved || a.cfg.Store == nil {
								return
							}
							if err := a.cfg.Store.SetSourceEnabled(item.URL, on); err != nil {
								enabledSig.Set(saved)
								a.Toast("保存书源状态失败："+err.Error(), true)
								return
							}
							saved = on
							a.reloadSources()
						})
					}
					more := kit.IconButton(kit.MoreHorizontal(), "书源操作:"+item.Name, kit.Ghost, nil)
					more.PopoverMenuButton(func(menu *myui.Menu) {
						disabled := m.busy.Peek()
						hasItem := false
						if unsup == "" {
							hasItem = true
							if item.EnabledExplore {
								menu.Item("停用发现").Disabled(disabled).OnClick(func() {
									a.setSourceExploreEnabled(item, false)
								})
							} else {
								menu.Item("启用发现").Disabled(disabled).OnClick(func() {
									a.setSourceExploreEnabled(item, true)
								})
							}
							if canLogin(item) {
								menu.Item("登录").OnClick(func() { a.startLogin(item, nil) })
								if loggedIn {
									menu.Item("退出登录").OnClick(func() { a.logout(item) })
								}
							}
							menu.Item("调试").Disabled(a.sourceDebug.busy.Peek()).OnClick(func() {
								a.openSourceDebug(item)
							})
							certLabel := "信任证书"
							if item.AllowBadCert {
								certLabel = "撤销证书信任"
							}
							menu.Item(certLabel).OnClick(func() {
								if a.cfg.Store == nil {
									return
								}
								if err := a.cfg.Store.SetAllowBadCert(item.URL, !item.AllowBadCert); err != nil {
									a.Toast("保存证书设置失败："+err.Error(), true)
									return
								}
								a.reloadSources()
								a.Toast(func() string {
									if item.AllowBadCert {
										return "已撤销证书信任"
									}
									return "已信任此书源的非可信证书"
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
							menu.Item("上移").Disabled(disabled || pos == 0).OnClick(func() {
								a.moveSourceInView(item.URL, -1, false, false)
							})
							menu.Item("置顶").Disabled(disabled || pos == 0).OnClick(func() {
								a.moveSourceInView(item.URL, 0, true, false)
							})
							menu.Item("下移").Disabled(disabled || pos >= count-1).OnClick(func() {
								a.moveSourceInView(item.URL, 1, false, false)
							})
							menu.Item("置底").Disabled(disabled || pos >= count-1).OnClick(func() {
								a.moveSourceInView(item.URL, 0, false, true)
							})
						}
						if hasItem {
							menu.Separator()
						}
						menu.Item("导出 JSON").OnClick(func() { a.exportSingleSource(item) })
						menu.Item("删除书源").Danger().Disabled(disabled).OnClick(func() {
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
