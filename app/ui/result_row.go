package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

// bookResultRow is shared by search and explore results.
func (a *App) bookResultRow(sb *model.SearchBook, action string) {
	if sb == nil {
		return
	}
	a.bookResultCard(sb, action+sb.Name, "", func() {
		a.openDetail(sb.Book(), false)
	})
}

func (a *App) bookResultCard(sb *model.SearchBook, label, badge string, onTap func()) {
	if sb == nil {
		return
	}
	book := sb.Book()
	kit.ClickableRow(label, onTap, func() {
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(10, 10),
			s.Gap(12),
			s.Align(s.Start),
			s.Reverse(true),
		).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				myui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					myui.Text(sb.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.SingleLine(true))
					if badge != "" {
						kit.Badge(badge, kit.Accent)
					} else if sb.OriginName != "" {
						kit.Badge(sb.OriginName, kit.Neutral)
					}
					myui.Show(func() bool { return a.bookOnShelf(sb) }, func() {
						kit.Badge(locales.ResultOnShelf(), kit.Success)
					})
				})
				meta := sb.Author
				if meta == "" {
					meta = locales.ResultUnknownAuthor()
				}
				if sb.Kind != "" {
					meta += " · " + sb.Kind
				}
				if sb.WordCount != "" {
					meta += " · " + sb.WordCount
				}
				myui.Text(meta).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				if sb.LatestChapterTitle != "" {
					myui.Text(locales.ResultLatest(sb.LatestChapterTitle)).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
				}
				if intro := strings.TrimSpace(sb.Intro); intro != "" {
					myui.Text(intro).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
				}
			})
			a.bookCoverView(book, resultCoverWidth, resultCoverHeight, coverListMaxSide)
		})
	})
}

func (a *App) bookOnShelf(sb *model.SearchBook) bool {
	if sb == nil {
		return false
	}
	for _, b := range a.books.Get() {
		if b.URL == sb.URL {
			return true
		}
		if b.Name == sb.Name && (b.Author == sb.Author || b.Author == "" || sb.Author == "") {
			return true
		}
	}
	return false
}
