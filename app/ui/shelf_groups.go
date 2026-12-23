package ui

import (
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

type shelfUIState struct {
	layoutOpen *myui.Signal[bool]
	manageOpen *myui.Signal[bool]

	confirmRemoveOpen   *myui.Signal[bool]
	confirmRemoveURL    string
	confirmRemoveName   string
	confirmRemoveDetail bool
	confirmDeleteOpen   *myui.Signal[bool]
	confirmDeleteID     int64
	confirmDeleteName   string

	editOpen       *myui.Signal[bool]
	editID         int64
	editIsNew      bool
	editFromAssign bool
	editName       *myui.Signal[string]
	editShownName  string // editName as first filled in
	editSort       *myui.Signal[int]
	editRefresh    *myui.Signal[bool]
	editErr        *myui.Signal[string]

	zipImport *zipImportState

	assignOpen   *myui.Signal[bool]
	assignBook   *myui.Signal[*model.Book]
	assignChecks map[int64]*myui.Signal[bool]
}

func newShelfState() *shelfUIState {
	return &shelfUIState{
		layoutOpen:        myui.NewSignal(false),
		manageOpen:        myui.NewSignal(false),
		confirmRemoveOpen: myui.NewSignal(false),
		confirmDeleteOpen: myui.NewSignal(false),
		editOpen:          myui.NewSignal(false),
		editName:          myui.NewSignal(""),
		editSort:          myui.NewSignal(-1),
		editRefresh:       myui.NewSignal(true),
		editErr:           myui.NewSignal(""),
		assignOpen:        myui.NewSignal(false),
		assignBook:        myui.NewSignalFunc[*model.Book](nil, nil),
	}
}

var shelfLayoutOptions = []struct {
	Value int
	Label func() string
}{
	{model.BookshelfLayoutList, locales.ShelfLayoutList},
	{model.BookshelfLayout3, locales.ShelfLayout3},
	{model.BookshelfLayout4, locales.ShelfLayout4},
	{model.BookshelfLayout5, locales.ShelfLayout5},
	{model.BookshelfLayout6, locales.ShelfLayout6},
}

var shelfSortOptions = []struct {
	Value int
	Label func() string
}{
	{model.BookshelfSortReadTime, locales.ShelfSortReadTime},
	{model.BookshelfSortUpdateTime, locales.ShelfSortUpdateTime},
	{model.BookshelfSortName, locales.ShelfSortName},
	{model.BookshelfSortManual, locales.ShelfSortManual},
	{model.BookshelfSortComposite, locales.ShelfSortComposite},
	{model.BookshelfSortAuthor, locales.ShelfSortAuthor},
}

func shelfSortLabel(mode int) string {
	for _, opt := range shelfSortOptions {
		if opt.Value == mode {
			return opt.Label()
		}
	}
	return locales.ShelfSortFollowGlobal()
}

func findBookGroup(groups []*model.BookGroup, id int64) *model.BookGroup {
	for _, g := range groups {
		if g != nil && g.GroupID == id {
			return g
		}
	}
	return nil
}

func customGroupMask(groups []*model.BookGroup) int64 {
	var mask int64
	for _, g := range groups {
		if g != nil && g.GroupID > 0 {
			mask |= g.GroupID
		}
	}
	return mask
}

func activeBookGroupOf(groups []*model.BookGroup, active int64) *model.BookGroup {
	if g := findBookGroup(groups, active); g != nil {
		return g
	}
	if g := findBookGroup(groups, model.BookGroupAll); g != nil {
		return g
	}
	return &model.BookGroup{
		GroupID:       model.BookGroupAll,
		GroupName:     locales.GroupAllFallback(),
		Order:         -10,
		EnableRefresh: true,
		Show:          true,
		BookSort:      -1,
	}
}

func (a *App) activeBookGroup() *model.BookGroup {
	return activeBookGroupOf(a.bookGroups.Peek(), a.prefs.Peek().ActiveBookGroup)
}

func (a *App) reloadBookGroups() {
	if a.cfg.Store == nil {
		return
	}
	groups, err := a.cfg.Store.BookGroups()
	if err != nil {
		return
	}
	a.bookGroups.Set(groups)
	active := a.prefs.Peek().ActiveBookGroup
	next := active
	if active != model.BookGroupAll {
		if g := findBookGroup(groups, active); g == nil || !g.Show {
			next = model.BookGroupAll
		}
	}
	if next != active {
		a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
			p.ActiveBookGroup = next
			return p
		})
	}
}

func (a *App) setActiveBookGroup(id int64) {
	if a.prefs.Peek().ActiveBookGroup == id {
		return
	}
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ActiveBookGroup = id
		return p
	})
}

func (a *App) setShelfLayout(layout int) {
	if a.prefs.Peek().BookshelfLayout == layout {
		return
	}
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.BookshelfLayout = layout
		return p
	})
}

func (a *App) setShelfSort(sortMode int) {
	if a.prefs.Peek().BookshelfSort == sortMode {
		return
	}
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.BookshelfSort = sortMode
		return p
	})
}

func (a *App) moveBookGroup(groupID int64, delta int) {
	groups := a.bookGroups.Peek()
	idx := -1
	for i, g := range groups {
		if g != nil && g.GroupID == groupID {
			idx = i
			break
		}
	}
	to := idx + delta
	if idx < 0 || to < 0 || to >= len(groups) {
		return
	}
	ids := make([]int64, len(groups))
	for i, g := range groups {
		ids[i] = g.GroupID
	}
	ids[idx], ids[to] = ids[to], ids[idx]
	if err := a.cfg.Store.ReorderBookGroups(ids); err != nil {
		a.Toast(locales.GroupReorderFailed(formatError(err)), true)
		return
	}
	a.reloadBookGroups()
}

func (a *App) setBookGroupShow(groupID int64, show bool) error {
	g := findBookGroup(a.bookGroups.Peek(), groupID)
	if g == nil {
		return errors.New(locales.GroupNotFound())
	}
	next := *g
	next.Show = show
	if err := a.cfg.Store.SaveBookGroup(&next); err != nil {
		return err
	}
	a.reloadBookGroups()
	if !show && a.prefs.Peek().ActiveBookGroup == groupID {
		a.setActiveBookGroup(model.BookGroupAll)
	}
	return nil
}

func (a *App) deleteCustomBookGroup(groupID int64, name string) {
	if groupID <= 0 || a.cfg.Store == nil {
		return
	}
	if err := a.cfg.Store.DeleteBookGroup(groupID); err != nil {
		a.Toast(locales.GroupDeleteFailed(formatError(err)), true)
		return
	}
	a.reloadBookGroups()
	a.reloadShelf()
	a.Toast(locales.GroupDeleted(name), false)
}

func (a *App) askDeleteCustomBookGroup(groupID int64, name string) {
	if groupID <= 0 || a.shelf == nil {
		return
	}
	st := a.shelf
	st.confirmDeleteID = groupID
	st.confirmDeleteName = name
	st.confirmDeleteOpen.Set(true)
}

func (a *App) confirmDeleteCustomBookGroup() {
	st := a.shelf
	if st == nil {
		return
	}
	id, name := st.confirmDeleteID, st.confirmDeleteName
	st.confirmDeleteID, st.confirmDeleteName = 0, ""
	if id > 0 {
		a.deleteCustomBookGroup(id, name)
	}
}

func (a *App) askDetailRemoveFromShelf(b *model.Book) {
	a.askRemoveBook(b, true)
}

func (a *App) askRemoveBook(b *model.Book, fromDetail bool) {
	if b == nil || a.shelf == nil {
		return
	}
	st := a.shelf
	st.confirmRemoveURL = b.URL
	st.confirmRemoveName = b.Name
	st.confirmRemoveDetail = fromDetail
	st.confirmRemoveOpen.Set(true)
}

func (a *App) confirmRemoveFromShelf() {
	st := a.shelf
	if st == nil {
		return
	}
	url, name, fromDetail := st.confirmRemoveURL, st.confirmRemoveName, st.confirmRemoveDetail
	st.confirmRemoveURL, st.confirmRemoveName, st.confirmRemoveDetail = "", "", false
	if url == "" {
		return
	}
	a.deleteBookFromShelf(&model.Book{URL: url, Name: name}, fromDetail)
}

func (a *App) openNewBookGroup(fromAssign bool) {
	st := a.shelf
	st.editID = 0
	st.editIsNew = true
	st.editFromAssign = fromAssign
	st.editName.Set("")
	st.editSort.Set(-1)
	st.editRefresh.Set(true)
	st.editErr.Set("")
	st.editOpen.Set(true)
}

func (a *App) openEditBookGroup(g *model.BookGroup) {
	if g == nil {
		return
	}
	st := a.shelf
	st.editID = g.GroupID
	st.editIsNew = false
	st.editFromAssign = false
	st.editShownName = bookGroupLabel(g)
	st.editName.Set(st.editShownName)
	st.editSort.Set(g.BookSort)
	st.editRefresh.Set(g.EnableRefresh)
	st.editErr.Set("")
	st.editOpen.Set(true)
}

func (a *App) saveBookGroupForm() {
	st := a.shelf
	if st == nil || a.cfg.Store == nil {
		return
	}
	name := strings.TrimSpace(st.editName.Peek())
	if name == "" {
		st.editErr.Set(locales.GroupNameEmpty())
		return
	}
	sortMode := st.editSort.Peek()
	enableRefresh := st.editRefresh.Peek()
	if st.editIsNew {
		g, err := a.cfg.Store.AddCustomBookGroup(name, sortMode, enableRefresh)
		if err != nil {
			st.editErr.Set(formatError(err))
			return
		}
		if st.editFromAssign && st.assignOpen.Peek() {
			if st.assignChecks == nil {
				st.assignChecks = make(map[int64]*myui.Signal[bool])
			}
			st.assignChecks[g.GroupID] = myui.NewSignal(true)
		}
		st.editOpen.Set(false)
		a.reloadBookGroups()
		a.reloadShelf()
		a.Toast(locales.GroupCreated(g.GroupName), false)
		return
	}
	old := findBookGroup(a.bookGroups.Peek(), st.editID)
	if old == nil {
		st.editErr.Set(locales.GroupNotFound())
		return
	}
	next := *old
	// An untouched name may be a translation: keep the stored one.
	if name != strings.TrimSpace(st.editShownName) {
		next.GroupName = name
	}
	next.BookSort = sortMode
	next.EnableRefresh = enableRefresh
	if err := a.cfg.Store.SaveBookGroup(&next); err != nil {
		st.editErr.Set(formatError(err))
		return
	}
	st.editOpen.Set(false)
	a.reloadBookGroups()
	a.reloadShelf()
	a.Toast(locales.GroupSaved(bookGroupLabel(&next)), false)
}

func (a *App) openBookGroupAssignFor(b *model.Book) {
	if b == nil || a.cfg.Store == nil || a.shelf == nil {
		return
	}
	st := a.shelf
	st.assignBook.Set(b.Clone())
	st.assignChecks = make(map[int64]*myui.Signal[bool])
	for _, g := range a.bookGroups.Peek() {
		if g != nil && g.GroupID > 0 {
			st.assignChecks[g.GroupID] = myui.NewSignal(b.Group&g.GroupID != 0)
		}
	}
	st.assignOpen.Set(true)
}

func (a *App) openBookGroupAssign() {
	a.openBookGroupAssignFor(a.detailBook.Peek())
}

func (a *App) openBookGroupPicker(b *model.Book) {
	a.openBookGroupAssignFor(b)
}

func (a *App) confirmBookGroupAssign() {
	st := a.shelf
	if st == nil {
		return
	}
	book := st.assignBook.Peek()
	if book == nil || a.cfg.Store == nil {
		st.assignOpen.Set(false)
		return
	}
	var mask int64
	for _, g := range a.bookGroups.Peek() {
		if g == nil || g.GroupID <= 0 {
			continue
		}
		if sig := st.assignChecks[g.GroupID]; sig != nil && sig.Peek() {
			mask |= g.GroupID
		}
	}
	if err := a.cfg.Store.UpdateBookGroupBits(book.URL, mask); err != nil {
		a.Toast(locales.GroupAssignSaveFailed(formatError(err)), true)
		return
	}
	if cur := a.detailBook.Peek(); cur != nil && cur.URL == book.URL {
		next := cur.Clone()
		next.Group = mask
		a.detailBook.Set(next)
	}
	st.assignOpen.Set(false)
	a.reloadShelf()
	a.Toast(locales.GroupAssignSaved(), false)
}

func (a *App) bookGroupManageRow(g *model.BookGroup) {
	item := *g
	name := bookGroupLabel(g)
	all := item.GroupID == model.BookGroupAll
	groups := a.bookGroups.Peek()
	idx := -1
	for i, x := range groups {
		if x != nil && x.GroupID == item.GroupID {
			idx = i
			break
		}
	}
	showSig := myui.NewSignal(item.Show)
	saved := item.Show
	myui.Watch(func() bool { return showSig.Get() }, func(on, _ bool) {
		if on == saved || a.cfg.Store == nil {
			return
		}
		if all && !on {
			showSig.Set(saved)
			return
		}
		if err := a.setBookGroupShow(item.GroupID, on); err != nil {
			showSig.Set(saved)
			a.Toast(locales.GroupSaveFailed(formatError(err)), true)
			return
		}
		saved = on
	})

	compact := s.Of(s.Padding(4, 8), s.FontSize(12))
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Margin(0, 0, 8, 0),
		s.Gap(6),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(kit.Radius2XL),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Text(name).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			if item.GroupID < 0 {
				myui.Badge(locales.GroupBadgeSystem())
			} else {
				myui.Badge(locales.GroupBadgeCustom())
			}
			if item.BookSort >= 0 {
				myui.Badge(locales.GroupBadgeSort(shelfSortLabel(item.BookSort)))
			}
			if !item.EnableRefresh {
				myui.Badge(locales.GroupBadgeNoRefresh())
			}
			if !item.Show && !all {
				myui.Badge(locales.GroupBadgeHidden())
			}
		})
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			kit.Switch(showSig, locales.GroupShow()).Label(locales.GroupShowA11y(name)).Disabled(all)
			kit.PlainButton(locales.GroupMoveUp()).Label(locales.GroupMoveUpA11y(name)).Disabled(idx <= 0).OnClick(func() {
				a.moveBookGroup(item.GroupID, -1)
			}).Style(compact)
			kit.PlainButton(locales.GroupMoveDown()).Label(locales.GroupMoveDownA11y(name)).Disabled(idx < 0 || idx >= len(groups)-1).OnClick(func() {
				a.moveBookGroup(item.GroupID, 1)
			}).Style(compact)
			kit.PlainButton(locales.GroupEdit()).Label(locales.GroupEditA11y(name)).OnClick(func() {
				a.openEditBookGroup(g)
			}).Style(compact)
			if item.GroupID > 0 {
				kit.PlainButton(locales.GroupDelete()).Label(locales.GroupDeleteA11y(name)).OnClick(func() {
					a.askDeleteCustomBookGroup(item.GroupID, item.GroupName)
				}).Style(compact)
			}
		})
	})
}

func (a *App) shelfDialogs() {
	st := a.shelf
	if st == nil {
		return
	}
	kit.AlertDialog(st.confirmRemoveOpen, locales.GroupRemoveDialogTitle(), func() string {
		return locales.GroupRemoveDialogBody(a.shelf.confirmRemoveName)
	}, locales.GroupRemoveConfirm(), true, func() { a.confirmRemoveFromShelf() })
	kit.AlertDialog(st.confirmDeleteOpen, locales.GroupDeleteDialogTitle(), func() string {
		return locales.GroupDeleteDialogBody(a.shelf.confirmDeleteName)
	}, locales.GroupDeleteConfirm(), true, func() { a.confirmDeleteCustomBookGroup() })
	a.layoutSortDialog()
	a.bookGroupManageDialog()
	a.bookGroupAssignDialog()
	a.bookGroupEditDialog()
	a.zipImportDialog()
}

func (a *App) layoutSortDialog() {
	st := a.shelf
	keyboardDialog(st.layoutOpen, func(panel myui.Element) {
		panel.Label(locales.GroupLayoutSortTitle()).Style(
			s.Width(440),
			s.MaxWidth(s.Percent(94)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text(locales.GroupLayoutSortTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.GroupLayout()).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			for _, opt := range shelfLayoutOptions {
				o := opt
				label := o.Label()
				kit.PlainButton(label).Label(locales.GroupLayoutOptionA11y(label)).OnClick(func() {
					a.setShelfLayout(o.Value)
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().BookshelfLayout == o.Value {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})
		myui.Text(locales.GroupSort()).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			for _, opt := range shelfSortOptions {
				o := opt
				label := o.Label()
				kit.PlainButton(label).Label(locales.GroupSortOptionA11y(label)).OnClick(func() {
					a.setShelfSort(o.Value)
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().BookshelfSort == o.Value {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})
		myui.Text(locales.GroupLayoutSortNote()).Style(
			s.FontSize(12),
			s.TextColor(s.Palette.TextMuted),
		)
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainPrimaryButton(locales.GroupClose()).OnClick(func() { st.layoutOpen.Set(false) })
		})
	})
}

func (a *App) bookGroupManageDialog() {
	st := a.shelf
	keyboardDialog(st.manageOpen, func(panel myui.Element) {
		panel.Label(locales.ShelfManageShelfGroups()).Style(
			s.Width(540),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			myui.Text(locales.ShelfManageShelfGroups()).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
			kit.PlainPrimaryButton(locales.GroupNew()).Label(locales.GroupNew()).OnClick(func() {
				a.openNewBookGroup(false)
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(420)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
				myui.For(a.bookGroups, func(g *model.BookGroup) int64 { return g.GroupID }, func(g *model.BookGroup) {
					a.bookGroupManageRow(g)
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainButton(locales.GroupClose()).OnClick(func() { st.manageOpen.Set(false) })
		})
	})
}

func (a *App) bookGroupEditDialog() {
	st := a.shelf
	keyboardDialog(st.editOpen, func(panel myui.Element) {
		heading := locales.GroupEditTitle()
		if st.editIsNew {
			heading = locales.GroupNew()
		}
		panel.Label(heading).Style(
			s.Width(460),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(st.editName).Label(locales.GroupNameLabel()).Placeholder(locales.GroupNamePlaceholder()).Style(s.Width(s.Fill))
		myui.Text(locales.GroupSortLabel()).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(260)).Children(func() {
			myui.RadioGroup(func() {
				myui.Radio(st.editSort, -1, locales.ShelfSortFollowGlobal())
				for _, opt := range shelfSortOptions {
					myui.Radio(st.editSort, opt.Value, opt.Label())
				}
			}).Label(locales.GroupSortLabel())
		})
		myui.Checkbox(st.editRefresh, locales.GroupAllowRefresh())
		myui.Show(func() bool { return st.editErr.Get() != "" }, func() {
			myui.Text(st.editErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton(locales.GroupCancel()).OnClick(func() { st.editOpen.Set(false) })
			kit.PlainPrimaryButton(locales.GroupSave()).OnClick(func() { a.saveBookGroupForm() })
		})
	})
}

func (a *App) bookGroupAssignDialog() {
	st := a.shelf
	keyboardDialog(st.assignOpen, func(panel myui.Element) {
		panel.Label(locales.GroupAssignTitle()).Style(
			s.Width(440),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text(locales.GroupAssignTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			if b := st.assignBook.Get(); b != nil {
				return b.Name
			}
			return ""
		}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(320)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				myui.Dynamic(func() {
					anyCustom := false
					for _, g := range a.bookGroups.Get() {
						if g == nil || g.GroupID <= 0 {
							continue
						}
						anyCustom = true
						sig := st.assignChecks[g.GroupID]
						if sig == nil {
							sig = myui.NewSignal(false)
							if st.assignChecks != nil {
								st.assignChecks[g.GroupID] = sig
							}
						}
						myui.Checkbox(sig, g.GroupName)
					}
					if !anyCustom {
						myui.Text(locales.GroupAssignEmpty()).Style(
							s.FontSize(12),
							s.TextColor(s.Palette.TextMuted),
						)
					}
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.GroupNew()).Label(locales.GroupNew()).OnClick(func() {
				a.openNewBookGroup(true)
			})
			myui.Spacer()
			kit.PlainButton(locales.GroupCancel()).OnClick(func() { st.assignOpen.Set(false) })
			kit.PlainPrimaryButton(locales.GroupAssignConfirm()).OnClick(func() { a.confirmBookGroupAssign() })
		})
	})
}
