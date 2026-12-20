package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/backup"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

const sourceSortSetting = backup.SettingSourceSort

type sourceSortPref struct {
	By  string `json:"by"`
	Asc bool   `json:"ascending"`
}

type sourceListState struct {
	sortBy     *myui.Signal[string]
	sortAsc    *myui.Signal[bool]
	quick      *myui.Signal[string]
	selectMode *myui.Signal[bool]
	selection  *myui.Set[string]
	busy       *myui.Signal[bool]

	groupsOpen         *myui.Signal[bool]
	groupAction        *myui.Signal[string]
	groupTarget        *myui.Signal[string]
	groupInput         *myui.Signal[string]
	groupErr           *myui.Signal[string]
	addGroupOpen       *myui.Signal[bool]
	addGroupText       *myui.Signal[string]
	removeOpen         *myui.Signal[bool]
	deleteOpen         *myui.Signal[bool]
	sortFilterOpen     *myui.Signal[bool]
	exportAllOpen      *myui.Signal[bool]
	deleteSourceOpen   *myui.Signal[bool]
	deleteSourceTarget *myui.Signal[*model.BookSource]
}

func loadSourceSort(db *store.Store) sourceSortPref {
	pref := sourceSortPref{By: "manual", Asc: true}
	if db != nil {
		if raw, ok, err := db.Setting(sourceSortSetting); err == nil && ok {
			var saved sourceSortPref
			if json.Unmarshal([]byte(raw), &saved) == nil && validSourceSort(saved.By) {
				pref = saved
			}
		}
	}
	return pref
}

func newSourceListState(db *store.Store) *sourceListState {
	pref := loadSourceSort(db)
	return &sourceListState{
		sortBy:             myui.NewSignal(pref.By),
		sortAsc:            myui.NewSignal(pref.Asc),
		quick:              myui.NewSignal("all"),
		selectMode:         myui.NewSignal(false),
		selection:          myui.NewSet[string](),
		busy:               myui.NewSignal(false),
		groupsOpen:         myui.NewSignal(false),
		groupAction:        myui.NewSignal(""),
		groupTarget:        myui.NewSignal(""),
		groupInput:         myui.NewSignal(""),
		groupErr:           myui.NewSignal(""),
		addGroupOpen:       myui.NewSignal(false),
		addGroupText:       myui.NewSignal(""),
		removeOpen:         myui.NewSignal(false),
		deleteOpen:         myui.NewSignal(false),
		sortFilterOpen:     myui.NewSignal(false),
		exportAllOpen:      myui.NewSignal(false),
		deleteSourceOpen:   myui.NewSignal(false),
		deleteSourceTarget: myui.NewSignal[*model.BookSource](nil),
	}
}

func validSourceSort(by string) bool {
	switch by {
	case "manual", "weight", "name", "url", "update", "respond", "enabled":
		return true
	default:
		return false
	}
}

func sourceSortLabel(by string) string {
	switch by {
	case "manual":
		return locales.SourceSortManual()
	case "weight":
		return locales.SourceSortWeight()
	case "name":
		return locales.SourceSortName()
	case "url":
		return locales.SourceSortURL()
	case "update":
		return locales.SourceSortUpdate()
	case "respond":
		return locales.SourceSortRespond()
	case "enabled":
		return locales.SourceSortEnabled()
	default:
		return by
	}
}

func sourceQuickLabel(value string) string {
	switch value {
	case "all":
		return locales.SourceFilterAll()
	case "enabled":
		return locales.SourceFilterEnabled()
	case "disabled":
		return locales.SourceFilterDisabled()
	case "login":
		return locales.SourceFilterLogin()
	case "no_group":
		return locales.SourceFilterNoGroup()
	case "enabled_explore":
		return locales.SourceFilterExploreEnabled()
	case "disabled_explore":
		return locales.SourceFilterExploreDisabled()
	}
	if group, ok := strings.CutPrefix(value, "group:"); ok {
		return locales.SourceFilterGroupPrefix() + group
	}
	return value
}

func sortedSourceGroups(sources []*model.BookSource) []string {
	groups := model.CollectSourceGroups(sources)
	coll := collate.New(language.SimplifiedChinese)
	slices.SortStableFunc(groups, coll.CompareString)
	return groups
}

func sourceMatchesQuick(src *model.BookSource, quick string) bool {
	switch quick {
	case "", "all":
		return true
	case "enabled":
		return src.Enabled
	case "disabled":
		return !src.Enabled
	case "login":
		return strings.TrimSpace(src.LoginURL) != ""
	case "no_group":
		return len(src.SourceGroups()) == 0 || src.HasSourceGroup("未分组")
	case "enabled_explore":
		return src.EnabledExplore
	case "disabled_explore":
		return !src.EnabledExplore
	}
	if group, ok := strings.CutPrefix(quick, "group:"); ok {
		return src.HasSourceGroup(group)
	}
	return true
}

func sourceMatchesText(src *model.BookSource, query string) bool {
	if query == "" {
		return true
	}
	return strings.Contains(strings.ToLower(src.Name), query) ||
		strings.Contains(strings.ToLower(src.Group), query) ||
		strings.Contains(strings.ToLower(src.URL), query) ||
		strings.Contains(strings.ToLower(src.Comment), query)
}

func sortSources(out []*model.BookSource, by string, ascending bool) {
	if by == "manual" {
		if !ascending {
			slices.Reverse(out)
		}
		return
	}
	coll := collate.New(language.SimplifiedChinese)
	dir := 1
	if !ascending {
		dir = -1
	}
	slices.SortStableFunc(out, func(a, b *model.BookSource) int {
		var cmp int
		switch by {
		case "weight":
			cmp = compareInt(a.Weight, b.Weight)
			return cmp * dir
		case "name":
			return coll.CompareString(a.Name, b.Name) * dir
		case "url":
			return strings.Compare(a.URL, b.URL) * dir
		case "update":
			// Android's default order shows the most recently updated first.
			cmp = compareInt64(a.LastUpdateTime, b.LastUpdateTime)
			return -cmp * dir
		case "respond":
			cmp = compareInt64(a.RespondTime, b.RespondTime)
			return cmp * dir
		case "enabled":
			if a.Enabled != b.Enabled {
				cmp = 1
				if a.Enabled {
					cmp = -1
				}
				return cmp * dir
			}
			return coll.CompareString(a.Name, b.Name)
		}
		return 0
	})
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func (a *App) filteredSources() []*model.BookSource {
	q := strings.ToLower(strings.TrimSpace(a.sourceFilter.Get()))
	quick := a.sourceManage.quick.Get()
	all := a.sources.Get()
	out := make([]*model.BookSource, 0, len(all))
	for _, src := range all {
		if src != nil && sourceMatchesQuick(src, quick) && sourceMatchesText(src, q) {
			out = append(out, src)
		}
	}
	sortSources(out, a.sourceManage.sortBy.Get(), a.sourceManage.sortAsc.Get())
	return out
}

func (a *App) selectedVisibleSources() []*model.BookSource {
	var out []*model.BookSource
	for _, src := range a.filteredSources() {
		if a.sourceManage.selection.PeekHas(src.URL) {
			out = append(out, src)
		}
	}
	return out
}

func (a *App) selectedVisibleURLs() []string {
	list := a.selectedVisibleSources()
	out := make([]string, len(list))
	for i, src := range list {
		out[i] = src.URL
	}
	return out
}

func (a *App) selectedVisibleCount() int {
	count := 0
	for _, src := range a.filteredSources() {
		if a.sourceManage.selection.Has(src.URL) {
			count++
		}
	}
	return count
}

func (a *App) saveSourceSort() {
	if a.cfg.Store == nil {
		return
	}
	pref := sourceSortPref{By: a.sourceManage.sortBy.Peek(), Asc: a.sourceManage.sortAsc.Peek()}
	raw, _ := json.Marshal(pref)
	if err := a.cfg.Store.SetSetting(sourceSortSetting, string(raw)); err != nil {
		a.Toast(locales.SourceSaveSortFailedPrefix()+err.Error(), true)
	}
}

func (a *App) runSourceUpdate(success string, write func() error, after func()) {
	if a.cfg.Store == nil || a.sourceManage.busy.Peek() {
		return
	}
	a.sourceManage.busy.Set(true)
	go func() {
		err := write()
		var list []*model.BookSource
		if err == nil {
			list, err = a.cfg.Store.Sources()
		}
		a.post(func() {
			a.sourceManage.busy.Set(false)
			if err != nil {
				msg := locales.SourceActionFailedPrefix() + err.Error()
				a.sourcesStatus.Set(msg)
				a.Toast(msg, true)
				return
			}
			a.sources.Set(list)
			if success != "" {
				a.sourcesStatus.Set(success)
				a.Toast(success, false)
			}
			if after != nil {
				after()
			}
		})
	}()
}

func (a *App) requireSelection() []string {
	urls := a.selectedVisibleURLs()
	if len(urls) == 0 {
		a.Toast(locales.SourceSelectInListFirst(), false)
	}
	return urls
}

func (a *App) batchSetEnabled(on bool) {
	urls := a.requireSelection()
	if len(urls) == 0 {
		return
	}
	status := locales.SourceBatchDisabledDone()
	if on {
		status = locales.SourceBatchEnabledDone()
	}
	a.runSourceUpdate(status, func() error { return a.cfg.Store.SetSourcesEnabled(urls, on) }, nil)
}

func (a *App) batchSetExplore(on bool) {
	urls := a.requireSelection()
	if len(urls) == 0 {
		return
	}
	status := locales.SourceBatchExploreDisabledDone()
	if on {
		status = locales.SourceBatchExploreEnabledDone()
	}
	a.runSourceUpdate(status, func() error { return a.cfg.Store.SetSourcesExploreEnabled(urls, on) }, nil)
}

func (a *App) batchMove(toTop bool) {
	urls := a.requireSelection()
	if len(urls) == 0 {
		return
	}
	status := locales.SourceBatchMovedBottom()
	if toTop {
		status = locales.SourceBatchMovedTop()
	}
	a.runSourceUpdate(status, func() error { return a.cfg.Store.MoveSources(urls, toTop) }, nil)
}

func (a *App) batchDelete() {
	urls := a.requireSelection()
	if len(urls) == 0 {
		return
	}
	var loggedOut []*model.BookSource
	for _, src := range a.selectedVisibleSources() {
		if a.cfg.Engine != nil && a.cfg.Engine.LoginSaved(src) {
			loggedOut = append(loggedOut, src)
		}
	}
	a.runSourceUpdate(locales.SourceBatchDeleted(), func() error { return a.cfg.Store.DeleteSources(urls) }, func() {
		a.sourceManage.deleteOpen.Set(false)
		a.sourceManage.selection.Clear()
		a.sourceManage.selectMode.Set(false)
		for _, src := range loggedOut {
			go func(src *model.BookSource) { _ = a.cfg.Engine.Logout(src) }(src)
		}
	})
}

func exportSourcesJSON(list []*model.BookSource) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, src := range list {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(src.JSON())
	}
	b.WriteString("]\n")
	return b.String()
}

func (a *App) copySelectedSources() {
	list := a.selectedVisibleSources()
	if len(list) == 0 {
		a.Toast(locales.SourceSelectInListFirst(), false)
		return
	}
	raw := exportSourcesJSON(list)
	if a.cfg.Clipboard != nil {
		a.cfg.Clipboard(raw)
	}
	msg := locales.SourceCopiedJSON(len(list))
	a.sourcesStatus.Set(msg)
	a.Toast(msg, false)
}

func (a *App) saveSelectedSources() {
	list := a.selectedVisibleSources()
	if len(list) == 0 {
		a.Toast(locales.SourceSelectInListFirst(), false)
		return
	}
	raw := exportSourcesJSON(list)
	go func() {
		path, err := a.cfg.SaveFile("bookSource.json", []byte(raw))
		if err == nil && path == "" {
			a.post(func() { a.sourcesStatus.Set(locales.SourceExportCanceled()) })
			return
		}
		a.post(func() {
			if err != nil {
				msg := locales.SourceExportFailedPrefix() + err.Error()
				a.sourcesStatus.Set(msg)
				a.Toast(msg, true)
				return
			}
			msg := locales.SourceExportedCount(len(list))
			a.sourcesStatus.Set(msg)
			a.Toast(msg, false)
		})
	}()
}

func (a *App) selectAllVisible() {
	view := a.filteredSources()
	keys := make([]string, len(view))
	for i, src := range view {
		keys[i] = src.URL
	}
	a.sourceManage.selection.Replace(keys...)
}

func (a *App) invertVisibleSelection() {
	selected := map[string]bool{}
	for _, url := range a.sourceManage.selection.PeekKeys() {
		selected[url] = true
	}
	var keys []string
	for _, src := range a.filteredSources() {
		if !selected[src.URL] {
			keys = append(keys, src.URL)
		}
	}
	a.sourceManage.selection.Replace(keys...)
}

func (a *App) enterSelectionMode() {
	a.sourceManage.selection.Clear()
	a.sourceManage.selectMode.Set(true)
}

func (a *App) leaveSelectionMode() {
	a.sourceManage.selection.Clear()
	a.sourceManage.selectMode.Set(false)
}

func (a *App) openSelectionAddGroup() {
	if len(a.selectedVisibleURLs()) == 0 {
		a.Toast(locales.SourceSelectInListFirst(), false)
		return
	}
	a.sourceManage.addGroupText.Set("")
	a.sourceManage.addGroupOpen.Set(true)
}

func (a *App) openSelectionRemoveGroup() {
	if len(a.selectedVisibleURLs()) == 0 {
		a.Toast(locales.SourceSelectInListFirst(), false)
		return
	}
	a.sourceManage.removeOpen.Set(true)
}

func (a *App) addGroupsToSelected(raw string) {
	urls := a.requireSelection()
	groups := model.SplitSourceGroups(raw)
	if len(urls) == 0 || len(groups) == 0 {
		if len(groups) == 0 {
			a.Toast(locales.SourceEnterGroupName(), false)
		}
		return
	}
	a.runSourceUpdate(locales.SourceGroupAdded(), func() error { return a.cfg.Store.AddSourceGroups(urls, groups) }, func() {
		a.sourceManage.addGroupOpen.Set(false)
	})
}

func (a *App) removeGroupFromSelected(group string) {
	urls := a.requireSelection()
	if len(urls) == 0 {
		return
	}
	a.runSourceUpdate(locales.SourceGroupRemovedPrefix()+group, func() error { return a.cfg.Store.RemoveSourceGroups(urls, []string{group}) }, func() {
		a.sourceManage.removeOpen.Set(false)
	})
}

func (a *App) openGroupManager() {
	a.sourceManage.groupAction.Set("")
	a.sourceManage.groupTarget.Set("")
	a.sourceManage.groupInput.Set("")
	a.sourceManage.groupErr.Set("")
	a.sourceManage.groupsOpen.Set(true)
}

func (a *App) startGroupRename(group string) {
	a.sourceManage.groupAction.Set("rename")
	a.sourceManage.groupTarget.Set(group)
	a.sourceManage.groupInput.Set(group)
	a.sourceManage.groupErr.Set("")
}

func (a *App) startGroupDelete(group string) {
	a.sourceManage.groupAction.Set("delete")
	a.sourceManage.groupTarget.Set(group)
	a.sourceManage.groupErr.Set("")
}

func (a *App) confirmGroupRename() {
	oldName := a.sourceManage.groupTarget.Peek()
	newName := strings.TrimSpace(a.sourceManage.groupInput.Peek())
	if newName == "" {
		a.sourceManage.groupErr.Set(locales.SourceGroupNameEmpty())
		return
	}
	if strings.ContainsAny(newName, ",;，；") {
		a.sourceManage.groupErr.Set(locales.SourceGroupNameInvalid())
		return
	}
	a.runSourceUpdate(locales.SourceGroupRenamed(), func() error { return a.cfg.Store.RenameSourceGroup(oldName, newName) }, func() {
		a.sourceManage.groupAction.Set("")
		a.sourceManage.groupTarget.Set("")
		a.sourceManage.groupInput.Set("")
	})
}

func (a *App) confirmGroupDelete() {
	group := a.sourceManage.groupTarget.Peek()
	a.runSourceUpdate(locales.SourceGroupDeletedPrefix()+group, func() error { return a.cfg.Store.DeleteSourceGroup(group) }, func() {
		a.sourceManage.groupAction.Set("")
		a.sourceManage.groupTarget.Set("")
	})
}

func (a *App) moveSourceInView(url string, delta int, top, bottom bool) {
	if a.cfg.Store == nil || a.sourceManage.sortBy.Peek() != "manual" || a.sourceManage.busy.Peek() {
		return
	}
	all := append([]*model.BookSource(nil), a.sources.Peek()...)
	display := append([]*model.BookSource(nil), all...)
	if !a.sourceManage.sortAsc.Peek() {
		slices.Reverse(display)
	}
	view := a.filteredSources()
	pos := -1
	for i, src := range view {
		if src.URL == url {
			pos = i
			break
		}
	}
	if pos < 0 {
		return
	}
	target := ""
	if top || bottom || pos+delta >= 0 && pos+delta < len(view) {
		from := -1
		for i, src := range display {
			if src.URL == url {
				from = i
				break
			}
		}
		if from < 0 {
			return
		}
		item := display[from]
		if top {
			display = append([]*model.BookSource{item}, append(display[:from], display[from+1:]...)...)
		} else if bottom {
			display = append(append(display[:from], display[from+1:]...), item)
		} else {
			target = view[pos+delta].URL
			to := -1
			for i, src := range display {
				if src.URL == target {
					to = i
					break
				}
			}
			if to >= 0 {
				display[from], display[to] = display[to], display[from]
			}
		}
	}
	order := make([]string, len(display))
	for i, src := range display {
		order[i] = src.URL
	}
	if !a.sourceManage.sortAsc.Peek() {
		slices.Reverse(order)
	}
	a.runSourceUpdate(locales.SourceOrderAdjusted(), func() error { return a.cfg.Store.ReorderSources(order) }, nil)
}

func (a *App) sourceQuickOptions() []string {
	out := []string{"all", "enabled", "disabled", "login", "no_group", "enabled_explore", "disabled_explore"}
	for _, group := range sortedSourceGroups(a.sources.Get()) {
		out = append(out, "group:"+group)
	}
	return out
}

func (a *App) sourceFilterActive() bool {
	m := a.sourceManage
	quick := m.quick.Get()
	return (quick != "" && quick != "all") || m.sortBy.Get() != "manual" || !m.sortAsc.Get()
}

func (a *App) sourceFilterSummary() string {
	m := a.sourceManage
	var parts []string
	if quick := m.quick.Get(); quick != "" && quick != "all" {
		parts = append(parts, sourceQuickLabel(quick))
	}
	by := m.sortBy.Get()
	asc := m.sortAsc.Get()
	if by != "manual" || !asc {
		dir := locales.SourceSortAscending()
		if !asc {
			dir = locales.SourceSortDescending()
		}
		parts = append(parts, sourceSortLabel(by)+" "+dir)
	}
	return strings.Join(parts, " · ")
}

func (a *App) resetSourceSortFilter() {
	m := a.sourceManage
	m.quick.Set("all")
	m.sortBy.Set("manual")
	m.sortAsc.Set(true)
	m.selection.Clear()
}

func (a *App) clearSourceSearchAndFilter() {
	a.sourceFilter.Set("")
	a.sourceManage.quick.Set("all")
	a.sourceManage.selection.Clear()
}

func (a *App) setSourceExploreEnabled(src *model.BookSource, on bool) {
	if src == nil || a.cfg.Store == nil {
		return
	}
	status := locales.SourceExploreDisabledPrefix() + src.Name
	if on {
		status = locales.SourceExploreEnabledPrefix() + src.Name
	}
	a.runSourceUpdate(status, func() error {
		return a.cfg.Store.SetSourceExploreEnabled(src.URL, on)
	}, nil)
}

func (a *App) exportSingleSource(src *model.BookSource) {
	if src == nil {
		return
	}
	raw := src.JSON()
	if a.cfg.Clipboard != nil {
		a.cfg.Clipboard(raw)
	}
	msg := locales.SourceSourceJSONCopiedPrefix() + src.Name
	a.sourcesStatus.Set(msg)
	a.Toast(msg, false)
}

func (a *App) allSourcesSnapshot() []*model.BookSource {
	all := a.sources.Peek()
	out := make([]*model.BookSource, 0, len(all))
	for _, src := range all {
		if src != nil {
			out = append(out, src)
		}
	}
	return out
}

func (a *App) copyAllSources() {
	list := a.allSourcesSnapshot()
	if len(list) == 0 {
		a.Toast(locales.SourceNothingToExport(), false)
		return
	}
	raw := exportSourcesJSON(list)
	if a.cfg.Clipboard != nil {
		a.cfg.Clipboard(raw)
	}
	msg := locales.SourceCopiedJSON(len(list))
	a.sourcesStatus.Set(msg)
	a.Toast(msg, false)
}

func (a *App) saveAllSources() {
	list := a.allSourcesSnapshot()
	if len(list) == 0 {
		a.Toast(locales.SourceNothingToExport(), false)
		return
	}
	raw := exportSourcesJSON(list)
	go func() {
		path, err := a.cfg.SaveFile("bookSource.json", []byte(raw))
		if err == nil && path == "" {
			a.post(func() { a.sourcesStatus.Set(locales.SourceExportCanceled()) })
			return
		}
		a.post(func() {
			if err != nil {
				msg := locales.SourceExportFailedPrefix() + err.Error()
				a.sourcesStatus.Set(msg)
				a.Toast(msg, true)
				return
			}
			msg := locales.SourceExportedCount(len(list))
			a.sourcesStatus.Set(msg)
			a.Toast(msg, false)
		})
	}()
}

func (a *App) requestDeleteSource(src *model.BookSource) {
	if src == nil || a.cfg.Store == nil {
		return
	}
	m := a.sourceManage
	if m.busy.Peek() {
		return
	}
	m.deleteSourceTarget.Set(src)
	m.deleteSourceOpen.Set(true)
}

func (a *App) confirmDeleteSource() {
	m := a.sourceManage
	src := m.deleteSourceTarget.Peek()
	if src == nil || a.cfg.Store == nil || m.busy.Peek() {
		return
	}
	loggedIn := a.cfg.Engine != nil && a.cfg.Engine.LoginSaved(src)
	a.runSourceUpdate(locales.SourceDeletedPrefix()+src.Name, func() error {
		return a.cfg.Store.DeleteSources([]string{src.URL})
	}, func() {
		m.selection.Delete(src.URL)
		if loggedIn {
			go func() { _ = a.cfg.Engine.Logout(src) }()
		}
	})
}

func appendSourceGroupValue(raw, group string) string {
	group = strings.TrimSpace(group)
	if group == "" {
		return raw
	}
	groups := model.SplitSourceGroups(raw)
	found := false
	for _, existing := range groups {
		if existing == group {
			found = true
			break
		}
	}
	if !found {
		groups = append(groups, group)
	}
	return strings.Join(groups, ",")
}

func (a *App) sourceManageDialogs() {
	m := a.sourceManage
	groups := myui.NewMemoFunc(func() []string { return sortedSourceGroups(a.sources.Get()) }, nil)
	keyboardDialog(m.groupsOpen, func(panel myui.Element) {
		panel.Label(locales.SourceGroupsTitle()).Style(s.Width(560), s.MaxWidth(s.Percent(92)), s.MaxHeight(s.Percent(88)), s.Gap(12))
		myui.Text(locales.SourceGroupsTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Show(func() bool { return m.groupAction.Get() == "" }, func() {
			myui.Show(func() bool { return len(groups.Get()) == 0 }, func() {
				myui.Text(locales.SourceNoGroups()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			})
			myui.List(groups, func(group string) string { return group }, func(group string, _ myui.ListRow) {
				count := 0
				for _, src := range a.sources.Peek() {
					if src.HasSourceGroup(group) {
						count++
					}
				}
				myui.Row().Style(s.Width(s.Fill), s.Padding(8, 4), s.Gap(8), s.Align(s.Center)).Children(func() {
					myui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						myui.Text(group).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						myui.Text(locales.SourceGroupCount(count)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					})
					kit.PlainButton(locales.SourceRename()).Label(locales.SourceRenameGroupLabelPrefix() + group).OnClick(func() { a.startGroupRename(group) })
					kit.PlainButton(locales.ActionDelete()).Label(locales.SourceDeleteGroupLabelPrefix() + group).OnClick(func() { a.startGroupDelete(group) })
				})
			}).Style(s.Width(s.Fill), s.MaxHeight(340))
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				kit.PlainButton(locales.SourceClose()).OnClick(func() { m.groupsOpen.Set(false) })
			})
		}, func() {
			myui.Show(func() bool { return m.groupAction.Get() == "rename" }, func() {
				myui.Text(locales.SourceRenameGroupTitle()).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				myui.Text(func() string { return m.groupTarget.Get() }).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				myui.TextInput(m.groupInput).Label(locales.SourceNewGroupName()).Style(s.Width(s.Fill))
				myui.Show(func() bool { return m.groupErr.Get() != "" }, func() {
					myui.Text(m.groupErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
				})
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					kit.PlainButton(locales.KitCancel()).OnClick(func() { m.groupAction.Set("") })
					kit.PlainPrimaryButton(locales.SourceSave()).Disabled(m.busy).OnClick(func() { a.confirmGroupRename() })
				})
			}, func() {
				myui.Text(locales.SourceDeleteGroupTitle()).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				myui.Text(func() string {
					return locales.SourceDeleteGroupDesc(m.groupTarget.Get())
				}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					kit.PlainButton(locales.KitCancel()).OnClick(func() { m.groupAction.Set("") })
					kit.PlainPrimaryButton(locales.SourceConfirmDelete()).Disabled(m.busy).OnClick(func() { a.confirmGroupDelete() })
				})
			})
		})
	})

	keyboardDialog(m.addGroupOpen, func(panel myui.Element) {
		panel.Label(locales.SourceAddGroupTitle()).Style(s.Width(500), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceAddGroupTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(m.addGroupText).
			Placeholder(locales.SourceAddGroupPlaceholder()).
			Label(locales.SourceGroupNameLabel()).
			Style(s.Width(s.Fill))
		existing := sortedSourceGroups(a.sources.Peek())
		if len(existing) > 0 {
			myui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for _, group := range existing {
					g := group
					kit.PlainButton(locales.SourceUseGroupPrefix() + g).Label(locales.SourceUseExistingGroupLabelPrefix() + g).OnClick(func() {
						m.addGroupText.Set(appendSourceGroupValue(m.addGroupText.Peek(), g))
					})
				}
			})
		}
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { m.addGroupOpen.Set(false) })
			kit.PlainPrimaryButton(locales.SourceConfirmAddGroup()).Disabled(m.busy).OnClick(func() { a.addGroupsToSelected(m.addGroupText.Peek()) })
		})
	})

	keyboardDialog(m.removeOpen, func(panel myui.Element) {
		panel.Label(locales.SourceRemoveGroupTitle()).Style(s.Width(500), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceRemoveGroupTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.SourceRemoveGroupDesc()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Show(func() bool { return len(groups.Get()) == 0 }, func() {
			myui.Text(locales.SourceNoGroups()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		})
		myui.List(groups, func(group string) string { return group }, func(group string, _ myui.ListRow) {
			kit.PlainButton(group).Label(locales.SourceRemoveGroupLabelPrefix() + group).Disabled(m.busy).OnClick(func() { a.removeGroupFromSelected(group) })
		}).Style(s.Width(s.Fill), s.MaxHeight(340))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainButton(locales.SourceClose()).OnClick(func() { m.removeOpen.Set(false) })
		})
	})

	keyboardDialog(m.sortFilterOpen, func(panel myui.Element) {
		panel.Label(locales.SourceSortFilterTitle()).Style(s.Width(500), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceSortFilterTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.SelectNamed(m.sortBy, []string{"manual", "weight", "name", "url", "update", "respond", "enabled"}, sourceSortLabel).
			Label(locales.SourceSortFieldLabel()).
			Style(s.Width(s.Fill))
		myui.Text(locales.SourceSortDirectionLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		kit.Segmented([]string{locales.SourceSortAscending(), locales.SourceSortDescending()}, func() int {
			if m.sortAsc.Get() {
				return 0
			}
			return 1
		}, func(i int) { m.sortAsc.Set(i == 0) })
		myui.SelectNamed(m.quick, func() []string { return a.sourceQuickOptions() }, sourceQuickLabel).
			Label(locales.SourceQuickFilterLabel()).
			Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.Button(locales.SourceReset(), kit.Outline, kit.SM, func() { a.resetSourceSortFilter() })
			kit.Button(locales.SourceClose(), kit.Primary, kit.SM, func() { m.sortFilterOpen.Set(false) })
		})
	})

	keyboardDialog(m.exportAllOpen, func(panel myui.Element) {
		panel.Label(locales.SourceExportAll()).Style(s.Width(460), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceExportAll()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return locales.SourceExportAllDesc(len(a.sources.Get()))
		}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.Button(locales.KitCancel(), kit.Outline, kit.SM, func() { m.exportAllOpen.Set(false) })
			kit.Button(locales.SourceExportClipboard(), kit.Outline, kit.SM, func() {
				m.exportAllOpen.Set(false)
				a.copyAllSources()
			})
			kit.Button(locales.SourceExportFile(), kit.Primary, kit.SM, func() {
				m.exportAllOpen.Set(false)
				a.saveAllSources()
			})
		})
	})

	myui.Dynamic(func() {
		desc := locales.SourceDeleteSourceConfirmDefault()
		if src := m.deleteSourceTarget.Get(); src != nil {
			desc = locales.SourceDeleteSourceConfirm(src.Name)
		}
		kit.AlertDialog(m.deleteSourceOpen, locales.SourceDeleteTitle(), desc, locales.SourceConfirmDelete(), true, func() {
			a.confirmDeleteSource()
		})
	})

	keyboardDialog(m.deleteOpen, func(panel myui.Element) {
		panel.Label(locales.SourceDeleteSelectedTitle()).Style(s.Width(480), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceDeleteSelectedTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return locales.SourceDeleteSelectedDesc(a.selectedVisibleCount())
		}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { m.deleteOpen.Set(false) })
			kit.PlainPrimaryButton(locales.SourceConfirmDelete()).Disabled(m.busy).OnClick(func() { a.batchDelete() })
		})
	})
}

// defaultSaveFile hands over a finished file: on a phone an app has no path to
// write to, only the system's picker that takes a copy.
func defaultSaveFile(name string, data []byte) (string, error) {
	dir, err := os.MkdirTemp("", "export")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return mygo.Dialog.SaveCopy(path, name)
}
