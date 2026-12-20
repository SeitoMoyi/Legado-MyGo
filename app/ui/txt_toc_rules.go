package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func (a *App) txtTocRuleManageView() {
	st := a.txtTocRules
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeTxtTocManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeTxtTocManage() })

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.SettingsTxtToc(), func() string {
			enabled := 0
			for _, r := range st.rules.Get() {
				if r.Enable {
					enabled++
				}
			}
			return locales.TxtTocStats(enabled, len(st.rules.Get()))
		}, locales.SettingsBack(), func() { a.closeTxtTocManage() }, func() {
			kit.IconButton(kit.Plus(), locales.TxtTocNewRule(), kit.Ghost, func() { a.openTxtTocEditor(nil, true) })
			overflowMenu(locales.TxtTocMoreOptions(), func(m *myui.Menu) {
				empty := len(st.rules.Peek()) == 0
				m.Item(locales.TxtTocImport()).OnClick(func() { a.openTxtTocImport("") })
				m.Item(locales.TxtTocImportFromFile()).OnClick(func() { a.pickTxtTocImportFile() })
				m.Item(locales.TxtTocRestoreDefault()).OnClick(func() { a.restoreDefaultTxtTocRules() })
				m.Separator()
				m.Item(locales.TxtTocExportAll()).Disabled(empty).OnClick(func() { a.exportTxtTocRules() })
				m.Item(locales.TxtTocCopyAll()).Disabled(empty).OnClick(func() { a.copyTxtTocRules() })
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.Show(func() bool { return st.status.Get() != "" }, func() {
				myui.Text(st.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return len(st.rules.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
					myui.Text(locales.TxtTocEmpty()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
					myui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.Center)).Children(func() {
						kit.PlainPrimaryButton(locales.TxtTocNewButton()).Label(locales.TxtTocNewRule()).OnClick(func() { a.openTxtTocEditor(nil, true) })
						kit.PlainButton(locales.TxtTocRestoreDefault()).Label(locales.TxtTocRestoreDefaultLabel()).OnClick(func() { a.restoreDefaultTxtTocRules() })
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
		s.Width(s.Fill), s.Padding(8, 6, 12, 14), s.Margin(0, 0, 8, 0), s.Gap(6),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			myui.Text(item.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
			if !item.Enable {
				myui.Badge(locales.TxtTocDisabledBadge())
			}
			kit.Switch(enabled, "").Label(locales.TxtTocEnableA11y(item.Name))
			ruleRowMenu(locales.TxtTocActionsA11y(item.Name),
				func() { a.openTxtTocEditor(item, false) },
				func(to string) { a.moveTxtTocRule(item.ID, to) },
				func() {
					a.txtTocRules.deleteID.Set(item.ID)
					a.txtTocRules.deleteName.Set(item.Name)
					a.txtTocRules.deleteOpen.Set(true)
				})
		})
		if item.Rule == "" {
			myui.Text(locales.TxtTocRegexEmpty()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		} else {
			myui.Text(locales.TxtTocRegex(item.Rule)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		}
		if item.Example != "" {
			myui.Text(locales.TxtTocExample(item.Example)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		}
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
		heading := locales.TxtTocEditRule()
		if f.isNew {
			heading = locales.TxtTocNewRule()
		}
		panel.Label(heading).Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(520), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				myui.TextInput(f.name).Placeholder(locales.TxtTocNamePlaceholder()).Label(locales.TxtTocNameLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.rule).Placeholder(locales.TxtTocRulePlaceholder()).Lines(3, 7).Label(locales.TxtTocRuleLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.example).Placeholder(locales.TxtTocExamplePlaceholder()).Lines(2, 4).Label(locales.TxtTocExampleLabel()).Style(s.Width(s.Fill))
				myui.Checkbox(f.enabled, locales.TxtTocEnabledCheckbox())
				myui.Text(locales.TxtTocHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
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
			kit.PlainPrimaryButton(locales.TxtTocSave()).Label(locales.TxtTocSaveLabel()).Disabled(f.saving).OnClick(func() { a.saveTxtTocForm() })
		})
	})

	keyboardDialog(st.deleteOpen, func(panel myui.Element) {
		panel.Label(locales.TxtTocDeleteTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.TxtTocDeleteTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return locales.TxtTocDeleteConfirm(st.deleteName.Get())
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				st.deleteOpen.Set(false)
				st.deleteID.Set(0)
				st.deleteName.Set("")
			})
			kit.PlainPrimaryButton(locales.ActionDelete()).Label(locales.TxtTocDeleteConfirmLabel()).Disabled(st.deleteBusy).OnClick(func() { a.confirmDeleteTxtTocRule() })
		})
	})

	a.txtTocImportDialog()
}
