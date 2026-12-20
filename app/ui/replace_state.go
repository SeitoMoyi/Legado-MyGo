package ui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

const (
	replaceFilterAll      = "all"
	replaceFilterEnabled  = "enabled"
	replaceFilterDisabled = "disabled"
	replaceFilterNoGroup  = "no-group"
	replaceFilterGroupPre = "group:"
)

type replaceState struct {
	app *App

	manageOpen    *myui.Signal[bool]
	rules         *myui.Signal[[]*model.ReplaceRule]
	search        *myui.Signal[string]
	filter        *myui.Signal[string]
	status        *myui.Signal[string]
	checks        map[int64]*myui.Signal[bool]
	selectedCount *myui.Signal[int]

	formOpen *myui.Signal[bool]
	form     *replaceForm

	deleteOpen *myui.Signal[bool]
	deleteIDs  []int64
	deleteBusy *myui.Signal[bool]

	groupOpen *myui.Signal[bool]
	groupText *myui.Signal[string]
	groupBusy *myui.Signal[bool]

	importOpen    *myui.Signal[bool]
	importText    *myui.Signal[string]
	importErr     *myui.Signal[string]
	importBusy    *myui.Signal[bool]
	importItems   *myui.Signal[[]*replaceImportItem]
	importSummary *myui.Signal[string]
	importRun     uint64
	importCancel  context.CancelFunc
	importSkipped int
}

type replaceForm struct {
	isNew    bool
	original model.ReplaceRule
	name     *myui.Signal[string]
	group    *myui.Signal[string]
	pattern  *myui.Signal[string]
	replace  *myui.Signal[string]
	scope    *myui.Signal[string]
	exclude  *myui.Signal[string]
	timeout  *myui.Signal[string]
	title    *myui.Signal[bool]
	content  *myui.Signal[bool]
	enabled  *myui.Signal[bool]
	regex    *myui.Signal[bool]
	err      *myui.Signal[string]
	saving   *myui.Signal[bool]
}

type replaceImportItem struct {
	rule     *model.ReplaceRule
	state    string
	selected *myui.Signal[bool]
}

func newReplaceState(a *App) *replaceState {
	return &replaceState{
		app:           a,
		manageOpen:    myui.NewSignal(false),
		rules:         myui.NewSignalFunc([]*model.ReplaceRule(nil), nil),
		search:        myui.NewSignal(""),
		filter:        myui.NewSignal(replaceFilterAll),
		status:        myui.NewSignal(""),
		checks:        map[int64]*myui.Signal[bool]{},
		selectedCount: myui.NewSignal(0),
		formOpen:      myui.NewSignal(false),
		deleteOpen:    myui.NewSignal(false),
		deleteBusy:    myui.NewSignal(false),
		groupOpen:     myui.NewSignal(false),
		groupText:     myui.NewSignal(""),
		groupBusy:     myui.NewSignal(false),
		importOpen:    myui.NewSignal(false),
		importText:    myui.NewSignal(""),
		importErr:     myui.NewSignal(""),
		importBusy:    myui.NewSignal(false),
		importItems:   myui.NewSignalFunc([]*replaceImportItem(nil), nil),
		importSummary: myui.NewSignal(""),
	}
}

func (a *App) reloadReplaceRules() {
	if a.cfg.Store == nil {
		return
	}
	list, err := a.cfg.Store.ReplaceRules()
	if err != nil {
		msg := "读取替换规则失败：" + err.Error()
		a.replace.status.Set(msg)
		a.Toast(msg, true)
		return
	}
	a.replace.rules.Set(list)
	a.replace.syncChecks(list)
}

func (r *replaceState) syncChecks(list []*model.ReplaceRule) {
	live := make(map[int64]bool, len(list))
	for _, rule := range list {
		if rule == nil {
			continue
		}
		live[rule.ID] = true
		if _, ok := r.checks[rule.ID]; !ok {
			r.checks[rule.ID] = myui.NewSignal(false)
		}
	}
	for id := range r.checks {
		if !live[id] {
			delete(r.checks, id)
		}
	}
	r.updateSelectedCount()
}

func (r *replaceState) check(id int64) *myui.Signal[bool] {
	s := r.checks[id]
	if s == nil {
		s = myui.NewSignal(false)
		r.checks[id] = s
	}
	return s
}

func (r *replaceState) updateSelectedCount() {
	n := 0
	for _, rule := range r.rules.Peek() {
		if s := r.checks[rule.ID]; s != nil && s.Peek() {
			n++
		}
	}
	r.selectedCount.Set(n)
}

func (r *replaceState) selectedIDs() []int64 {
	ids := make([]int64, 0)
	for _, rule := range r.rules.Peek() {
		if s := r.checks[rule.ID]; s != nil && s.Peek() {
			ids = append(ids, rule.ID)
		}
	}
	return ids
}

func (r *replaceState) selectedRules() []*model.ReplaceRule {
	out := make([]*model.ReplaceRule, 0)
	for _, rule := range r.rules.Peek() {
		if s := r.checks[rule.ID]; s != nil && s.Peek() {
			out = append(out, rule)
		}
	}
	return out
}

func (r *replaceState) clearSelection(ids ...int64) {
	for _, id := range ids {
		if s := r.checks[id]; s != nil {
			s.Set(false)
		}
	}
	r.updateSelectedCount()
}

// mutateReplaceRules writes off the UI goroutine and publishes the new list.
func (a *App) mutateReplaceRules(op func(*store.Store) error, after func(error)) {
	st := a.cfg.Store
	if st == nil {
		if after != nil {
			after(fmt.Errorf("数据库未初始化"))
		}
		return
	}
	go func() {
		err := op(st)
		var list []*model.ReplaceRule
		if err == nil {
			list, err = st.ReplaceRules()
		}
		a.post(func() {
			if err == nil {
				a.replace.rules.Set(list)
				a.replace.syncChecks(list)
			}
			if after != nil {
				after(err)
			}
			if err == nil {
				a.replaceRulesMutated()
			}
		})
	}()
}

func (a *App) replaceRulesMutated() {
	a.reader.content.rulesChanged()
	a.refreshDetailTitles()
}

func (a *App) openReplaceManage() {
	a.replace.closeDialogs()
	a.replace.status.Set("")
	a.reloadReplaceRules()
	a.replace.manageOpen.Set(true)
}

func (a *App) closeReplaceManage() {
	if !a.replace.closeDialogs() {
		a.replace.manageOpen.Set(false)
		if a.settingsPage != nil {
			a.settingsPage.Set(settingsHome)
		}
	}
}

func (r *replaceState) closeDialogs() bool {
	switch {
	case r.formOpen.Peek():
		if r.form != nil && r.form.saving.Peek() {
			return true
		}
		r.formOpen.Set(false)
		r.form = nil
		return true
	case r.deleteOpen.Peek():
		if r.deleteBusy.Peek() {
			return true
		}
		r.deleteOpen.Set(false)
		r.deleteIDs = nil
		return true
	case r.groupOpen.Peek():
		if r.groupBusy.Peek() {
			return true
		}
		r.groupOpen.Set(false)
		return true
	case r.importOpen.Peek():
		r.importRun++
		if r.importCancel != nil {
			r.importCancel()
			r.importCancel = nil
		}
		r.importOpen.Set(false)
		r.importBusy.Set(false)
		r.importItems.Set(nil)
		return true
	}
	return false
}

func (r *replaceState) openDelete(ids []int64) {
	if len(ids) == 0 {
		return
	}
	r.deleteIDs = append([]int64(nil), ids...)
	r.deleteOpen.Set(true)
}

func (a *App) deleteReplaceRules() {
	ids := append([]int64(nil), a.replace.deleteIDs...)
	if len(ids) == 0 {
		a.replace.deleteOpen.Set(false)
		return
	}
	a.replace.deleteBusy.Set(true)
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.DeleteReplaceRules(ids...)
	}, func(err error) {
		a.replace.deleteBusy.Set(false)
		if err != nil {
			msg := "删除替换规则失败：" + err.Error()
			a.replace.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		a.replace.clearSelection(ids...)
		a.replace.deleteOpen.Set(false)
		a.replace.deleteIDs = nil
		msg := fmt.Sprintf("已删除 %d 条替换规则", len(ids))
		a.replace.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) setReplaceRulesEnabled(ids []int64, on bool) {
	if len(ids) == 0 {
		return
	}
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.SetReplaceRulesEnabled(ids, on)
	}, func(err error) {
		if err != nil {
			msg := "保存替换规则状态失败：" + err.Error()
			a.replace.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		action := "停用"
		if on {
			action = "启用"
		}
		a.replace.status.Set(fmt.Sprintf("已%s %d 条替换规则", action, len(ids)))
	})
}

func (a *App) moveReplaceRule(id int64, how string) {
	list := a.replace.rules.Peek()
	ids := make([]int64, 0, len(list))
	from := -1
	for i, rule := range list {
		ids = append(ids, rule.ID)
		if rule.ID == id {
			from = i
		}
	}
	if from < 0 {
		return
	}
	to := from
	switch how {
	case "up":
		to--
	case "down":
		to++
	case "top":
		to = 0
	case "bottom":
		to = len(ids) - 1
	}
	if to < 0 || to >= len(ids) || to == from {
		return
	}
	ids = slices.Delete(ids, from, from+1)
	ids = slices.Insert(ids, to, id)
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.ReorderReplaceRules(ids)
	}, func(err error) {
		if err != nil {
			msg := "调整替换规则顺序失败：" + err.Error()
			a.replace.status.Set(msg)
			a.Toast(msg, true)
		}
	})
}

func (a *App) applyReplaceRuleGroup() {
	ids := a.replace.selectedIDs()
	if len(ids) == 0 {
		a.replace.groupOpen.Set(false)
		return
	}
	chosen := strings.TrimSpace(a.replace.groupText.Peek())
	byID := make(map[int64]*model.ReplaceRule, len(a.replace.rules.Peek()))
	for _, rule := range a.replace.rules.Peek() {
		byID[rule.ID] = rule
	}
	updated := make([]*model.ReplaceRule, 0, len(ids))
	for _, id := range ids {
		if rule := byID[id]; rule != nil {
			cp := *rule
			cp.Group = chosen
			updated = append(updated, &cp)
		}
	}
	a.replace.groupBusy.Set(true)
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.SaveReplaceRules(updated...)
	}, func(err error) {
		a.replace.groupBusy.Set(false)
		if err != nil {
			msg := "设置替换规则分组失败：" + err.Error()
			a.replace.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		a.replace.groupOpen.Set(false)
		msg := fmt.Sprintf("已更新 %d 条替换规则的分组", len(updated))
		a.replace.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) exportReplaceRules(rules []*model.ReplaceRule) {
	if len(rules) == 0 {
		a.Toast("请先选择要导出的替换规则", true)
		return
	}
	raw := model.ReplaceRulesJSON(rules)
	go func() {
		path, err := a.cfg.SaveFile("exportReplaceRule.json", []byte(raw))
		a.post(func() {
			msg := fmt.Sprintf("已导出 %d 条替换规则", len(rules))
			switch {
			case err != nil:
				msg = "导出替换规则失败：" + err.Error()
			case path == "":
				a.replace.status.Set("已取消导出")
				return
			}
			a.replace.status.Set(msg)
			a.Toast(msg, err != nil)
		})
	}()
}

func (a *App) copyReplaceRules(rules []*model.ReplaceRule) {
	if len(rules) == 0 || a.cfg.Clipboard == nil {
		return
	}
	a.cfg.Clipboard(model.ReplaceRulesJSON(rules))
	msg := fmt.Sprintf("已复制 %d 条替换规则的 JSON", len(rules))
	a.replace.status.Set(msg)
	a.Toast(msg, false)
}

func replaceRuleLabel(rule *model.ReplaceRule) string {
	if rule == nil {
		return ""
	}
	if strings.TrimSpace(rule.Name) != "" {
		return rule.Name
	}
	if strings.TrimSpace(rule.Pattern) != "" {
		return rule.Pattern
	}
	return fmt.Sprintf("%d", rule.ID)
}

func replaceRuleGroupNames(rules []*model.ReplaceRule) []string {
	seen := map[string]bool{}
	for _, rule := range rules {
		for _, group := range model.SplitSourceGroups(rule.Group) {
			seen[group] = true
		}
	}
	out := make([]string, 0, len(seen))
	for group := range seen {
		out = append(out, group)
	}
	sort.Strings(out)
	return out
}

func replaceRuleIsUngrouped(rule *model.ReplaceRule) bool {
	group := strings.TrimSpace(rule.Group)
	return group == "" || strings.Contains(group, "未分组")
}
