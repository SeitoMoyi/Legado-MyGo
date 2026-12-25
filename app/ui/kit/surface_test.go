package kit

import (
	"fmt"
	"image"
	"image/color"
	"math/rand"
	"reflect"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestAppThemeForBgDefaultIsUnchanged(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := AppThemeForBg(dark, "", false)
		if !reflect.DeepEqual(th, AppTheme(dark)) {
			t.Fatalf("AppThemeForBg(%v, empty, false) differs from AppTheme", dark)
		}
		if _, _, ok := SurfaceOf(th); ok {
			t.Fatalf("default theme carries surface state for dark=%v", dark)
		}
	}
	// Invalid colour with no picture falls back to default too.
	if th := AppThemeForBg(true, "not-a-colour", false); !reflect.DeepEqual(th, AppTheme(true)) {
		t.Fatal("invalid hex without picture changed default theme")
	}
}

func TestAppThemeForBgContrastOverAnyPictureAndColour(t *testing.T) {
	hexes := []string{
		"#000000", "#ffffff", "#777777", "#808080", "#888888", "#a0a0a0",
		"#e8f4e8", "#102030", "#1a1025", "#ffd700", "#ff0000", "#00ff00",
		"#0000ff", "#00cccc", "#800080", "#b35900", "#123456", "#fedcba",
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 120; i++ {
		hexes = append(hexes, fmt.Sprintf("#%02x%02x%02x", rng.Intn(256), rng.Intn(256), rng.Intn(256)))
	}
	midGrey := s.RGB(128, 128, 128)
	pictureSamples := []s.Color{s.RGB(0, 0, 0), s.RGB(255, 255, 255), midGrey}
	for i := 0; i < 24; i++ {
		pictureSamples = append(pictureSamples, s.RGB(uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256))))
	}

	checkPair := func(label string, text s.Color, surfaces []s.Color) {
		t.Helper()
		for i, bg := range surfaces {
			if c := wcagContrast(text, bg); c < 4.5 {
				t.Fatalf("%s: text %+v on [%d]=%+v contrast %.3f < 4.5", label, text, i, bg, c)
			}
		}
	}

	for _, hex := range hexes {
		for _, appearanceDark := range []bool{false, true} {
			for _, hasPic := range []bool{false, true} {
				th := AppThemeForBg(appearanceDark, hex, hasPic)
				tok, pic, ok := SurfaceOf(th)
				label := fmt.Sprintf("hex=%s appearanceDark=%v pic=%v", hex, appearanceDark, hasPic)
				if !ok || pic != hasPic {
					t.Fatalf("%s: missing surface state", label)
				}
				if th.Background.A != 255 || th.Inverse.A != 255 || th.InverseText.A != 255 {
					t.Fatalf("%s: background or inverse surface not opaque", label)
				}
				checkPair(label+" accent", th.AccentText, []s.Color{th.Accent, th.AccentHover, th.AccentPressed})
				checkPair(label+" toast", th.InverseText, []s.Color{th.Inverse})
				checkPair(label+" background", th.Text, []s.Color{th.Background})
				checkPair(label+" muted background", th.TextMuted, []s.Color{th.Background})

				if !pic {
					checkPair(label+" card", th.Text, []s.Color{th.Surface})
					checkPair(label+" muted card", th.TextMuted, []s.Color{th.Surface})
					checkPair(label+" sidebar", th.Text, []s.Color{tok.Sidebar})
					checkPair(label+" muted sidebar", th.TextMuted, []s.Color{tok.Sidebar})
					if th.Surface.A != 255 {
						t.Fatalf("%s: colour-only Surface alpha = %d, want opaque", label, th.Surface.A)
					}
					continue
				}

				if th.Surface.A == 255 {
					t.Fatalf("%s: picture Surface is opaque", label)
				}
				base, weakest := PictureColors(hex, appearanceDark)
				if base != th.Background || weakest != th.TextMuted {
					t.Fatalf("%s: the picture is blended for %v on %v, the theme has %v on %v", label, weakest, base, th.TextMuted, th.Background)
				}
				// Half the picture is one color and half another, so neither is a
				// few points that may be off.
				for i, p := range pictureSamples {
					img := image.NewRGBA(image.Rect(0, 0, 4, 2))
					q := pictureSamples[(i+1)%len(pictureSamples)]
					for n := range 8 {
						c := p
						if n < 4 {
							c = q
						}
						img.SetRGBA(n%4, n/4, color.RGBA{c.R, c.G, c.B, 255})
					}
					op := ReadableOpacity(img, base, weakest)
					if op < 0.2 {
						t.Fatalf("%s: a picture of %v and %v all but vanishes: %v", label, p, q, op)
					}
					page := Mix(base, p, op)
					bar := th.Surface.Over(page)
					side := Alpha(tok.Sidebar, pictureSurfaceAlpha).Over(page)
					checkPair(label+" on picture", th.TextMuted, []s.Color{page, bar, side})
					checkPair(label+" on picture", th.Text, []s.Color{page, bar, side, Alpha(tok.Foreground, 0.08).Over(page)})
				}
			}
		}
	}
	// A picture that suits the color is not faded.
	img := image.NewRGBA(image.Rect(0, 0, 50, 50))
	for i := range img.Pix {
		img.Pix[i] = 240
	}
	if base, text := PictureColors("", false); ReadableOpacity(img, base, text) != 1 {
		t.Fatal("a light picture is faded on a light page")
	}
}

func TestAppThemeForBgDarkColourInLightAppearanceFlipsTextAndBars(t *testing.T) {
	th := AppThemeForBg(false, "#101828", false)
	tok, _, ok := SurfaceOf(th)
	if !ok {
		t.Fatal("expected custom surface")
	}
	if !th.Dark || !tok.Dark || th.Background.R != 0x10 || th.Background.G != 0x18 || th.Background.B != 0x28 {
		t.Fatalf("dark colour in light appearance: th.Dark=%v bg=%+v", th.Dark, th.Background)
	}
	if luminance(th.Text) <= luminance(th.Background) || wcagContrast(th.Text, th.Background) < 4.5 {
		t.Fatalf("text did not turn light on dark custom colour: fg=%+v bg=%+v", th.Text, th.Background)
	}
	// And a bright colour in dark appearance flips text dark.
	th2 := AppThemeForBg(true, "#ffffff", false)
	if th2.Dark || luminance(th2.Text) >= luminance(th2.Background) || wcagContrast(th2.Text, th2.Background) < 4.5 {
		t.Fatalf("bright custom colour in dark appearance did not flip text dark: %+v", th2)
	}
}

func TestAppBgBasePolarsAndHexCleaning(t *testing.T) {
	_, dark, custom := AppBgBase("#000000", false)
	if !dark || !custom {
		t.Fatal("black custom bg should be dark polarity and custom")
	}
	bg, dark, custom := AppBgBase("  #A1b2C3  ", true)
	if dark || !custom || bg.A != 255 {
		t.Fatalf("hex trim/alpha: bg=%+v dark=%v custom=%v", bg, dark, custom)
	}
	bg, dark, custom = AppBgBase("", true)
	if custom || !dark || bg != DarkTokens.Background {
		t.Fatalf("default dark fallback changed: %+v", bg)
	}
}
