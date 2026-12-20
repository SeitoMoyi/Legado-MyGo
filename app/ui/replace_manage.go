package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func (a *App) replaceManageView() {
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeReplaceManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeReplaceManage() })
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
		subpageHeader("替换净化", func() string {
			rules := a.replace.rules.Get()
			enabled := 0
			for _, rule := range rules {
				if rule.IsEnabled {
					enabled++
				}
			}
			return fmt.Sprintf("%d 启用 / %d 总计", enabled, len(rules))
		}, "返回设置", func() { a.closeReplaceManage() }, func() {
			kit.IconButton(kit.Plus(), "新建规则", kit.Ghost, func() { a.openReplaceEditor(nil, true) })
			overflowMenu("替换规则更多选项", func(m *myui.Menu) {
				m.Item("导入").OnClick(func() { a.openReplaceImport("") })
				m.Item("从文件导入").OnClick(func() { a.pickReplaceImportFile() })
				m.Separator()
				m.Item("导出全部").Disabled(len(a.replace.rules.Peek()) == 0).OnClick(func() {
					a.exportReplaceRules(a.replace.rules.Peek())
				})
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.TextInput(a.replace.search).Placeholder("按名称、分组或替换内容搜索").Label("搜索替换规则").Style(kit.SearchField(), s.Width(s.Fill))

			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				a.replaceFilterButton("全部", replaceFilterAll)
				a.replaceFilterButton("已启用", replaceFilterEnabled)
				a.replaceFilterButton("已停用", replaceFilterDisabled)
				a.replaceFilterButton("未分组", replaceFilterNoGroup)
				for _, group := range replaceRuleGroupNames(a.replace.rules.Get()) {
					g := group
					key := replaceFilterGroupPre + g
					kit.PlainButton(g).Label("分组:" + g).OnClick(func() { a.replace.filter.Set(key) }).Style(s.Dynamic(func() s.Attr {
						if a.replace.filter.Get() == key {
							return selectedButtonStyle()
						}
						return s.Of()
					}))
				}
			})

			myui.Row().Style(
				s.Width(s.Fill), s.MinHeight(38), s.Gap(8), s.Align(s.Center),
			).Children(func() {
				visible := filtered.Get()
				allOn := len(visible) > 0 && a.replaceVisibleAllSelected(visible)
				label := "全选"
				if allOn {
					label = "取消全选"
				}
				kit.PlainButton(label).Label("选择当前列表").OnClick(func() {
					a.setReplaceVisibleSelection(filtered.Peek(), !allOn)
				})
				myui.Text(func() string {
					return fmt.Sprintf("已选择 %d 条", a.replace.selectedCount.Get())
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Spacer()
				myui.Show(func() bool { return a.replace.selectedCount.Get() > 0 }, func() {
					kit.WithMenu(kit.PlainButton("批量操作"), func(m *myui.Menu) {
						m.Item("启用选中").OnClick(func() { a.setReplaceRulesEnabled(a.replace.selectedIDs(), true) })
						m.Item("停用选中").OnClick(func() { a.setReplaceRulesEnabled(a.replace.selectedIDs(), false) })
						m.Item("设置分组").OnClick(func() {
							a.replace.groupText.Set("")
							a.replace.groupOpen.Set(true)
						})
						m.Separator()
						m.Item("导出选中").OnClick(func() { a.exportReplaceRules(a.replace.selectedRules()) })
						m.Item("复制选中").OnClick(func() { a.copyReplaceRules(a.replace.selectedRules()) })
						m.Separator()
						m.Item("删除选中").Danger().OnClick(func() { a.replace.openDelete(a.replace.selectedIDs()) })
					}, myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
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
					kit.PlainPrimaryButton("新建规则").OnClick(func() { a.openReplaceEditor(nil, true) })
				})
			}, func() {
				myui.List(filtered, func(rule *model.ReplaceRule) string {
					return fmt.Sprintf("%d", rule.ID)
				}, func(rule *model.ReplaceRule, _ myui.ListRow) {
					a.replaceRuleRow(rule)
				}).Style(s.Grow(1), s.Width(s.Fill))
			})
		})
	})
}

func (a *App) replaceFilterButton(label, key string) {
	kit.PlainButton(label).Label("筛选:" + label).OnClick(func() {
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

func (a *App) replaceRuleRow(rule *model.ReplaceRule) {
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
		s.Width(s.Fill), s.Padding(8, 6, 12, 14), s.Margin(0, 0, 8, 0), s.Gap(7),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			myui.Checkbox(check, "").Label("选择替换规则:" + label)
			myui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
			myui.Switch(enabled, "").Label("启用规则:" + label)
			ruleRowMenu("规则操作:"+label,
				func() { a.openReplaceEditor(item, false) },
				func(to string) { a.moveReplaceRule(item.ID, to) },
				func() { a.replace.openDelete([]int64{item.ID}) })
		})
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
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
	})
}
