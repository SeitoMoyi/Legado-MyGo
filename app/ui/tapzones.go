package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

const (
	clickActionNone        = -1
	clickActionMenu        = 0
	clickActionNextPage    = 1
	clickActionPrevPage    = 2
	clickActionNextChapter = 3
	clickActionPrevChapter = 4
	clickActionBookmark    = 7 // Android ReadView.kt: add bookmark
	clickActionEditContent = 8
	clickActionReplace     = 9
	clickActionChapterList = 10
	clickActionSearchText  = 11
	clickActionRefresh     = 100 // not Android's, whose numbers go on from 13
	clickZoneCount         = 9
	clickZoneCenter        = 4
)

type clickActionDef struct {
	Value int
	Label string
}

var clickActionDefs = [...]clickActionDef{
	{clickActionNone, "none"},
	{clickActionMenu, "menu"},
	{clickActionNextPage, "nextPage"},
	{clickActionPrevPage, "prevPage"},
	{clickActionNextChapter, "nextChapter"},
	{clickActionPrevChapter, "prevChapter"},
	{clickActionBookmark, "bookmark"},
	{clickActionEditContent, "editContent"},
	{clickActionChapterList, "chapterList"},
	{clickActionReplace, "replace"},
	{clickActionSearchText, "contentSearch"},
	{clickActionRefresh, "refresh"},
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

func clickActionLabel(action int) string {
	switch action {
	case clickActionNone:
		return locales.TapzoneActionNone()
	case clickActionMenu:
		return locales.ReaderMenu()
	case clickActionNextPage:
		return locales.TapzoneActionNextPage()
	case clickActionPrevPage:
		return locales.TapzoneActionPrevPage()
	case clickActionNextChapter:
		return locales.ReaderNextChapter()
	case clickActionPrevChapter:
		return locales.ReaderPrevChapter()
	case clickActionBookmark:
		return locales.BookmarkAdd()
	case clickActionChapterList:
		return locales.ReaderToc()
	case clickActionEditContent:
		return locales.ChapterEditTitle()
	case clickActionSearchText:
		return locales.ContentSearchTitle()
	case clickActionReplace:
		return locales.TapzoneActionReplace()
	case clickActionRefresh:
		return locales.ReaderRefreshChapter()
	default:
		return locales.TapzoneUnsupportedAction()
	}
}

func clickActionName(action int) string {
	for _, def := range clickActionDefs {
		if def.Value == action {
			return clickActionLabel(action)
		}
	}
	return locales.TapzoneUnsupportedAction()
}

func clickZoneName(zone int) string {
	switch zone {
	case 0:
		return locales.TapzoneZoneTopLeft()
	case 1:
		return locales.TapzoneZoneTopCenter()
	case 2:
		return locales.TapzoneZoneTopRight()
	case 3:
		return locales.TapzoneZoneMiddleLeft()
	case clickZoneCenter:
		return locales.TapzoneZoneCenter()
	case 5:
		return locales.TapzoneZoneMiddleRight()
	case 6:
		return locales.TapzoneZoneBottomLeft()
	case 7:
		return locales.TapzoneZoneBottomCenter()
	case 8:
		return locales.TapzoneZoneBottomRight()
	default:
		return ""
	}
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

// readingTapZone tells the zone of a tap on the reading surface. The place of
// the event is already inside the safe area. A tap beside the camera cutout is
// left or right of it (readerSideSlop) and counts for the nearest column.
func readingTapZone(e myui.PointerEvent, size myui.Size, insets myui.Insets) int {
	width := size.Width - insets.Left - insets.Right
	height := size.Height - insets.Top - insets.Bottom
	return hitTapZone(min(max(e.X, 0), width-1), e.Y, width, height)
}

// readerSideSlop lets the reading surface take touches in the strips beside
// it, which a phone on its side leaves free for the camera. Nothing may reach
// the text under the contents or a picture, which leave the strips open.
func (a *App) readerSideSlop() s.Attr {
	c := myui.Current()
	rs := a.reader
	return s.Dynamic(func() s.Attr {
		in := c.SafeArea().Get()
		if rs.showTOC.Get() || rs.preview.Get().Open {
			in = myui.Insets{}
		}
		return s.Of(s.HitSlopLeft(in.Left), s.HitSlopRight(in.Right))
	})
}

func (a *App) openTapZoneDialog() {
	a.tapZones.editing.Set(-1)
	a.tapZones.dialog.Set(true)
}

func (a *App) viewTapZoneDialog() {
	keyboardDialog(a.tapZones.dialog, func(panel myui.Element) {
		panel.Label(locales.TapzoneSettingsTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.TapzoneSettingsTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Show(
			func() bool { return a.tapZones.editing.Get() < 0 },
			a.tapZoneGridView,
			a.tapZoneActionListView,
		)
	})
}

func (a *App) tapZoneGridView() {
	myui.Text(locales.TapzonePickZoneHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	for row := 0; row < 3; row++ {
		myui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for col := 0; col < 3; col++ {
				zone := row*3 + col
				cell := myui.ButtonBase().Label(locales.TapzoneZoneButtonLabel(clickZoneName(zone))).OnClick(func() {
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
		kit.PlainButton(locales.TapzoneRestoreDefaults()).Label(locales.TapzoneRestoreDefaultsLabel()).OnClick(func() {
			a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				p.ClickActions = defaultClickActions()
				return p
			})
			a.Toast(locales.TapzoneRestoredDefaults(), false)
		})
		kit.PlainButton(locales.ReaderClose()).Label(locales.TapzoneCloseLabel()).OnClick(func() {
			a.tapZones.dialog.Set(false)
		})
	})
}

func (a *App) tapZoneActionListView() {
	zone := a.tapZones.editing.Peek()
	c := myui.Current()
	myui.Text(locales.TapzoneChooseAction()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
	myui.Text(locales.TapzoneZoneActionsLabel(clickZoneName(zone))).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	myui.ScrollView().Label(locales.TapzoneActionListLabel()).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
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
				label := clickActionLabel(def.Value)
				kit.PlainButton(label).Label(locales.TapzoneActionLabel(label)).OnClick(func() {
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
		kit.PlainButton(locales.TapzoneBack()).Label(locales.TapzoneBackLabel()).OnClick(func() {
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
		a.Toast(locales.TapzoneMenuRepairedToast(), true)
	}
}

func (rs *readerState) runClickAction(action int, scrollViewH float32) {
	switch action {
	case clickActionNone:
		return
	case clickActionMenu:
		if rs.auto.running.Peek() {
			if rs.auto.panel.Peek() {
				rs.hideAutoPanel()
			} else {
				rs.showAutoPanel()
			}
			return
		}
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
	case clickActionEditContent:
		rs.app.openChapterEdit()
	case clickActionSearchText:
		rs.app.openContentSearch("", false)
	case clickActionReplace:
		rs.app.toggleReaderUseReplace()
	case clickActionRefresh:
		rs.refreshChapter()
	default:
		rs.app.Toast(locales.TapzoneUnsupportedActionToast(action), false)
	}
}
