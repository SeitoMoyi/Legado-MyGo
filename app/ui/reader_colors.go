package ui

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

const (
	customDayThemeID     = "custom"
	customNightThemeID   = "custom-night"
	defaultCustomDayBG   = "#e8f1f8"
	defaultCustomNightBG = "#1a2430"
	readerMinContrast    = 4.5
	customSaveDelay      = 300 * time.Millisecond
)

var (
	readerBlack = s.RGB(0, 0, 0)
	readerWhite = s.RGB(255, 255, 255)
)

func isCustomThemeID(id string) bool {
	return id == customDayThemeID || id == customNightThemeID
}

func isNightThemeID(id string) bool {
	return id == "night" || id == customNightThemeID
}

func readerHexOf(c s.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func cleanCustomHex(v string) string {
	c, err := s.ParseHex(v)
	if err != nil {
		return ""
	}
	return readerHexOf(c)
}

func readerRelLumChannel(v uint8) float64 {
	c := float64(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func readerLuminance(c s.Color) float64 {
	return 0.2126*readerRelLumChannel(c.R) + 0.7152*readerRelLumChannel(c.G) + 0.0722*readerRelLumChannel(c.B)
}

func readerContrastRatio(a, b s.Color) float64 {
	la, lb := readerLuminance(a), readerLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// autoTextContrast is what automatic text is softened down to: black on white
// is 21:1, and white on a dark page glares at night. The built-in sets have 9 to
// 16.
const autoTextContrast = 10

// autoReaderFG returns black or white, whichever has more contrast, mixed with
// the background as far as autoTextContrast allows. The smaller of the two
// maxima is sqrt(21) (~4.58), so it never drops below 4.5:1 and reaches 7:1
// wherever any text color could.
func autoReaderFG(bg s.Color) s.Color {
	fg := readerBlack
	if readerContrastRatio(bg, readerWhite) > readerContrastRatio(bg, readerBlack) {
		fg = readerWhite
	}
	for t := float32(0.4); t > 0.01; t -= 0.02 {
		m := fg.Mix(bg, t)
		m = s.RGB(m.R, m.G, m.B)
		if readerContrastRatio(m, bg) >= autoTextContrast {
			return m
		}
	}
	return fg
}

// customBarFor sets the bars off from the page, away from the text color where
// moving towards it would make their text hard to read.
func customBarFor(bg, fg s.Color) s.Color {
	bar := bg.Mix(fg, 0.06)
	if readerContrastRatio(bar, fg) < readerMinContrast && readerContrastRatio(bg, fg) >= readerMinContrast {
		away := readerBlack
		if readerLuminance(fg) < readerLuminance(bg) {
			away = readerWhite
		}
		bar = bg.Mix(away, 0.06)
	}
	return s.RGB(bar.R, bar.G, bar.B)
}

func customMutedFor(bg, fg s.Color) s.Color {
	for t := float32(0.45); t >= 0; t -= 0.05 {
		m := fg.Mix(bg, t)
		m = s.RGB(m.R, m.G, m.B)
		if readerContrastRatio(m, bg) >= readerMinContrast {
			return m
		}
	}
	return fg
}

func makeCustomTheme(id string, bg, fg s.Color) ReaderTheme {
	bg = s.RGB(bg.R, bg.G, bg.B)
	fg = s.RGB(fg.R, fg.G, fg.B)
	label := locales.ReaderThemeCustom
	if id == customNightThemeID {
		label = locales.ReaderThemeCustomNight
	}
	dark := readerContrastRatio(bg, readerWhite) > readerContrastRatio(bg, readerBlack)
	return ReaderTheme{
		ID:    id,
		label: label,
		BG:    bg,
		FG:    fg,
		Muted: customMutedFor(bg, fg),
		BarBG: customBarFor(bg, fg),
		Dark:  dark,
	}
}

func (p ReaderPrefs) customBGHex(id string) string {
	if id == customNightThemeID {
		return p.NightCustomBG
	}
	return p.CustomBG
}

func (p ReaderPrefs) customFGAuto(id string) bool {
	if id == customNightThemeID {
		return p.NightCustomFGAuto
	}
	return p.CustomFGAuto
}

func (p *ReaderPrefs) setCustomBG(id, hex string) {
	if id == customNightThemeID {
		p.NightCustomBG = hex
	} else {
		p.CustomBG = hex
	}
}

func (p *ReaderPrefs) setCustomFG(id, hex string, auto bool) {
	if id == customNightThemeID {
		p.NightCustomFG, p.NightCustomFGAuto = hex, auto
	} else {
		p.CustomFG, p.CustomFGAuto = hex, auto
	}
}

func customThemeFor(p ReaderPrefs, id string) ReaderTheme {
	p = p.clamped()
	bgHex, fallbackBG := p.CustomBG, defaultCustomDayBG
	if id == customNightThemeID {
		bgHex, fallbackBG = p.NightCustomBG, defaultCustomNightBG
	}
	bg, err := s.ParseHex(bgHex)
	if err != nil {
		bg = s.Hex(fallbackBG)
	}
	fg := autoReaderFG(bg)
	if !p.customFGAuto(id) {
		fgHex := p.CustomFG
		if id == customNightThemeID {
			fgHex = p.NightCustomFG
		}
		if c, err := s.ParseHex(fgHex); err == nil {
			fg = s.RGB(c.R, c.G, c.B)
		}
	}
	return makeCustomTheme(id, bg, fg)
}

type customColorsUI struct {
	open *myui.Signal[bool]
}

func (a *App) customColorUI() *customColorsUI {
	if a.customColors == nil {
		a.customColors = &customColorsUI{open: myui.NewSignal(false)}
	}
	return a.customColors
}

func (a *App) readerCustomColorsEntry() {
	settingsValueRow(locales.ReaderCustomColorsTitle(), locales.ReaderCustomColorsTitle(), func() string {
		p := a.prefs.Get()
		id := customDayThemeID
		if isCustomThemeID(p.ThemeID) {
			id = p.ThemeID
		}
		return readerHexOf(p.readerThemeByID(id).BG)
	}, func() { a.customColorUI().open.Set(true) })
}

func (a *App) customColorDialog() {
	st := a.customColorUI()
	keyboardDialog(st.open, func(panel myui.Element) {
		c := myui.Current()
		initialSlot := customDayThemeID
		if a.prefs.Peek().EffectiveReaderTheme(a.systemDark.Peek()).ID == customNightThemeID {
			initialSlot = customNightThemeID
		}
		slot := myui.NewSignal(initialSlot)
		targetBG := myui.NewSignal(true)
		curColor := func() s.Color {
			rt := a.prefs.Peek().readerThemeByID(slot.Peek())
			if targetBG.Peek() {
				return rt.BG
			}
			return rt.FG
		}
		pick := myui.NewSignal(curColor())

		var cancelTimer func()
		dirty := false
		flushSave := func() {
			if cancelTimer != nil {
				cancelTimer()
				cancelTimer = nil
			}
			if dirty {
				dirty = false
				savePrefs(a.cfg.Store, a.prefs.Peek())
			}
		}
		scheduleSave := func() {
			dirty = true
			if cancelTimer != nil {
				cancelTimer()
			}
			cancelTimer = c.After(customSaveDelay, func() {
				cancelTimer = nil
				if dirty {
					dirty = false
					savePrefs(a.cfg.Store, a.prefs.Peek())
				}
			})
		}
		myui.OnCleanup(flushSave)

		panel.Label(locales.ReaderCustomColorsTitle()).Style(
			s.Width(440), s.MaxWidth(s.Percent(95)), s.MaxHeight(s.Percent(92)), s.Gap(10),
		)

		segButton := func(text, a11y string, selected func() bool, onClick func()) myui.Element {
			return myui.ButtonBase().Label(a11y).OnClick(onClick).Style(
				s.Grow(1), s.MinWidth(0), s.MinHeight(kit.ControlHeight), s.Padding(4, 8),
				s.Radius(kit.RadiusPill), s.SingleLine(true), s.Cursor(s.CursorPointer),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					if selected() {
						return s.Of(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
					}
					return s.Of(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))
				}),
			).Children(func() { myui.Text(text).Style(s.FontSize(13)) })
		}

		myui.Text(locales.ReaderCustomColorsTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))

		myui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Width(s.Fill), s.MinHeight(120)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					for _, id := range []string{customDayThemeID, customNightThemeID} {
						id := id
						theme := a.prefs.Peek().readerThemeByID(id)
						segButton(theme.DisplayLabel(), locales.ReaderCustomSlotLabel(theme.DisplayLabel()),
							func() bool { return slot.Get() == id },
							func() {
								slot.Set(id)
								a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
									p.ThemeID = id
									if id == customNightThemeID {
										p.DarkTheme = id
									} else {
										p.LightTheme = id
									}
									return p
								})
								pick.Set(curColor())
							})
					}
				})
				myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					segButton(locales.ReaderCustomBGColor(), locales.ReaderCustomBGColor(),
						func() bool { return targetBG.Get() },
						func() { targetBG.Set(true); pick.Set(curColor()) })
					segButton(locales.ReaderCustomFGColor(), locales.ReaderCustomFGColor(),
						func() bool { return !targetBG.Get() },
						func() { targetBG.Set(false); pick.Set(curColor()) })
				})
				myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
					myui.Text(func() string {
						if a.prefs.Get().customFGAuto(slot.Get()) {
							return locales.ReaderCustomFGAutoState()
						}
						return locales.ReaderCustomFGManualState()
						// Without room for the line, the button goes below it.
					}).Style(s.Grow(1), s.MinWidth(120), s.FontSize(12), s.TextColor(s.Palette.Text))
					kit.PlainButton(locales.ReaderCustomUseAutoFG()).Label(locales.ReaderCustomUseAutoFG()).
						Disabled(func() bool { return a.prefs.Get().customFGAuto(slot.Get()) }).
						OnClick(func() {
							a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
								next := p
								next.setCustomFG(slot.Peek(), "", true)
								return next
							})
							pick.Set(curColor())
						})
				})
				myui.Show(func() bool {
					rt := a.prefs.Get().readerThemeByID(slot.Get())
					return readerContrastRatio(rt.BG, rt.FG) < readerMinContrast
				}, func() {
					myui.Text(locales.ReaderCustomLowContrast()).Style(s.FontSize(12), s.TextColor(s.Palette.Text))
				})
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Gap(4),
					s.Dynamic(func() s.Attr {
						rt := a.prefs.Get().readerThemeByID(slot.Get())
						return s.Of(s.Background(rt.BG), s.BorderColor(rt.Muted.Alpha(0.4)), s.BorderWidth(1))
					}),
				).Children(func() {
					myui.Text(locales.ReaderCustomPreviewSample()).Style(s.FontSize(14), s.Dynamic(func() s.Attr {
						return s.TextColor(a.prefs.Get().readerThemeByID(slot.Get()).FG)
					}))
					myui.Text(func() string {
						rt := a.prefs.Get().readerThemeByID(slot.Get())
						return fmt.Sprintf("%s  %.2f:1", readerHexOf(rt.BG), readerContrastRatio(rt.BG, rt.FG))
					}).Style(s.FontSize(11), s.Dynamic(func() s.Attr {
						return s.TextColor(a.prefs.Get().readerThemeByID(slot.Get()).Muted)
					}))
				})
				myui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					myui.ColorPicker(pick).Label(func() string {
						if targetBG.Get() {
							return locales.ReaderCustomBGColor()
						}
						return locales.ReaderCustomFGColor()
					}).ObserveInput(func(ev myui.InputEvent) {
						// ColorPicker's hex field is its own TextInput; keep the dialog's
						// leaveTextOnTap from blurring it on a touch tap.
						if ev.Kind == myui.InputPointerDown {
							pressOnField.Store(true)
						}
					}).OnChange(func() {
						col := pick.Peek()
						opaque := s.RGB(col.R, col.G, col.B)
						if col != opaque {
							pick.Set(opaque)
						}
						id := slot.Peek()
						next := a.prefs.Peek()
						if targetBG.Peek() {
							next.setCustomBG(id, readerHexOf(opaque))
						} else {
							next.setCustomFG(id, readerHexOf(opaque), false)
						}
						a.applyPrefs(next, false)
						scheduleSave()
					})
				})
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainPrimaryButton(locales.FontDone()).Label(locales.FontDone()).OnClick(func() {
				st.open.Set(false)
			})
		})
	})
}
