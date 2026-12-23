package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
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
		subpageHeader(locales.SettingsReplace(), func() string {
			rules := a.replace.rules.Get()
			enabled := 0
			for _, rule := range rules {
				if rule.IsEnabled {
					enabled++
				}
			}
			return locales.ReplaceStats(enabled, len(rules))
		}, locales.SettingsBack(), func() { a.closeReplaceManage() }, func() {
			kit.IconButton(kit.Plus(), locales.ReplaceNewButton(), kit.Ghost, func() { a.openReplaceEditor(nil, true) })
			overflowMenu(locales.ReplaceMoreOptions(), func(m *myui.Menu) {
				m.Item(locales.ReplaceImport()).OnClick(func() { a.openReplaceImport("") })
				m.Item(locales.ReplaceImportFromFile()).OnClick(func() { a.pickReplaceImportFile() })
				m.Separator()
				m.Item(locales.ReplaceExportAll()).Disabled(len(a.replace.rules.Peek()) == 0).OnClick(func() {
					a.exportReplaceRules(a.replace.rules.Peek())
				})
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
			myui.TextInput(a.replace.search).Placeholder(locales.ReplaceSearchPlaceholder()).Label(locales.ReplaceSearchLabel()).Style(kit.SearchField(), s.Width(s.Fill))

			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				a.replaceFilterButton(locales.ReplaceFilterAllLabel(), replaceFilterAll)
				a.replaceFilterButton(locales.ReplaceFilterEnabledLabel(), replaceFilterEnabled)
				a.replaceFilterButton(locales.ReplaceFilterDisabledLabel(), replaceFilterDisabled)
				a.replaceFilterButton(locales.ReplaceFilterUngroupedLabel(), replaceFilterNoGroup)
				for _, group := range replaceRuleGroupNames(a.replace.rules.Get()) {
					g := group
					key := replaceFilterGroupPre + g
					kit.PlainButton(g).Label(locales.ReplaceGroupA11y(g)).OnClick(func() { a.replace.filter.Set(key) }).Style(s.Dynamic(func() s.Attr {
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
				label := locales.ReplaceSelectAll()
				if allOn {
					label = locales.ReplaceDeselectAll()
				}
				kit.PlainButton(label).Label(locales.ReplaceSelectAllLabel()).OnClick(func() {
					a.setReplaceVisibleSelection(filtered.Peek(), !allOn)
				})
				myui.Text(func() string {
					return locales.ReplaceSelectedCount(a.replace.selectedCount.Get())
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Spacer()
				myui.Show(func() bool { return a.replace.selectedCount.Get() > 0 }, func() {
					kit.WithMenu(kit.PlainButton(locales.ReplaceBatchActions()), func(m *myui.Menu) {
						m.Item(locales.ReplaceEnableSelected()).OnClick(func() { a.setReplaceRulesEnabled(a.replace.selectedIDs(), true) })
						m.Item(locales.ReplaceDisableSelected()).OnClick(func() { a.setReplaceRulesEnabled(a.replace.selectedIDs(), false) })
						m.Item(locales.ReplaceGroupTitle()).OnClick(func() {
							a.replace.groupText.Set("")
							a.replace.groupOpen.Set(true)
						})
						m.Separator()
						m.Item(locales.ReplaceExportSelected()).OnClick(func() { a.exportReplaceRules(a.replace.selectedRules()) })
						m.Item(locales.ReplaceCopySelected()).OnClick(func() { a.copyReplaceRules(a.replace.selectedRules()) })
						m.Separator()
						m.Item(locales.ReplaceDeleteSelected()).Danger().OnClick(func() { a.replace.openDelete(a.replace.selectedIDs()) })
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
							return locales.ReplaceEmpty()
						}
						return locales.ReplaceNoMatch()
					}).Style(s.FontSize(16), s.FontWeight(s.Semibold))
					kit.PlainPrimaryButton(locales.ReplaceNewButton()).OnClick(func() { a.openReplaceEditor(nil, true) })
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
	kit.PlainButton(label).Label(locales.ReplaceFilterA11y(label)).OnClick(func() {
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
				msg := locales.ReplaceStatusSaveError(formatError(err))
				a.replace.status.Set(msg)
				a.Toast(msg, true)
				return
			}
			if on {
				a.replace.status.Set(locales.ReplaceEnabledRule(label))
			} else {
				a.replace.status.Set(locales.ReplaceDisabledRule(label))
			}
		})
	})

	myui.Column().Style(
		s.Width(s.Fill), s.Padding(8, 6, 12, 14), s.Margin(0, 0, 8, 0), s.Gap(7),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			myui.Checkbox(check, "").Label(locales.ReplaceSelectA11y(label))
			myui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
			kit.Switch(enabled, "").Label(locales.ReplaceToggleA11y(label))
			ruleRowMenu(locales.ReplaceActionsA11y(label),
				func() { a.openReplaceEditor(item, false) },
				func(to string) { a.moveReplaceRule(item.ID, to) },
				func() { a.replace.openDelete([]int64{item.ID}) })
		})
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			if item.Group != "" {
				myui.Badge(item.Group)
			}
			if !item.IsEnabled {
				myui.Badge(locales.ReplaceBadgeDisabled())
			}
			if item.ScopeTitle {
				myui.Badge(locales.ReplaceBadgeTitle())
			}
			if item.ScopeContent {
				myui.Badge(locales.ReplaceBadgeContent())
			}
		})

		myui.Text(item.Pattern).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(s.Fill),
		)
		if item.Scope != "" || item.ExcludeScope != "" {
			var scope string
			switch {
			case item.Scope == "" && item.ExcludeScope == "":
				scope = locales.ReplaceScopeAll()
			case item.Scope == "":
				scope = locales.ReplaceScopeAllExclude(item.ExcludeScope)
			case item.ExcludeScope == "":
				scope = locales.ReplaceScopeValue(item.Scope)
			default:
				scope = locales.ReplaceScopeExclude(item.Scope, item.ExcludeScope)
			}
			myui.Text(scope).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		}
	})
}
