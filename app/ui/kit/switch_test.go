package kit

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

func contrastRatio(a, b s.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestSwitchPaletteContrastLightAndDark(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			th := AppTheme(dark)
			col := switchPalette(th)
			for label, c := range map[string]s.Color{
				"off track": col.offTrack,
				"on track":  col.onTrack,
				"off knob":  col.offKnob,
				"on knob":   col.onKnob,
			} {
				if c.A != 255 {
					t.Errorf("%s is not opaque: %+v", label, c)
				}
			}
			if col.offTrack == col.onTrack {
				t.Errorf("off track and on track are the same: %+v", col.offTrack)
			}
			if ratio := contrastRatio(col.offTrack, th.Background); ratio < 1.2 {
				t.Errorf("off track barely contrasts background: ratio %.2f", ratio)
			}
			if ratio := contrastRatio(col.offKnob, col.offTrack); ratio < 1.35 {
				t.Errorf("off knob barely contrasts off track: ratio %.2f", ratio)
			}
			if ratio := contrastRatio(col.onKnob, col.onTrack); ratio < 4.5 {
				t.Errorf("on knob barely contrasts on track: ratio %.2f", ratio)
			}
		})
	}
}

func TestSwitchRendersContrastingThumbInLightAndDark(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			on := myui.NewSignal(false)
			changes := 0
			view := func() {
				myui.Current().SetThemes(AppTheme(false), AppTheme(true))
				myui.Column().Style(s.Padding(20)).Children(func() {
					Switch(on, "").Label("开关").OnChange(func() { changes++ })
				})
			}
			tt := myui.NewTester(view, 240, 120)
			defer tt.Close()
			if dark {
				tt.SetDark(true)
			}
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			r, ok := tt.Find("开关")
			if !ok {
				t.Fatalf("switch not found: %q", tt.Texts())
			}
			if r.W != 36 || r.H != 20 {
				t.Fatalf("unlabeled switch bounds = %+v, want 36x20", r)
			}
			th := AppTheme(dark)
			col := switchPalette(th)

			// Off: knob on the left, exposed track on the right.
			img := tt.Image()
			offKnobPx := toColor(img.RGBAAt(int(r.X+10), int(r.Y+r.H/2)))
			offTrackPx := toColor(img.RGBAAt(int(r.X+30), int(r.Y+r.H/2)))
			if !nearColor(offKnobPx, col.offKnob, 8) {
				t.Errorf("off knob pixel = %+v, want %+v", offKnobPx, col.offKnob)
			}
			if !nearColor(offTrackPx, col.offTrack, 8) {
				t.Errorf("off track pixel = %+v, want %+v", offTrackPx, col.offTrack)
			}
			if ratio := contrastRatio(offKnobPx, offTrackPx); ratio < 1.35 {
				t.Errorf("rendered off thumb contrast = %.2f", ratio)
			}

			tt.ClickAt(r.Center())
			if !on.Peek() || changes != 1 {
				t.Fatalf("click: on=%v changes=%d", on.Peek(), changes)
			}
			tt.Advance(200 * time.Millisecond)
			img = tt.Image()
			onKnobPx := toColor(img.RGBAAt(int(r.X+26), int(r.Y+r.H/2)))
			onTrackPx := toColor(img.RGBAAt(int(r.X+6), int(r.Y+r.H/2)))
			if !nearColor(onKnobPx, col.onKnob, 8) {
				t.Errorf("on knob pixel = %+v, want %+v", onKnobPx, col.onKnob)
			}
			if !nearColor(onTrackPx, col.onTrack, 8) {
				t.Errorf("on track pixel = %+v, want %+v", onTrackPx, col.onTrack)
			}
			if ratio := contrastRatio(onKnobPx, onTrackPx); ratio < 4.5 {
				t.Errorf("rendered on thumb contrast = %.2f", ratio)
			}

			tt.ClickAt(r.Center())
			if on.Peek() || changes != 2 {
				t.Fatalf("second click: on=%v changes=%d", on.Peek(), changes)
			}
			tt.Advance(200 * time.Millisecond)
		})
	}
}

func toColor(c color.RGBA) s.Color {
	return s.RGB(c.R, c.G, c.B)
}

func nearColor(got, want s.Color, tol int) bool {
	diff := func(a, b uint8) int {
		d := int(a) - int(b)
		if d < 0 {
			d = -d
		}
		return d
	}
	return diff(got.R, want.R) <= tol && diff(got.G, want.G) <= tol && diff(got.B, want.B) <= tol
}

func TestSwitchToggleKeyboardDisabledAndOnChange(t *testing.T) {
	on := myui.NewSignal(false)
	disabled := myui.NewSignal(false)
	changes := 0
	tt := myui.NewTester(func() {
		myui.Column().Style(s.Padding(16), s.Gap(12)).Children(func() {
			Switch(on, "启用功能").OnChange(func() { changes++ })
			Switch(on, "关闭功能").Disabled(func() bool { return disabled.Get() })
		})
	}, 300, 160)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("启用功能") || !tt.HasText("关闭功能") {
		t.Fatalf("switch labels missing: %q", tt.Texts())
	}

	if err := tt.Click("启用功能"); err != nil {
		t.Fatal(err)
	}
	if !on.Peek() || changes != 1 {
		t.Fatalf("click: on=%v changes=%d", on.Peek(), changes)
	}

	// Setting the signal from code updates the switch without OnChange.
	on.Set(false)
	tt.Frame()
	if on.Peek() || changes != 1 {
		t.Fatalf("programmatic set: on=%v changes=%d", on.Peek(), changes)
	}

	if err := tt.Focus("启用功能"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, myui.KeySpace)
	if !on.Peek() || changes != 2 {
		t.Fatalf("Space: on=%v changes=%d", on.Peek(), changes)
	}
	tt.Key(0, myui.KeyEnter)
	if on.Peek() || changes != 3 {
		t.Fatalf("Enter: on=%v changes=%d", on.Peek(), changes)
	}

	disabled.Set(true)
	tt.Frame()
	if err := tt.Click("关闭功能"); err != nil {
		t.Fatal(err)
	}
	if on.Peek() || changes != 3 {
		t.Fatalf("disabled click toggled: on=%v changes=%d", on.Peek(), changes)
	}
}
