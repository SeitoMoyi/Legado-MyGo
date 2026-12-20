package ui

import (
	"fmt"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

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

func (a *App) pickSourceFiles() {
	go func() {
		paths, err := a.cfg.PickFiles("选择书源 JSON 文件", []string{"json", "txt"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast("无法打开文件选择器："+err.Error(), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		var total, unsup int
		var errs []string
		for _, p := range paths {
			b, rerr := os.ReadFile(p)
			if rerr != nil {
				errs = append(errs, rerr.Error())
				continue
			}
			n, u, ierr := a.importSourcesToStore(string(b))
			if ierr != nil {
				errs = append(errs, ierr.Error())
				continue
			}
			total += n
			unsup += u
		}
		a.post(func() {
			a.reloadSources()
			if total > 0 {
				msg := fmt.Sprintf("已导入 %d 个书源", total)
				if unsup > 0 {
					msg += fmt.Sprintf("（其中 %d 个为不支持类型，不参与搜索）", unsup)
				}
				a.sourcesStatus.Set(msg)
				a.Toast(msg, false)
			} else if len(errs) > 0 {
				msg := "导入书源失败：" + errs[0]
				a.sourcesStatus.Set(msg)
				a.Toast(msg, true)
			}
		})
	}()
}

func (a *App) sourcesView() {
	narrow := narrowList()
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
		// Header bar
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
			myui.Text("书源管理").Style(s.FontSize(18), s.FontWeight(s.Bold), s.SingleLine(true), s.NoShrink(true))
			myui.Text(func() string {
				all := a.sources.Get()
				enabled := 0
				for _, src := range all {
					if src.Enabled && src.Unsupported() == "" {
						enabled++
					}
				}
				if narrow() {
					return fmt.Sprintf("%d/%d", enabled, len(all))
				}
				return fmt.Sprintf("%d 启用 / %d 总计", enabled, len(all))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			myui.Spacer()
			myui.Button("粘贴导入").OnClick(func() {
				a.pasteText.Set("")
				a.pasteOpen.Set(true)
			})
			myui.PrimaryButton("从文件导入").OnClick(func() {
				a.pickSourceFiles()
			})
		})

		sourceManagerControls(a)

		// Status banner
		myui.Show(func() bool { return a.sourcesStatus.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(4, 16, 8, 16)).Children(func() {
				myui.Text(a.sourcesStatus).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})

		// Source list or empty state
		myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
			myui.Column().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(32),
				s.Gap(10),
			).Children(func() {
				myui.Show(func() bool { return len(a.sources.Get()) == 0 }, func() {
					myui.Text("还没有书源").Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Text("支持导入安卓 Legado 格式的 JSON 文件，或直接粘贴 JSON 文本。").Style(
						s.FontSize(13),
						s.TextColor(s.Palette.TextMuted),
					)
					myui.Row().Style(s.Gap(8)).Children(func() {
						myui.PrimaryButton("从文件导入").OnClick(func() { a.pickSourceFiles() })
						myui.Button("粘贴导入").OnClick(func() { a.pasteText.Set(""); a.pasteOpen.Set(true) })
					})
				}, func() {
					myui.Text("没有匹配的书源").Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Text("换一个关键词、筛选条件或分组试试。").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
					myui.Button("清除筛选").OnClick(func() {
						a.sourceFilter.Set("")
						a.sourceManage.quick.Set("all")
						a.sourceManage.selection.Clear()
					})
				})
			})
		}, func() {
			myui.List(filtered, func(src *model.BookSource) string { return src.URL }, func(src *model.BookSource, row myui.ListRow) {
				a.sourceRow(src, narrow, row)
			}).Style(s.Grow(1), s.Width(s.Fill), s.Padding(6, 16, 12, 16))
		})
	})

	// Paste JSON modal dialog
	keyboardDialog(a.pasteOpen, func(panel myui.Element) {
		panel.Label("粘贴导入书源").Style(s.Width(520), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("粘贴书源 JSON").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text("支持单个书源 JSON 对象或数组，未知字段将原样保留。").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.TextArea(a.pasteText).
			Placeholder(`[{"bookSourceName": "...", "bookSourceUrl": "..."}]`).
			Lines(6, 12).
			Label("书源 JSON 内容").
			Style(s.Width(s.Fill))
		myui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("取消").OnClick(func() {
				a.pasteOpen.Set(false)
			})
			myui.PrimaryButton("确认导入").OnClick(func() {
				raw := strings.TrimSpace(a.pasteText.Peek())
				n, unsup, err := a.ImportSourcesJSON(raw)
				if err != nil {
					a.Toast(err.Error(), true)
					return
				}
				msg := fmt.Sprintf("已导入 %d 个书源", n)
				if unsup > 0 {
					msg += fmt.Sprintf("（其中 %d 个为不支持类型）", unsup)
				}
				a.sourcesStatus.Set(msg)
				a.pasteOpen.Set(false)
				a.Toast(msg, false)
			})
		})
	})

	a.sourceManageDialogs()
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

func (a *App) sourceRow(src *model.BookSource, narrow func() bool, row myui.ListRow) {
	item := src
	unsup := item.Unsupported()
	enabledSig := myui.NewSignal(item.Enabled)
	exploreSig := myui.NewSignal(item.EnabledExplore)
	loggedIn := a.cfg.Engine != nil && a.cfg.Engine.LoginSaved(item)
	m := a.sourceManage

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Margin(0, 0, 8, 0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(10),
		s.Gap(10),
		s.Dynamic(func() s.Attr {
			if m.selectMode.Get() && m.selection.Has(item.URL) {
				return s.Of(s.Background(s.Palette.SurfacePressed))
			}
			return s.Of()
		}),
		s.Dynamic(func() s.Attr {
			if narrow() { // the controls go below the name
				return s.Of(s.Direction(s.Vertical), s.Align(s.Stretch))
			}
			return s.Of()
		}),
	).Children(func() {
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			myui.Show(func() bool { return m.selectMode.Get() }, func() {
				checked := myui.NewSignal(m.selection.PeekHas(item.URL))
				myui.Checkbox(checked, "选择").Label("选择书源:" + item.Name)
				myui.Watch(checked.Get, func(on, _ bool) {
					if !m.selectMode.Peek() || m.selection.PeekHas(item.URL) == on {
						return
					}
					m.selection.Set(item.URL, on)
				})
				myui.Watch(func() bool { return m.selection.Has(item.URL) }, func(on, _ bool) {
					if checked.Peek() != on {
						checked.Set(on)
					}
				})
			})
			myui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				myui.Text(item.Name).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				if item.Group != "" {
					myui.Badge(item.Group)
				}
				if unsup != "" {
					myui.Badge("不支持：" + unsup)
				}
				if item.AllowBadCert {
					myui.Badge("已信任非可信证书")
				}
				if loggedIn {
					myui.Badge("已保存登录信息")
				}
				if unsup == "" && !item.EnabledExplore {
					myui.Badge("发现已停用")
				}
			})
			myui.Text(item.URL).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})

		myui.Show(func() bool { return !m.selectMode.Get() }, func() {
			myui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.End), s.MinWidth(0)).Children(func() {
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
					myui.Switch(exploreSig, "发现").Label("启用发现:" + item.Name).Tooltip("启用发现")
					savedExplore := item.EnabledExplore
					myui.Watch(func() bool { return exploreSig.Get() }, func(on, _ bool) {
						if on == savedExplore || a.cfg.Store == nil {
							return
						}
						if err := a.cfg.Store.SetSourceExploreEnabled(item.URL, on); err != nil {
							exploreSig.Set(savedExplore)
							a.Toast("保存发现状态失败："+err.Error(), true)
							return
						}
						savedExplore = on
						a.reloadSources()
					})
				}
				a.loginButtons(item, loggedIn)
				myui.Show(func() bool { return unsup == "" || m.sortBy.Get() == "manual" }, func() {
					myui.PopoverMenuButton("更多", func(menu *myui.Menu) {
						if unsup == "" {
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
							if unsup == "" {
								menu.Separator()
							}
							pos := row.Index()
							count := len(a.filteredSources())
							disabled := m.busy.Peek()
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
					}).Label("更多操作:" + item.Name)
				})
				myui.Button("删除").Label("删除书源:" + item.Name).Disabled(m.busy).OnClick(func() {
					if a.cfg.Store != nil {
						_ = a.cfg.Store.DeleteSource(item.URL)
						if loggedIn {
							go func() { _ = a.cfg.Engine.Logout(item) }()
						}
						a.reloadSources()
						a.Toast("已删除书源："+item.Name, false)
					}
				})
			})
		})
	})
}
