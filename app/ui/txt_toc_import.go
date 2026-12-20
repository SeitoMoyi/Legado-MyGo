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

type txtTocImportItem struct {
	rule     *model.TxtTocRule
	state    string
	selected *myui.Signal[bool]
}

func (a *App) openTxtTocImport(text string) {
	st := a.txtTocRules
	if st == nil {
		return
	}
	a.closeTxtTocImport()
	st.importText.Set(text)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	st.importBusy.Set(false)
	st.importSkipped = 0
	st.importOpen.Set(true)
	if strings.TrimSpace(text) != "" {
		a.parseTxtTocImport()
	}
}

func (a *App) closeTxtTocImport() {
	st := a.txtTocRules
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

func (a *App) pickTxtTocImportFile() {
	go func() {
		paths, err := a.cfg.PickFiles(locales.TxtTocPickFileTitle(), []string{"json", "txt"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast(locales.TxtTocPickFileError(err.Error()), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		data, err := os.ReadFile(paths[0])
		if err != nil {
			msg := locales.TxtTocReadFileError(err.Error())
			a.post(func() {
				if a.txtTocRules != nil {
					a.txtTocRules.status.Set(msg)
				}
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() { a.openTxtTocImport(string(data)) })
	}()
}

func (a *App) parseTxtTocImport() {
	st := a.txtTocRules
	if st == nil {
		return
	}
	raw := strings.TrimSpace(st.importText.Peek())
	if raw == "" {
		st.importErr.Set(locales.TxtTocImportEmptyInput())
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
		body, err := resolveImportContent(ctx, raw, importKindTextTocRule)
		var rules []*model.TxtTocRule
		var skipped int
		if err == nil {
			rules, skipped, err = model.ParseTxtTocRules([]byte(body))
		}
		var existing []*model.TxtTocRule
		if err == nil && a.cfg.Store != nil {
			existing, err = a.cfg.Store.TxtTocRules()
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		type candidate struct {
			rule     *model.TxtTocRule
			state    string
			selected bool
		}
		byID := make(map[int64]*model.TxtTocRule, len(existing))
		for _, r := range existing {
			byID[r.ID] = r
		}
		newCount, updateCount, sameCount := 0, 0, 0
		var candidates []candidate
		for _, r := range rules {
			old := byID[r.ID]
			state, selected := locales.TxtTocStateNew(), true
			switch {
			case old == nil:
				newCount++
			case txtTocRuleSame(r, old):
				state, selected = locales.TxtTocStateExisting(), false
				sameCount++
			default:
				state = locales.TxtTocStateUpdated()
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
				st.importErr.Set(locales.TxtTocParseError(formatError(err)))
				return
			}
			st.importSkipped = skipped
			items := make([]*txtTocImportItem, 0, len(candidates))
			for _, c := range candidates {
				items = append(items, &txtTocImportItem{
					rule: c.rule, state: c.state, selected: myui.NewSignal(c.selected),
				})
			}
			st.importItems.Set(items)
			st.importSummary.Set(locales.TxtTocImportSummary(newCount, updateCount, sameCount, skipped))
			if len(items) == 0 {
				msg := locales.TxtTocImportNoValid()
				if skipped > 0 {
					msg += locales.TxtTocImportSkipped(skipped)
				}
				st.importErr.Set(msg)
			}
		})
	}()
}

func txtTocRuleSame(a, b *model.TxtTocRule) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.ID != b.ID || a.Name != b.Name || a.Rule != b.Rule || a.Example != b.Example ||
		a.SerialNumber != b.SerialNumber || a.Enable != b.Enable {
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

func (a *App) selectedTxtTocImportRules() []*model.TxtTocRule {
	var out []*model.TxtTocRule
	for _, item := range a.txtTocRules.importItems.Peek() {
		if item.selected.Peek() {
			out = append(out, item.rule)
		}
	}
	return out
}

func (a *App) confirmTxtTocImport() {
	st := a.txtTocRules
	if st == nil || st.importBusy.Peek() {
		return
	}
	rules := a.selectedTxtTocImportRules()
	if len(rules) == 0 {
		a.Toast(locales.TxtTocImportSelectFirst(), true)
		return
	}
	st.importBusy.Set(true)
	skipped := st.importSkipped
	a.mutateTxtTocRules(func(db *store.Store) error {
		return db.SaveTxtTocRules(rules...)
	}, func(err error) {
		st.importBusy.Set(false)
		if err != nil {
			st.importErr.Set(locales.TxtTocImportError(err.Error()))
			return
		}
		st.importOpen.Set(false)
		st.importItems.Set(nil)
		st.importCancel = nil
		msg := locales.TxtTocImported(len(rules))
		if skipped > 0 {
			msg += locales.TxtTocImportSkippedInline(skipped)
		}
		st.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) txtTocImportDialog() {
	st := a.txtTocRules
	if st == nil {
		return
	}
	keyboardDialog(st.importOpen, func(panel myui.Element) {
		panel.Label(locales.TxtTocImportTitle()).Style(s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(locales.TxtTocImportTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextArea(st.importText).Placeholder(locales.TxtTocImportPlaceholder()).Lines(4, 8).Label(locales.TxtTocImportInputLabel()).Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(locales.TxtTocImportPreview()).Disabled(st.importBusy).OnClick(func() { a.parseTxtTocImport() })
			kit.PlainButton(locales.TxtTocImportFromFile()).Label(locales.TxtTocImportFromFileLabel()).OnClick(func() { a.pickTxtTocImportFile() })
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).OnClick(func() { a.closeTxtTocImport() })
			kit.PlainPrimaryButton(locales.TxtTocConfirmImport()).Label(locales.TxtTocConfirmImportLabel()).Disabled(func() bool {
				return st.importBusy.Get() || len(a.selectedTxtTocImportRules()) == 0
			}).OnClick(func() { a.confirmTxtTocImport() })
		})
		myui.Show(st.importBusy, func() {
			myui.Text(locales.TxtTocImportBusy()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return st.importErr.Get() != "" }, func() {
			myui.Text(st.importErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return st.importSummary.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(st.importSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return locales.TxtTocSelectedCount(len(a.selectedTxtTocImportRules()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(st.importItems, func(item *txtTocImportItem) string {
				return fmt.Sprintf("%d:%s:%s", item.rule.ID, item.rule.Name, item.state)
			}, func(item *txtTocImportItem, _ myui.ListRow) {
				r := item.rule
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					myui.Checkbox(item.selected, fmt.Sprintf("[%s] %s", item.state, r.Name)).Label(locales.TxtTocImportItemA11y(r.Name))
					ruleText := r.Rule
					if ruleText == "" {
						ruleText = locales.TxtTocEmptyRuleText()
					}
					myui.Text(ruleText).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
