package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
	"legado-mygo/locales"
)

type searchScopeState struct {
	open           *myui.Signal[bool]
	mode           *myui.Signal[int]
	filter         *myui.Signal[string]
	selectedSource *myui.Signal[string]
	sources        []*model.BookSource
	groups         []string
	groupChecks    map[string]*myui.Signal[bool]
}

func newSearchScopeState() *searchScopeState {
	return &searchScopeState{
		open:           myui.NewSignal(false),
		mode:           myui.NewSignal(0),
		filter:         myui.NewSignal(""),
		selectedSource: myui.NewSignal(""),
	}
}

// reloadSearchScope reads the saved scope from SQLite.
func (a *App) reloadSearchScope() {
	value := ""
	if a.cfg.Store != nil {
		if raw, ok, err := a.cfg.Store.Setting(model.SearchScopeSetting); err == nil && ok {
			value = string(model.ParseSearchScope(raw))
		}
	}
	a.searchScope.Set(value)
}

// applySearchScope saves a new scope and, when asked, runs the current search
// again while one is on screen.
func (a *App) applySearchScope(raw string, rerun bool) {
	next := model.ParseSearchScope(raw)
	prev := model.ParseSearchScope(a.searchScope.Peek())
	if next == prev {
		return
	}
	a.searchScope.Set(string(next))
	if a.cfg.Store != nil {
		if err := a.cfg.Store.SetSetting(model.SearchScopeSetting, string(next)); err != nil {
			a.Toast(locales.SearchSaveScopeFailed(formatError(err)), true)
		}
	}
	if rerun {
		a.rerunSearchForScopeChange()
	}
}

func (a *App) rerunSearchForScopeChange() {
	if a.searchKey == "" && len(a.searchResults.Peek()) == 0 && !a.searchBusy.Peek() {
		return
	}
	key := strings.TrimSpace(a.searchKey)
	if key == "" {
		key = strings.TrimSpace(a.searchQuery.Peek())
	}
	if key != "" {
		a.StartSearch(key)
	}
}

func (a *App) openSearchScopeDialog() {
	st := a.searchScopeDlg
	if st == nil || a.cfg.Store == nil {
		return
	}
	sources, err := a.cfg.Store.SearchableSources()
	if err != nil {
		a.Toast(locales.SearchLoadSourcesFailed(formatError(err)), true)
		return
	}
	scope := model.ParseSearchScope(a.searchScope.Peek())
	st.sources = sources
	st.groups = model.CollectSourceGroups(sources)
	st.filter.Set("")
	st.mode.Set(0)
	st.selectedSource.Set("")
	if scope.IsSource() {
		st.mode.Set(1)
		st.selectedSource.Set(scope.SourceURL())
	}
	selected := map[string]bool{}
	for _, group := range scope.Groups() {
		selected[group] = true
	}
	st.groupChecks = make(map[string]*myui.Signal[bool], len(st.groups))
	for _, group := range st.groups {
		st.groupChecks[group] = myui.NewSignal(selected[group])
	}
	st.open.Set(true)
}

func (a *App) confirmSearchScopeDialog() {
	st := a.searchScopeDlg
	if st == nil {
		return
	}
	var next model.SearchScope
	if st.mode.Peek() == 1 {
		url := st.selectedSource.Peek()
		for _, src := range st.sources {
			if src != nil && src.URL == url {
				next = model.SourceSearchScope(src)
				break
			}
		}
	} else {
		var groups []string
		for _, group := range st.groups {
			if checked := st.groupChecks[group]; checked != nil && checked.Peek() {
				groups = append(groups, group)
			}
		}
		next = model.GroupSearchScope(groups)
	}
	st.open.Set(false)
	a.applySearchScope(string(next), true)
}

func (a *App) searchScopeDialogView() {
	st := a.searchScopeDlg
	if st == nil {
		return
	}
	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Label(locales.SearchScopeTitle()).Style(
			s.Width(460),
			s.MaxWidth(s.Percent(92)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text(locales.SearchScopeTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Segmented(st.mode, locales.SearchScopeByGroup(), locales.SearchScopeBySource()).
			FillEqually().
			Label(locales.SearchScopeTypeLabel())

		myui.Show(func() bool { return st.mode.Get() == 0 }, func() {
			if len(st.groups) == 0 {
				myui.Text(locales.SearchScopeNoGroups()).
					Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Padding(8, 0))
				return
			}
			myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(320), s.Gap(6)).Children(func() {
				myui.For(st.groups, func(group string) string { return group }, func(group string) {
					if checked := st.groupChecks[group]; checked != nil {
						myui.Checkbox(checked, group)
					}
				})
			})
		}, func() {
			myui.TextInput(st.filter).
				Label(locales.SearchScopeFilterSources()).
				Placeholder(locales.SearchScopeFilterPlaceholder()).
				Style(s.Width(s.Fill))
			filtered := myui.NewMemoFunc(func() []*model.BookSource {
				all := st.sources
				q := strings.ToLower(strings.TrimSpace(st.filter.Get()))
				if q == "" {
					return all
				}
				out := make([]*model.BookSource, 0, len(all))
				for _, src := range all {
					if src == nil {
						continue
					}
					if strings.Contains(strings.ToLower(src.Name), q) ||
						strings.Contains(strings.ToLower(src.URL), q) ||
						strings.Contains(strings.ToLower(src.Group), q) {
						out = append(out, src)
					}
				}
				return out
			}, nil)
			myui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				myui.Text(func() string {
					if strings.TrimSpace(st.filter.Get()) == "" {
						return locales.SearchScopeNoEnabledSources()
					}
					return locales.SearchScopeNoMatchingSources()
				}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Padding(8, 0))
			}, func() {
				myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(320)).Children(func() {
					myui.RadioGroup(func() {
						myui.For(filtered, func(src *model.BookSource) string { return src.URL }, func(src *model.BookSource) {
							myui.Radio(st.selectedSource, src.URL, src.Name)
						})
					}).Label(locales.SearchScopeSourcesLabel())
				})
			})
		})

		myui.Row().Style(
			s.Width(s.Fill),
			s.Justify(s.SpaceBetween),
			s.Align(s.Center),
			s.Wrap(true),
			s.Gap(8),
		).Children(func() {
			kit.PlainButton(locales.SearchScopeAll()).OnClick(func() {
				st.open.Set(false)
				a.applySearchScope("", true)
			})
			myui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.End)).Children(func() {
				kit.PlainButton(locales.SearchScopeCancel()).OnClick(func() { st.open.Set(false) })
				kit.PlainPrimaryButton(locales.SearchScopeConfirm()).OnClick(func() { a.confirmSearchScopeDialog() })
			})
		})
	})
}
