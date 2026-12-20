package ui

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

const (
	shelfCoverWidth   = 54
	shelfCoverHeight  = 72
	resultCoverWidth  = 48
	resultCoverHeight = 64
	detailCoverWidth  = 108
	detailCoverHeight = 144
)

// bookCoverView is a fixed 3:4 cover for a row.
func (a *App) bookCoverView(b *model.Book, width, height float32, maxSide int) myui.Element {
	return a.coverCell(b, width, height, maxSide)
}

// dynamicCoverView follows a changing book, as on the detail screen after a
// source switch or when its metadata brings a new cover address.
func (a *App) dynamicCoverView(book func() *model.Book, width, height float32, maxSide int) myui.Element {
	return myui.Box().Style(s.Width(width), s.Height(height), s.NoShrink(true)).Children(func() {
		myui.Dynamic(func() {
			if b := book(); b != nil {
				a.coverCell(b, width, height, maxSide)
			}
		})
	})
}

func (a *App) coverCell(b *model.Book, width, height float32, maxSide int) myui.Element {
	name := strings.TrimSpace(b.Name)
	if name == "" {
		name = "未命名"
	}
	author := strings.TrimSpace(b.Author)
	if author == "" {
		author = "未知作者"
	}

	source := myui.NewSignal[myui.ImageSource](nil).OwnedWrite()
	ref := coverRefForBook(b)
	if a.covers != nil && ref.loadable() {
		stop := a.covers.watch(context.Background(), ref, maxSide, func(bm *myui.Bitmap) {
			source.Set(bm)
		})
		myui.OnCleanup(stop)
	}

	return myui.Box().Role(myui.RoleImage).Label("封面:"+name).Style(
		s.Width(width),
		s.Height(height),
		s.NoShrink(true),
		s.Radius(6),
		s.Overflow(s.Clip),
		s.Background(s.Palette.SurfacePressed),
	).Children(func() {
		myui.Show(func() bool { return source.Get() == nil }, func() {
			defaultCoverView(name, author, width, height)
		}, func() {
			myui.Image(func() myui.ImageSource { return source.Get() }).Fit(myui.Cover).Style(
				s.Position(s.Absolute),
				s.Left(0),
				s.Top(0),
				s.Right(0),
				s.Bottom(0),
			)
		})
	})
}

func defaultCoverView(name, author string, width, height float32) myui.Element {
	pad := float32(4)
	titleSize := 9
	authorSize := 7
	lines := 3
	if width >= 80 {
		pad, titleSize, authorSize, lines = 7, 13, 9, 4
	}
	return myui.Column().Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Top(0),
		s.Right(0),
		s.Bottom(0),
		s.Padding(pad),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Gap(3),
		s.Background(s.Palette.SurfacePressed),
	).Children(func() {
		myui.Box().Style(
			s.Width(max(12, width/5)),
			s.Height(2),
			s.Radius(1),
			s.Background(s.Palette.Accent),
		)
		myui.Text(name).Style(
			s.Width(s.Fill),
			s.FontSize(titleSize),
			s.FontWeight(s.Semibold),
			s.TextAlign(s.Center),
			s.MaxLines(lines),
			s.LineHeight(1.15),
			s.TextColor(s.Palette.Text),
		)
		myui.Text(author).Style(
			s.Width(s.Fill),
			s.FontSize(authorSize),
			s.TextAlign(s.Center),
			s.SingleLine(true),
			s.TextColor(s.Palette.TextMuted),
		)
	})
}
