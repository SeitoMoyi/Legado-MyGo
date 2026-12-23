package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func reloadRuleList[T any](a *App, rules *myui.Signal[[]*T], status *myui.Signal[string], load func(*store.Store) ([]*T, error), errMsg func(string) string) {
	if a.cfg.Store == nil {
		return
	}
	list, err := load(a.cfg.Store)
	if err != nil {
		msg := errMsg(formatError(err))
		status.Set(msg)
		a.Toast(msg, true)
		return
	}
	rules.Set(list)
}

func (a *App) mutateRuleStore(ready bool, noDBMsg string, reload func(), op func(*store.Store) error, after func(error)) {
	st := a.cfg.Store
	if st == nil || !ready {
		if after != nil {
			after(fmt.Errorf("%s", noDBMsg))
		}
		return
	}
	go func() {
		err := op(st)
		a.post(func() {
			reload()
			if after != nil {
				after(err)
			}
		})
	}()
}

func ruleFormFooter(err *myui.Signal[string], saving *myui.Signal[bool], saveText, saveLabel string, onSave, onCancel func()) {
	myui.Show(func() bool { return err.Get() != "" }, func() {
		myui.Text(err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
		kit.PlainButton(locales.KitCancel()).OnClick(func() {
			if !saving.Peek() {
				onCancel()
			}
		})
		kit.PlainPrimaryButton(saveText).Label(saveLabel).Disabled(saving).OnClick(onSave)
	})
}

func ruleDeleteDialog(open, busy *myui.Signal[bool], name *myui.Signal[string], title, confirmLabel string, confirmText func(string) string, onDelete, onCancelExtra func()) {
	keyboardDialog(open, func(panel myui.Element) {
		panel.Label(title).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return confirmText(name.Get())
		}).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				open.Set(false)
				onCancelExtra()
			})
			kit.PlainPrimaryButton(locales.ActionDelete()).Label(confirmLabel).Disabled(busy).OnClick(onDelete)
		})
	})
}
