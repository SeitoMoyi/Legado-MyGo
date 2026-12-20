package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

// subpageHeader is the header of a screen opened from another: a back arrow,
// the title with an optional line under it, and controls at the end.
func subpageHeader(title, subtitle any, backLabel string, onBack func(), trailing func()) myui.Element {
	return kit.PageHeader(title, subtitle, func() {
		kit.IconButton(kit.ArrowLeft(), backLabel, kit.Ghost, onBack)
	}, trailing)
}

// overflowMenu is the "more" button that holds what is used less often.
func overflowMenu(label string, build func(m *myui.Menu)) myui.Element {
	return kit.IconMenuButton(kit.MoreHorizontal(), label, kit.Ghost, build,
		myui.PopoverMenuButtonOptions{Placement: myui.Placement{Align: s.End}})
}

// ruleRowMenu holds the actions of one rule in a management list. move takes
// top, up, down or bottom.
func ruleRowMenu(label string, edit func(), move func(string), remove func()) myui.Element {
	return overflowMenu(label, func(m *myui.Menu) {
		m.Item(locales.ActionEdit()).OnClick(edit)
		m.Separator()
		m.Item(locales.ActionMoveTop()).OnClick(func() { move("top") })
		m.Item(locales.ActionMoveUp()).OnClick(func() { move("up") })
		m.Item(locales.ActionMoveDown()).OnClick(func() { move("down") })
		m.Item(locales.ActionMoveBottom()).OnClick(func() { move("bottom") })
		m.Separator()
		m.Item(locales.ActionDelete()).Danger().OnClick(remove)
	})
}
