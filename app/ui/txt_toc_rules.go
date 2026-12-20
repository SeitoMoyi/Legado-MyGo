package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func (a *App) txtTocRuleManageView() {
	st := a.txtTocRules
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeTxtTocManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeTxtTocManage() })

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		myui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(8),
			s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border), s.Padding(12, 16),
		).Children(func() {
			myui.Button("返回").Label("返回设置").OnClick(func() { a.closeTxtTocManage() })
			myui.Text("TXT 目录规则").Style(s.FontSize(18), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0))
			myui.Text(func() string {
				enabled := 0
				for _, r := range st.rules.Get() {
					if r.Enable {
						enabled++
					}
				}
				return fmt.Sprintf("%d 启用 / %d 总计", enabled, len(st.rules.Get()))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.PrimaryButton("新建规则").Label("新建TXT目录规则").OnClick(func() { a.openTxtTocEditor(nil, true) })
			myui.Button("导入").Label("导入TXT目录规则").OnClick(func() { a.openTxtTocImport("") })
			myui.Button("从文件导入").Label("从文件导入TXT目录规则").OnClick(func() { a.pickTxtTocImportFile() })
			myui.Button("恢复默认").Label("恢复默认TXT目录规则").OnClick(func() { a.restoreDefaultTxtTocRules() })
			myui.Button("导出").Label("导出全部TXT目录规则").Disabled(func() bool {
				return len(st.rules.Get()) == 0
			}).OnClick(func() { a.exportTxtTocRules() })
			myui.Button("复制").Label("复制全部TXT目录规则").Disabled(func() bool {
				return len(st.rules.Get()) == 0
			}).OnClick(func() { a.copyTxtTocRules() })
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.Show(func() bool { return st.status.Get() != "" }, func() {
				myui.Text(st.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return len(st.rules.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
					myui.Text("还没有TXT目录规则").Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.Center)).Children(func() {
						myui.PrimaryButton("新建规则").Label("新建TXT目录规则").OnClick(func() { a.openTxtTocEditor(nil, true) })
						myui.Button("恢复默认").Label("恢复默认TXT目录规则").OnClick(func() { a.restoreDefaultTxtTocRules() })
					})
				})
			}, func() {
				list := myui.List(st.rules, func(r *model.TxtTocRule) string { return fmt.Sprintf("%d", r.ID) }, func(r *model.TxtTocRule, _ myui.ListRow) {
					a.txtTocRuleRow(r)
				}).Style(s.Grow(1), s.Width(s.Fill))
				// Adding or moving a rule keeps it in view, as the list holds its
				// top item otherwise.
				myui.Watch(func() int64 { return st.reveal.Get() }, func(id, _ int64) {
					if id == 0 {
						return
					}
					idx := -1
					for i, r := range st.rules.Peek() {
						if r != nil && r.ID == id {
							idx = i
							break
						}
					}
					if idx >= 0 {
						list.ScrollTo(idx, s.Start)
					}
					st.reveal.Set(0)
				})
			})
		})
	})
}

func (a *App) txtTocRuleRow(rule *model.TxtTocRule) {
	item := rule
	enabled := myui.NewSignal(item.Enable)
	saved := item.Enable
	myui.Watch(func() bool { return enabled.Get() }, func(on, _ bool) {
		if on == saved {
			return
		}
		saved = on
		a.setTxtTocRuleEnabled(item.ID, on)
	})
	myui.Column().Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Margin(0, 0, 8, 0), s.Gap(6),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			myui.Text(item.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(120))
			if !item.Enable {
				myui.Badge("已停用")
			}
		})
		if item.Rule == "" {
			myui.Text("正则：（空规则，按字数分章）").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		} else {
			myui.Text("正则："+item.Rule).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		}
		if item.Example != "" {
			myui.Text("示例："+item.Example).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		}
		ruleButton := s.Of(s.Padding(5, 10), s.FontSize(12))
		myui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Switch(enabled, "启用").Label("启用TXT目录:" + item.Name)
			myui.Button("置顶").Label("置顶TXT目录:" + item.Name).OnClick(func() { a.moveTxtTocRule(item.ID, "top") }).Style(ruleButton)
			myui.Button("上移").Label("上移TXT目录:" + item.Name).OnClick(func() { a.moveTxtTocRule(item.ID, "up") }).Style(ruleButton)
			myui.Button("下移").Label("下移TXT目录:" + item.Name).OnClick(func() { a.moveTxtTocRule(item.ID, "down") }).Style(ruleButton)
			myui.Button("置底").Label("置底TXT目录:" + item.Name).OnClick(func() { a.moveTxtTocRule(item.ID, "bottom") }).Style(ruleButton)
			myui.Button("编辑").Label("编辑TXT目录:" + item.Name).OnClick(func() { a.openTxtTocEditor(item, false) }).Style(ruleButton)
			myui.Button("删除").Label("删除TXT目录:" + item.Name).OnClick(func() {
				a.txtTocRules.deleteID.Set(item.ID)
				a.txtTocRules.deleteName.Set(item.Name)
				a.txtTocRules.deleteOpen.Set(true)
			}).Style(ruleButton)
		})
	})
}

func (a *App) txtTocDialogs() {
	st := a.txtTocRules
	if st == nil {
		return
	}
	keyboardDialog(st.formOpen, func(panel myui.Element) {
		f := st.form
		if f == nil {
			return
		}
		heading := "编辑TXT目录规则"
		if f.isNew {
			heading = "新建TXT目录规则"
		}
		panel.Label(heading).Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(520), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				myui.TextInput(f.name).Placeholder("规则名称").Label("规则名称").Style(s.Width(s.Fill))
				myui.TextArea(f.rule).Placeholder("例如 ^第[0-9一二三四五六七八九十百千万]+章.*$").Lines(3, 7).Label("正则表达式").Style(s.Width(s.Fill))
				myui.TextArea(f.example).Placeholder("可填写标题示例，方便识别").Lines(2, 4).Label("示例文本").Style(s.Width(s.Fill))
				myui.Checkbox(f.enabled, "启用此规则")
				myui.Text("正则按多行模式匹配；留空表示按字数分章。").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
		})
		myui.Show(func() bool { return f.err.Get() != "" }, func() {
			myui.Text(f.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			myui.Button("取消").OnClick(func() {
				if !f.saving.Peek() {
					st.formOpen.Set(false)
					st.form = nil
				}
			})
			myui.PrimaryButton("保存").Label("保存TXT目录规则").Disabled(f.saving).OnClick(func() { a.saveTxtTocForm() })
		})
	})

	keyboardDialog(st.deleteOpen, func(panel myui.Element) {
		panel.Label("删除TXT目录规则").Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("删除TXT目录规则").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return fmt.Sprintf("确定删除TXT目录规则「%s」吗？", st.deleteName.Get())
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("取消").OnClick(func() {
				st.deleteOpen.Set(false)
				st.deleteID.Set(0)
				st.deleteName.Set("")
			})
			myui.PrimaryButton("删除").Label("确认删除TXT目录规则").Disabled(st.deleteBusy).OnClick(func() { a.confirmDeleteTxtTocRule() })
		})
	})

	a.txtTocImportDialog()
}
