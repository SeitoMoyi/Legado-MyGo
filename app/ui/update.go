package ui

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/update"
	"legado-mygo/locales"
)

const (
	settingUpdateOff      = "update_auto_off"      // "1" when the user turned the automatic check off
	settingUpdateChecked  = "update_checked_at"    // when GitHub last answered, in ms
	settingUpdateFound    = "update_found_version" // the newest version it named
	settingUpdateReminded = "update_told_version"  // the version a message was shown for
	updateEvery           = 24 * time.Hour
	updateToastTime       = 10 * time.Second
)

// updateState looks for newer versions of the app. Its fields belong to the UI
// goroutine.
type updateState struct {
	app     *App
	auto    *myui.Signal[bool]
	found   *myui.Signal[string] // a newer version than this one, or ""
	busy    *myui.Signal[bool]
	status  *myui.Signal[string] // what the check the user asked for said
	open    *myui.Signal[bool]
	release *myui.Signal[*update.Release] // what the dialog shows
	remind  *myui.Signal[string]          // a version to tell about once no book is open
	asked   bool                          // the user waits for the check under way
	ctx     context.Context
	cancel  context.CancelFunc
}

func newUpdateState(a *App) *updateState {
	u := &updateState{
		app:     a,
		auto:    myui.NewSignal(true),
		found:   myui.NewSignal(""),
		busy:    myui.NewSignal(false),
		status:  myui.NewSignal(""),
		open:    myui.NewSignal(false),
		release: myui.NewSignalFunc[*update.Release](nil, nil),
		remind:  myui.NewSignal(""),
	}
	u.ctx, u.cancel = context.WithCancel(context.Background())
	if !u.enabled() {
		return u
	}
	u.auto.Set(u.setting(settingUpdateOff) != "1")
	if v := u.setting(settingUpdateFound); update.Newer(v, appVersion) {
		u.found.Set(v)
	}
	a.post(u.checkIfDue)
	mygo.App.OnActivate(func(visible bool) { // phones keep the app open for days
		if visible {
			a.post(u.checkIfDue)
		}
	})
	return u
}

func (u *updateState) enabled() bool {
	return u.app.cfg.Updates != nil && u.app.cfg.Store != nil && u.app.cfg.Engine != nil
}

func (u *updateState) setting(key string) string {
	v, _, _ := u.app.cfg.Store.Setting(key)
	return v
}

func (u *updateState) save(key, value string) { _ = u.app.cfg.Store.SetSetting(key, value) }

// checkIfDue asks GitHub if a day has passed since it last answered.
func (u *updateState) checkIfDue() {
	if !u.auto.Peek() || u.busy.Peek() || u.ctx.Err() != nil {
		return
	}
	last, _ := strconv.ParseInt(u.setting(settingUpdateChecked), 10, 64)
	// A clock that was set back must not stop the checks.
	if since := time.Since(time.UnixMilli(last)); since >= 0 && since < updateEvery {
		return
	}
	u.check()
}

// checkNow is for the button: it says how the check went.
func (u *updateState) checkNow() {
	u.asked = true
	u.status.Set("")
	u.check()
}

func (u *updateState) check() {
	if u.busy.Peek() {
		return
	}
	u.busy.Set(true)
	src, client := *u.app.cfg.Updates, u.app.cfg.Engine.Net
	go func() {
		r, err := src.Latest(u.ctx, client)
		u.app.post(func() { u.done(r, err) })
	}()
}

func (u *updateState) done(r *update.Release, err error) {
	u.busy.Set(false)
	asked := u.asked
	u.asked = false
	if u.ctx.Err() != nil {
		return
	}
	if err != nil {
		if asked { // the automatic check fails in silence, and is tried again
			u.status.Set(locales.UpdateFailed())
		}
		return
	}
	u.save(settingUpdateChecked, strconv.FormatInt(time.Now().UnixMilli(), 10))
	u.save(settingUpdateFound, r.Version)
	if !update.Newer(r.Version, appVersion) {
		u.found.Set("")
		if asked {
			u.status.Set(locales.UpdateLatest())
		}
		return
	}
	u.found.Set(r.Version)
	u.release.Set(r)
	if asked {
		u.save(settingUpdateReminded, r.Version)
		u.open.Set(true)
	} else if u.setting(settingUpdateReminded) != r.Version {
		u.remind.Set(r.Version)
	}
}

func (u *updateState) setAuto(on bool) {
	v := "1"
	if on {
		v = ""
	}
	u.save(settingUpdateOff, v)
	if on {
		u.checkIfDue()
	}
}

// reminder tells about each new version once, and not over a book.
func (u *updateState) reminder() {
	if !u.enabled() {
		return
	}
	c := myui.Current()
	myui.Watch(func() string {
		if u.app.screen.Get() == ScreenReader {
			return ""
		}
		return u.remind.Get()
	}, func(v, _ string) {
		if v == "" {
			return
		}
		u.remind.Set("")
		u.save(settingUpdateReminded, v)
		c.AddToast(myui.Toast{
			Title:    locales.UpdateFound(v),
			Timeout:  updateToastTime,
			Action:   locales.UpdateToastAction(),
			OnAction: func() { u.open.Set(true) },
		})
	})
}

// dot marks what leads to a new version.
func (u *updateState) dot(style ...s.Attr) {
	myui.Show(func() bool { return u.found.Get() != "" }, func() {
		myui.Box().Style(append([]s.Attr{
			s.Width(8), s.Height(8), s.NoShrink(true), s.Radius(kit.RadiusPill), s.Background(s.Palette.Danger),
		}, style...)...)
	})
}

// settings is the part of the About page about updates.
func (u *updateState) settings() {
	if !u.enabled() {
		return
	}
	u.app.settingsCard(locales.UpdateTitle(), 12, func() {
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Text(locales.UpdateAuto()).Style(s.FontSize(14), s.FontWeight(s.Medium))
				myui.Text(locales.UpdateAutoDesc()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			kit.Switch(u.auto, "").Label(locales.UpdateAuto()).OnChange(func() { u.setAuto(u.auto.Peek()) })
		})
		label := func() string {
			switch {
			case u.busy.Get():
				return locales.UpdateChecking()
			case u.found.Get() != "":
				return locales.UpdateView()
			}
			return locales.UpdateCheck()
		}
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
			kit.PlainButton(label).Disabled(u.busy).OnClick(u.checkNow)
			myui.Show(func() bool { return u.found.Get() != "" }, func() {
				myui.Text(func() string { return locales.UpdateFound(u.found.Get()) }).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent))
			})
		})
		myui.Show(func() bool { return u.status.Get() != "" }, func() {
			myui.Text(u.status).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (u *updateState) dialog() {
	c := myui.Current()
	keyboardDialog(u.open, func(panel myui.Element) {
		r := u.release.Peek()
		if r == nil {
			return
		}
		title := locales.UpdateFound(r.Version)
		panel.Label(title).Style(s.Width(480), s.MaxWidth(s.Percent(92)), s.MaxHeight(s.Percent(86)), s.Gap(12))
		myui.Column().Style(s.Gap(2)).Children(func() {
			myui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
			myui.Text(locales.UpdateInstalled(appVersion)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		notes := r.NotesIn(strings.HasPrefix(c.Locale(), "en"))
		if notes == "" {
			myui.Text(locales.UpdateNoNotes()).Style(s.FontSize(13))
		} else {
			myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.MinHeight(0), s.Shrink(1)).Children(func() {
				markdown.View(notes, &markdown.Options{OnLink: func(link string) bool {
					u.openURL(link)
					return true
				}})
			})
		}
		if runtime.GOOS == "android" {
			myui.Text(locales.UpdateInstallHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.NoShrink(true)).Children(func() {
			kit.PlainButton(locales.UpdateLater()).OnClick(func() { u.open.Set(false) })
			kit.PlainPrimaryButton(locales.UpdateOpenPage()).OnClick(func() {
				u.open.Set(false)
				u.openURL(r.URL)
			})
		})
	})
}

func (u *updateState) openURL(link string) {
	if u.app.cfg.OpenURL == nil || !strings.HasPrefix(link, "http") {
		return
	}
	if err := u.app.cfg.OpenURL(link); err != nil {
		u.app.Toast(formatError(err), true)
	}
}
