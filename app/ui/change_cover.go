package ui

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

const (
	changeCoverCellWidth  = 84
	changeCoverCellHeight = 112
)

func (a *App) changeCoverDialog() {
	st := a.changeCover
	if st == nil {
		return
	}
	keyboardDialog(st.open, func(panel myui.Element) {
		myui.OnCleanup(func() { a.stopCoverSearch() })
		panel.Label(locales.ChangeCoverTitle()).Style(
			s.Width(620), s.MaxWidth(s.Percent(95)), s.MaxHeight(s.Percent(90)), s.Gap(10),
		)
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.Text(locales.ChangeCoverTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0))
			kit.IconButton(kit.X(), locales.ChangeCoverClose(), kit.Ghost, func() { a.closeChangeCover() })
		})
		myui.Text(func() string {
			if st.busy.Get() {
				return locales.ChangeCoverSearching()
			}
			return locales.ChangeCoverCount(strconv.Itoa(len(st.items.Get())))
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
			myui.Dynamic(func() {
				if st.busy.Get() {
					kit.PlainButton(locales.ChangeCoverStop()).OnClick(func() { a.stopCoverSearch() })
				} else {
					kit.PlainPrimaryButton(locales.ChangeCoverRefresh()).OnClick(func() { a.startCoverSearch() })
				}
			})
			kit.PlainButton(locales.ChangeCoverPickImage()).Disabled(st.picking).OnClick(func() { a.pickLocalCover() })
			kit.PlainButton(locales.ChangeCoverUseDefault()).OnClick(func() { a.setCustomCover("") })
		})
		myui.Show(func() bool { return st.err.Get() != "" }, func() {
			myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(240)).Children(func() {
			myui.Dynamic(func() {
				items := st.items.Get()
				b := a.detailBook.Get()
				name, author := "", ""
				if b != nil {
					name, author = b.Name, b.Author
				}
				myui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(2)).Children(func() {
					for i := 0; i < len(items); i += 3 {
						end := i + 3
						if end > len(items) {
							end = len(items)
						}
						rowItems := append([]coverCandidate(nil), items[i:end]...)
						myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Children(func() {
							for _, c := range rowItems {
								cand := c
								a.coverCandidateTile(cand, name, author)
							}
						})
					}
				})
			})
		})
	})
}

func (a *App) coverCandidateTile(c coverCandidate, bookName, bookAuthor string) myui.Element {
	label := locales.ChangeCoverChoose(c.label)
	if c.isDefault {
		label = locales.ChangeCoverDefaultTile()
	}
	return myui.ButtonBase().Label(label).OnClick(func() {
		a.setCustomCover(c.custom)
	}).Style(
		s.Width(s.Percent(32)),
		s.Padding(4, 2),
		s.Radius(kit.RadiusCover),
		s.Background(transparentColor),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	).Children(func() {
		myui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			myui.Box().Style(s.Width(changeCoverCellWidth), s.Height(changeCoverCellHeight), s.AlignSelf(s.Center)).Children(func() {
				if c.isDefault {
					defaultCoverView(bookName, bookAuthor, changeCoverCellWidth, changeCoverCellHeight)
				} else {
					a.coverCell(c.book(bookName), changeCoverCellWidth, changeCoverCellHeight, coverListMaxSide)
				}
			})
			myui.Text(c.label).Style(
				s.Width(s.Fill), s.FontSize(11), s.TextAlign(s.Center), s.MaxLines(2), s.TextColor(s.Palette.TextMuted),
			)
		})
	})
}
