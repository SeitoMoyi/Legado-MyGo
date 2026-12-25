package kit

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/locales"
)

// ButtonVariant selects the coss button look.
type ButtonVariant string

const (
	Primary            ButtonVariant = "primary"
	Secondary          ButtonVariant = "secondary"
	Outline            ButtonVariant = "outline"
	Ghost              ButtonVariant = "ghost"
	Destructive        ButtonVariant = "destructive"
	DestructiveOutline ButtonVariant = "destructive-outline"
)

// ButtonSize selects button padding and height.
type ButtonSize string

const (
	XS ButtonSize = "xs"
	SM ButtonSize = "sm"
	MD ButtonSize = "md"
)

// Tone selects a subtle badge color.
type Tone string

const (
	Neutral Tone = "neutral"
	Accent  Tone = "accent"
	Success Tone = "success"
	Warning Tone = "warning"
	Danger  Tone = "danger"
)

// AdaptiveBreakpoint is the viewport width where AdaptiveButton shows its label.
const AdaptiveBreakpoint float32 = 560

var (
	primaryBg          = s.Palette.Accent
	primaryText        = s.Palette.AccentText
	primaryHoverBg     = s.Palette.AccentHover
	primaryPressedBg   = s.Palette.AccentPressed
	outlineBg          = s.Palette.Surface
	outlineHoverBg     = s.LightDark(s.RGBA(0, 0, 0, 0.04), s.RGBA(255, 255, 255, 0.09))
	outlinePressedBg   = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.13))
	inputBorder        = s.LightDark(s.RGBA(0, 0, 0, 0.10), s.RGBA(255, 255, 255, 0.10))
	secondaryHoverBg   = s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.07))
	secondaryPressBg   = s.LightDark(s.RGBA(0, 0, 0, 0.11), s.RGBA(255, 255, 255, 0.11))
	ghostHoverBg       = s.LightDark(s.RGBA(0, 0, 0, 0.05), s.RGBA(255, 255, 255, 0.07))
	ghostPressedBg     = s.LightDark(s.RGBA(0, 0, 0, 0.09), s.RGBA(255, 255, 255, 0.11))
	destructiveBg      = s.LightDark(s.Hex("#fb2c36"), s.Hex("#e7000b"))
	destructiveHover   = s.LightDark(s.RGBA(251, 44, 54, 0.90), s.RGBA(231, 0, 11, 0.90))
	destructivePress   = s.LightDark(s.RGBA(251, 44, 54, 0.84), s.RGBA(231, 0, 11, 0.84))
	destructiveText    = s.LightDark(s.Hex("#c10007"), s.Hex("#ff6467"))
	destructiveBorder  = s.LightDark(s.RGBA(251, 44, 54, 0.32), s.RGBA(255, 100, 103, 0.40))
	destructiveHoverBg = s.LightDark(s.RGBA(251, 44, 54, 0.06), s.RGBA(255, 100, 103, 0.10))
	destructivePressBg = s.LightDark(s.RGBA(251, 44, 54, 0.11), s.RGBA(255, 100, 103, 0.15))
	mutedSurface       = s.LightDark(s.RGBA(0, 0, 0, 0.04), s.RGBA(255, 255, 255, 0.05))
	mutedSurfaceHover  = s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.08))
	transparent        = s.RGBA(0, 0, 0, 0)

	buttonShadow = s.Shadow(s.BoxShadow{
		Y: 1, Blur: 2,
		Color: s.LightDark(s.RGBA(0, 0, 0, 0.05), s.RGBA(0, 0, 0, 0.24)),
	})
	segmentShadow = s.Shadow(s.BoxShadow{
		Y: 1, Blur: 2,
		Color: s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(0, 0, 0, 0.30)),
	})

	badgeNeutralBg = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.RGBA(255, 255, 255, 0.09))
	badgeNeutralFg = s.LightDark(s.Hex("#262626"), s.Hex("#f5f5f5"))
	badgeAccentBg  = s.LightDark(s.RGBA(38, 38, 38, 0.08), s.RGBA(245, 245, 245, 0.14))
	badgeAccentFg  = s.LightDark(s.Hex("#262626"), s.Hex("#f5f5f5"))
	badgeSuccessBg = s.LightDark(s.RGBA(0, 188, 125, 0.12), s.RGBA(0, 188, 125, 0.18))
	badgeSuccessFg = s.LightDark(s.Hex("#007a55"), s.Hex("#00d492"))
	badgeWarningBg = s.LightDark(s.RGBA(254, 154, 0, 0.13), s.RGBA(254, 154, 0, 0.20))
	badgeWarningFg = s.LightDark(s.Hex("#bb4d00"), s.Hex("#ffb900"))
	badgeDangerBg  = s.LightDark(s.RGBA(251, 44, 54, 0.11), s.RGBA(251, 44, 54, 0.20))
	badgeDangerFg  = s.LightDark(s.Hex("#c10007"), s.Hex("#ff6467"))
)

var adaptiveCardShadow = s.Shadow(cardOuterShadow, cardInsetShadow)

func variantStyle(variant ButtonVariant) s.Attr {
	switch variant {
	case Secondary:
		return s.Of(
			s.Background(mutedSurface),
			s.TextColor(s.Palette.Text),
			s.BorderWidth(1),
			s.BorderColor(transparent),
			s.Hover(s.Background(secondaryHoverBg)),
			s.Pressed(s.Background(secondaryPressBg)),
		)
	case Outline:
		return s.Of(
			s.Background(outlineBg),
			s.TextColor(s.Palette.Text),
			s.BorderWidth(1),
			s.BorderColor(inputBorder),
			s.Hover(s.Background(outlineHoverBg)),
			s.Pressed(s.Background(outlinePressedBg)),
			buttonShadow,
		)
	case Ghost:
		return s.Of(
			s.Background(transparent),
			s.TextColor(s.Palette.Text),
			s.Hover(s.Background(ghostHoverBg)),
			s.Pressed(s.Background(ghostPressedBg)),
		)
	case Destructive:
		return s.Of(
			s.Background(destructiveBg),
			s.TextColor(s.RGB(255, 255, 255)),
			s.BorderWidth(1),
			s.BorderColor(destructiveBg),
			s.Hover(s.Background(destructiveHover)),
			s.Pressed(s.Background(destructivePress)),
			buttonShadow,
		)
	case DestructiveOutline:
		return s.Of(
			s.Background(outlineBg),
			s.TextColor(destructiveText),
			s.BorderWidth(1),
			s.BorderColor(destructiveBorder),
			s.Hover(s.Background(destructiveHoverBg), s.BorderColor(destructiveBorder)),
			s.Pressed(s.Background(destructivePressBg)),
		)
	default:
		return s.Of(
			s.Background(primaryBg),
			s.TextColor(primaryText),
			s.BorderWidth(1),
			s.BorderColor(primaryBg),
			s.Hover(s.Background(primaryHoverBg)),
			s.Pressed(s.Background(primaryPressedBg)),
			buttonShadow,
		)
	}
}

func sizeStyle(size ButtonSize) s.Attr {
	switch size {
	case XS:
		return s.Of(s.MinHeight(30), s.Padding(5, 10), s.FontSize(12), s.Radius(RadiusPill))
	case SM:
		return s.Of(s.MinHeight(36), s.Padding(7, 12), s.FontSize(13), s.Radius(RadiusPill))
	default:
		return s.Of(s.MinHeight(40), s.Padding(9, 14), s.FontSize(14), s.Radius(RadiusPill))
	}
}

// ButtonStyle returns the coss style for a button variant and size.
func ButtonStyle(variant ButtonVariant, size ButtonSize) s.Attr {
	return s.Of(
		variantStyle(variant),
		sizeStyle(size),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Overflow(s.Clip),
		s.SingleLine(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Disabled(s.Opacity(0.5)),
	)
}

func iconEl(icon *myui.SVG, size float32) myui.Element {
	if icon == nil {
		return myui.Box().Style(s.Width(0), s.Height(0))
	}
	return myui.Icon(icon).Style(s.Width(size), s.Height(size))
}

// Button returns a coss-styled button with a visible label.
func Button(label string, variant ButtonVariant, size ButtonSize, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(ButtonStyle(variant, size))
	el.Children(func() { myui.Text(label) })
	return el
}

// IconButton returns a fixed 40x40 icon-only button with an accessible label.
func IconButton(icon *myui.SVG, a11yLabel string, variant ButtonVariant, onClick func()) myui.Element {
	if a11yLabel == "" {
		a11yLabel = locales.KitButton()
	}
	el := myui.ButtonBase().Label(a11yLabel).OnClick(onClick).Style(
		ButtonStyle(variant, MD),
		s.Width(40),
		s.Height(40),
		s.MinWidth(40),
		s.MinHeight(40),
		s.Padding(0),
	)
	el.Children(func() { iconEl(icon, 18) })
	return el
}

// IconMenuButton returns an icon-only button with an accessible label that
// opens a popover menu.
func IconMenuButton(icon *myui.SVG, a11yLabel string, variant ButtonVariant, build func(m *myui.Menu), options ...myui.PopoverMenuButtonOptions) myui.Element {
	if a11yLabel == "" {
		a11yLabel = locales.KitMore()
	}
	el := myui.ButtonBase().Label(a11yLabel).Style(
		ButtonStyle(variant, MD),
		s.Width(40),
		s.Height(40),
		s.MinWidth(40),
		s.MinHeight(40),
		s.Padding(0),
	)
	el.Children(func() { iconEl(icon, 18) })
	return WithMenu(el, build, options...)
}

// WithMenu makes el open a popover menu. MyGo treats a tap as a key press and
// highlights the first item, which looks like a choice already made; opening
// through the signal highlights nothing. Enter and Space still highlight it.
func WithMenu(el myui.Element, build func(m *myui.Menu), options ...myui.PopoverMenuButtonOptions) myui.Element {
	var o myui.PopoverMenuButtonOptions
	if len(options) > 0 {
		o = options[0]
	}
	if o.Open == nil {
		o.Open = myui.NewSignal(false)
	}
	open := o.Open
	ctx := myui.Current()
	el = el.PopoverMenuButton(touchMenu(build), o).OnClick(func() { open.Set(!open.Peek()) })
	watchMenuGuard(ctx, open, &menuTrigger{el: el})
	return el
}

// touchMenu gives the items of a menu room for a finger.
func touchMenu(build func(m *myui.Menu)) func(m *myui.Menu) {
	return func(m *myui.Menu) {
		m.Style(s.Radius(Radius2XL), s.Padding(6))
		m.ItemStyle(s.MinHeight(40), s.Padding(6, 12), s.Radius(RadiusXL))
		build(m)
	}
}

// SearchField is the pill shape of search and filter fields.
func SearchField() s.Attr {
	return s.Of(s.Radius(RadiusPill), s.MinHeight(38), s.Padding(6, 16))
}

// AdaptiveButton shows an icon-only square below 560px and icon plus text label above.
func AdaptiveButton(icon *myui.SVG, label, a11yLabel string, variant ButtonVariant, onClick func()) myui.Element {
	accessible := a11yLabel
	if accessible == "" {
		accessible = label
	}
	if accessible == "" {
		accessible = locales.KitButton()
	}
	wide := func() bool {
		c := myui.Current()
		return c != nil && c.Size().Get().Width >= AdaptiveBreakpoint
	}
	el := myui.ButtonBase().Label(accessible).OnClick(onClick).Style(
		ButtonStyle(variant, MD),
		s.Dynamic(func() s.Attr {
			if wide() {
				return s.Of(s.MinHeight(40), s.MinWidth(40), s.Padding(0, 12), s.Gap(6))
			}
			return s.Of(s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40), s.Padding(0))
		}),
	)
	el.Children(func() {
		myui.Show(wide, func() {
			iconEl(icon, 18)
			myui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))
		}, func() {
			iconEl(icon, 18)
		})
	})
	return el
}

// Card wraps children in a rounded coss surface with subtle border and shadow.
func Card(dark bool, children func()) myui.Element {
	_ = dark
	return myui.Column().Style(
		s.Width(s.Fill),
		s.Background(s.Palette.Surface),
		s.TextColor(s.Palette.Text),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(Radius2XL),
		s.Overflow(s.Clip),
		adaptiveCardShadow,
	).Children(children)
}

// FlatRow wraps children in a borderless rounded surface, for rows of long
// lists, where a frame around each would draw more attention than its content.
func FlatRow(children func()) myui.Element {
	return myui.Column().Style(
		s.Width(s.Fill),
		s.Background(transparent),
		s.TextColor(s.Palette.Text),
		s.Radius(RadiusXL),
		s.Overflow(s.Clip),
	).Children(children)
}

// ClickableRow wraps children in a borderless row that reacts to hover and press.
func ClickableRow(label string, onClick func(), children func()) myui.Element {
	if label == "" {
		label = locales.KitOpen()
	}
	return myui.Row().Label(label).OnClick(onClick).Style(
		s.Width(s.Fill),
		s.Background(transparent),
		s.TextColor(s.Palette.Text),
		s.Radius(RadiusXL),
		s.Overflow(s.Clip),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	).Children(children)
}

// Badge returns a subtle tinted pill. The label may be a string or a reactive
// string source such as func() string.
func Badge(label any, tone Tone) myui.Element {
	bg, fg := badgeNeutralBg, badgeNeutralFg
	switch tone {
	case Accent:
		bg, fg = badgeAccentBg, badgeAccentFg
	case Success:
		bg, fg = badgeSuccessBg, badgeSuccessFg
	case Warning:
		bg, fg = badgeWarningBg, badgeWarningFg
	case Danger:
		bg, fg = badgeDangerBg, badgeDangerFg
	}
	return textValueEl(label).Style(
		s.Background(bg),
		s.TextColor(fg),
		s.Padding(2, 8),
		s.Radius(999),
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.SingleLine(true),
	)
}

func textValueEl(v any) myui.Element {
	switch x := v.(type) {
	case string:
		return myui.Text(x)
	case func() string:
		return myui.Text(x)
	case *myui.Signal[string]:
		return myui.Text(x)
	case *myui.Memo[string]:
		return myui.Text(x)
	case nil:
		return myui.Text("")
	default:
		return myui.Text(fmt.Sprint(v))
	}
}

func isBlank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	}
	return false
}

// ListRow returns a whole-row clickable settings item with icon, title, optional
// subtitle, optional trailing value and a chevron.
func ListRow(icon *myui.SVG, title, subtitle, trailing any, onClick func()) myui.Element {
	label := ""
	if s, ok := title.(string); ok {
		label = s
	}
	return listRow(icon, title, subtitle, trailing, label, onClick)
}

// ListRowLabeled is ListRow with an explicit accessibility label.
func ListRowLabeled(icon *myui.SVG, title, subtitle, trailing any, label string, onClick func()) myui.Element {
	return listRow(icon, title, subtitle, trailing, label, onClick)
}

func listRow(icon *myui.SVG, title, subtitle, trailing any, label string, onClick func()) myui.Element {
	if label == "" {
		label = locales.KitOpenListItem()
	}
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(s.Fill),
		s.MinHeight(48),
		s.Padding(8, 10),
		s.Gap(12),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Background(transparent),
		s.Radius(RadiusXL),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
	el.Children(func() {
		myui.Row().Style(
			s.Width(34), s.Height(34), s.MinWidth(34),
			s.Radius(RadiusPill),
			s.Background(mutedSurface),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			if icon != nil {
				myui.Icon(icon).Style(s.Width(18), s.Height(18))
			}
		})
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			textValueEl(title).Style(
				s.FontSize(14),
				s.FontWeight(s.Medium),
				s.MinWidth(0),
			)
			if !isBlank(subtitle) {
				myui.Show(func() bool { return !isBlank(subtitle) }, func() {
					textValueEl(subtitle).Style(
						s.FontSize(12),
						s.TextColor(s.Palette.TextMuted),
						s.MinWidth(0),
					)
				})
			}
		})
		if !isBlank(trailing) {
			textValueEl(trailing).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true),
				s.NoShrink(true),
			)
		}
		myui.Icon(ChevronRight()).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
	})
	return el
}

// AlertDialog shows a reusable confirmation dialog bound to open. Title and
// description accept plain or reactive strings.
func AlertDialog[T, M myui.StringValue](open *myui.Signal[bool], title T, description M, confirmLabel string, destructive bool, onConfirm func()) {
	if confirmLabel == "" {
		confirmLabel = locales.KitConfirm()
	}
	myui.AlertDialog(open, title, description,
		myui.AlertButton{Label: locales.KitCancel()},
		myui.AlertButton{Label: confirmLabel, Destructive: destructive, OnClick: onConfirm},
	)
}

// CompactSheet shows a bottom-anchored rounded sheet with a drag indicator.
func CompactSheet(open *myui.Signal[bool], maxHeightFraction float64, children func()) {
	if maxHeightFraction <= 0 || maxHeightFraction > 1 {
		maxHeightFraction = 0.85
	}
	myui.DialogBase(open, func(backdrop, panel myui.Element) {
		backdrop.Style(
			s.Justify(s.End),
			s.Align(s.Center),
			s.Padding(0),
			s.Background(s.RGBA(0, 0, 0, 0.4)),
		)
		panel.Style(
			s.Width(s.Fill),
			s.MaxWidth(720),
			s.Background(func() s.Color { return OpaqueSurfaceColor() }),
			s.TextColor(s.Palette.Text),
			s.BorderWidth(1, 1, 0, 1),
			s.BorderColor(s.Palette.Border),
			s.Radius(RadiusSheet, RadiusSheet, 0, 0),
			s.Padding(10, 16, 20),
			s.Gap(12),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				h := float32(600)
				if c := myui.Current(); c != nil {
					h = c.Size().Get().Height
				}
				return s.MaxHeight(h * float32(maxHeightFraction))
			}),
		)
		panel.Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				myui.Box().Style(
					s.Width(36),
					s.Height(4),
					s.Radius(999),
					s.Background(s.Palette.BorderStrong),
				)
			})
			children()
		})
	})
}

// EmptyState shows a centered icon, title, description and action buttons.
// Less important actions go in a second row under the main one.
func EmptyState(icon *myui.SVG, title, desc string, actions func(), secondary ...func()) myui.Element {
	return myui.Column().Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(10),
		s.Padding(24, 16),
	).Children(func() {
		myui.Row().Style(
			s.Width(56), s.Height(56), s.MinWidth(56),
			s.Radius(999),
			s.Background(mutedSurface),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			if icon != nil {
				myui.Icon(icon).Style(s.Width(24), s.Height(24), s.TextColor(s.Palette.TextMuted))
			}
		})
		myui.Text(title).Style(
			s.FontSize(16),
			s.FontWeight(s.Semibold),
			s.TextAlign(s.Center),
		)
		if desc != "" {
			myui.Text(desc).Style(
				s.FontSize(13),
				s.TextColor(s.Palette.TextMuted),
				s.TextAlign(s.Center),
				s.MaxWidth(340),
			)
		}
		if actions != nil {
			myui.Row().Style(
				s.Wrap(true),
				s.Gap(8),
				s.Justify(s.Center),
				s.Align(s.Center),
				s.Margin(6, 0, 0, 0),
			).Children(actions)
		}
		for _, more := range secondary {
			myui.Row().Style(
				s.Wrap(true),
				s.Gap(4),
				s.Justify(s.Center),
				s.Align(s.Center),
			).Children(more)
		}
	})
}

// PageHeader shows a consistent top bar with an optional leading control,
// optional trailing controls, a single-line title and optional subtitle.
func PageHeader(title, subtitle any, leading, trailing func()) myui.Element {
	left := float32(16)
	if leading != nil {
		left = 8
	}
	return myui.Row().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.MinHeight(56),
		s.Background(func() s.Color { return PageBackground() }),
		s.Padding(10, 8, 6, left),
		s.Gap(8),
		s.Align(s.Center),
	).Children(func() {
		if leading != nil {
			leading()
		}
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			if titleEl, ok := title.(func() myui.Element); ok && titleEl != nil {
				titleEl()
			} else {
				textValueEl(title).Style(
					s.FontSize(20),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.MinWidth(0),
					s.Grow(1),
				)
			}
			if !isBlank(subtitle) {
				myui.Show(func() bool { return !isBlank(subtitle) }, func() {
					textValueEl(subtitle).Style(
						s.FontSize(12),
						s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true),
						s.MinWidth(0),
					)
				})
			}
		})
		if trailing != nil {
			myui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(trailing)
		}
	})
}

func selectedIndex(selected any) func() int {
	switch v := selected.(type) {
	case int:
		return func() int { return v }
	case func() int:
		return v
	case *myui.Signal[int]:
		return v.Get
	case *myui.Memo[int]:
		return v.Get
	default:
		return func() int { return -1 }
	}
}

// Segmented shows a muted track with an elevated active pill.
func Segmented(options []string, selected any, onSelect func(int)) myui.Element {
	return SegmentedLabeled(options, options, selected, onSelect)
}

// SegmentedLabeled is Segmented with an accessibility label for each option.
func SegmentedLabeled(options, labels []string, selected any, onSelect func(int)) myui.Element {
	get := selectedIndex(selected)
	return myui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(ControlHeight),
		s.Background(mutedSurface),
		s.Padding(3),
		s.Gap(2),
		s.Radius(RadiusPill),
		s.Align(s.Center),
	).Children(func() {
		for i, option := range options {
			idx, text, label := i, option, option
			if i < len(labels) {
				label = labels[i]
			}
			btn := myui.ButtonBase().Label(label).OnClick(func() {
				if onSelect != nil {
					onSelect(idx)
				}
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(ControlHeight-6),
				s.Padding(4, 6),
				s.Radius(RadiusPill),
				s.Cursor(s.CursorPointer),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.SingleLine(true),
				s.FontSize(13),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if get() == idx {
						return s.Of(
							s.Background(s.Palette.Background),
							s.TextColor(s.Palette.Text),
							segmentShadow,
						)
					}
					return s.Of(
						s.Background(transparent),
						s.TextColor(s.Palette.TextMuted),
						s.Hover(s.Background(s.Palette.SurfaceHover)),
					)
				}),
			)
			btn.Children(func() { myui.Text(text) })
		}
	})
}

// ControlHeight is the height of steppers and segmented controls.
const ControlHeight float32 = 40

const (
	stepperCapsuleWidth  float32 = 88
	stepperCapsuleHeight float32 = 36
	stepperButtonWidth   float32 = 28
	// stepperMinWidth leaves the label room for a word of about 50 DIP.
	stepperMinWidth float32 = 140
)

// Stepper shows the label on the left and a compact right-aligned capsule with
// minus and plus at its ends and the value centered between them. A long label
// takes two lines at the same height. In a row that wraps, steppers go below
// each other where the window is too narrow for two.
func Stepper(label, decLabel, incLabel string, value func() string, onDec, onInc func()) myui.Element {
	step := func(text, a11y string, fn func()) myui.Element {
		el := myui.ButtonBase().Label(a11y).OnClick(fn).Style(
			s.Width(stepperButtonWidth), s.Height(stepperCapsuleHeight),
			s.MinWidth(stepperButtonWidth), s.MinHeight(stepperCapsuleHeight),
			s.Padding(0), s.Radius(RadiusPill), s.Cursor(s.CursorPointer),
			s.Background(transparent), s.TextColor(s.Palette.Text),
			s.Hover(s.Background(s.Palette.SurfacePressed)),
			s.Pressed(s.Background(s.Palette.SurfacePressed)),
			s.Align(s.Center), s.Justify(s.Center),
		)
		el.Children(func() {
			myui.Text(text).Style(s.FontSize(18), s.SingleLine(true))
		})
		return el
	}
	return myui.Row().Style(
		s.Grow(1), s.Basis(0), s.MinWidth(stepperMinWidth), s.Height(ControlHeight),
		s.Gap(2), s.Align(s.Center),
	).Children(func() {
		myui.Text(label).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted),
			s.MaxLines(2), s.Grow(1), s.MinWidth(0),
		)
		myui.Row().Style(
			s.Width(stepperCapsuleWidth), s.MinWidth(stepperCapsuleWidth),
			s.Height(stepperCapsuleHeight), s.NoShrink(true),
			s.Radius(RadiusPill), s.Background(s.Palette.SurfaceHover),
			s.Align(s.Center),
		).Children(func() {
			step("−", decLabel, onDec)
			myui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.Height(stepperCapsuleHeight),
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				myui.Text(value).Label(locales.KitStepperValue(label)).Style(
					s.FontSize(14), s.FontWeight(s.Semibold),
					s.SingleLine(true), s.NoShrink(true),
				)
			})
			step("+", incLabel, onInc)
		})
	})
}

// PlainButton is myui.Button in the app's pill shape.
func PlainButton[V myui.StringValue](label V) myui.Element {
	return myui.Button(label).Style(s.Radius(RadiusPill), s.MinHeight(34), s.Padding(6, 14), s.Disabled(s.Opacity(0.5)))
}

// PlainPrimaryButton is myui.PrimaryButton in the app's pill shape.
func PlainPrimaryButton[V myui.StringValue](label V) myui.Element {
	return myui.PrimaryButton(label).Style(s.Radius(RadiusPill), s.MinHeight(34), s.Padding(6, 14), s.Disabled(s.Opacity(0.5)))
}
