package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type ruleImportItem[T any] struct {
	rule     *T
	state    string
	selected *myui.Signal[bool]
}

type ruleImportState[T any] struct {
	status        *myui.Signal[string]
	importOpen    *myui.Signal[bool]
	importText    *myui.Signal[string]
	importErr     *myui.Signal[string]
	importBusy    *myui.Signal[bool]
	importItems   *myui.Signal[[]*ruleImportItem[T]]
	importSummary *myui.Signal[string]
	importRun     uint64
	importCancel  context.CancelFunc
	importSkipped int
}

func newRuleImportState[T any](status *myui.Signal[string]) ruleImportState[T] {
	return ruleImportState[T]{
		status:        status,
		importOpen:    myui.NewSignal(false),
		importText:    myui.NewSignal(""),
		importErr:     myui.NewSignal(""),
		importBusy:    myui.NewSignal(false),
		importItems:   myui.NewSignalFunc([]*ruleImportItem[T](nil), nil),
		importSummary: myui.NewSignal(""),
	}
}

type ruleImportMessages struct {
	title         func() string
	placeholder   func() string
	inputLabel    func() string
	preview       func() string
	fromFile      func() string
	fromFileA11y  func() string
	confirm       func() string
	confirmA11y   func() string
	busy          func() string
	pickTitle     func() string
	pickError     func(string) string
	readError     func(string) string
	emptyInput    func() string
	parseError    func(string) string
	stateNew      func() string
	stateExisting func() string
	stateUpdated  func() string
	summary       func(int, int, int, int) string
	noValid       func() string
	skipped       func(int) string
	importError   func(string) string
	imported      func(int) string
	skippedInline func(int) string
	selectFirst   func() string
	selectedCount func(int) string
	itemA11y      func(string) string
}

type ruleImportSpec[T any] struct {
	importKind string
	parse      func(string) ([]*T, int, error)
	load       func(*store.Store) ([]*T, error)
	save       func(*store.Store, ...*T) error
	mutate     func(op func(*store.Store) error, after func(error))
	key        func(*T) any
	same       func(*T, *T) bool
	name       func(*T) string
	rowKey     func(*T, string) string
	meta       func(*T) string
	msg        ruleImportMessages
}

func extraJSONSame(a, b *jre.Object) bool {
	ae, be := "", ""
	if a != nil {
		ae = jre.JSON(a)
	}
	if b != nil {
		be = jre.JSON(b)
	}
	return ae == be
}

func openRuleImport[T any](a *App, st *ruleImportState[T], spec ruleImportSpec[T], text string) {
	if st == nil {
		return
	}
	closeRuleImport(st)
	st.importText.Set(text)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	st.importBusy.Set(false)
	st.importSkipped = 0
	st.importOpen.Set(true)
	if strings.TrimSpace(text) != "" {
		parseRuleImport(a, st, spec)
	}
}

func closeRuleImport[T any](st *ruleImportState[T]) {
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

func pickRuleImportFile[T any](a *App, st *ruleImportState[T], spec ruleImportSpec[T]) {
	if st == nil {
		return
	}
	m := spec.msg
	go func() {
		paths, err := a.cfg.PickFiles(m.pickTitle(), []string{"json", "txt"})
		if err != nil {
			if !isPickerCancel(err) {
				a.Toast(m.pickError(formatError(err)), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		data, err := os.ReadFile(paths[0])
		if err != nil {
			msg := m.readError(formatError(err))
			a.post(func() {
				st.status.Set(msg)
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() { openRuleImport(a, st, spec, string(data)) })
	}()
}

func parseRuleImport[T any](a *App, st *ruleImportState[T], spec ruleImportSpec[T]) {
	if st == nil {
		return
	}
	raw := strings.TrimSpace(st.importText.Peek())
	if raw == "" {
		st.importErr.Set(spec.msg.emptyInput())
		return
	}
	st.importRun++
	run := st.importRun
	if st.importCancel != nil {
		st.importCancel()
	}
	ctx, cancel := host.WithTimeout(context.Background(), importTimeout)
	st.importCancel = cancel
	st.importBusy.Set(true)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	go func() {
		defer cancel()
		body, err := resolveImportContent(ctx, raw, spec.importKind)
		var rules []*T
		var skipped int
		if err == nil {
			rules, skipped, err = spec.parse(body)
		}
		var existing []*T
		if err == nil && a.cfg.Store != nil {
			existing, err = spec.load(a.cfg.Store)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		type candidate struct {
			rule     *T
			state    string
			selected bool
		}
		m := spec.msg
		byKey := make(map[any]*T, len(existing))
		for _, r := range existing {
			byKey[spec.key(r)] = r
		}
		newCount, updateCount, sameCount := 0, 0, 0
		var candidates []candidate
		for _, r := range rules {
			old := byKey[spec.key(r)]
			state, selected := m.stateNew(), true
			switch {
			case old == nil:
				newCount++
			case spec.same(r, old):
				state, selected = m.stateExisting(), false
				sameCount++
			default:
				state = m.stateUpdated()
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
				st.importErr.Set(m.parseError(formatError(err)))
				return
			}
			st.importSkipped = skipped
			items := make([]*ruleImportItem[T], 0, len(candidates))
			for _, c := range candidates {
				items = append(items, &ruleImportItem[T]{
					rule: c.rule, state: c.state, selected: myui.NewSignal(c.selected),
				})
			}
			st.importItems.Set(items)
			a.hideKeyboard()
			st.importSummary.Set(m.summary(newCount, updateCount, sameCount, skipped))
			if len(items) == 0 {
				msg := m.noValid()
				if skipped > 0 {
					msg += m.skipped(skipped)
				}
				st.importErr.Set(msg)
			}
		})
	}()
}

func selectedRuleImportRules[T any](st *ruleImportState[T]) []*T {
	var out []*T
	for _, item := range st.importItems.Peek() {
		if item.selected.Peek() {
			out = append(out, item.rule)
		}
	}
	return out
}

func confirmRuleImport[T any](a *App, st *ruleImportState[T], spec ruleImportSpec[T]) {
	if st == nil || st.importBusy.Peek() {
		return
	}
	rules := selectedRuleImportRules(st)
	if len(rules) == 0 {
		a.Toast(spec.msg.selectFirst(), true)
		return
	}
	st.importBusy.Set(true)
	skipped := st.importSkipped
	m := spec.msg
	spec.mutate(func(db *store.Store) error {
		return spec.save(db, rules...)
	}, func(err error) {
		st.importBusy.Set(false)
		if err != nil {
			st.importErr.Set(m.importError(formatError(err)))
			return
		}
		st.importOpen.Set(false)
		st.importItems.Set(nil)
		st.importCancel = nil
		msg := m.imported(len(rules))
		if skipped > 0 {
			msg += m.skippedInline(skipped)
		}
		st.status.Set(msg)
		a.Toast(msg, false)
	})
}

func ruleImportDialog[T any](a *App, st *ruleImportState[T], spec ruleImportSpec[T]) {
	if st == nil {
		return
	}
	keyboardDialog(st.importOpen, func(panel myui.Element) {
		m := spec.msg
		panel.Label(m.title()).Style(s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(m.title()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		textArea(st.importText).Placeholder(m.placeholder()).Lines(4, 8).Label(m.inputLabel()).Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(m.preview()).Disabled(st.importBusy).OnClick(func() { parseRuleImport(a, st, spec) })
			kit.PlainButton(m.fromFile()).Label(m.fromFileA11y()).OnClick(func() { pickRuleImportFile(a, st, spec) })
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).OnClick(func() { closeRuleImport(st) })
			kit.PlainPrimaryButton(m.confirm()).Label(m.confirmA11y()).Disabled(func() bool {
				return st.importBusy.Get() || len(selectedRuleImportRules(st)) == 0
			}).OnClick(func() { confirmRuleImport(a, st, spec) })
		})
		myui.Show(st.importBusy, func() {
			myui.Text(m.busy()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return st.importErr.Get() != "" }, func() {
			myui.Text(st.importErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return st.importSummary.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(st.importSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return m.selectedCount(len(selectedRuleImportRules(st)))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(st.importItems, func(item *ruleImportItem[T]) string {
				return spec.rowKey(item.rule, item.state)
			}, func(item *ruleImportItem[T], _ myui.ListRow) {
				r := item.rule
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					myui.Checkbox(item.selected, fmt.Sprintf("[%s] %s", item.state, spec.name(r))).Label(m.itemA11y(spec.name(r)))
					myui.Text(spec.meta(r)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
