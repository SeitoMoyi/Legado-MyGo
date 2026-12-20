package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

// bookResultRow is shared by search and explore results.
func (a *App) bookResultRow(sb *model.SearchBook, action string) {
	if sb == nil {
		return
	}
	book := sb.Book()
	myui.Row().Label(action+sb.Name).OnClick(func() {
		a.openDetail(sb.Book(), false)
	}).Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Margin(0, 0, 8, 0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(10),
		s.Gap(10),
		s.Align(s.Start),
		s.Reverse(true),
	).Children(func() {
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			myui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				myui.Text(sb.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.SingleLine(true))
				myui.Show(func() bool { return a.bookOnShelf(sb) }, func() {
					myui.Badge("已在书架")
				})
				if sb.OriginName != "" {
					myui.Badge(sb.OriginName)
				}
			})
			meta := sb.Author
			if meta == "" {
				meta = "未知作者"
			}
			if sb.Kind != "" {
				meta += " · " + sb.Kind
			}
			if sb.WordCount != "" {
				meta += " · " + sb.WordCount
			}
			myui.Text(meta).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			if sb.LatestChapterTitle != "" {
				myui.Text("最新："+sb.LatestChapterTitle).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
			}
			if intro := strings.TrimSpace(sb.Intro); intro != "" {
				myui.Text(intro).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
			}
		})
		a.bookCoverView(book, resultCoverWidth, resultCoverHeight, coverListMaxSide)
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
