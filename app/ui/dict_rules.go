package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func (a *App) dictRuleManageView() {
	st := a.dictRules
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeDictManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeDictManage() })

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.SettingsDict(), func() string {
			enabled := 0
			for _, r := range st.rules.Get() {
				if r.Enabled {
					enabled++
				}
			}
			return locales.DictStats(enabled, len(st.rules.Get()))
		}, locales.SettingsBack(), func() { a.closeDictManage() }, func() {
			kit.IconButton(kit.Plus(), locales.DictNewButton(), kit.Ghost, func() { a.openDictEditor(nil, true) })
			overflowMenu(locales.DictMoreOptions(), func(m *myui.Menu) {
				empty := len(st.rules.Peek()) == 0
				m.Item(locales.DictImport()).OnClick(func() { a.openDictImport("") })
				m.Item(locales.DictImportFromFile()).OnClick(func() { a.pickDictImportFile() })
				m.Item(locales.DictRestoreDefault()).OnClick(func() { a.restoreDefaultDictRules() })
				m.Separator()
				m.Item(locales.DictExportAll()).Disabled(empty).OnClick(func() { a.exportDictRules() })
				m.Item(locales.DictCopyAll()).Disabled(empty).OnClick(func() { a.copyDictRules() })
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.Show(func() bool { return st.status.Get() != "" }, func() {
				myui.Text(st.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return len(st.rules.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
					myui.Text(locales.DictEmpty()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.Center)).Children(func() {
						kit.PlainPrimaryButton(locales.DictNewButton()).OnClick(func() { a.openDictEditor(nil, true) })
						kit.PlainButton(locales.DictRestoreDefault()).OnClick(func() { a.restoreDefaultDictRules() })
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
				myui.Badge(locales.DictDisabledBadge())
			}
			kit.Switch(enabled, "").Label(locales.DictEnableA11y(item.Name))
			ruleRowMenu(locales.DictActionsA11y(item.Name),
				func() { a.openDictEditor(item, false) },
				func(to string) { a.moveDictRule(item.Name, to) },
				func() {
					a.dictRules.deleteName.Set(item.Name)
					a.dictRules.deleteOpen.Set(true)
				})
		})
		myui.Text(item.URLRule).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		if item.ShowRule != "" {
			myui.Text(locales.DictShowRule(item.ShowRule)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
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
		heading := locales.DictEditRule()
		if f.isNew {
			heading = locales.DictNewRule()
		}
		panel.Label(heading).Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(520), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				myui.TextInput(f.name).Placeholder(locales.DictNamePlaceholder()).Label(locales.DictNameLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.urlRule).Placeholder(locales.DictURLPlaceholder()).Lines(3, 6).Label(locales.DictURLLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.showRule).Placeholder(locales.DictShowPlaceholder()).Lines(4, 9).Label(locales.DictShowLabel()).Style(s.Width(s.Fill))
				myui.Checkbox(f.enabled, locales.DictEnabledCheckbox())
				myui.Text(locales.DictHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
		})
		myui.Show(func() bool { return f.err.Get() != "" }, func() {
			myui.Text(f.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				if !f.saving.Peek() {
					st.formOpen.Set(false)
					st.form = nil
				}
			})
			kit.PlainPrimaryButton(locales.DictSave()).Disabled(f.saving).OnClick(func() { a.saveDictForm() })
		})
	})

	keyboardDialog(st.deleteOpen, func(panel myui.Element) {
		panel.Label(locales.DictDeleteTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.DictDeleteTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return locales.DictDeleteConfirm(st.deleteName.Get())
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				st.deleteOpen.Set(false)
				st.deleteName.Set("")
			})
			kit.PlainPrimaryButton(locales.ActionDelete()).Label(locales.DictDeleteConfirmLabel()).Disabled(st.deleteBusy).OnClick(func() { a.confirmDeleteDictRule() })
		})
	})

	a.dictImportDialog()
	a.dictDialogView()
}
