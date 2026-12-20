package kit

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// Switch returns a coss-styled switch, on while on is true. The track and
// knob follow the active theme, including reader themes, so the knob keeps
// contrast against the track in light and dark mode.
func Switch(on *myui.Signal[bool], label string) myui.Element {
	c := myui.Current()
	st := s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.NoShrink(true),
		s.Disabled(s.Opacity(0.5)),
	)
	if label == "" {
		st = s.Of(st, s.Width(36), s.Height(20))
	}
	el := myui.SwitchBase(on).BaseStyle(st).Label(label).FocusRing(false)
	el.Children(func() {
		track := myui.Box().Style(s.Width(36), s.Height(20), s.NoShrink(true))
		start := boolFloat(on.Peek())
		k := &switchSlide{from: start, to: start, shown: start}
		focusVisible, rtl := false, false
		track.Draw(func(p *myui.Painter, r myui.Rect) {
			pos := k.at(p, 140*time.Millisecond)
			col := switchPalette(p.Theme())
			p.Fill(r, Mix(col.offTrack, col.onTrack, pos), r.H/2)
			place := pos
			if rtl {
				place = 1 - place
			}
			const inset = 2
			d := r.H - 2*inset
			knob := myui.Rect{X: r.X + inset + place*(r.W-r.H), Y: r.Y + inset, W: d, H: d}
			knobColor := col.offKnob
			if pos >= 0.5 {
				knobColor = col.onKnob
			}
			p.Shadow(knob, d/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.25))
			p.Fill(knob, knobColor, d/2)
			if focusVisible {
				p.FocusRing(r, r.H/2)
			}
		})
		myui.Effect(func() {
			k.set(boolFloat(on.Get()))
			focusVisible = el.FocusVisible()
			rtl = c.Direction() == myui.RightToLeft
			track.Repaint()
		})
		if label != "" {
			myui.Text(label)
		}
	})
	return el
}

type switchColors struct {
	offTrack, onTrack s.Color
	offKnob, onKnob   s.Color
}

func switchPalette(t *myui.Theme) switchColors {
	offTrack := Mix(t.Background, t.Text, 0.20)
	col := switchColors{
		offTrack: offTrack,
		onTrack:  t.Accent,
		onKnob:   t.AccentText,
		offKnob:  t.Background,
	}
	if luminance(t.Background) < 0.5 {
		col.offKnob = t.Text
	}
	return col
}

func luminance(c s.Color) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

type switchSlide struct {
	from, to, shown float32
	start           time.Time
	turned          bool
}

func (k *switchSlide) set(to float32) {
	if to == k.to {
		return
	}
	k.from, k.to, k.turned = k.shown, to, true
}

func (k *switchSlide) at(p *myui.Painter, d time.Duration) float32 {
	if k.turned {
		k.turned, k.start = false, p.Now()
	}
	el := p.Now().Sub(k.start)
	if k.from == k.to || el >= d || p.ReduceMotion() {
		k.from, k.shown = k.to, k.to
		return k.to
	}
	f := float32(el) / float32(d)
	f = 1 - (1-f)*(1-f)*(1-f)
	p.AnimationFrame()
	k.shown = k.from + (k.to-k.from)*f
	return k.shown
}

func boolFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
