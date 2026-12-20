package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
)

func (a *App) dictRuleManageView() {
	st := a.dictRules
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeDictManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeDictManage() })

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader("字典规则", func() string {
			enabled := 0
			for _, r := range st.rules.Get() {
				if r.Enabled {
					enabled++
				}
			}
			return fmt.Sprintf("%d 启用 / %d 总计", enabled, len(st.rules.Get()))
		}, "返回设置", func() { a.closeDictManage() }, func() {
			kit.IconButton(kit.Plus(), "新建规则", kit.Ghost, func() { a.openDictEditor(nil, true) })
			overflowMenu("字典规则更多选项", func(m *myui.Menu) {
				empty := len(st.rules.Peek()) == 0
				m.Item("导入").OnClick(func() { a.openDictImport("") })
				m.Item("从文件导入").OnClick(func() { a.pickDictImportFile() })
				m.Item("恢复默认").OnClick(func() { a.restoreDefaultDictRules() })
				m.Separator()
				m.Item("导出全部").Disabled(empty).OnClick(func() { a.exportDictRules() })
				m.Item("复制全部").Disabled(empty).OnClick(func() { a.copyDictRules() })
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.Show(func() bool { return st.status.Get() != "" }, func() {
				myui.Text(st.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return len(st.rules.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
					myui.Text("还没有字典规则").Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.Center)).Children(func() {
						kit.PlainPrimaryButton("新建规则").OnClick(func() { a.openDictEditor(nil, true) })
						kit.PlainButton("恢复默认").OnClick(func() { a.restoreDefaultDictRules() })
					})
				})
			}, func() {
				myui.List(st.rules, func(r *model.DictRule) string { return r.Name }, func(r *model.DictRule, _ myui.ListRow) {
					a.dictRuleRow(r)
				}).Style(s.Grow(1), s.Width(s.Fill))
			})
		})
	})
}

func (a *App) dictRuleRow(rule *model.DictRule) {
	item := rule
	enabled := myui.NewSignal(item.Enabled)
	saved := item.Enabled
	myui.Watch(func() bool { return enabled.Get() }, func(on, _ bool) {
		if on == saved {
			return
		}
		saved = on
		a.setDictRuleEnabled(item.Name, on)
	})
	myui.Column().Style(
		s.Width(s.Fill), s.Padding(8, 6, 12, 14), s.Margin(0, 0, 8, 0), s.Gap(6),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			myui.Text(item.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
			if !item.Enabled {
				myui.Badge("已停用")
			}
			myui.Switch(enabled, "").Label("启用字典:" + item.Name)
			ruleRowMenu("字典操作:"+item.Name,
				func() { a.openDictEditor(item, false) },
				func(to string) { a.moveDictRule(item.Name, to) },
				func() {
					a.dictRules.deleteName.Set(item.Name)
					a.dictRules.deleteOpen.Set(true)
				})
		})
		myui.Text(item.URLRule).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		if item.ShowRule != "" {
			myui.Text("显示规则："+item.ShowRule).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		}
	})
}

func (a *App) dictDialogs() {
	st := a.dictRules
	if st == nil {
		return
	}
	keyboardDialog(st.formOpen, func(panel myui.Element) {
		f := st.form
		if f == nil {
			return
		}
		heading := "编辑字典规则"
		if f.isNew {
			heading = "新建字典规则"
		}
		panel.Label(heading).Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(520), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				myui.TextInput(f.name).Placeholder("字典名称").Label("字典名称").Style(s.Width(s.Fill))
				myui.TextArea(f.urlRule).Placeholder("例如 https://dict.example.com/s?wd={{key}}，也支持 @js: 和请求参数").Lines(3, 6).Label("字典网址规则").Style(s.Width(s.Fill))
				myui.TextArea(f.showRule).Placeholder("从返回内容提取结果的规则，支持 @js:；留空显示整个返回内容").Lines(4, 9).Label("字典显示规则").Style(s.Width(s.Fill))
				myui.Checkbox(f.enabled, "启用字典")
				myui.Text("网址规则里的 {{key}} 会替换成要查的词；显示规则与书源规则写法相同。").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
		})
		myui.Show(func() bool { return f.err.Get() != "" }, func() {
			myui.Text(f.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton("取消").OnClick(func() {
				if !f.saving.Peek() {
					st.formOpen.Set(false)
					st.form = nil
				}
			})
			kit.PlainPrimaryButton("保存").Disabled(f.saving).OnClick(func() { a.saveDictForm() })
		})
	})

	keyboardDialog(st.deleteOpen, func(panel myui.Element) {
		panel.Label("删除字典规则").Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("删除字典规则").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return fmt.Sprintf("确定删除字典规则「%s」吗？", st.deleteName.Get())
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton("取消").OnClick(func() {
				st.deleteOpen.Set(false)
				st.deleteName.Set("")
			})
			kit.PlainPrimaryButton("删除").Label("确认删除字典规则").Disabled(st.deleteBusy).OnClick(func() { a.confirmDeleteDictRule() })
		})
	})

	a.dictImportDialog()
	a.dictDialogView()
}
