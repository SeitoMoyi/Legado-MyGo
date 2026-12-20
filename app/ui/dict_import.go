package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type dictImportItem struct {
	rule     *model.DictRule
	state    string
	selected *myui.Signal[bool]
}

func (a *App) openDictImport(text string) {
	st := a.dictRules
	if st == nil {
		return
	}
	a.closeDictImport()
	st.importText.Set(text)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	st.importBusy.Set(false)
	st.importSkipped = 0
	st.importOpen.Set(true)
	if strings.TrimSpace(text) != "" {
		a.parseDictImport()
	}
}

func (a *App) closeDictImport() {
	st := a.dictRules
	if st == nil {
		return
	}
	st.importRun++
	if st.importCancel != nil {
		st.importCancel()
		st.importCancel = nil
	}
	st.importOpen.Set(false)
	st.importBusy.Set(false)
	st.importItems.Set(nil)
}

func (a *App) pickDictImportFile() {
	go func() {
		paths, err := a.cfg.PickFiles(locales.DictPickFileTitle(), []string{"json", "txt"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast(locales.DictPickFileError(err.Error()), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		data, err := os.ReadFile(paths[0])
		if err != nil {
			msg := locales.DictReadFileError(err.Error())
			a.post(func() {
				if a.dictRules != nil {
					a.dictRules.status.Set(msg)
				}
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() { a.openDictImport(string(data)) })
	}()
}

func (a *App) parseDictImport() {
	st := a.dictRules
	if st == nil {
		return
	}
	raw := strings.TrimSpace(st.importText.Peek())
	if raw == "" {
		st.importErr.Set(locales.DictImportEmptyInput())
		return
	}
	st.importRun++
	run := st.importRun
	if st.importCancel != nil {
		st.importCancel()
	}
	ctx, cancel := host.WithTimeout(context.Background(), 20*time.Second)
	st.importCancel = cancel
	st.importBusy.Set(true)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	go func() {
		defer cancel()
		body, err := resolveImportContent(ctx, raw, importKindDictRule)
		var rules []*model.DictRule
		var skipped int
		if err == nil {
			rules, skipped, err = model.ParseDictRules(body)
		}
		var existing []*model.DictRule
		if err == nil && a.cfg.Store != nil {
			existing, err = a.cfg.Store.DictRules()
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		type candidate struct {
			rule     *model.DictRule
			state    string
			selected bool
		}
		byName := make(map[string]*model.DictRule, len(existing))
		for _, r := range existing {
			byName[r.Name] = r
		}
		newCount, updateCount, sameCount := 0, 0, 0
		var candidates []candidate
		for _, r := range rules {
			old := byName[r.Name]
			state, selected := locales.DictStateNew(), true
			switch {
			case old == nil:
				newCount++
			case dictRuleSame(r, old):
				state, selected = locales.DictStateExisting(), false
				sameCount++
			default:
				state = locales.DictStateUpdated()
				updateCount++
			}
			candidates = append(candidates, candidate{r, state, selected})
		}
		a.post(func() {
			if run != st.importRun {
				return
			}
			st.importBusy.Set(false)
			st.importCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				st.importErr.Set(locales.DictParseError(formatError(err)))
				return
			}
			st.importSkipped = skipped
			items := make([]*dictImportItem, 0, len(candidates))
			for _, c := range candidates {
				items = append(items, &dictImportItem{
					rule: c.rule, state: c.state, selected: myui.NewSignal(c.selected),
				})
			}
			st.importItems.Set(items)
			st.importSummary.Set(locales.DictImportSummary(newCount, updateCount, sameCount, skipped))
			if len(items) == 0 {
				msg := locales.DictImportNoValid()
				if skipped > 0 {
					msg += locales.DictImportSkipped(skipped)
				}
				st.importErr.Set(msg)
			}
		})
	}()
}

func dictRuleSame(a, b *model.DictRule) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Name != b.Name || a.URLRule != b.URLRule || a.ShowRule != b.ShowRule || a.Enabled != b.Enabled || a.SortNumber != b.SortNumber {
		return false
	}
	ae, be := "", ""
	if a.Extra != nil {
		ae = jre.JSON(a.Extra)
	}
	if b.Extra != nil {
		be = jre.JSON(b.Extra)
	}
	return ae == be
}

func (a *App) selectedDictImportRules() []*model.DictRule {
	var out []*model.DictRule
	for _, item := range a.dictRules.importItems.Peek() {
		if item.selected.Peek() {
			out = append(out, item.rule)
		}
	}
	return out
}

func (a *App) confirmDictImport() {
	st := a.dictRules
	if st == nil || st.importBusy.Peek() {
		return
	}
	rules := a.selectedDictImportRules()
	if len(rules) == 0 {
		a.Toast(locales.DictImportSelectFirst(), true)
		return
	}
	st.importBusy.Set(true)
	skipped := st.importSkipped
	a.mutateDictRules(func(db *store.Store) error {
		return db.SaveDictRules(rules...)
	}, func(err error) {
		st.importBusy.Set(false)
		if err != nil {
			st.importErr.Set(locales.DictImportError(err.Error()))
			return
		}
		st.importOpen.Set(false)
		st.importItems.Set(nil)
		st.importCancel = nil
		msg := locales.DictImported(len(rules))
		if skipped > 0 {
			msg += locales.DictImportSkippedInline(skipped)
		}
		st.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) dictImportDialog() {
	st := a.dictRules
	if st == nil {
		return
	}
	keyboardDialog(st.importOpen, func(panel myui.Element) {
		panel.Label(locales.DictImportTitle()).Style(s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(locales.DictImportTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextArea(st.importText).Placeholder(locales.DictImportPlaceholder()).Lines(4, 8).Label(locales.DictImportInputLabel()).Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(locales.DictImportPreview()).Disabled(st.importBusy).OnClick(func() { a.parseDictImport() })
			kit.PlainButton(locales.DictImportFromFile()).OnClick(func() { a.pickDictImportFile() })
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).OnClick(func() { a.closeDictImport() })
			kit.PlainPrimaryButton(locales.DictConfirmImport()).Label(locales.DictConfirmImportLabel()).Disabled(func() bool {
				return st.importBusy.Get() || len(a.selectedDictImportRules()) == 0
			}).OnClick(func() { a.confirmDictImport() })
		})
		myui.Show(st.importBusy, func() {
			myui.Text(locales.DictImportBusy()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return st.importErr.Get() != "" }, func() {
			myui.Text(st.importErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return st.importSummary.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(st.importSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return locales.DictSelectedCount(len(a.selectedDictImportRules()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(st.importItems, func(item *dictImportItem) string {
				return fmt.Sprintf("%s:%s", item.rule.Name, item.state)
			}, func(item *dictImportItem, _ myui.ListRow) {
				r := item.rule
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					myui.Checkbox(item.selected, fmt.Sprintf("[%s] %s", item.state, r.Name)).Label(locales.DictImportItemA11y(r.Name))
					myui.Text(r.URLRule).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
