package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type coverRuleEditState struct {
	enable    *myui.Signal[bool]
	searchURL *myui.Signal[string]
	rule      *myui.Signal[string]
	summary   *myui.Signal[string]
	err       *myui.Signal[string]
	busy      *myui.Signal[bool]
	loadRun   uint64
	saveRun   uint64
}

func newCoverRuleEditState() *coverRuleEditState {
	return &coverRuleEditState{
		enable:    myui.NewSignal(false),
		searchURL: myui.NewSignal(""),
		rule:      myui.NewSignal(""),
		summary:   myui.NewSignal(locales.CoverRuleStatusOff()),
		err:       myui.NewSignal(""),
		busy:      myui.NewSignal(false),
	}
}

func (st *coverRuleEditState) applyRule(r *model.CoverRule) {
	st.enable.Set(r.Enable)
	st.searchURL.Set(r.SearchURL)
	st.rule.Set(r.CoverRule)
	st.summary.Set(coverRuleSummary(r))
}

func coverRuleSummary(r *model.CoverRule) string {
	if r.Enable {
		return locales.CoverRuleStatusOn()
	}
	return locales.CoverRuleStatusOff()
}

func (a *App) initCoverRuleEdit() {
	a.coverRuleEdit = newCoverRuleEditState()
	if a.cfg.Store != nil {
		r, err := a.readCoverRule(a.cfg.Store)
		if err == nil {
			a.coverRuleEdit.applyRule(r)
		}
	}
}

func (a *App) readCoverRule(db *store.Store) (*model.CoverRule, error) {
	if db == nil {
		return model.DefaultCoverRule(), nil
	}
	raw, ok, err := db.Passthrough(coverRuleFileName)
	if err != nil || !ok || len(raw) == 0 {
		return model.DefaultCoverRule(), err
	}
	r, err := model.ParseCoverRule(string(raw))
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (a *App) openCoverRuleEdit() {
	st := a.coverRuleEdit
	if st == nil {
		return
	}
	a.openSettingsPage(settingsCoverRule)
	db := a.cfg.Store
	if db == nil {
		return
	}
	st.loadRun++
	lr := st.loadRun
	go func() {
		r, err := a.readCoverRule(db)
		a.post(func() {
			if st.loadRun != lr {
				return
			}
			if err != nil {
				st.err.Set(locales.CoverRuleSaveFailed(formatError(err)))
				return
			}
			st.err.Set("")
			st.applyRule(r)
		})
	}()
}

func (a *App) saveCoverRuleEdit() {
	st := a.coverRuleEdit
	if st == nil || st.busy.Peek() {
		return
	}
	enable := st.enable.Peek()
	searchURL := strings.TrimSpace(st.searchURL.Peek())
	rule := strings.TrimSpace(st.rule.Peek())
	if searchURL == "" || rule == "" {
		st.err.Set(locales.CoverRuleEmptyFields())
		return
	}
	db := a.cfg.Store
	if db == nil {
		st.err.Set(locales.CoverRuleSaveFailed(""))
		return
	}
	st.err.Set("")
	st.busy.Set(true)
	st.saveRun++
	sr := st.saveRun
	go func() {
		// Load again to keep unknown fields from coverRule.json.
		r, err := a.readCoverRule(db)
		if err != nil {
			r = model.DefaultCoverRule()
		}
		r.Enable = enable
		r.SearchURL = searchURL
		r.CoverRule = rule
		data := []byte(r.JSON())
		if err := db.SetPassthrough(coverRuleFileName, data); err != nil {
			a.post(func() {
				if st.saveRun == sr {
					st.busy.Set(false)
					st.err.Set(locales.CoverRuleSaveFailed(formatError(err)))
				}
			})
			return
		}
		a.post(func() {
			if st.saveRun != sr {
				return
			}
			st.busy.Set(false)
			st.applyRule(r)
			a.Toast(locales.CoverRuleSaved(), false)
		})
	}()
}

func (a *App) resetCoverRuleEdit() {
	st := a.coverRuleEdit
	if st == nil || st.busy.Peek() {
		return
	}
	db := a.cfg.Store
	if db == nil {
		return
	}
	st.saveRun++
	sr := st.saveRun
	st.busy.Set(true)
	go func() {
		err := db.DeletePassthrough(coverRuleFileName)
		a.post(func() {
			if st.saveRun != sr {
				return
			}
			st.busy.Set(false)
			if err != nil {
				st.err.Set(locales.CoverRuleSaveFailed(formatError(err)))
				return
			}
			st.err.Set("")
			st.applyRule(model.DefaultCoverRule())
			a.Toast(locales.CoverRuleResetDone(), false)
		})
	}()
}

func (a *App) settingsCoverRuleView() {
	st := a.coverRuleEdit
	if st == nil {
		return
	}
	a.settingsSubpage(locales.CoverRuleSettingsTitle(), func() {
		a.settingsCard("", 12, func() {
			myui.Checkbox(st.enable, locales.CoverRuleEnabled())
			myui.Field(locales.CoverRuleSearchURL(), func() {
				myui.TextInput(st.searchURL).Placeholder(locales.CoverRuleSearchPlaceholder()).Style(s.Width(s.Fill), s.MinWidth(0))
			}).Style(s.Width(s.Fill), s.MinWidth(0))
			myui.Field(locales.CoverRuleRuleLabel(), func() {
				myui.TextArea(st.rule).Placeholder(locales.CoverRuleRulePlaceholder()).
					Lines(3, 6).Style(s.Width(s.Fill), s.MinWidth(0))
			}).Style(s.Width(s.Fill), s.MinWidth(0))
			myui.Text(locales.CoverRuleHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Show(func() bool { return st.err.Get() != "" }, func() {
				myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.CoverRuleResetText()).Label(locales.CoverRuleResetA11y()).
					Disabled(st.busy).OnClick(func() { a.resetCoverRuleEdit() })
				kit.PlainPrimaryButton(locales.CoverRuleSave()).Label(locales.CoverRuleSave()).
					Disabled(st.busy).OnClick(func() { a.saveCoverRuleEdit() })
			})
		})
	})
}
