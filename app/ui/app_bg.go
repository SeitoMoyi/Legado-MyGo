package ui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

const appBgSaveDelay = 350 * time.Millisecond

type appBgState struct {
	cache      *readerBgCache
	picking    *myui.Signal[bool]
	targetDark *myui.Signal[bool]
	dayColor   *myui.Signal[s.Color]
	nightColor *myui.Signal[s.Color]

	// UI goroutine only: colour changes save once after they settle.
	timer   *time.Timer
	saveGen uint64
	dirty   bool
}

func cleanAppBgColor(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	c, err := s.ParseHex(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func (p ReaderPrefs) AppBgColorFor(dark bool) string {
	if dark {
		return cleanAppBgColor(p.AppBgColorDark)
	}
	return cleanAppBgColor(p.AppBgColorLight)
}

func (p ReaderPrefs) AppBgImageFor(dark bool) (string, int) {
	if dark {
		return cleanBgImageName(p.AppBgImageDark), min(max(p.AppBgAlphaDark, 0), 100)
	}
	return cleanBgImageName(p.AppBgImageLight), min(max(p.AppBgAlphaLight, 0), 100)
}

func (p *ReaderPrefs) setAppBgColorFor(dark bool, hex string) {
	if dark {
		p.AppBgColorDark = cleanAppBgColor(hex)
	} else {
		p.AppBgColorLight = cleanAppBgColor(hex)
	}
}

func (p *ReaderPrefs) setAppBgImageFor(dark bool, file string, alpha int) {
	file = cleanBgImageName(file)
	alpha = min(max(alpha, 0), 100)
	if dark {
		p.AppBgImageDark, p.AppBgAlphaDark = file, alpha
	} else {
		p.AppBgImageLight, p.AppBgAlphaLight = file, alpha
	}
}

func appPictureActive(p ReaderPrefs, dark bool) bool {
	file, alpha := p.AppBgImageFor(dark)
	return file != "" && alpha > 0
}

func appBgWellInitial(p ReaderPrefs, dark bool) s.Color {
	bg, _, _ := kit.AppBgBase(p.AppBgColorFor(dark), dark)
	return bg
}

func newAppBgState(a *App) *appBgState {
	p := a.prefs.Peek()
	return &appBgState{
		cache:      newReaderBgCache(a),
		picking:    myui.NewSignal(false),
		targetDark: myui.NewSignal(p.EffectiveDark(a.systemDark.Peek())),
		dayColor:   myui.NewSignal(appBgWellInitial(p, false)),
		nightColor: myui.NewSignal(appBgWellInitial(p, true)),
	}
}

func appBgStatusBarDark(p ReaderPrefs, systemDark bool) bool {
	dark := p.EffectiveDark(systemDark)
	_, bgDark, _ := kit.AppBgBase(p.AppBgColorFor(dark), dark)
	return bgDark
}

// scheduleAppBgSave saves prefs once after colour edits stop changing.
func (a *App) scheduleAppBgSave() {
	st := a.appBg
	st.saveGen++
	g := st.saveGen
	st.dirty = true
	if st.timer != nil {
		st.timer.Stop()
	}
	st.timer = time.AfterFunc(appBgSaveDelay, func() {
		a.post(func() {
			if g == st.saveGen && st.dirty {
				st.dirty = false
				savePrefs(a.cfg.Store, a.prefs.Peek())
			}
		})
	})
}

// flushAppBgSave cancels any pending timer and writes a dirty colour now.
func (a *App) flushAppBgSave() {
	st := a.appBg
	st.saveGen++
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	if st.dirty {
		st.dirty = false
		savePrefs(a.cfg.Store, a.prefs.Peek())
	}
}

// appBackground draws one pre-blended picture behind the whole window, out to
// the edges under the status bar and bottom bar, like the reader's picture. It
// is blended only as strongly as text on it allows, so nothing on a page needs
// a panel of its own to be readable.
func (a *App) appBackground() {
	c := myui.Current()
	cache := a.appBg.cache
	var canvas myui.Element
	myui.Effect(func() {
		a.prefs.Get()
		a.systemDark.Get()
		cache.ver.Get()
		canvas.Repaint()
	})
	myui.Box().Ref(&canvas).Style(
		s.Position(s.Absolute),
		s.Dynamic(func() s.Attr {
			in := c.SafeArea().Get()
			return s.Of(s.Top(-in.Top), s.Bottom(-in.Bottom), s.Left(-in.Left), s.Right(-in.Right))
		}),
	).Draw(func(p *myui.Painter, r myui.Rect) {
		prefs := a.prefs.Peek()
		dark := prefs.EffectiveDark(a.systemDark.Peek())
		file, alpha := prefs.AppBgImageFor(dark)
		bg, text := kit.PictureColors(prefs.AppBgColorFor(dark), dark)
		bm := cache.bitmapWithColor(file, alpha, r.W, r.H, bg, text)
		if bm == nil {
			return
		}
		p.Image(bm, r, myui.Cover)
	})
}

func (a *App) pickAppBg(targetDark bool) {
	st := a.appBg
	dir := a.managedBgDir()
	if dir == "" || a.cfg.PickFiles == nil || st.picking.Peek() {
		return
	}
	st.picking.Set(true)
	go func() {
		paths, err := a.cfg.PickFiles(locales.AppBgPickTitle(), []string{"png", "jpg", "jpeg", "webp", "gif"})
		if err != nil || len(paths) == 0 {
			a.post(func() {
				st.picking.Set(false)
				if err != nil && !isPickerCancel(err) {
					a.Toast(locales.AppBgImportFailed(formatError(err)), true)
				}
			})
			return
		}
		name, impErr := importReaderBg(paths[0], dir)
		a.post(func() {
			st.picking.Set(false)
			if impErr != nil {
				a.Toast(locales.AppBgImportFailed(formatError(impErr)), true)
				return
			}
			a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				_, alpha := p.AppBgImageFor(targetDark)
				p.setAppBgImageFor(targetDark, name, alpha)
				return p
			})
			st.cache.Reset()
			a.removeUnusedReaderBg()
		})
	}()
}

func (a *App) removeAppBgPicture(targetDark bool) {
	a.flushAppBgSave()
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		_, alpha := p.AppBgImageFor(targetDark)
		p.setAppBgImageFor(targetDark, "", alpha)
		return p
	})
	a.appBg.cache.Reset()
	a.removeUnusedReaderBg()
}

func (a *App) settingsAppBgView() {
	a.settingsSubpage(locales.AppBgTitle(), func() {
		myui.OnCleanup(func() { a.flushAppBgSave() })
		kit.SegmentedLabeled(
			[]string{locales.ThemeModeLight(), locales.ThemeModeDark()},
			[]string{locales.AppBgDayA11y(), locales.AppBgNightA11y()},
			func() int {
				if a.appBg.targetDark.Get() {
					return 1
				}
				return 0
			},
			func(i int) { a.appBg.targetDark.Set(i == 1) },
		)
		myui.Dynamic(func() {
			targetDark := a.appBg.targetDark.Get()
			colSig := a.appBg.dayColor
			if targetDark {
				colSig = a.appBg.nightColor
			}
			picked := opaquePick(colSig)
			myui.Effect(func() {
				hex := a.prefs.Get().AppBgColorFor(targetDark)
				want, _, _ := kit.AppBgBase(hex, targetDark)
				c := colSig.Peek()
				if c.A != 255 && s.RGB(c.R, c.G, c.B) == want {
					return // being typed; opaquePick takes the opacity out
				}
				if c != want {
					colSig.Set(want)
				}
			})

			a.settingsCard("", 12, func() {
				myui.Field(locales.AppBgColorLabel(), func() {
					myui.ColorWell(colSig).OnChange(func() {
						opaque := picked()
						next := a.prefs.Peek()
						next.setAppBgColorFor(targetDark, fmt.Sprintf("#%02x%02x%02x", opaque.R, opaque.G, opaque.B))
						a.applyPrefs(next, false)
						a.scheduleAppBgSave()
					})
				})
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					kit.PlainButton(locales.AppBgColorReset()).Label(locales.AppBgColorReset()).OnClick(func() {
						a.flushAppBgSave()
						next := a.prefs.Peek()
						next.setAppBgColorFor(targetDark, "")
						a.applyPrefs(next, true)
						bg, _, _ := kit.AppBgBase("", targetDark)
						colSig.Set(bg)
					})
				})
			})

			a.settingsCard(locales.AppBgPicLabel(), 12, func() {
				myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					kit.PlainButton(locales.AppBgChoose()).Label(locales.AppBgChoose()).OnClick(func() {
						a.pickAppBg(targetDark)
					}).Disabled(func() bool { return a.appBg.picking.Get() })
					myui.Show(func() bool {
						file, _ := a.prefs.Get().AppBgImageFor(targetDark)
						return file != ""
					}, func() {
						kit.PlainButton(locales.AppBgRemove()).Label(locales.AppBgRemove()).OnClick(func() {
							a.removeAppBgPicture(targetDark)
						})
					})
				})
				// A stepper grows along its parent, so it needs a row to keep its height.
				myui.Row().Style(s.Width(s.Fill)).Children(func() {
					kit.Stepper(
						locales.AppBgAlphaLabel(),
						locales.AppBgAlphaDec(),
						locales.AppBgAlphaInc(),
						func() string {
							_, alpha := a.prefs.Get().AppBgImageFor(targetDark)
							return fmt.Sprintf("%d%%", alpha)
						},
						func() { a.stepAppBgAlpha(targetDark, -5) },
						func() { a.stepAppBgAlpha(targetDark, 5) },
					)
				})
				myui.Text(locales.AppBgReaderNote()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

func (a *App) stepAppBgAlpha(targetDark bool, delta int) {
	a.flushAppBgSave()
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		file, alpha := p.AppBgImageFor(targetDark)
		p.setAppBgImageFor(targetDark, file, alpha+delta)
		return p
	})
}
