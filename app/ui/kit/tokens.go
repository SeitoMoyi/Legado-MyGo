package kit

import (
	"math"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

const (
	RadiusXS  float32 = 4
	RadiusSM  float32 = 6
	RadiusMD  float32 = 8
	RadiusLG  float32 = 10
	RadiusXL  float32 = 12
	Radius2XL float32 = 16

	// The shapes of the app: buttons and chips are pills, cards 2XL, rows and
	// fields inside them XL, bottom sheets and dialogs Sheet, covers Cover.
	RadiusPill  float32 = 999
	RadiusSheet float32 = 22
	RadiusCover float32 = 5
)

// Tokens holds the neutral coss design tokens for one appearance.
type Tokens struct {
	Dark bool

	Background            s.Color
	Foreground            s.Color
	Card                  s.Color
	CardForeground        s.Color
	Popover               s.Color
	PopoverForeground     s.Color
	Sidebar               s.Color
	Muted                 s.Color
	MutedForeground       s.Color
	Secondary             s.Color
	Accent                s.Color
	AccentForeground      s.Color
	Border                s.Color
	Input                 s.Color
	Ring                  s.Color
	Primary               s.Color
	PrimaryForeground     s.Color
	Destructive           s.Color
	DestructiveForeground s.Color
	Success               s.Color
	SuccessForeground     s.Color
	Warning               s.Color
	WarningForeground     s.Color
	Info                  s.Color
	InfoForeground        s.Color

	RadiusXS  float32
	RadiusSM  float32
	RadiusMD  float32
	RadiusLG  float32
	RadiusXL  float32
	Radius2XL float32
}

// LightTokens is the coss neutral light palette.
var LightTokens = buildTokens(false)

// DarkTokens is the coss neutral dark palette.
var DarkTokens = buildTokens(true)

func buildTokens(dark bool) Tokens {
	white := s.RGB(255, 255, 255)
	black := s.RGB(0, 0, 0)
	neutral50 := s.Hex("#fafafa")
	neutral100 := s.Hex("#f5f5f5")
	neutral400 := s.Hex("#a3a3a3")
	neutral500 := s.Hex("#737373")
	neutral800 := s.Hex("#262626")
	neutral950 := s.Hex("#0a0a0a")

	t := Tokens{
		Dark:                  dark,
		RadiusXS:              RadiusXS,
		RadiusSM:              RadiusSM,
		RadiusMD:              RadiusMD,
		RadiusLG:              RadiusLG,
		RadiusXL:              RadiusXL,
		Radius2XL:             Radius2XL,
		Success:               s.Hex("#00bc7d"),
		Warning:               s.Hex("#fe9a00"),
		Info:                  s.Hex("#2b7fff"),
		Secondary:             Alpha(black, 0.04),
		Accent:                Alpha(black, 0.04),
		Input:                 Alpha(black, 0.10),
		Border:                Alpha(black, 0.08),
		Background:            white,
		Card:                  white,
		Popover:               white,
		Sidebar:               neutral50,
		Muted:                 Alpha(black, 0.04),
		Foreground:            neutral800,
		CardForeground:        neutral800,
		PopoverForeground:     neutral800,
		MutedForeground:       Mix(neutral500, black, 0.10),
		AccentForeground:      neutral800,
		Primary:               neutral800,
		PrimaryForeground:     neutral50,
		Destructive:           s.Hex("#fb2c36"),
		DestructiveForeground: s.Hex("#c10007"),
		SuccessForeground:     s.Hex("#007a55"),
		WarningForeground:     s.Hex("#bb4d00"),
		InfoForeground:        s.Hex("#1447e6"),
		Ring:                  neutral400,
	}
	if dark {
		bg := Mix(neutral950, white, 0.05)
		card := Mix(bg, white, 0.02)
		t.Background = bg
		t.Card = card
		t.Popover = card
		t.Sidebar = Mix(neutral950, white, 0.03)
		t.Muted = Alpha(white, 0.04)
		t.Secondary = Alpha(white, 0.04)
		t.Accent = Alpha(white, 0.04)
		t.Input = Alpha(white, 0.08)
		t.Border = Alpha(white, 0.10)
		t.Foreground = neutral100
		t.CardForeground = neutral100
		t.PopoverForeground = neutral100
		t.MutedForeground = Mix(neutral500, white, 0.10)
		t.AccentForeground = neutral100
		t.Primary = neutral100
		t.PrimaryForeground = neutral800
		t.Destructive = Mix(s.Hex("#fb2c36"), white, 0.10)
		t.DestructiveForeground = s.Hex("#ff6467")
		t.SuccessForeground = s.Hex("#00d492")
		t.WarningForeground = s.Hex("#ffb900")
		t.InfoForeground = s.Hex("#51a2ff")
		t.Ring = neutral500
	}
	return t
}

// ThemeTokens resolves the token set for light or dark appearance.
func ThemeTokens(dark bool) Tokens {
	if dark {
		return DarkTokens
	}
	return LightTokens
}

// CurrentTokens resolves tokens from the active MyGo theme, falling back to
// the light palette when called outside a window.
func CurrentTokens() (t Tokens) {
	t = LightTokens
	defer func() {
		if recover() != nil {
			t = LightTokens
		}
	}()
	c := myui.Current()
	if c == nil {
		return LightTokens
	}
	if th := c.Theme(); th != nil {
		if st, ok := surfaceKey.Lookup(th); ok && st.Active {
			return st.Tokens
		}
		return ThemeTokens(th.Dark)
	}
	return LightTokens
}

// AppTheme converts coss tokens into a MyGo theme so native widgets match.
func AppTheme(dark bool) *myui.Theme {
	t := ThemeTokens(dark)
	base := myui.LightTheme()
	if dark {
		base = myui.DarkTheme()
	}
	base.Dark = dark
	base.DisableAutoDimming = true
	base.DisabledOpacity = 0.55
	base.Background = t.Background
	base.Surface = t.Card
	base.SurfaceHover = t.Accent
	base.SurfacePressed = Alpha(t.Foreground, 0.08)
	base.Border = t.Border
	base.Text = t.Foreground
	base.TextMuted = t.MutedForeground
	base.Accent = t.Primary
	base.AccentHover = Alpha(t.Primary, 0.90)
	base.AccentPressed = Alpha(t.Primary, 0.84)
	base.AccentText = t.PrimaryForeground
	base.Danger = t.Destructive
	base.Warning = t.Warning
	base.Success = t.Success
	base.Selection = Alpha(t.Primary, 0.22)
	base.Focus = t.Ring
	base.FocusRingWidth = 2
	base.FocusRingOffset = 1
	base.Inverse = t.Primary
	base.InverseText = t.PrimaryForeground
	base.Radius = t.RadiusXL
	base.FontSize = 14
	thumbAlpha := float32(0.14)
	hoverAlpha := float32(0.28)
	activeAlpha := float32(0.42)
	if dark {
		thumbAlpha = 0.16
		hoverAlpha = 0.30
		activeAlpha = 0.46
	}
	base.Scrollbar = Alpha(t.Foreground, thumbAlpha)
	base.ScrollbarWidth = 4
	base.ScrollbarStyle = myui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 4,
		MinLength:  28,
		Thumb:      Alpha(t.Foreground, thumbAlpha),
		Hover:      Alpha(t.Foreground, hoverAlpha),
		Active:     Alpha(t.Foreground, activeAlpha),
	}
	return base
}

// CurrentTheme returns the app theme for the requested appearance.
func CurrentTheme(dark bool) *myui.Theme { return AppTheme(dark) }

var cardOuterShadow = s.BoxShadow{
	X: 0, Y: 1, Blur: 2,
	Color: s.LightDark(s.RGBA(0, 0, 0, 0.05), s.RGBA(0, 0, 0, 0.28)),
}

var cardInsetShadow = s.BoxShadow{
	X: 0, Y: 1, Blur: 0, Inset: true,
	Color: s.LightDark(s.RGBA(255, 255, 255, 0), s.RGBA(255, 255, 255, 0.05)),
}

// PanelShadow returns the subtle card shadow, with a dark top inset highlight.
func PanelShadow(t Tokens) s.Attr {
	if t.Dark {
		return s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.28)},
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Inset: true, Color: s.RGBA(255, 255, 255, 0.05)},
		)
	}
	return s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.05)})
}

// CardStyle returns the static coss card surface style for tokens t.
func CardStyle(t Tokens) s.Attr {
	return s.Of(
		s.Background(t.Card),
		s.TextColor(t.CardForeground),
		s.BorderWidth(1),
		s.BorderColor(t.Border),
		s.Radius(t.Radius2XL),
		s.Overflow(s.Clip),
		PanelShadow(t),
	)
}

// SurfaceStyle returns the base surface background and text colors.
func SurfaceStyle(t Tokens) s.Attr {
	return s.Of(s.Background(t.Background), s.TextColor(t.Foreground))
}

// Alpha multiplies c's alpha by factor in [0, 1].
func Alpha(c s.Color, factor float32) s.Color {
	if factor < 0 {
		factor = 0
	}
	if factor > 1 {
		factor = 1
	}
	base := float32(c.A) / 255.0
	return s.RGBA(c.R, c.G, c.B, base*factor)
}

// Mix linearly blends sRGB colors a and b, where t=0 returns a and t=1 returns b.
func Mix(a, b s.Color, t float32) s.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	lerp := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x)*(1-float64(t)) + float64(y)*float64(t)))
	}
	return s.Color{
		R: lerp(a.R, b.R),
		G: lerp(a.G, b.G),
		B: lerp(a.B, b.B),
		A: lerp(a.A, b.A),
	}
}
