package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func (a *App) openReplaceEditor(rule *model.ReplaceRule, isNew bool) {
	if rule == nil {
		rule = model.NewReplaceRule()
		isNew = true
	}
	original := *rule
	timeout := original.TimeoutMillisecond
	if timeout <= 0 {
		timeout = 3000
	}
	a.replace.closeDialogs()
	a.replace.form = &replaceForm{
		isNew:    isNew,
		original: original,
		name:     myui.NewSignal(original.Name),
		group:    myui.NewSignal(original.Group),
		pattern:  myui.NewSignal(original.Pattern),
		replace:  myui.NewSignal(original.Replacement),
		scope:    myui.NewSignal(original.Scope),
		exclude:  myui.NewSignal(original.ExcludeScope),
		timeout:  myui.NewSignal(strconv.FormatInt(timeout, 10)),
		title:    myui.NewSignal(original.ScopeTitle),
		content:  myui.NewSignal(original.ScopeContent),
		enabled:  myui.NewSignal(original.IsEnabled),
		regex:    myui.NewSignal(original.IsRegex),
		err:      myui.NewSignal(""),
		saving:   myui.NewSignal(false),
	}
	a.replace.formOpen.Set(true)
}

func (a *App) saveReplaceForm() {
	f := a.replace.form
	if f == nil || f.saving.Peek() {
		return
	}
	timeoutText := strings.TrimSpace(f.timeout.Peek())
	timeout := int64(3000)
	if timeoutText != "" {
		var err error
		timeout, err = strconv.ParseInt(timeoutText, 10, 64)
		if err != nil {
			f.err.Set(locales.ReplaceTimeoutInvalid())
			return
		}
	}
	if timeout <= 0 {
		timeout = 3000
	}
	rule := f.original
	rule.Name = f.name.Peek()
	rule.Group = f.group.Peek()
	rule.Pattern = f.pattern.Peek()
	rule.Replacement = f.replace.Peek()
	rule.Scope = f.scope.Peek()
	rule.ExcludeScope = f.exclude.Peek()
	rule.ScopeTitle = f.title.Peek()
	rule.ScopeContent = f.content.Peek()
	rule.IsEnabled = f.enabled.Peek()
	rule.IsRegex = f.regex.Peek()
	rule.TimeoutMillisecond = timeout
	if f.isNew {
		rule.ID = a.availableReplaceRuleID(rule.ID)
		nextOrder := 0
		for _, other := range a.replace.rules.Peek() {
			if other.Order >= nextOrder {
				nextOrder = other.Order + 1
			}
		}
		rule.Order = nextOrder
	}
	if err := rule.Validate(); err != nil {
		f.err.Set(formatError(err))
		return
	}
	f.err.Set("")
	f.saving.Set(true)
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.SaveReplaceRules(&rule)
	}, func(err error) {
		f.saving.Set(false)
		if err != nil {
			f.err.Set(locales.ReplaceSaveError(formatError(err)))
			return
		}
		if a.replace.form == f {
			a.replace.formOpen.Set(false)
			a.replace.form = nil
		}
		msg := locales.ReplaceSaved()
		a.replace.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) availableReplaceRuleID(id int64) int64 {
	if id <= 0 {
		id = model.NextReplaceRuleID()
	}
	for {
		used := false
		for _, rule := range a.replace.rules.Peek() {
			if rule.ID == id {
				used = true
				break
			}
		}
		if !used {
			return id
		}
		id = model.NextReplaceRuleID()
	}
}

func (a *App) replaceEditorDialog() {
	keyboardDialog(a.replace.formOpen, func(panel myui.Element) {
		f := a.replace.form
		if f == nil {
			return
		}
		heading := locales.ReplaceEditRule()
		if f.isNew {
			heading = locales.ReplaceNewRule()
		}
		panel.Label(heading).Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(530), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				myui.TextInput(f.name).Placeholder(locales.ReplaceNamePlaceholder()).Label(locales.ReplaceNameLabel()).Style(s.Width(s.Fill))
				myui.TextInput(f.group).Placeholder(locales.ReplaceGroupPlaceholder()).Label(locales.ReplaceGroupLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.pattern).Placeholder(locales.ReplacePatternPlaceholder()).Lines(3, 7).Label(locales.ReplacePatternLabel()).Style(s.Width(s.Fill))
				myui.TextArea(f.replace).Placeholder(locales.ReplaceReplacementPlaceholder()).Lines(3, 7).Label(locales.ReplaceReplacementLabel()).Style(s.Width(s.Fill))

				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(14)).Children(func() {
					myui.Checkbox(f.regex, locales.ReplaceUseRegex())
					myui.Checkbox(f.enabled, locales.ReplaceEnabledCheckbox())
					myui.Checkbox(f.title, locales.ReplaceScopeTitleCheckbox())
					myui.Checkbox(f.content, locales.ReplaceScopeContentCheckbox())
				})

				myui.TextInput(f.scope).Placeholder(locales.ReplaceScopePlaceholder()).Label(locales.ReplaceScopeLabel()).Style(s.Width(s.Fill))
				myui.TextInput(f.exclude).Placeholder(locales.ReplaceExcludePlaceholder()).Label(locales.ReplaceExcludeLabel()).Style(s.Width(s.Fill))
				myui.TextInput(f.timeout).Placeholder("3000").Label(locales.ReplaceTimeoutLabel()).Style(s.Width(s.Fill))
			})
		})
		myui.Show(func() bool { return f.err.Get() != "" }, func() {
			myui.Text(f.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton(locales.KitCancel()).Disabled(f.saving).OnClick(func() {
				if !f.saving.Peek() {
					a.replace.formOpen.Set(false)
					a.replace.form = nil
				}
			})
			kit.PlainPrimaryButton(locales.ReplaceSave()).Label(locales.ReplaceSaveLabel()).Disabled(f.saving).OnClick(func() {
				a.saveReplaceForm()
			})
		})
	})
}

func (a *App) replaceDeleteDialog() {
	keyboardDialog(a.replace.deleteOpen, func(panel myui.Element) {
		panel.Label(locales.ReplaceDeleteConfirmLabel()).Style(s.Width(460), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.ReplaceDeleteTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(a.replaceDeleteSummary).Style(s.FontSize(14))
		myui.Text(locales.ReplaceDeleteWarning()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).Disabled(a.replace.deleteBusy).OnClick(func() {
				if !a.replace.deleteBusy.Peek() {
					a.replace.deleteOpen.Set(false)
					a.replace.deleteIDs = nil
				}
			})
			kit.PlainButton(locales.ReplaceConfirmDelete()).Label(locales.ReplaceDeleteConfirmLabel()).Disabled(a.replace.deleteBusy).OnClick(func() {
				a.deleteReplaceRules()
			})
		})
	})
}

func (a *App) replaceDeleteSummary() string {
	ids := a.replace.deleteIDs
	if len(ids) == 1 {
		for _, rule := range a.replace.rules.Peek() {
			if rule.ID == ids[0] {
				return locales.ReplaceDeleteOne(replaceRuleLabel(rule))
			}
		}
	}
	return locales.ReplaceDeleteMany(len(ids))
}

func (a *App) replaceGroupDialog() {
	keyboardDialog(a.replace.groupOpen, func(panel myui.Element) {
		panel.Label(locales.ReplaceGroupDialogTitle()).Style(s.Width(460), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.ReplaceGroupTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(a.replace.groupText).Placeholder(locales.ReplaceGroupInputPlaceholder()).Label(locales.ReplaceGroupInputLabel()).Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).Disabled(a.replace.groupBusy).OnClick(func() {
				if !a.replace.groupBusy.Peek() {
					a.replace.groupOpen.Set(false)
				}
			})
			kit.PlainPrimaryButton(locales.ReplaceApplyGroup()).Disabled(a.replace.groupBusy).OnClick(func() {
				a.applyReplaceRuleGroup()
			})
		})
	})
}

func (a *App) replaceDialogs() {
	a.replaceEditorDialog()
	a.replaceDeleteDialog()
	a.replaceGroupDialog()
	a.replaceImportDialog()
}
