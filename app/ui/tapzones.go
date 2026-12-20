package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

const (
	clickActionNone        = -1
	clickActionMenu        = 0
	clickActionNextPage    = 1
	clickActionPrevPage    = 2
	clickActionNextChapter = 3
	clickActionPrevChapter = 4
	clickActionBookmark    = 7 // Android ReadView.kt: add bookmark
	clickActionReplace     = 9
	clickActionChapterList = 10
	clickActionRefresh     = 100 // not Android's, whose numbers go on from 13
	clickZoneCount         = 9
	clickZoneCenter        = 4
)

type clickActionDef struct {
	Value int
	Label string
}

var clickActionDefs = [...]clickActionDef{
	{clickActionNone, "无"},
	{clickActionMenu, "菜单"},
	{clickActionNextPage, "下一页"},
	{clickActionPrevPage, "上一页"},
	{clickActionNextChapter, "下一章"},
	{clickActionPrevChapter, "上一章"},
	{clickActionBookmark, "添加书签"},
	{clickActionChapterList, "目录"},
	{clickActionReplace, "切换替换净化"},
	{clickActionRefresh, "刷新本章"},
}

var clickZoneNames = [clickZoneCount]string{
	"左上", "中上", "右上",
	"左中", "正中", "右中",
	"左下", "中下", "右下",
}

type tapZoneState struct {
	dialog  *myui.Signal[bool]
	editing *myui.Signal[int]
}

func newTapZoneState() *tapZoneState {
	return &tapZoneState{
		dialog:  myui.NewSignal(false),
		editing: myui.NewSignal(-1),
	}
}

func defaultClickActions() [9]int {
	return [9]int{
		clickActionPrevPage, clickActionPrevPage, clickActionNextPage,
		clickActionPrevPage, clickActionMenu, clickActionNextPage,
		clickActionPrevPage, clickActionNextPage, clickActionNextPage,
	}
}

// normalizeClickActions repairs a layout that would leave no way to open the reader menu.
func normalizeClickActions(actions [9]int) ([9]int, bool) {
	for _, action := range actions {
		if action == clickActionMenu {
			return actions, false
		}
	}
	actions[clickZoneCenter] = clickActionMenu
	return actions, true
}

func clickActionName(action int) string {
	for _, def := range clickActionDefs {
		if def.Value == action {
			return def.Label
		}
	}
	return "不支持的操作"
}

func clickZoneName(zone int) string {
	if zone < 0 || zone >= clickZoneCount {
		return ""
	}
	return clickZoneNames[zone]
}

func hitTapZone(x, y, width, height float32) int {
	if width <= 0 || height <= 0 || x < 0 || y < 0 || x >= width || y >= height {
		return -1
	}
	col := int(x * 3 / width)
	row := int(y * 3 / height)
	col = min(max(col, 0), 2)
	row = min(max(row, 0), 2)
	return row*3 + col
}

func readingTapZone(e myui.PointerEvent, size myui.Size, insets myui.Insets) int {
	width := size.Width - insets.Left - insets.Right
	height := size.Height - insets.Top - insets.Bottom
	return hitTapZone(e.X-insets.Left, e.Y-insets.Top, width, height)
}

func (a *App) openTapZoneDialog() {
	a.tapZones.editing.Set(-1)
	a.tapZones.dialog.Set(true)
}

func (a *App) viewTapZoneDialog() {
	keyboardDialog(a.tapZones.dialog, func(panel myui.Element) {
		panel.Label("点击区域设置").Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("点击区域设置").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Show(
			func() bool { return a.tapZones.editing.Get() < 0 },
			a.tapZoneGridView,
			a.tapZoneActionListView,
		)
	})
}

func (a *App) tapZoneGridView() {
	myui.Text("点击一个区域选择操作").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	for row := 0; row < 3; row++ {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for col := 0; col < 3; col++ {
				zone := row*3 + col
				cell := myui.ButtonBase().Label("点击区域:"+clickZoneName(zone)).OnClick(func() {
					a.tapZones.editing.Set(zone)
				}).Style(
					s.Grow(1),
					s.Basis(s.Percent(30)),
					s.MinWidth(0),
					s.MinHeight(58),
					s.Padding(4, 4),
					s.Justify(s.Center),
					s.Align(s.Center),
					s.Gap(2),
				)
				cell.Children(func() {
					myui.Text(clickZoneName(zone)).Style(
						s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.TextAlign(s.Center),
					)
					myui.Text(func() string {
						return clickActionName(a.prefs.Get().ClickActions[zone])
					}).Style(
						s.FontSize(12), s.TextAlign(s.Center), s.MaxLines(2), s.LineHeight(1.15),
					)
				})
			}
		})
	}
	myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
		myui.Button("恢复默认").Label("恢复默认点击区域").OnClick(func() {
			a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				p.ClickActions = defaultClickActions()
				return p
			})
			a.Toast("已恢复默认点击区域", false)
		})
		myui.Button("关闭").Label("关闭点击区域").OnClick(func() {
			a.tapZones.dialog.Set(false)
		})
	})
}

func (a *App) tapZoneActionListView() {
	zone := a.tapZones.editing.Peek()
	c := myui.Current()
	myui.Text("选择操作").Style(s.FontSize(16), s.FontWeight(s.Semibold))
	myui.Text("点击区域："+clickZoneName(zone)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	myui.ScrollView().Label("点击区域操作列表").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		maxH := float32(360)
		if c != nil {
			if vh := c.Size().Get().Height; vh > 0 {
				maxH = max(min(vh-230, 400), 160)
			}
		}
		return s.Of(s.MaxHeight(maxH))
	})).Children(func() {
		myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for _, def := range clickActionDefs {
				def := def
				myui.Button(def.Label).Label("操作:"+def.Label).OnClick(func() {
					a.setClickAction(zone, def.Value)
					a.tapZones.editing.Set(-1)
				}).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
					if a.prefs.Get().ClickActions[zone] == def.Value {
						return s.Of(selectedButtonStyle(), s.Width(s.Fill))
					}
					return s.Of(s.Width(s.Fill))
				}))
			}
		})
	})
	myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
		myui.Button("返回").Label("返回点击区域").OnClick(func() {
			a.tapZones.editing.Set(-1)
		})
	})
}

func (a *App) setClickAction(zone, action int) {
	if zone < 0 || zone >= clickZoneCount {
		return
	}
	repaired := false
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.ClickActions[zone] = action
		p.ClickActions, repaired = normalizeClickActions(p.ClickActions)
		return p
	})
	if repaired {
		a.Toast("当前没有配置菜单区域，已自动恢复中间区域为菜单", true)
	}
}

func (a *App) readerTapControls() {
	myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		myui.Text("点击区域").Style(s.Width(64), s.FontSize(13))
		myui.Button("调整点击区域").Label("调整点击区域").OnClick(func() {
			a.openTapZoneDialog()
		}).Style(s.Grow(1))
	})
}

func (rs *readerState) runClickAction(action int, scrollViewH float32) {
	switch action {
	case clickActionNone:
		return
	case clickActionMenu:
		rs.showMenu.Set(true)
	case clickActionNextPage:
		if rs.app.prefs.Peek().ScrollMode {
			rs.scrollPage(1, scrollViewH)
		} else {
			rs.turnPage(1)
		}
	case clickActionPrevPage:
		if rs.app.prefs.Peek().ScrollMode {
			rs.scrollPage(-1, scrollViewH)
		} else {
			rs.turnPage(-1)
		}
	case clickActionNextChapter:
		rs.nextChapter()
	case clickActionPrevChapter:
		rs.prevChapter(false)
	case clickActionBookmark:
		rs.app.openBookmarkEditorAt(rs.charPos.Peek(), "")
	case clickActionChapterList:
		rs.showMenu.Set(false)
		rs.showTOC.Set(true)
	case clickActionReplace:
		rs.app.toggleReaderUseReplace()
	case clickActionRefresh:
		rs.refreshChapter()
	default:
		rs.app.Toast(fmt.Sprintf("点击区域对应操作（%d）当前版本不支持", action), false)
	}
}
