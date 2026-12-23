package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func ruleSubTypeLabel(t int) string {
	switch t {
	case model.RuleSubTypeBookSource:
		return locales.RuleSubTypeBookSource()
	case model.RuleSubTypeReplaceRule:
		return locales.RuleSubTypeReplaceRule()
	case model.RuleSubTypeRSS:
		return locales.RuleSubTypeRSS()
	default:
		return locales.RuleSubTypeOther()
	}
}

func (a *App) ruleSubManageView() {
	st := a.ruleSubs
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeRuleSubManage() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeRuleSubManage() })

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.RuleSubTitle(), func() string {
			return locales.RuleSubSummary(len(st.rules.Get()))
		}, locales.SettingsBack(), func() { a.closeRuleSubManage() }, func() {
			kit.IconButton(kit.Plus(), locales.RuleSubNewButton(), kit.Ghost, func() { a.openRuleSubEditor(nil) })
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.Text(locales.RuleSubListHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Show(func() bool { return st.status.Get() != "" }, func() {
				myui.Text(st.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			myui.Show(func() bool { return len(st.rules.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(24)).Children(func() {
					myui.Text(locales.RuleSubEmpty()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
					kit.PlainPrimaryButton(locales.RuleSubNewButton()).Label(locales.RuleSubNewLabel()).OnClick(func() { a.openRuleSubEditor(nil) })
				})
			}, func() {
				myui.List(st.rules, func(r *model.RuleSub) string { return fmt.Sprintf("%d", r.ID) }, func(r *model.RuleSub, _ myui.ListRow) {
					a.ruleSubRow(r)
				}).Style(s.Grow(1), s.Width(s.Fill))
			})
		})
	})
}

func (a *App) ruleSubRow(rule *model.RuleSub) {
	item := rule
	unsupported := item.Type != model.RuleSubTypeBookSource && item.Type != model.RuleSubTypeReplaceRule
	myui.Column().Style(
		s.Width(s.Fill), s.Padding(8, 6, 12, 14), s.Margin(0, 0, 8, 0), s.Gap(6),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			myui.Text(item.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
			myui.Badge(ruleSubTypeLabel(item.Type))
			kit.PlainPrimaryButton(locales.RuleSubOpenButton()).Label(locales.RuleSubOpenLabel(item.Name)).OnClick(func() {
				a.openRuleSub(item)
			})
			ruleRowMenu(locales.RuleSubActionsLabel(item.Name),
				func() { a.openRuleSubEditor(item) },
				func(to string) { a.moveRuleSub(item.ID, to) },
				func() {
					a.ruleSubs.deleteID.Set(item.ID)
					a.ruleSubs.deleteName.Set(item.Name)
					a.ruleSubs.deleteOpen.Set(true)
				})
		})
		myui.Text(item.URL).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill))
		if unsupported {
			myui.Text(locales.RuleSubUnsupportedBadgeHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
	})
}

func (a *App) ruleSubDialogs() {
	st := a.ruleSubs
	if st == nil {
		return
	}
	keyboardDialog(st.formOpen, func(panel myui.Element) {
		f := st.form
		if f == nil {
			return
		}
		heading := locales.RuleSubEditTitle()
		if f.isNew {
			heading = locales.RuleSubNewTitle()
		}
		panel.Label(heading).Style(s.Width(560), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(460), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				kit.SegmentedLabeled(
					[]string{locales.RuleSubTypeBookSource(), locales.RuleSubTypeReplaceRule(), locales.RuleSubTypeRSS()},
					[]string{locales.RuleSubTypeBookSource(), locales.RuleSubTypeReplaceRule(), locales.RuleSubTypeRSS()},
					f.segType, func(i int) { f.segType.Set(i) },
				)
				myui.TextInput(f.name).Placeholder(locales.RuleSubNamePlaceholder()).Label(locales.RuleSubNameLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.url).Placeholder(locales.RuleSubURLPlaceholder()).Lines(2, 5).Label(locales.RuleSubURLLabel()).Style(s.Width(s.Fill))
				myui.Show(func() bool { return f.segType.Get() == 2 }, func() {
					myui.Text(locales.RuleSubUnsupportedBadgeHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
		ruleFormFooter(f.err, f.saving, locales.RuleSubSave(), locales.RuleSubSaveLabel(), func() { a.saveRuleSubForm() }, func() {
			st.formOpen.Set(false)
			st.form = nil
		})
	})

	ruleDeleteDialog(st.deleteOpen, st.deleteBusy, st.deleteName, locales.RuleSubDeleteTitle(), locales.RuleSubDeleteConfirmLabel(), locales.RuleSubDeleteConfirm,
		func() { a.confirmDeleteRuleSub() }, func() {
			st.deleteID.Set(0)
			st.deleteName.Set("")
		})
}
