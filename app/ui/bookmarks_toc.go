package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

// tocBookmarksPanel overlays the TOC panel's bookmark tab, keeping the
// original chapter list code untouched for parallel work.
func (a *App) tocBookmarksPanel(
	heading string,
	book *model.Book,
	tab *myui.Signal[int],
	onClose func(),
	onBookmarkJump func(*model.Bookmark),
) {
	safe := myui.Current().SafeArea()
	myui.Column().Style(
		s.Position(s.Absolute),
		s.Top(0),
		s.Left(0),
		s.Right(0),
		// The chapter list below goes on under the navigation bar.
		s.Dynamic(func() s.Attr { return s.Bottom(-safe.Get().Bottom) }),
		s.ZIndex(2),
		s.Background(s.Palette.Background),
	).Children(func() {
		myui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			s.Padding(12, 16), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			myui.Button("返回").Label("关闭书签").OnClick(onClose)
			myui.Text(heading+" · 书签").Style(s.FontSize(16), s.FontWeight(s.Semibold), s.Grow(1), s.SingleLine(true))
			myui.Button("目录").Label("切换到目录").OnClick(func() { tab.Set(0) })
		})
		a.tocBookmarksView(book, func(bm *model.Bookmark) {
			onClose()
			if onBookmarkJump != nil {
				onBookmarkJump(bm)
			}
		})
	})
}
