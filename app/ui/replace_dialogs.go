package ui

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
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
			f.err.Set("超时时间必须是整数（毫秒）")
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
		f.err.Set(err.Error())
		return
	}
	f.err.Set("")
	f.saving.Set(true)
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.SaveReplaceRules(&rule)
	}, func(err error) {
		f.saving.Set(false)
		if err != nil {
			f.err.Set("保存替换规则失败：" + err.Error())
			return
		}
		if a.replace.form == f {
			a.replace.formOpen.Set(false)
			a.replace.form = nil
		}
		msg := "已保存替换规则"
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
		heading := "编辑替换规则"
		if f.isNew {
			heading = "新建替换规则"
		}
		panel.Label(heading).Style(s.Width(620), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(530), s.Grow(1)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
				myui.TextInput(f.name).Placeholder("规则名称").Label("规则名称").Style(s.Width(s.Fill))
				myui.TextInput(f.group).Placeholder("分组（可不填）").Label("规则分组").Style(s.Width(s.Fill))
				myui.TextArea(f.pattern).Placeholder("要查找的文字或正则表达式").Lines(3, 7).Label("替换内容").Style(s.Width(s.Fill))
				myui.TextArea(f.replace).Placeholder("替换后的文字；正则中可使用 $1，@js: 可按匹配执行脚本").Lines(3, 7).Label("替换为").Style(s.Width(s.Fill))

				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(14)).Children(func() {
					myui.Checkbox(f.regex, "使用正则表达式")
					myui.Checkbox(f.enabled, "启用规则")
					myui.Checkbox(f.title, "作用于标题")
					myui.Checkbox(f.content, "作用于正文")
				})

				myui.TextInput(f.scope).Placeholder("书名或书源网址，包含任一项时生效；留空为全部").Label("作用范围").Style(s.Width(s.Fill))
				myui.TextInput(f.exclude).Placeholder("书名或书源网址，包含任一项时排除").Label("排除范围").Style(s.Width(s.Fill))
				myui.TextInput(f.timeout).Placeholder("3000").Label("超时时间（毫秒）").Style(s.Width(s.Fill))
			})
		})
		myui.Show(func() bool { return f.err.Get() != "" }, func() {
			myui.Text(f.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton("取消").Disabled(f.saving).OnClick(func() {
				if !f.saving.Peek() {
					a.replace.formOpen.Set(false)
					a.replace.form = nil
				}
			})
			kit.PlainPrimaryButton("保存").Label("保存替换规则").Disabled(f.saving).OnClick(func() {
				a.saveReplaceForm()
			})
		})
	})
}

func (a *App) replaceDeleteDialog() {
	keyboardDialog(a.replace.deleteOpen, func(panel myui.Element) {
		panel.Label("确认删除替换规则").Style(s.Width(460), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("删除替换规则").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(a.replaceDeleteSummary).Style(s.FontSize(14))
		myui.Text("删除后无法恢复。").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton("取消").Disabled(a.replace.deleteBusy).OnClick(func() {
				if !a.replace.deleteBusy.Peek() {
					a.replace.deleteOpen.Set(false)
					a.replace.deleteIDs = nil
				}
			})
			kit.PlainButton("确认删除").Label("确认删除替换规则").Disabled(a.replace.deleteBusy).OnClick(func() {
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
				return fmt.Sprintf("确定删除替换规则「%s」吗？", replaceRuleLabel(rule))
			}
		}
	}
	return fmt.Sprintf("确定删除选中的 %d 条替换规则吗？", len(ids))
}

func (a *App) replaceGroupDialog() {
	keyboardDialog(a.replace.groupOpen, func(panel myui.Element) {
		panel.Label("设置替换规则分组").Style(s.Width(460), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("设置分组").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(a.replace.groupText).Placeholder("留空可清除分组").Label("替换规则分组").Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton("取消").Disabled(a.replace.groupBusy).OnClick(func() {
				if !a.replace.groupBusy.Peek() {
					a.replace.groupOpen.Set(false)
				}
			})
			kit.PlainPrimaryButton("应用分组").Disabled(a.replace.groupBusy).OnClick(func() {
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
