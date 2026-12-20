package ui

import (
	"errors"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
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
	editSort       *myui.Signal[int]
	editRefresh    *myui.Signal[bool]
	editErr        *myui.Signal[string]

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
	Label string
}{
	{model.BookshelfLayoutList, "列表"},
	{model.BookshelfLayout3, "3列"},
	{model.BookshelfLayout4, "4列"},
	{model.BookshelfLayout5, "5列"},
	{model.BookshelfLayout6, "6列"},
}

var shelfSortOptions = []struct {
	Value int
	Label string
}{
	{model.BookshelfSortReadTime, "按阅读时间"},
	{model.BookshelfSortUpdateTime, "按更新时间"},
	{model.BookshelfSortName, "按书名"},
	{model.BookshelfSortManual, "手动排序"},
	{model.BookshelfSortComposite, "综合排序"},
	{model.BookshelfSortAuthor, "按作者"},
}

func shelfSortLabel(mode int) string {
	for _, opt := range shelfSortOptions {
		if opt.Value == mode {
			return opt.Label
		}
	}
	return "跟随全局"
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
		GroupName:     "全部",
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
		a.Toast("调整分组顺序失败："+err.Error(), true)
		return
	}
	a.reloadBookGroups()
}

func (a *App) setBookGroupShow(groupID int64, show bool) error {
	g := findBookGroup(a.bookGroups.Peek(), groupID)
	if g == nil {
		return errors.New("分组不存在")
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
		a.Toast("删除分组失败："+err.Error(), true)
		return
	}
	a.reloadBookGroups()
	a.reloadShelf()
	a.Toast("已删除分组："+name, false)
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

func (a *App) askRemoveFromShelf(b *model.Book) {
	a.askRemoveBook(b, false)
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
	st.editName.Set(g.GroupName)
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
		st.editErr.Set("分组名称不能为空")
		return
	}
	sortMode := st.editSort.Peek()
	enableRefresh := st.editRefresh.Peek()
	if st.editIsNew {
		g, err := a.cfg.Store.AddCustomBookGroup(name, sortMode, enableRefresh)
		if err != nil {
			st.editErr.Set(err.Error())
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
		a.Toast("已新建分组："+g.GroupName, false)
		return
	}
	old := findBookGroup(a.bookGroups.Peek(), st.editID)
	if old == nil {
		st.editErr.Set("分组不存在")
		return
	}
	next := *old
	next.GroupName = name
	next.BookSort = sortMode
	next.EnableRefresh = enableRefresh
	if err := a.cfg.Store.SaveBookGroup(&next); err != nil {
		st.editErr.Set(err.Error())
		return
	}
	st.editOpen.Set(false)
	a.reloadBookGroups()
	a.reloadShelf()
	a.Toast("已保存分组："+name, false)
}

func (a *App) openBookGroupAssignFor(b *model.Book) {
	if b == nil || a.cfg.Store == nil || a.shelf == nil {
		return
	}
	st := a.shelf
	st.assignBook.Set(cloneBook(b))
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
		a.Toast("保存书籍分组失败："+err.Error(), true)
		return
	}
	if cur := a.detailBook.Peek(); cur != nil && cur.URL == book.URL {
		next := cloneBook(cur)
		next.Group = mask
		a.detailBook.Set(next)
	}
	st.assignOpen.Set(false)
	a.reloadShelf()
	a.Toast("已更新书籍分组", false)
}

func (a *App) bookGroupManageRow(g *model.BookGroup) {
	item := *g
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
			a.Toast("保存分组失败："+err.Error(), true)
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
			myui.Text(item.GroupName).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			if item.GroupID < 0 {
				myui.Badge("系统")
			} else {
				myui.Badge("自定义")
			}
			if item.BookSort >= 0 {
				myui.Badge("排序：" + shelfSortLabel(item.BookSort))
			}
			if !item.EnableRefresh {
				myui.Badge("不刷新")
			}
			if !item.Show && !all {
				myui.Badge("已隐藏")
			}
		})
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Switch(showSig, "显示").Label("显示分组:" + item.GroupName).Disabled(all)
			kit.PlainButton("上移").Label("上移分组:" + item.GroupName).Disabled(idx <= 0).OnClick(func() {
				a.moveBookGroup(item.GroupID, -1)
			}).Style(compact)
			kit.PlainButton("下移").Label("下移分组:" + item.GroupName).Disabled(idx < 0 || idx >= len(groups)-1).OnClick(func() {
				a.moveBookGroup(item.GroupID, 1)
			}).Style(compact)
			kit.PlainButton("编辑").Label("编辑分组:" + item.GroupName).OnClick(func() {
				a.openEditBookGroup(g)
			}).Style(compact)
			if item.GroupID > 0 {
				kit.PlainButton("删除").Label("删除分组:" + item.GroupName).OnClick(func() {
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
	kit.AlertDialog(st.confirmRemoveOpen, "移出书架", func() string {
		return fmt.Sprintf("确定要将《%s》移出书架吗？移出后书籍会从书架移除。", a.shelf.confirmRemoveName)
	}, "确认移出", true, func() { a.confirmRemoveFromShelf() })
	kit.AlertDialog(st.confirmDeleteOpen, "删除分组", func() string {
		return fmt.Sprintf("确定要删除分组「%s」吗？书籍仍会保留在书架，只会失去这个分组标记。", a.shelf.confirmDeleteName)
	}, "确认删除", true, func() { a.confirmDeleteCustomBookGroup() })
	a.layoutSortDialog()
	a.bookGroupManageDialog()
	a.bookGroupAssignDialog()
	a.bookGroupEditDialog()
}

func (a *App) layoutSortDialog() {
	st := a.shelf
	keyboardDialog(st.layoutOpen, func(panel myui.Element) {
		panel.Label("书架布局与排序").Style(
			s.Width(440),
			s.MaxWidth(s.Percent(94)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text("书架布局与排序").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text("布局").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			for _, opt := range shelfLayoutOptions {
				o := opt
				kit.PlainButton(o.Label).Label("布局:" + o.Label).OnClick(func() {
					a.setShelfLayout(o.Value)
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().BookshelfLayout == o.Value {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})
		myui.Text("排序").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			for _, opt := range shelfSortOptions {
				o := opt
				kit.PlainButton(o.Label).Label("排序:" + o.Label).OnClick(func() {
					a.setShelfSort(o.Value)
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().BookshelfSort == o.Value {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})
		myui.Text("全局排序对跟随全局的分组生效；可在“管理分组”中为单个分组设置排序。").Style(
			s.FontSize(12),
			s.TextColor(s.Palette.TextMuted),
		)
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainPrimaryButton("关闭").OnClick(func() { st.layoutOpen.Set(false) })
		})
	})
}

func (a *App) bookGroupManageDialog() {
	st := a.shelf
	keyboardDialog(st.manageOpen, func(panel myui.Element) {
		panel.Label("管理书架分组").Style(
			s.Width(540),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			myui.Text("管理书架分组").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
			kit.PlainPrimaryButton("新建分组").Label("新建分组").OnClick(func() {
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
			kit.PlainButton("关闭").OnClick(func() { st.manageOpen.Set(false) })
		})
	})
}

func (a *App) bookGroupEditDialog() {
	st := a.shelf
	keyboardDialog(st.editOpen, func(panel myui.Element) {
		heading := "编辑分组"
		if st.editIsNew {
			heading = "新建分组"
		}
		panel.Label(heading).Style(
			s.Width(460),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(st.editName).Label("分组名称").Placeholder("输入分组名称").Style(s.Width(s.Fill))
		myui.Text("分组排序").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(260)).Children(func() {
			myui.RadioGroup(func() {
				myui.Radio(st.editSort, -1, "跟随全局")
				for _, opt := range shelfSortOptions {
					myui.Radio(st.editSort, opt.Value, opt.Label)
				}
			}).Label("分组排序")
		})
		myui.Checkbox(st.editRefresh, "允许刷新目录")
		myui.Show(func() bool { return st.editErr.Get() != "" }, func() {
			myui.Text(st.editErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			kit.PlainButton("取消").OnClick(func() { st.editOpen.Set(false) })
			kit.PlainPrimaryButton("保存").OnClick(func() { a.saveBookGroupForm() })
		})
	})
}

func (a *App) bookGroupAssignDialog() {
	st := a.shelf
	keyboardDialog(st.assignOpen, func(panel myui.Element) {
		panel.Label("设置书籍分组").Style(
			s.Width(440),
			s.MaxWidth(s.Percent(94)),
			s.MaxHeight(s.Percent(90)),
			s.Padding(16),
			s.Gap(10),
		)
		myui.Text("设置书籍分组").Style(s.FontSize(17), s.FontWeight(s.Bold))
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
						myui.Text("还没有自定义分组，可点击“新建分组”创建。").Style(
							s.FontSize(12),
							s.TextColor(s.Palette.TextMuted),
						)
					}
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainButton("新建分组").Label("新建分组").OnClick(func() {
				a.openNewBookGroup(true)
			})
			myui.Spacer()
			kit.PlainButton("取消").OnClick(func() { st.assignOpen.Set(false) })
			kit.PlainPrimaryButton("确定").OnClick(func() { a.confirmBookGroupAssign() })
		})
	})
}
