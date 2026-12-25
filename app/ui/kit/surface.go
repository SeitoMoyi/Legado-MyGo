package kit

import (
	"image"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// surfaceTheme holds the derived colours and shared surface rule of a custom
// app background. It rides on myui.Theme so reader themes never carry it.
type surfaceTheme struct {
	Active  bool
	Picture bool
	Tokens  Tokens
}

var surfaceKey = myui.NewThemeKey[surfaceTheme]()

func wcagContrast(a, b s.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func minContrastOver(text s.Color, surfaces []s.Color) float64 {
	m := 1000.0
	for _, bg := range surfaces {
		if c := wcagContrast(text, bg); c < m {
			m = c
		}
	}
	return m
}

// AppBgBase resolves the opaque base colour and its light/dark polarity from a
// custom hex and the requested appearance. An empty or bad hex uses the
// appearance's default background.
func AppBgBase(bgHex string, dark bool) (bg s.Color, bgDark bool, custom bool) {
	if h := strings.TrimSpace(bgHex); h != "" {
		if c, err := s.ParseHex(h); err == nil {
			bg = s.RGB(c.R, c.G, c.B)
			custom = true
		}
	}
	if !custom {
		bg = ThemeTokens(dark).Background
	}
	white, black := s.RGB(255, 255, 255), s.RGB(0, 0, 0)
	bgDark = wcagContrast(white, bg) >= wcagContrast(black, bg)
	return bg, bgDark, custom
}

func deriveSurfaceTheme(bg s.Color, bgDark, picture bool) surfaceTheme {
	white, black := s.RGB(255, 255, 255), s.RGB(0, 0, 0)
	if picture {
		bg = pictureBase(bg, bgDark)
	}
	t := ThemeTokens(bgDark)
	t.Dark = bgDark
	t.Background = bg
	if bgDark {
		t.Card = Mix(bg, black, 0.15)
		t.Sidebar = Mix(bg, black, 0.25)
		t.Foreground = white
	} else {
		t.Card = Mix(bg, white, 0.38)
		t.Sidebar = Mix(bg, white, 0.28)
		t.Foreground = black
	}
	t.Popover = t.Card
	t.MutedForeground = t.Foreground
	if picture {
		t.MutedForeground = pictureMuted(bg, t.Foreground)
	} else {
		surfaces := []s.Color{t.Background, t.Card, t.Sidebar}
		for i := 35; i >= 0; i -= 5 {
			cand := Mix(t.Foreground, bg, float32(i)/100)
			if minContrastOver(cand, surfaces) >= 4.55 {
				t.MutedForeground = cand
				break
			}
		}
	}
	t.CardForeground = t.Foreground
	t.PopoverForeground = t.Foreground
	t.AccentForeground = t.Foreground
	t.Primary = t.Foreground
	t.PrimaryForeground = white
	if wcagContrast(white, t.Primary) < 4.6 {
		t.PrimaryForeground = black
	}
	if bgDark {
		t.Border = Alpha(t.Foreground, 0.20)
		t.Input = Alpha(t.Foreground, 0.26)
	} else {
		t.Border = Alpha(t.Foreground, 0.16)
		t.Input = Alpha(t.Foreground, 0.22)
	}
	return surfaceTheme{Active: true, Picture: picture, Tokens: t}
}

// Over a picture the page color must leave room for the picture: text needs
// this contrast on the plain color, and pictureContrast on every pixel.
const (
	pictureBaseContrast = 15
	pictureContrast     = 4.7
	pictureSurfaceAlpha = 0.55
)

func pictureBase(bg s.Color, bgDark bool) s.Color {
	text, end := s.RGB(0, 0, 0), s.RGB(255, 255, 255)
	if bgDark {
		text, end = end, text
	}
	base := bg
	for i := 5; i <= 100 && wcagContrast(text, base) < pictureBaseContrast; i += 5 {
		base = Mix(bg, end, float32(i)/100)
	}
	return base
}

func pictureMuted(base, text s.Color) s.Color { return Mix(text, base, 0.12) }

// PictureColors returns the color to blend an app picture over, and the
// weakest text color that must stay readable on the result.
func PictureColors(bgHex string, dark bool) (base, text s.Color) {
	bg, bgDark, _ := AppBgBase(bgHex, dark)
	base = pictureBase(bg, bgDark)
	if bgDark {
		return base, pictureMuted(base, s.RGB(255, 255, 255))
	}
	return base, pictureMuted(base, s.RGB(0, 0, 0))
}

// ReadableOpacity is how strongly img may show over base for text to stay
// readable anywhere on it, 0 to 1. A picture that suits the color shows fully;
// one percent of its points may be off, so that a few sparks do not decide.
func ReadableOpacity(img *image.RGBA, base, text s.Color) float32 {
	b := img.Bounds()
	step := max(b.Dx(), b.Dy())/200 + 1
	var points []s.Color
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			c := img.RGBAAt(x, y)
			// See-through parts of a picture show the base color.
			points = append(points, s.RGBA(c.R, c.G, c.B, 1).Over(base))
		}
	}
	for pct := 100; pct > 0; pct -= 5 {
		bad := 0
		for _, c := range points {
			if wcagContrast(text, Mix(base, c, float32(pct)/100)) < pictureContrast {
				bad++
			}
		}
		if bad*100 <= len(points) {
			return float32(pct) / 100
		}
	}
	return 0
}

// AppThemeForBg builds the app theme for a custom background colour and/or
// picture. With neither, it is exactly AppTheme(dark).
func AppThemeForBg(dark bool, bgHex string, picture bool) *myui.Theme {
	bg, bgDark, custom := AppBgBase(bgHex, dark)
	if !custom && !picture {
		return AppTheme(dark)
	}
	st := deriveSurfaceTheme(bg, bgDark, picture)
	t := st.Tokens
	th := AppTheme(bgDark)
	th.Dark = t.Dark
	th.Background = t.Background
	if picture {
		th.Surface = Alpha(t.Card, pictureSurfaceAlpha)
	} else {
		th.Surface = t.Card
	}
	th.SurfaceHover = Alpha(t.Foreground, 0.07)
	th.SurfacePressed = Alpha(t.Foreground, 0.12)
	th.Border = t.Border
	th.BorderStrong = Alpha(t.Foreground, 0.32)
	th.Text = t.Foreground
	th.TextMuted = t.MutedForeground
	th.Accent = t.Primary
	th.AccentHover = Alpha(t.Primary, 0.90).Over(t.Card)
	th.AccentPressed = Alpha(t.Primary, 0.82).Over(t.Card)
	if minContrastOver(t.PrimaryForeground, []s.Color{th.AccentHover, th.AccentPressed}) < 4.5 {
		th.AccentHover, th.AccentPressed = t.Primary, t.Primary
	}
	th.AccentText = t.PrimaryForeground
	th.Selection = Alpha(t.Primary, 0.22)
	th.Focus = t.Foreground
	th.Inverse = t.Primary
	th.InverseText = t.PrimaryForeground
	return surfaceKey.With(th, st)
}

// SurfaceOf returns the derived tokens attached to th and whether a picture is
// behind the window.
func SurfaceOf(th *myui.Theme) (tokens Tokens, picture, ok bool) {
	st, found := surfaceKey.Lookup(th)
	if !found || !st.Active {
		return Tokens{}, false, false
	}
	return st.Tokens, st.Picture, true
}

func currentSurface() (st surfaceTheme) {
	defer func() {
		if recover() != nil {
			st = surfaceTheme{}
		}
	}()
	c := myui.Current()
	if c == nil {
		return surfaceTheme{}
	}
	st, _ = surfaceKey.Lookup(c.Theme())
	return st
}

// SidebarColor keeps fallback until a custom app background is active.
func SidebarColor(fallback s.Color) s.Color {
	st := currentSurface()
	if !st.Active {
		return fallback
	}
	if st.Picture {
		return Alpha(st.Tokens.Sidebar, pictureSurfaceAlpha)
	}
	return st.Tokens.Sidebar
}

// NavTint keeps fallback until a custom app background is active, then uses a
// foreground tint that reads on both light and dark custom backgrounds.
func NavTint(fallback s.Color, alpha float32) s.Color {
	st := currentSurface()
	if !st.Active {
		return fallback
	}
	return Alpha(st.Tokens.Foreground, alpha)
}

// PageBackground is transparent only while a custom picture is behind the app.
func PageBackground() s.Color {
	if st := currentSurface(); st.Picture {
		return s.Transparent
	}
	return s.Palette.Background
}

// OpaqueSurfaceColor resolves the current theme's card surface without alpha,
// for dialogs, bottom sheets, menus, popovers and toasts.
func OpaqueSurfaceColor() (col s.Color) {
	col = s.Palette.Surface
	defer func() {
		if recover() != nil {
			col = s.Palette.Surface
		}
	}()
	if c := myui.Current(); c != nil {
		col = c.Theme().Resolve(s.Palette.Surface)
		col.A = 255
	}
	return col
}

// SeeThrough makes children in a theme whose page color is see-through while a
// picture is behind the window, for a MyGo part that paints that color itself.
func SeeThrough(children func()) myui.Element {
	c := myui.Current()
	theme := myui.NewMemo(func() *myui.Theme {
		th := c.Theme()
		if st, ok := surfaceKey.Lookup(th); !ok || !st.Picture {
			return nil
		}
		clear := *th
		clear.Background = s.Transparent
		return &clear
	})
	return myui.Themed(theme).Style(s.Width(s.Fill), s.Background(s.Transparent)).Children(children)
}

// BarColor is the color of a bar at the top of a page: the page's own once a
// custom background is set, so that it goes on under the status bar.
func BarColor() s.Color {
	if st := currentSurface(); st.Active {
		return s.Transparent
	}
	return s.Palette.Surface
}

// BottomBarEdge carries a bottom bar's color on behind the phone's gesture bar.
// Only a custom background needs it: otherwise the page color goes there.
func BottomBarEdge() {
	c := myui.Current()
	myui.Box().Style(s.Position(s.Absolute), s.Dynamic(func() s.Attr {
		if _, _, ok := SurfaceOf(c.Theme()); !ok {
			return s.Height(0)
		}
		h := c.SafeArea().Get().Bottom
		return s.Of(s.Left(0), s.Right(0), s.Bottom(-h), s.Height(h), s.Background(s.Palette.Surface))
	}))
}
