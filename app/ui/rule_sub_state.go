package ui

import (
	"errors"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type ruleSubForm struct {
	isNew    bool
	original model.RuleSub
	segType  *myui.Signal[int] // 0 book source, 1 replace rule, 2 RSS (unsupported)
	name     *myui.Signal[string]
	url      *myui.Signal[string]
	err      *myui.Signal[string]
	saving   *myui.Signal[bool]
}

type ruleSubState struct {
	rules      *myui.Signal[[]*model.RuleSub]
	status     *myui.Signal[string]
	manageOpen *myui.Signal[bool]

	formOpen *myui.Signal[bool]
	form     *ruleSubForm

	deleteOpen *myui.Signal[bool]
	deleteID   *myui.Signal[int64]
	deleteName *myui.Signal[string]
	deleteBusy *myui.Signal[bool]
}

func newRuleSubState() *ruleSubState {
	return &ruleSubState{
		rules:      myui.NewSignalFunc([]*model.RuleSub(nil), nil),
		status:     myui.NewSignal(""),
		manageOpen: myui.NewSignal(false),
		formOpen:   myui.NewSignal(false),
		deleteOpen: myui.NewSignal(false),
		deleteID:   myui.NewSignal(int64(0)),
		deleteName: myui.NewSignal(""),
		deleteBusy: myui.NewSignal(false),
	}
}

func (a *App) initRuleSubs() {
	a.ruleSubs = newRuleSubState()
	a.reloadRuleSubs()
}

func (a *App) reloadRuleSubs() {
	if a.ruleSubs == nil {
		return
	}
	reloadRuleList(a, a.ruleSubs.rules, a.ruleSubs.status, (*store.Store).RuleSubs, locales.RuleSubLoadError)
}

func (a *App) mutateRuleSubs(op func(*store.Store) error, after func(error)) {
	a.mutateRuleStore(a.ruleSubs != nil, locales.RuleSubErrNoDB(), a.reloadRuleSubs, op, after)
}

func (a *App) openRuleSubManage() {
	if a.ruleSubs == nil {
		return
	}
	a.ruleSubs.status.Set("")
	a.reloadRuleSubs()
	a.ruleSubs.manageOpen.Set(true)
}

func (a *App) closeRuleSubManage() {
	st := a.ruleSubs
	if st == nil {
		return
	}
	if st.formOpen.Peek() {
		st.formOpen.Set(false)
		st.form = nil
		return
	}
	if st.deleteOpen.Peek() {
		st.deleteOpen.Set(false)
		return
	}
	st.manageOpen.Set(false)
	if a.settingsPage != nil {
		a.settingsPage.Set(settingsHome)
	}
}

func ruleSubSegToType(seg int) int {
	switch seg {
	case 1:
		return model.RuleSubTypeReplaceRule
	case 2:
		return model.RuleSubTypeRSS
	default:
		return model.RuleSubTypeBookSource
	}
}

func ruleSubTypeToSeg(t int) int {
	switch t {
	case model.RuleSubTypeReplaceRule:
		return 1
	case model.RuleSubTypeRSS:
		return 2
	default:
		return 0
	}
}

func (a *App) openRuleSubEditor(rule *model.RuleSub) {
	isNew := rule == nil
	if rule == nil {
		rule = model.NewRuleSub()
	} else {
		cp := *rule
		rule = &cp
	}
	original := *rule
	a.ruleSubs.form = &ruleSubForm{
		isNew:    isNew,
		original: original,
		segType:  myui.NewSignal(ruleSubTypeToSeg(original.Type)),
		name:     myui.NewSignal(original.Name),
		url:      myui.NewSignal(original.URL),
		err:      myui.NewSignal(""),
		saving:   myui.NewSignal(false),
	}
	a.ruleSubs.formOpen.Set(true)
}

func (a *App) saveRuleSubForm() {
	f := a.ruleSubs.form
	if f == nil || f.saving.Peek() {
		return
	}
	rule := f.original
	rule.Type = ruleSubSegToType(f.segType.Peek())
	rule.Name = strings.TrimSpace(f.name.Peek())
	rule.URL = strings.TrimSpace(f.url.Peek())
	if err := rule.Validate(); err != nil {
		f.err.Set(formatError(err))
		return
	}
	f.err.Set("")
	f.saving.Set(true)
	a.mutateRuleSubs(func(st *store.Store) error {
		if rule.ID == 0 {
			rule.ID = model.NextRuleSubID()
		}
		other, err := st.OtherRuleSubByURL(rule.URL, rule.ID)
		if err != nil {
			return err
		}
		if other != nil {
			return errors.New(locales.RuleSubDuplicateURLError(other.Name))
		}
		if f.isNew {
			maxOrder, err := st.MaxRuleSubOrder()
			if err != nil {
				return err
			}
			rule.CustomOrder = maxOrder + 1
		}
		rule.Update = time.Now().UnixMilli()
		return st.SaveRuleSub(&rule)
	}, func(err error) {
		f.saving.Set(false)
		if err != nil {
			f.err.Set(locales.RuleSubSaveError(formatError(err)))
			return
		}
		if a.ruleSubs.form == f {
			a.ruleSubs.formOpen.Set(false)
			a.ruleSubs.form = nil
		}
		msg := locales.RuleSubSaved()
		a.ruleSubs.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) moveRuleSub(id int64, where string) {
	list := append([]*model.RuleSub(nil), a.ruleSubs.rules.Peek()...)
	from := -1
	for i, r := range list {
		if r != nil && r.ID == id {
			from = i
			break
		}
	}
	if from < 0 {
		return
	}
	item := list[from]
	rest := append([]*model.RuleSub{}, list[:from]...)
	rest = append(rest, list[from+1:]...)
	target := from
	switch where {
	case "top":
		target = 0
	case "bottom":
		target = len(rest)
	case "up":
		if from == 0 {
			return
		}
		target = from - 1
	case "down":
		if from == len(list)-1 {
			return
		}
		target = from + 1
	default:
		return
	}
	if target == from {
		return
	}
	list = append(rest[:target], append([]*model.RuleSub{item}, rest[target:]...)...)
	ids := make([]int64, len(list))
	for i, r := range list {
		ids[i] = r.ID
	}
	a.mutateRuleSubs(func(st *store.Store) error {
		return st.ReorderRuleSubs(ids)
	}, func(err error) {
		if err != nil {
			msg := locales.RuleSubMoveError(formatError(err))
			a.ruleSubs.status.Set(msg)
			a.Toast(msg, true)
		}
	})
}

func (a *App) confirmDeleteRuleSub() {
	st := a.ruleSubs
	id := st.deleteID.Peek()
	name := st.deleteName.Peek()
	if id == 0 || st.deleteBusy.Peek() {
		return
	}
	st.deleteBusy.Set(true)
	a.mutateRuleSubs(func(st *store.Store) error {
		return st.DeleteRuleSubs(id)
	}, func(err error) {
		st.deleteBusy.Set(false)
		st.deleteOpen.Set(false)
		st.deleteID.Set(0)
		st.deleteName.Set("")
		if err != nil {
			msg := locales.RuleSubDeleteError(formatError(err))
			st.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		msg := locales.RuleSubDeleted(name)
		st.status.Set(msg)
		a.Toast(msg, false)
	})
}

// openRuleSub opens a saved subscription in the matching import preview. RSS is
// kept as data but never opened or fetched, matching the no-RSS scope.
func (a *App) openRuleSub(rule *model.RuleSub) {
	if rule == nil {
		return
	}
	switch rule.Type {
	case model.RuleSubTypeBookSource:
		a.openSourceImport(rule.URL)
	case model.RuleSubTypeReplaceRule:
		a.openReplaceImport(rule.URL)
	case model.RuleSubTypeRSS:
		msg := locales.RuleSubRSSUnsupported()
		a.ruleSubs.status.Set(msg)
		a.Toast(msg, true)
	default:
		msg := locales.RuleSubTypeUnsupported(rule.Type)
		a.ruleSubs.status.Set(msg)
		a.Toast(msg, true)
	}
}
