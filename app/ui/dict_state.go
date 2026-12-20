package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

const (
	dictSeededKey     = "dictRulesSeeded"
	dictSearchTimeout = 30 * time.Second
)

type dictForm struct {
	isNew    bool
	original model.DictRule
	name     *myui.Signal[string]
	urlRule  *myui.Signal[string]
	showRule *myui.Signal[string]
	enabled  *myui.Signal[bool]
	err      *myui.Signal[string]
	saving   *myui.Signal[bool]
}

type dictState struct {
	rules      *myui.Signal[[]*model.DictRule]
	status     *myui.Signal[string]
	manageOpen *myui.Signal[bool]

	formOpen *myui.Signal[bool]
	form     *dictForm

	deleteOpen *myui.Signal[bool]
	deleteName *myui.Signal[string]
	deleteBusy *myui.Signal[bool]

	importOpen    *myui.Signal[bool]
	importText    *myui.Signal[string]
	importErr     *myui.Signal[string]
	importBusy    *myui.Signal[bool]
	importItems   *myui.Signal[[]*dictImportItem]
	importSummary *myui.Signal[string]
	importRun     uint64
	importCancel  context.CancelFunc
	importSkipped int

	dialogOpen    *myui.Signal[bool]
	word          *myui.Signal[string]
	dialogRules   *myui.Signal[[]*model.DictRule]
	dialogTab     *myui.Signal[int]
	dialogLoading *myui.Signal[bool]
	dialogBusy    *myui.Signal[bool]
	dialogErr     *myui.Signal[string]
	dialogResult  *myui.Signal[string]
	dialogRun     uint64
	dialogCancel  context.CancelFunc
}

func newDictState() *dictState {
	return &dictState{
		rules:         myui.NewSignalFunc([]*model.DictRule(nil), nil),
		status:        myui.NewSignal(""),
		manageOpen:    myui.NewSignal(false),
		formOpen:      myui.NewSignal(false),
		deleteOpen:    myui.NewSignal(false),
		deleteName:    myui.NewSignal(""),
		deleteBusy:    myui.NewSignal(false),
		importOpen:    myui.NewSignal(false),
		importText:    myui.NewSignal(""),
		importErr:     myui.NewSignal(""),
		importBusy:    myui.NewSignal(false),
		importItems:   myui.NewSignalFunc([]*dictImportItem(nil), nil),
		importSummary: myui.NewSignal(""),
		dialogOpen:    myui.NewSignal(false),
		word:          myui.NewSignal(""),
		dialogRules:   myui.NewSignalFunc([]*model.DictRule(nil), nil),
		dialogTab:     myui.NewSignal(0),
		dialogLoading: myui.NewSignal(false),
		dialogBusy:    myui.NewSignal(false),
		dialogErr:     myui.NewSignal(""),
		dialogResult:  myui.NewSignal(""),
	}
}

// seedDictRulesOnce imports Android's default dictionary rules on first run.
// The setting remembers it even if the user later deletes them all.
func (a *App) seedDictRulesOnce() {
	if a.cfg.Store == nil {
		return
	}
	if _, ok, err := a.cfg.Store.Setting(dictSeededKey); err == nil && ok {
		return
	}
	if err := a.cfg.Store.ImportDefaultDictRules(); err != nil {
		msg := "导入默认字典规则失败：" + err.Error()
		a.dictRules.status.Set(msg)
		a.Toast(msg, true)
		return
	}
	_ = a.cfg.Store.SetSetting(dictSeededKey, "1")
}

func (a *App) reloadDictRules() {
	if a.dictRules == nil || a.cfg.Store == nil {
		return
	}
	list, err := a.cfg.Store.DictRules()
	if err != nil {
		msg := "读取字典规则失败：" + err.Error()
		a.dictRules.status.Set(msg)
		a.Toast(msg, true)
		return
	}
	a.dictRules.rules.Set(list)
}

// mutateDictRules writes off the UI goroutine and publishes the reloaded list.
func (a *App) mutateDictRules(op func(*store.Store) error, after func(error)) {
	st := a.cfg.Store
	if st == nil || a.dictRules == nil {
		if after != nil {
			after(fmt.Errorf("数据库未初始化"))
		}
		return
	}
	go func() {
		err := op(st)
		a.post(func() {
			a.reloadDictRules()
			if after != nil {
				after(err)
			}
		})
	}()
}

func (a *App) openDictManage() {
	if a.dictRules == nil {
		return
	}
	a.dictRules.status.Set("")
	a.reloadDictRules()
	a.dictRules.manageOpen.Set(true)
}

func (a *App) closeDictManage() {
	if a.dictRules == nil {
		return
	}
	if a.dictRules.formOpen.Peek() {
		a.dictRules.formOpen.Set(false)
		a.dictRules.form = nil
		return
	}
	if a.dictRules.importOpen.Peek() {
		a.closeDictImport()
		return
	}
	a.dictRules.manageOpen.Set(false)
}

func (a *App) openDictEditor(rule *model.DictRule, isNew bool) {
	if rule == nil {
		rule = &model.DictRule{Enabled: true}
		isNew = true
	}
	original := *rule
	a.dictRules.form = &dictForm{
		isNew:    isNew,
		original: original,
		name:     myui.NewSignal(original.Name),
		urlRule:  myui.NewSignal(original.URLRule),
		showRule: myui.NewSignal(original.ShowRule),
		enabled:  myui.NewSignal(original.Enabled),
		err:      myui.NewSignal(""),
		saving:   myui.NewSignal(false),
	}
	a.dictRules.formOpen.Set(true)
}

func (a *App) saveDictForm() {
	f := a.dictRules.form
	if f == nil || f.saving.Peek() {
		return
	}
	rule := f.original
	rule.Name = strings.TrimSpace(f.name.Peek())
	rule.URLRule = strings.TrimSpace(f.urlRule.Peek())
	rule.ShowRule = f.showRule.Peek()
	rule.Enabled = f.enabled.Peek()
	if err := rule.Validate(); err != nil {
		f.err.Set(err.Error())
		return
	}
	f.err.Set("")
	f.saving.Set(true)
	renamed := !f.isNew && f.original.Name != "" && f.original.Name != rule.Name
	a.mutateDictRules(func(st *store.Store) error {
		if renamed {
			return st.ReplaceDictRule(f.original.Name, &rule)
		}
		return st.SaveDictRules(&rule)
	}, func(err error) {
		f.saving.Set(false)
		if err != nil {
			f.err.Set("保存字典规则失败：" + err.Error())
			return
		}
		if a.dictRules.form == f {
			a.dictRules.formOpen.Set(false)
			a.dictRules.form = nil
		}
		msg := "已保存字典规则"
		a.dictRules.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) setDictRuleEnabled(name string, on bool) {
	a.mutateDictRules(func(st *store.Store) error {
		rule, err := st.DictRule(name)
		if err != nil {
			return err
		}
		if rule == nil {
			return fmt.Errorf("字典规则不存在")
		}
		rule.Enabled = on
		return st.SaveDictRules(rule)
	}, func(err error) {
		if err != nil {
			a.dictRules.status.Set("保存字典规则状态失败：" + err.Error())
			a.Toast("保存字典规则状态失败："+err.Error(), true)
		}
	})
}

// moveDictRule moves a rule in the displayed order.
func (a *App) moveDictRule(name, where string) {
	list := append([]*model.DictRule(nil), a.dictRules.rules.Peek()...)
	from := -1
	for i, r := range list {
		if r.Name == name {
			from = i
			break
		}
	}
	if from < 0 {
		return
	}
	item := list[from]
	list = append(list[:from], list[from+1:]...)
	target := from
	switch where {
	case "top":
		target = 0
	case "bottom":
		target = len(list)
	case "up":
		if from == 0 {
			return
		}
		target = from - 1
	case "down":
		if from >= len(list) {
			return
		}
		target = from + 1
	default:
		return
	}
	list = append(list[:target], append([]*model.DictRule{item}, list[target:]...)...)
	names := make([]string, len(list))
	for i, r := range list {
		names[i] = r.Name
	}
	a.mutateDictRules(func(st *store.Store) error {
		return st.ReorderDictRules(names)
	}, func(err error) {
		if err != nil {
			a.dictRules.status.Set("调整字典顺序失败：" + err.Error())
			a.Toast("调整字典顺序失败："+err.Error(), true)
		}
	})
}

func (a *App) confirmDeleteDictRule() {
	name := a.dictRules.deleteName.Peek()
	if name == "" || a.dictRules.deleteBusy.Peek() {
		return
	}
	a.dictRules.deleteBusy.Set(true)
	a.mutateDictRules(func(st *store.Store) error {
		return st.DeleteDictRules(name)
	}, func(err error) {
		a.dictRules.deleteBusy.Set(false)
		a.dictRules.deleteOpen.Set(false)
		a.dictRules.deleteName.Set("")
		if err != nil {
			msg := "删除字典规则失败：" + err.Error()
			a.dictRules.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		msg := fmt.Sprintf("已删除字典规则「%s」", name)
		a.dictRules.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) restoreDefaultDictRules() {
	a.mutateDictRules(func(st *store.Store) error {
		return st.ImportDefaultDictRules()
	}, func(err error) {
		if err != nil {
			msg := "恢复默认字典规则失败：" + err.Error()
			a.dictRules.status.Set(msg)
			a.Toast(msg, true)
			return
		}
		a.Toast("已恢复默认字典规则", false)
	})
}

func (a *App) exportDictRules() {
	list := a.dictRules.rules.Peek()
	if len(list) == 0 {
		a.Toast("没有可导出的字典规则", true)
		return
	}
	path, err := a.cfg.SaveFile("exportDictRule.json", []byte(model.DictRulesJSON(list)))
	if err != nil {
		a.Toast("导出字典规则失败："+err.Error(), true)
		return
	}
	if path != "" {
		a.Toast("已导出到："+path, false)
	}
}

func (a *App) copyDictRules() {
	list := a.dictRules.rules.Peek()
	if len(list) == 0 {
		a.Toast("没有可复制的字典规则", true)
		return
	}
	if a.cfg.Clipboard != nil {
		a.cfg.Clipboard(model.DictRulesJSON(list))
		a.Toast("已复制字典规则到剪贴板", false)
	}
}

// openDictDialog shows the dictionary for word. Enabled rules load first and
// the first tab starts searching as soon as the dialog is shown.
func (a *App) openDictDialog(word string) {
	if a.dictRules == nil {
		return
	}
	word = strings.TrimSpace(word)
	if word == "" {
		a.Toast("请先选择或输入要查询的词语", true)
		return
	}
	st := a.dictRules
	st.cancelDictSearch()
	st.dialogRun++
	run := st.dialogRun
	st.word.Set(word)
	st.dialogTab.Set(0)
	st.dialogRules.Set(nil)
	st.dialogLoading.Set(false)
	st.dialogBusy.Set(true)
	st.dialogErr.Set("")
	st.dialogResult.Set("")
	st.dialogOpen.Set(true)
	go func() {
		var list []*model.DictRule
		var err error
		if a.cfg.Store != nil {
			list, err = a.cfg.Store.EnabledDictRules()
		} else {
			err = fmt.Errorf("数据库未初始化")
		}
		a.post(func() {
			if run != st.dialogRun {
				return
			}
			st.dialogBusy.Set(false)
			if err != nil {
				st.dialogErr.Set("读取字典规则失败：" + err.Error())
				return
			}
			st.dialogRules.Set(list)
			if len(list) == 0 {
				st.dialogErr.Set("没有启用的字典规则，请先在设置的字典规则中启用")
				return
			}
			a.loadDictTab(0)
		})
	}()
}

func (a *App) closeDictDialog() {
	if a.dictRules == nil {
		return
	}
	st := a.dictRules
	st.dialogRun++
	st.cancelDictSearch()
	st.dialogOpen.Set(false)
	st.dialogLoading.Set(false)
	st.dialogBusy.Set(false)
}

func (st *dictState) cancelDictSearch() {
	if st.dialogCancel != nil {
		st.dialogCancel()
		st.dialogCancel = nil
	}
}

func (a *App) loadDictTab(idx int) {
	st := a.dictRules
	rules := st.dialogRules.Peek()
	if idx < 0 || idx >= len(rules) {
		return
	}
	word := strings.TrimSpace(st.word.Peek())
	st.dialogRun++
	run := st.dialogRun
	st.cancelDictSearch()
	st.dialogTab.Set(idx)
	st.dialogResult.Set("")
	st.dialogErr.Set("")
	if word == "" {
		st.dialogLoading.Set(false)
		st.dialogErr.Set("请输入要查询的词语")
		return
	}
	rule := *rules[idx]
	st.dialogLoading.Set(true)
	ctx, cancel := host.WithTimeout(context.Background(), dictSearchTimeout)
	st.dialogCancel = cancel
	engine := a.cfg.Engine
	go func() {
		defer cancel()
		var result string
		var err error
		if engine == nil {
			err = errors.New("引擎未就绪")
		} else {
			result, err = engine.DictSearch(ctx, &rule, word)
		}
		a.post(func() {
			if run != st.dialogRun {
				return
			}
			st.dialogLoading.Set(false)
			st.dialogCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				st.dialogErr.Set("查询失败：" + formatError(err))
				return
			}
			st.dialogResult.Set(result)
		})
	}()
}
