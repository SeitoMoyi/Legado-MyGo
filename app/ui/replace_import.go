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

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func (a *App) openReplaceImport(text string) {
	a.replace.closeDialogs()
	a.replace.importRun++
	a.replace.importText.Set(text)
	a.replace.importErr.Set("")
	a.replace.importSummary.Set("")
	a.replace.importItems.Set(nil)
	a.replace.importBusy.Set(false)
	a.replace.importSkipped = 0
	a.replace.importOpen.Set(true)
	if strings.TrimSpace(text) != "" {
		a.parseReplaceImport()
	}
}

func (a *App) pickReplaceImportFile() {
	go func() {
		paths, err := a.cfg.PickFiles(locales.ReplacePickFileTitle(), []string{"json", "txt"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast(locales.ReplacePickFileError(err.Error()), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		data, err := os.ReadFile(paths[0])
		if err != nil {
			msg := locales.ReplaceReadFileError(err.Error())
			a.post(func() {
				a.replace.status.Set(msg)
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() { a.openReplaceImport(string(data)) })
	}()
}

func (a *App) parseReplaceImport() {
	raw := strings.TrimSpace(a.replace.importText.Peek())
	if raw == "" {
		a.replace.importErr.Set(locales.ReplaceImportEmptyInput())
		return
	}
	if a.replace.importCancel != nil {
		a.replace.importCancel()
	}
	a.replace.importRun++
	run := a.replace.importRun
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.replace.importCancel = cancel
	a.replace.importBusy.Set(true)
	a.replace.importErr.Set("")
	a.replace.importSummary.Set("")
	a.replace.importItems.Set(nil)

	go func() {
		defer cancel()
		body, err := resolveImportContent(ctx, raw, importKindReplaceRule)
		var (
			rules   []*model.ReplaceRule
			skipped int
		)
		if err == nil {
			rules, skipped, err = model.ParseReplaceRules(body)
		}
		var existing []*model.ReplaceRule
		if err == nil && a.cfg.Store != nil {
			existing, err = a.cfg.Store.ReplaceRules()
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		type candidate struct {
			rule     *model.ReplaceRule
			state    string
			selected bool
		}
		candidates := make([]candidate, 0, len(rules))
		byID := make(map[int64]*model.ReplaceRule, len(existing))
		for _, rule := range existing {
			byID[rule.ID] = rule
		}
		newCount, updateCount, sameCount := 0, 0, 0
		for _, rule := range rules {
			old := byID[rule.ID]
			state, selected := locales.ReplaceStateNew(), true
			switch {
			case old == nil:
				newCount++
			case rule.Same(old):
				state, selected = locales.ReplaceStateExisting(), false
				sameCount++
			default:
				state = locales.ReplaceStateUpdated()
				updateCount++
			}
			candidates = append(candidates, candidate{rule, state, selected})
		}
		a.post(func() {
			if run != a.replace.importRun {
				return
			}
			a.replace.importBusy.Set(false)
			a.replace.importCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				msg := locales.ReplaceParseError(formatError(err))
				a.replace.importErr.Set(msg)
				return
			}
			a.replace.importSkipped = skipped
			items := make([]*replaceImportItem, 0, len(candidates))
			for _, c := range candidates {
				items = append(items, &replaceImportItem{
					rule: c.rule, state: c.state, selected: myui.NewSignal(c.selected),
				})
			}
			a.replace.importItems.Set(items)
			a.replace.importSummary.Set(locales.ReplaceImportSummary(newCount, updateCount, sameCount, skipped))
			if len(items) == 0 {
				msg := locales.ReplaceImportNoValid()
				if skipped > 0 {
					msg += locales.ReplaceImportSkipped(skipped)
				}
				a.replace.importErr.Set(msg)
			}
		})
	}()
}

func (a *App) selectedReplaceImportRules() []*model.ReplaceRule {
	var out []*model.ReplaceRule
	for _, item := range a.replace.importItems.Peek() {
		if item.selected.Peek() {
			out = append(out, item.rule)
		}
	}
	return out
}

func (a *App) confirmReplaceImport() {
	if a.replace.importBusy.Peek() {
		return
	}
	rules := a.selectedReplaceImportRules()
	if len(rules) == 0 {
		a.Toast(locales.ReplaceImportSelectFirst(), true)
		return
	}
	a.replace.importBusy.Set(true)
	skipped := a.replace.importSkipped
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.SaveReplaceRules(rules...)
	}, func(err error) {
		a.replace.importBusy.Set(false)
		if err != nil {
			a.replace.importErr.Set(locales.ReplaceImportError(err.Error()))
			return
		}
		a.replace.importOpen.Set(false)
		a.replace.importItems.Set(nil)
		a.replace.importCancel = nil
		msg := locales.ReplaceImported(len(rules))
		if skipped > 0 {
			msg += locales.ReplaceImportSkippedInline(skipped)
		}
		a.replace.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) replaceImportDialog() {
	keyboardDialog(a.replace.importOpen, func(panel myui.Element) {
		panel.Label(locales.ReplaceImportTitle()).Style(
			s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10),
		)
		myui.Text(locales.ReplaceImportTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextArea(a.replace.importText).
			Placeholder(locales.ReplaceImportPlaceholder()).
			Lines(4, 8).
			Label(locales.ReplaceImportInputLabel()).
			Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(locales.ReplaceImportPreview()).Disabled(a.replace.importBusy).OnClick(func() {
				a.parseReplaceImport()
			})
			kit.PlainButton(locales.ReplaceImportFromFile()).OnClick(func() { a.pickReplaceImportFile() })
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				a.replace.closeDialogs()
			})
			kit.PlainPrimaryButton(locales.ReplaceConfirmImport()).Label(locales.ReplaceConfirmImportLabel()).Disabled(func() bool {
				return a.replace.importBusy.Get() || len(a.selectedReplaceImportRules()) == 0
			}).OnClick(func() {
				a.confirmReplaceImport()
			})
		})
		myui.Show(a.replace.importBusy, func() {
			myui.Text(locales.ReplaceImportBusy()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return a.replace.importErr.Get() != "" }, func() {
			myui.Text(a.replace.importErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return a.replace.importSummary.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(a.replace.importSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return locales.ReplaceSelectedCount(len(a.selectedReplaceImportRules()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(a.replace.importItems, func(item *replaceImportItem) string {
				return fmt.Sprintf("%d:%s", item.rule.ID, item.state)
			}, func(item *replaceImportItem, _ myui.ListRow) {
				rule := item.rule
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					label := fmt.Sprintf("[%s] %s", item.state, replaceRuleLabel(rule))
					myui.Checkbox(item.selected, label).Label(locales.ReplaceImportItemA11y(replaceRuleLabel(rule)))
					meta := rule.Pattern
					if rule.Group != "" {
						meta = rule.Group + " · " + meta
					}
					myui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
