package ui

import (
	"strings"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type txtTocForm struct {
	isNew    bool
	original model.TxtTocRule
	name     *myui.Signal[string]
	rule     *myui.Signal[string]
	example  *myui.Signal[string]
	enabled  *myui.Signal[bool]
	err      *myui.Signal[string]
	saving   *myui.Signal[bool]
}

type txtTocRuleState struct {
	rules      *myui.Signal[[]*model.TxtTocRule]
	status     *myui.Signal[string]
	manageOpen *myui.Signal[bool]
	reveal     *myui.Signal[int64]

	formOpen *myui.Signal[bool]
	form     *txtTocForm

	deleteOpen *myui.Signal[bool]
	deleteID   *myui.Signal[int64]
	deleteName *myui.Signal[string]
	deleteBusy *myui.Signal[bool]

	ruleImportState[model.TxtTocRule]
}

func newTxtTocRuleState() *txtTocRuleState {
	status := myui.NewSignal("")
	return &txtTocRuleState{
		rules:           myui.NewSignalFunc([]*model.TxtTocRule(nil), nil),
		status:          status,
		manageOpen:      myui.NewSignal(false),
		reveal:          myui.NewSignal(int64(0)),
		formOpen:        myui.NewSignal(false),
		deleteOpen:      myui.NewSignal(false),
		deleteID:        myui.NewSignal(int64(0)),
		deleteName:      myui.NewSignal(""),
		deleteBusy:      myui.NewSignal(false),
		ruleImportState: newRuleImportState[model.TxtTocRule](status),
	}
}

func (a *App) initTxtTocRules() {
	a.txtTocRules = newTxtTocRuleState()
	if a.cfg.Store == nil {
		return
	}
	if err := local.EnsureDefaultTxtTocRules(a.cfg.Store); err != nil {
		a.txtTocRules.status.Set(locales.TxtTocInitError(formatError(err)))
		return
	}
	a.reloadTxtTocRules()
}

func (a *App) reloadTxtTocRules() {
	if a.txtTocRules == nil {
		return
	}
	reloadRuleList(a, a.txtTocRules.rules, a.txtTocRules.status, (*store.Store).TxtTocRules, locales.TxtTocLoadError)
}

func (a *App) mutateTxtTocRules(op func(*store.Store) error, after func(error)) {
	a.mutateRuleStore(a.txtTocRules != nil, locales.TxtTocErrNoDB(), a.reloadTxtTocRules, op, after)
}

func (a *App) openTxtTocManage() {
	if a.txtTocRules == nil {
		return
	}
	a.txtTocRules.status.Set("")
	a.reloadTxtTocRules()
	a.txtTocRules.manageOpen.Set(true)
}

func (a *App) closeTxtTocManage() {
	if a.txtTocRules == nil {
		return
	}
	if a.txtTocRules.formOpen.Peek() {
		a.txtTocRules.formOpen.Set(false)
		a.txtTocRules.form = nil
		return
	}
	if a.txtTocRules.importOpen.Peek() {
		a.closeTxtTocImport()
		return
	}
	a.txtTocRules.manageOpen.Set(false)
	if a.settingsPage != nil {
		a.settingsPage.Set(settingsHome)
	}
}

func (a *App) openTxtTocEditor(rule *model.TxtTocRule, isNew bool) {
	if rule == nil {
		rule = model.NewTxtTocRule()
		isNew = true
	}
	original := *rule
	a.txtTocRules.form = &txtTocForm{
		isNew:    isNew,
		original: original,
		name:     myui.NewSignal(original.Name),
		rule:     myui.NewSignal(original.Rule),
		example:  myui.NewSignal(original.Example),
		enabled:  myui.NewSignal(original.Enable),
		err:      myui.NewSignal(""),
		saving:   myui.NewSignal(false),
	}
	a.txtTocRules.formOpen.Set(true)
}

func (a *App) saveTxtTocForm() {
	f := a.txtTocRules.form
	if f == nil || f.saving.Peek() {
		return
	}
	rule := f.original
	rule.Name = strings.TrimSpace(f.name.Peek())
	rule.Rule = f.rule.Peek()
	rule.Example = f.example.Peek()
	rule.Enable = f.enabled.Peek()
	if err := rule.Validate(); err != nil {
		f.err.Set(formatError(err))
		return
	}
	f.err.Set("")
	f.saving.Set(true)
	a.mutateTxtTocRules(func(st *store.Store) error {
		return st.SaveTxtTocRule(&rule)
	}, func(err error) {
		f.saving.Set(false)
		if err != nil {
			f.err.Set(locales.TxtTocSaveError(formatError(err)))
			return
		}
		if a.txtTocRules.form == f {
			a.txtTocRules.formOpen.Set(false)
			a.txtTocRules.form = nil
		}
		if f.isNew {
			a.txtTocRules.reveal.Set(rule.ID)
		}
		msg := locales.TxtTocSaved()
		a.txtTocRules.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) setTxtTocRuleEnabled(id int64, on bool) {
	a.mutateTxtTocRules(func(st *store.Store) error {
		rule, err := st.TxtTocRule(id)
		if err != nil {
			return err
		}
		if rule == nil {
			return store.ErrTxtTocRuleNotFound
		}
		rule.Enable = on
		return st.SaveTxtTocRule(rule)
	}, func(err error) {
		if err != nil {
			msg := locales.TxtTocStatusSaveError(formatError(err))
			a.txtTocRules.status.Set(msg)
			a.Toast(msg, true)
		}
	})
}

func (a *App) moveTxtTocRule(id int64, where string) {
	list := append([]*model.TxtTocRule(nil), a.txtTocRules.rules.Peek()...)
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
	rest := append([]*model.TxtTocRule{}, list[:from]...)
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
	list = append(rest[:target], append([]*model.TxtTocRule{item}, rest[target:]...)...)
	ids := make([]int64, len(list))
	for i, r := range list {
		ids[i] = r.ID
	}
	a.mutateTxtTocRules(func(st *store.Store) error {
		return st.ReorderTxtTocRules(ids)
	}, func(err error) {
		if err != nil {
			msg := locales.TxtTocMoveError(formatError(err))
			a.txtTocRules.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		a.txtTocRules.reveal.Set(id)
	})
}

func (a *App) confirmDeleteTxtTocRule() {
	id := a.txtTocRules.deleteID.Peek()
	name := a.txtTocRules.deleteName.Peek()
	if id == 0 || a.txtTocRules.deleteBusy.Peek() {
		return
	}
	a.txtTocRules.deleteBusy.Set(true)
	a.mutateTxtTocRules(func(st *store.Store) error {
		return st.DeleteTxtTocRules(id)
	}, func(err error) {
		a.txtTocRules.deleteBusy.Set(false)
		a.txtTocRules.deleteOpen.Set(false)
		a.txtTocRules.deleteID.Set(0)
		a.txtTocRules.deleteName.Set("")
		if err != nil {
			msg := locales.TxtTocDeleteError(formatError(err))
			a.txtTocRules.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		msg := locales.TxtTocDeleted(name)
		a.txtTocRules.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) restoreDefaultTxtTocRules() {
	defaults := local.DefaultAndroidTxtTocRules()
	if len(defaults) == 0 {
		a.Toast(locales.TxtTocNoDefaults(), true)
		return
	}
	a.mutateTxtTocRules(func(st *store.Store) error {
		return st.ResetDefaultTxtTocRules(defaults)
	}, func(err error) {
		if err != nil {
			msg := locales.TxtTocRestoreError(formatError(err))
			a.txtTocRules.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		a.Toast(locales.TxtTocRestored(), false)
	})
}

func (a *App) exportTxtTocRules() {
	list := a.txtTocRules.rules.Peek()
	if len(list) == 0 {
		a.Toast(locales.TxtTocNoExport(), true)
		return
	}
	data := []byte(model.TxtTocRulesJSON(list))
	go a.saveExport("txtTocRule.json", data, locales.TxtTocExported(len(list)))
}

func (a *App) copyTxtTocRules() {
	list := a.txtTocRules.rules.Peek()
	if len(list) == 0 {
		a.Toast(locales.TxtTocNoCopy(), true)
		return
	}
	if a.cfg.Clipboard != nil {
		a.cfg.Clipboard(model.TxtTocRulesJSON(list))
		a.Toast(locales.TxtTocCopied(), false)
	}
}
