package ui

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/model"
	"legado-mygo/locales"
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
	return myui.Box().Style(s.Width(width), s.Height(height), s.NoShrink(true)).Children(func() {
		myui.Dynamic(func() {
			if a.coverVersion != nil {
				_ = a.coverVersion.Get()
			}
			a.coverCell(b, width, height, maxSide)
		})
	})
}

// dynamicCoverView follows a changing book, as on the detail screen after a
// source switch or when its metadata brings a new cover address.
func (a *App) dynamicCoverView(book func() *model.Book, width, height float32, maxSide int) myui.Element {
	return myui.Box().Style(s.Width(width), s.Height(height), s.NoShrink(true)).Children(func() {
		myui.Dynamic(func() {
			if a.coverVersion != nil {
				_ = a.coverVersion.Get()
			}
			if b := book(); b != nil {
				a.coverCell(b, width, height, maxSide)
			}
		})
	})
}

func (a *App) coverCell(b *model.Book, width, height float32, maxSide int) myui.Element {
	name := strings.TrimSpace(b.Name)
	if name == "" {
		name = locales.CoverUntitled()
	}
	author := strings.TrimSpace(bookAuthorLabel(b))
	if author == "" {
		author = locales.CoverUnknownAuthor()
	}

	source := myui.NewSignal[myui.ImageSource](nil).OwnedWrite()
	ref := coverRefForBook(b)
	if a.covers != nil && ref.loadable() {
		stop := a.covers.watch(context.Background(), ref, maxSide, func(bm *myui.Bitmap) {
			source.Set(bm)
		})
		myui.OnCleanup(stop)
	}

	return myui.Box().Role(myui.RoleImage).Label(locales.CoverA11y(name)).Style(
		s.Width(width),
		s.Height(height),
		s.NoShrink(true),
		s.Radius(kit.RadiusCover),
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

type coverPalette struct {
	lightBg     s.Color
	darkBg      s.Color
	lightInk    s.Color
	darkInk     s.Color
	lightMuted  s.Color
	darkMuted   s.Color
	lightAccent s.Color
	darkAccent  s.Color
}

var morandiCoverPalettes = []coverPalette{
	// soft slate
	{
		lightBg: s.Hex("#d7dde3"), darkBg: s.Hex("#3b444c"),
		lightInk: s.Hex("#2f3740"), darkInk: s.Hex("#e4e9ee"),
		lightMuted: s.Hex("#5c6773"), darkMuted: s.Hex("#aab4be"),
		lightAccent: s.Hex("#7c8b99"), darkAccent: s.Hex("#8fa0ae"),
	},
	// warm linen
	{
		lightBg: s.Hex("#e8e0d2"), darkBg: s.Hex("#4a4338"),
		lightInk: s.Hex("#3b342b"), darkInk: s.Hex("#f0e8da"),
		lightMuted: s.Hex("#6f6557"), darkMuted: s.Hex("#bdb3a3"),
		lightAccent: s.Hex("#a08f78"), darkAccent: s.Hex("#b8a68d"),
	},
	// sage
	{
		lightBg: s.Hex("#d9e0d5"), darkBg: s.Hex("#3c463b"),
		lightInk: s.Hex("#303a2f"), darkInk: s.Hex("#e3ebdf"),
		lightMuted: s.Hex("#5f6d5c"), darkMuted: s.Hex("#aebaa9"),
		lightAccent: s.Hex("#81917c"), darkAccent: s.Hex("#96a891"),
	},
	// muted terracotta
	{
		lightBg: s.Hex("#e6d3c8"), darkBg: s.Hex("#4c3b33"),
		lightInk: s.Hex("#3f2f27"), darkInk: s.Hex("#f0e0d6"),
		lightMuted: s.Hex("#766056"), darkMuted: s.Hex("#c0aaa0"),
		lightAccent: s.Hex("#a57e6b"), darkAccent: s.Hex("#bb917c"),
	},
	// dusty indigo
	{
		lightBg: s.Hex("#d7dae4"), darkBg: s.Hex("#373b4a"),
		lightInk: s.Hex("#2c3040"), darkInk: s.Hex("#e2e5f0"),
		lightMuted: s.Hex("#5a6078"), darkMuted: s.Hex("#aab0c4"),
		lightAccent: s.Hex("#7a82a0"), darkAccent: s.Hex("#8f98b8"),
	},
	// warm taupe
	{
		lightBg: s.Hex("#e2dcd6"), darkBg: s.Hex("#45403c"),
		lightInk: s.Hex("#37322e"), darkInk: s.Hex("#ede7e1"),
		lightMuted: s.Hex("#6b635c"), darkMuted: s.Hex("#b9b1aa"),
		lightAccent: s.Hex("#958a80"), darkAccent: s.Hex("#aba096"),
	},
	// muted rose
	{
		lightBg: s.Hex("#e6d8d8"), darkBg: s.Hex("#4a3c3d"),
		lightInk: s.Hex("#3e3031"), darkInk: s.Hex("#f0e3e3"),
		lightMuted: s.Hex("#746263"), darkMuted: s.Hex("#bfadad"),
		lightAccent: s.Hex("#a18283"), darkAccent: s.Hex("#b8999a"),
	},
	// olive parchment
	{
		lightBg: s.Hex("#e4e0cf"), darkBg: s.Hex("#444234"),
		lightInk: s.Hex("#383528"), darkInk: s.Hex("#eeead9"),
		lightMuted: s.Hex("#6d6854"), darkMuted: s.Hex("#bab5a1"),
		lightAccent: s.Hex("#979170"), darkAccent: s.Hex("#ada785"),
	},
}

func coverPaletteFor(name string) coverPalette {
	var h uint32 = 2166136261
	for _, r := range name {
		h ^= uint32(r)
		h *= 16777619
	}
	return morandiCoverPalettes[int(h%uint32(len(morandiCoverPalettes)))]
}

func defaultCoverView(name, author string, width, height float32) myui.Element {
	pad := float32(4)
	titleSize := 9
	authorSize := 7
	lines := 3
	if width >= 80 {
		pad, titleSize, authorSize, lines = 7, 13, 9, 4
	}
	pal := coverPaletteFor(name)
	bg := s.LightDark(pal.lightBg, pal.darkBg)
	ink := s.LightDark(pal.lightInk, pal.darkInk)
	muted := s.LightDark(pal.lightMuted, pal.darkMuted)
	accent := s.LightDark(pal.lightAccent, pal.darkAccent)
	spineW := max(float32(3), min(width/16, float32(5)))
	return myui.Box().Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Top(0),
		s.Right(0),
		s.Bottom(0),
		s.Background(bg),
		s.Overflow(s.Clip),
	).Children(func() {
		myui.Box().Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Top(0),
			s.Bottom(0),
			s.Width(spineW),
			s.Background(accent),
		)
		myui.Box().Style(
			s.Position(s.Absolute),
			s.Left(spineW+4),
			s.Right(4),
			s.Top(height*0.12),
			s.Bottom(4),
			s.BorderWidth(1),
			s.BorderColor(accent),
			s.Radius(2),
		)
		myui.Column().Style(
			s.Position(s.Absolute),
			s.Left(spineW),
			s.Top(4),
			s.Right(4),
			s.Bottom(4),
			s.Padding(pad/2, pad),
			s.Justify(s.Center),
			s.Align(s.Center),
			s.Gap(3),
		).Children(func() {
			myui.Box().Style(
				s.Width(max(12, width/5)),
				s.Height(2),
				s.Radius(1),
				s.Background(accent),
			)
			myui.Text(name).Style(
				s.Width(s.Fill),
				s.FontSize(titleSize),
				s.FontWeight(s.Semibold),
				s.TextAlign(s.Center),
				s.MaxLines(lines),
				s.LineHeight(1.15),
				s.TextColor(ink),
			)
			myui.Text(author).Style(
				s.Width(s.Fill),
				s.FontSize(authorSize),
				s.TextAlign(s.Center),
				s.SingleLine(true),
				s.TextColor(muted),
			)
		})
	})
}
