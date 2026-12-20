package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func (a *App) replaceManageView() {
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeReplaceManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeReplaceManage() })
	narrow := narrowList()
	filtered := myui.NewMemoFunc(func() []*model.ReplaceRule {
		rules := a.replace.rules.Get()
		query := strings.ToLower(strings.TrimSpace(a.replace.search.Get()))
		filter := a.replace.filter.Get()
		out := make([]*model.ReplaceRule, 0, len(rules))
		for _, rule := range rules {
			if filter == replaceFilterEnabled && !rule.IsEnabled {
				continue
			}
			if filter == replaceFilterDisabled && rule.IsEnabled {
				continue
			}
			if filter == replaceFilterNoGroup && !replaceRuleIsUngrouped(rule) {
				continue
			}
			if group, ok := strings.CutPrefix(filter, replaceFilterGroupPre); ok {
				found := false
				for _, g := range model.SplitSourceGroups(rule.Group) {
					if g == group {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			if query != "" && !strings.Contains(strings.ToLower(rule.Name), query) &&
				!strings.Contains(strings.ToLower(rule.Group), query) &&
				!strings.Contains(strings.ToLower(rule.Pattern), query) {
				continue
			}
			out = append(out, rule)
		}
		return out
	}, nil)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		myui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			s.Padding(10, 14), s.Gap(8), s.Wrap(true), s.Align(s.Center),
		).Children(func() {
			myui.Button("返回").Label("返回设置").OnClick(func() { a.closeReplaceManage() })
			myui.Text("替换净化").Style(s.FontSize(18), s.FontWeight(s.Bold), s.SingleLine(true))
			myui.Text(func() string {
				rules := a.replace.rules.Get()
				enabled := 0
				for _, rule := range rules {
					if rule.IsEnabled {
						enabled++
					}
				}
				return fmt.Sprintf("%d 启用 / %d 总计", enabled, len(rules))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			myui.Spacer()
			myui.PrimaryButton("新建规则").OnClick(func() {
				a.openReplaceEditor(nil, true)
			})
			myui.Button("导入").OnClick(func() { a.openReplaceImport("") })
			myui.Button("从文件导入").OnClick(func() { a.pickReplaceImportFile() })
			myui.Button("导出全部").Disabled(func() bool { return len(a.replace.rules.Get()) == 0 }).OnClick(func() {
				a.exportReplaceRules(a.replace.rules.Peek())
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.TextInput(a.replace.search).Placeholder("按名称、分组或替换内容搜索").Label("搜索替换规则").Style(s.Width(s.Fill))

			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				a.replaceFilterButton("全部", replaceFilterAll)
				a.replaceFilterButton("已启用", replaceFilterEnabled)
				a.replaceFilterButton("已停用", replaceFilterDisabled)
				a.replaceFilterButton("未分组", replaceFilterNoGroup)
				for _, group := range replaceRuleGroupNames(a.replace.rules.Get()) {
					g := group
					key := replaceFilterGroupPre + g
					myui.Button(g).Label("分组:" + g).OnClick(func() { a.replace.filter.Set(key) }).Style(s.Dynamic(func() s.Attr {
						if a.replace.filter.Get() == key {
							return selectedButtonStyle()
						}
						return s.Of()
					}))
				}
			})

			myui.Row().Style(
				s.Width(s.Fill), s.Padding(8, 10), s.Background(s.Palette.Surface),
				s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8), s.Gap(7), s.Wrap(true), s.Align(s.Center),
			).Children(func() {
				visible := filtered.Get()
				allOn := len(visible) > 0 && a.replaceVisibleAllSelected(visible)
				label := "全选"
				if allOn {
					label = "取消全选"
				}
				myui.Button(label).Label("选择当前列表").OnClick(func() {
					a.setReplaceVisibleSelection(filtered.Peek(), !allOn)
				})
				myui.Text(func() string {
					return fmt.Sprintf("已选择 %d 条", a.replace.selectedCount.Get())
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				none := func() bool { return a.replace.selectedCount.Get() == 0 }
				myui.Button("启用选中").Disabled(none).OnClick(func() {
					a.setReplaceRulesEnabled(a.replace.selectedIDs(), true)
				})
				myui.Button("停用选中").Disabled(none).OnClick(func() {
					a.setReplaceRulesEnabled(a.replace.selectedIDs(), false)
				})
				myui.Button("设置分组").Disabled(none).OnClick(func() {
					a.replace.groupText.Set("")
					a.replace.groupOpen.Set(true)
				})
				myui.Button("导出选中").Disabled(none).OnClick(func() {
					a.exportReplaceRules(a.replace.selectedRules())
				})
				myui.Button("复制选中").Disabled(none).OnClick(func() {
					a.copyReplaceRules(a.replace.selectedRules())
				})
				myui.Button("删除选中").Disabled(none).OnClick(func() {
					a.replace.openDelete(a.replace.selectedIDs())
				})
			})

			myui.Show(func() bool { return a.replace.status.Get() != "" }, func() {
				myui.Text(a.replace.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})

			myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
					myui.Text(func() string {
						if len(a.replace.rules.Get()) == 0 {
							return "还没有替换规则"
						}
						return "没有符合条件的替换规则"
					}).Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.PrimaryButton("新建规则").OnClick(func() { a.openReplaceEditor(nil, true) })
				})
			}, func() {
				myui.List(filtered, func(rule *model.ReplaceRule) string {
					return fmt.Sprintf("%d", rule.ID)
				}, func(rule *model.ReplaceRule, _ myui.ListRow) {
					a.replaceRuleRow(rule, narrow)
				}).Style(s.Grow(1), s.Width(s.Fill))
			})
		})
	})
}

func (a *App) replaceFilterButton(label, key string) {
	myui.Button(label).Label("筛选:" + label).OnClick(func() {
		a.replace.filter.Set(key)
	}).Style(s.Dynamic(func() s.Attr {
		if a.replace.filter.Get() == key {
			return selectedButtonStyle()
		}
		return s.Of()
	}))
}

func (a *App) replaceVisibleAllSelected(rules []*model.ReplaceRule) bool {
	if len(rules) == 0 {
		return false
	}
	for _, rule := range rules {
		if check := a.replace.checks[rule.ID]; check == nil || !check.Peek() {
			return false
		}
	}
	return true
}

func (a *App) setReplaceVisibleSelection(rules []*model.ReplaceRule, on bool) {
	for _, rule := range rules {
		a.replace.check(rule.ID).Set(on)
	}
	a.replace.updateSelectedCount()
}

func (a *App) replaceRuleRow(rule *model.ReplaceRule, narrow func() bool) {
	item := rule
	label := replaceRuleLabel(item)
	enabled := myui.NewSignal(item.IsEnabled)
	check := a.replace.check(item.ID)
	myui.Watch(func() bool { return check.Get() }, func(bool, bool) {
		a.replace.updateSelectedCount()
	})
	saved := item.IsEnabled
	myui.Watch(func() bool { return enabled.Get() }, func(on, _ bool) {
		if on == saved {
			return
		}
		previous := saved
		saved = on
		a.mutateReplaceRules(func(st *store.Store) error {
			return st.SetReplaceRuleEnabled(item.ID, on)
		}, func(err error) {
			if err != nil {
				enabled.Set(previous)
				msg := "保存替换规则状态失败：" + err.Error()
				a.replace.status.Set(msg)
				a.Toast(msg, true)
				return
			}
			action := "停用"
			if on {
				action = "启用"
			}
			a.replace.status.Set(fmt.Sprintf("已%s替换规则「%s」", action, label))
		})
	})

	myui.Column().Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Margin(0, 0, 8, 0), s.Gap(7),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			myui.Checkbox(check, "").Label("选择替换规则:" + label)
			myui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(120))
			if item.Group != "" {
				myui.Badge(item.Group)
			}
			if !item.IsEnabled {
				myui.Badge("已停用")
			}
			if item.ScopeTitle {
				myui.Badge("标题")
			}
			if item.ScopeContent {
				myui.Badge("正文")
			}
		})

		myui.Text(item.Pattern).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill),
		)
		if item.Scope != "" || item.ExcludeScope != "" {
			scope := "范围：" + item.Scope
			if scope == "范围：" {
				scope = "范围：全部"
			}
			if item.ExcludeScope != "" {
				scope += " · 排除：" + item.ExcludeScope
			}
			myui.Text(scope).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		}

		myui.Row().Style(
			s.Width(s.Fill), s.Gap(7), s.Wrap(true), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if narrow() {
					return s.Of(s.Direction(s.Vertical), s.Align(s.Stretch))
				}
				return s.Of()
			}),
		).Children(func() {
			myui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				myui.Switch(enabled, "启用规则:"+label)
				myui.Text("启用").Style(s.FontSize(12))
			})
			myui.Button("置顶").Label("置顶规则:" + label).OnClick(func() { a.moveReplaceRule(item.ID, "top") })
			myui.Button("上移").Label("上移规则:" + label).OnClick(func() { a.moveReplaceRule(item.ID, "up") })
			myui.Button("下移").Label("下移规则:" + label).OnClick(func() { a.moveReplaceRule(item.ID, "down") })
			myui.Button("置底").Label("置底规则:" + label).OnClick(func() { a.moveReplaceRule(item.ID, "bottom") })
			myui.Button("编辑").Label("编辑规则:" + label).OnClick(func() { a.openReplaceEditor(item, false) })
			myui.Button("删除").Label("删除规则:" + label).OnClick(func() { a.replace.openDelete([]int64{item.ID}) })
		})
	})
}
