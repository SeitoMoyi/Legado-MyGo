package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const (
	bgImportMaxSide  = 1920
	bgDisplayMaxSide = 1440
	bgMaxFileBytes   = 64 << 20
	bgMaxPixels      = 64_000_000
)

// cleanBgImageName keeps only a plain file name inside the managed bg folder.
func cleanBgImageName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 || name == "." || name == ".." {
		return ""
	}
	if strings.ContainsAny(name, `/\`) || filepath.Base(name) != name {
		return ""
	}
	return name
}

func bgThemeKey(themeID string) string {
	switch themeID {
	case "day", "green", "night", customDayThemeID, customNightThemeID:
		return themeID
	default:
		return "paper"
	}
}

func (p ReaderPrefs) BgImageFor(themeID string) (string, int) {
	p = p.clamped()
	switch bgThemeKey(themeID) {
	case "day":
		return p.BgImageDay, p.BgAlphaDay
	case "green":
		return p.BgImageGreen, p.BgAlphaGreen
	case "night":
		return p.BgImageNight, p.BgAlphaNight
	case customDayThemeID:
		return p.BgImageCustom, p.BgAlphaCustom
	case customNightThemeID:
		return p.BgImageCustomNight, p.BgAlphaCustomNight
	default:
		return p.BgImagePaper, p.BgAlphaPaper
	}
}

func (p *ReaderPrefs) setBgImageFor(themeID, file string, alpha int) {
	file = cleanBgImageName(file)
	alpha = model.Clamp(alpha, 0, 100)
	switch bgThemeKey(themeID) {
	case "day":
		p.BgImageDay, p.BgAlphaDay = file, alpha
	case "green":
		p.BgImageGreen, p.BgAlphaGreen = file, alpha
	case "night":
		p.BgImageNight, p.BgAlphaNight = file, alpha
	case customDayThemeID:
		p.BgImageCustom, p.BgAlphaCustom = file, alpha
	case customNightThemeID:
		p.BgImageCustomNight, p.BgAlphaCustomNight = file, alpha
	default:
		p.BgImagePaper, p.BgAlphaPaper = file, alpha
	}
}

func (a *App) managedBgDir() string {
	base := strings.TrimSpace(a.cfg.UserDataDir)
	if base == "" && a.cfg.DBPath != "" && a.cfg.DBPath != ":memory:" {
		base = filepath.Join(filepath.Dir(a.cfg.DBPath), "user-data")
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "bg")
}

// importReaderBg validates an image picked by the user, scales it down, stores
// it as PNG in dir under its content hash and returns the plain file name.
func importReaderBg(srcPath, dir string) (string, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, bgMaxFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > bgMaxFileBytes {
		return "", errors.New(locales.RlBgTooLarge())
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > bgMaxPixels {
		return "", errors.New(locales.RlBgTooLarge())
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := min(1, float64(bgImportMaxSide)/float64(max(w, h)))
	tw := max(int(float64(w)*scale+0.5), 1)
	th := max(int(float64(h)*scale+0.5), 1)
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	if tw != w || th != h {
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	} else {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	name := hex.EncodeToString(sum[:]) + ".png"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".bg-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		return "", err
	}
	ok = true
	return name, nil
}

type bgBitmapKey struct {
	file    string
	alpha   int
	w, h    int
	r, g, b uint8
	text    s.Color // weakest text that must stay readable; none when see-through
}

// readerBgCache keeps one blended background bitmap at a time so memory stays
// bounded. Decoding and blending run off the UI thread.
type readerBgCache struct {
	app *App
	ver *myui.Signal[int]

	mu      sync.Mutex
	gen     uint64
	bm      *myui.Bitmap
	key     bgBitmapKey
	ready   bool
	loading bgBitmapKey
}

func newReaderBgCache(app *App) *readerBgCache {
	return &readerBgCache{
		app: app,
		ver: myui.NewSignal(0),
	}
}

func (c *readerBgCache) Reset() {
	c.mu.Lock()
	c.gen++
	c.bm = nil
	c.key = bgBitmapKey{}
	c.ready = false
	c.loading = bgBitmapKey{}
	c.mu.Unlock()
	c.ver.Update(func(v int) int { return v + 1 })
}

func quantizeBgDim(v float32) int {
	n := int(v/32+0.5) * 32
	if n < 32 {
		n = 32
	}
	return min(n, bgDisplayMaxSide)
}

// bitmap returns the cached bitmap for the current key, kicking off a decode
// when needed. It never touches signals, so it is safe to call from Draw.
func (c *readerBgCache) bitmap(file string, alpha int, w, h float32, rt ReaderTheme) *myui.Bitmap {
	return c.bitmapWithColor(file, alpha, w, h, rt.BG, s.Color{})
}

// bitmapWithColor blends file over bg. A failed decode is cached as nil for
// that key so a broken file falls back to the colour without decoding per frame.
func (c *readerBgCache) bitmapWithColor(file string, alpha int, w, h float32, bg, text s.Color) *myui.Bitmap {
	file = cleanBgImageName(file)
	if file == "" || alpha <= 0 {
		return nil
	}
	alpha = model.Clamp(alpha, 0, 100)
	tw, th := quantizeBgDim(w), quantizeBgDim(h)
	key := bgBitmapKey{file: file, alpha: alpha, w: tw, h: th, r: bg.R, g: bg.G, b: bg.B, text: text}

	dir := c.app.managedBgDir()
	c.mu.Lock()
	if c.ready && c.key == key {
		bm := c.bm
		c.mu.Unlock()
		return bm
	}
	// Until the new blend is ready, show the last one of the same picture.
	var prev *myui.Bitmap
	if c.key.file == file {
		prev = c.bm
	}
	// One blend at a time while a color or the opacity moves: when it is done
	// the page draws again and asks for the newest.
	if c.loading.file == file {
		c.mu.Unlock()
		return prev
	}
	if dir == "" {
		c.bm = nil
		c.key = key
		c.ready = true
		c.loading = bgBitmapKey{}
		c.mu.Unlock()
		return nil
	}
	c.gen++
	g := c.gen
	c.loading = key
	c.mu.Unlock()

	go func() {
		bm := renderBgBitmap(filepath.Join(dir, file), key)
		c.app.post(func() {
			c.mu.Lock()
			if g != c.gen {
				if c.loading == key {
					c.loading = bgBitmapKey{}
				}
				c.mu.Unlock()
				return
			}
			c.bm = bm
			c.key = key
			c.ready = true
			c.loading = bgBitmapKey{}
			c.mu.Unlock()
			c.ver.Update(func(v int) int { return v + 1 })
		})
	}()
	return prev
}

func renderBgBitmap(path string, key bgBitmapKey) *myui.Bitmap {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, bgMaxFileBytes+1))
	if err != nil || len(data) > bgMaxFileBytes {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	sw, sh := float64(b.Dx()), float64(b.Dy())
	// Cover crop centered on the source, then scale to key.w x key.h.
	aspect := float64(key.w) / float64(key.h)
	cw, ch := sw, sw/aspect
	if ch > sh {
		ch = sh
		cw = sh * aspect
	}
	sr := image.Rect(
		b.Min.X+int((sw-cw)/2), b.Min.Y+int((sh-ch)/2),
		b.Min.X+int((sw-cw)/2+cw), b.Min.Y+int((sh-ch)/2+ch),
	)
	scaled := image.NewRGBA(image.Rect(0, 0, key.w, key.h))
	xdraw.ApproxBiLinear.Scale(scaled, scaled.Bounds(), src, sr, draw.Src, nil)

	out := image.NewRGBA(image.Rect(0, 0, key.w, key.h))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.RGBA{R: key.r, G: key.g, B: key.b, A: 255}), image.Point{}, draw.Src)
	// Blend the picture over the theme colour at Android's bgAlpha opacity.
	alpha := float32(model.Clamp(key.alpha, 0, 100)) / 100
	if key.text.A != 0 {
		alpha *= kit.ReadableOpacity(scaled, s.RGB(key.r, key.g, key.b), key.text)
	}
	mask := image.NewUniform(color.Alpha{A: uint8(alpha * 255)})
	draw.DrawMask(out, out.Bounds(), scaled, image.Point{}, mask, image.Point{}, draw.Over)
	return myui.NewBitmap(out)
}

// readerBackground draws the page's picture behind the text and the bars, out to
// the edges of the window: under the status bar and beside a camera too.
func (a *App) readerBackground() {
	c := myui.Current()
	rs := a.reader
	var canvas myui.Element
	myui.Effect(func() {
		a.prefs.Get()
		a.systemDark.Get()
		rs.bg.ver.Get()
		canvas.Repaint()
	})
	myui.Box().Ref(&canvas).Style(
		s.Position(s.Absolute),
		s.Dynamic(func() s.Attr {
			in := c.SafeArea().Get()
			return s.Of(s.Top(-in.Top), s.Bottom(-in.Bottom), s.Left(-in.Left), s.Right(-in.Right))
		}),
	).Draw(func(p *myui.Painter, r myui.Rect) {
		rs.drawBgImage(p, r, a.prefs.Peek().EffectiveReaderTheme(a.systemDark.Peek()))
	})
}

func (rs *readerState) drawBgImage(p *myui.Painter, r myui.Rect, rt ReaderTheme) {
	if rs == nil || rs.bg == nil {
		return
	}
	prefs := rs.app.prefs.Peek()
	file, alpha := prefs.BgImageFor(rt.ID)
	if file == "" || alpha <= 0 {
		return
	}
	bm := rs.bg.bitmap(file, alpha, r.W, r.H, rt)
	if bm == nil {
		return
	}
	p.Image(bm, r, myui.Cover)
}

func (a *App) pickReaderBg(themeID string) {
	dir := a.managedBgDir()
	if dir == "" || a.cfg.PickFiles == nil {
		return
	}
	if a.reader != nil && a.reader.bgPicking.Peek() {
		return
	}
	a.reader.bgPicking.Set(true)
	go func() {
		paths, err := a.cfg.PickFiles(locales.RlBgPickTitle(), []string{"png", "jpg", "jpeg", "webp", "gif"})
		if err != nil || len(paths) == 0 {
			a.post(func() {
				a.reader.bgPicking.Set(false)
				if err != nil && !isPickerCancel(err) {
					a.Toast(locales.RlBgImportFailed(formatError(err)), true)
				}
			})
			return
		}
		name, impErr := importReaderBg(paths[0], dir)
		a.post(func() {
			a.reader.bgPicking.Set(false)
			if impErr != nil {
				a.Toast(locales.RlBgImportFailed(formatError(impErr)), true)
				return
			}
			a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				_, curAlpha := p.BgImageFor(themeID)
				p.setBgImageFor(themeID, name, curAlpha)
				return p
			})
			a.reader.bg.Reset()
			a.removeUnusedReaderBg()
		})
	}()
}

// removeUnusedReaderBg deletes imported pictures that no color set uses. A
// picture being imported is in the folder before a color set names it.
func (a *App) removeUnusedReaderBg() {
	dir := a.managedBgDir()
	if dir == "" {
		return
	}
	if a.reader != nil && a.reader.bgPicking.Peek() {
		return
	}
	if a.appBg != nil && a.appBg.picking.Peek() {
		return
	}
	p := a.prefs.Peek()
	used := []string{p.BgImagePaper, p.BgImageDay, p.BgImageGreen, p.BgImageNight, p.BgImageCustom, p.BgImageCustomNight, p.AppBgImageLight, p.AppBgImageDark}
	old, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	for _, path := range old {
		if !slices.Contains(used, filepath.Base(path)) {
			_ = os.Remove(path)
		}
	}
}

func (a *App) readerBgControls() myui.Element {
	rs := a.reader
	col := myui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(4, 0))
	col.Children(func() {
		myui.Text(locales.RlBgLabel()).Style(
			s.FontSize(13), s.Dynamic(func() s.Attr { return s.TextColor(readerThemeGet(a).FG) }),
		)
		row := myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center))
		row.Children(func() {
			kit.PlainButton(locales.RlBgChoose()).Label(locales.RlBgChoose()).OnClick(func() {
				rs.noteReaderInput()
				a.pickReaderBg(readerThemeGet(a).ID)
			}).Disabled(func() bool { return rs.bgPicking.Get() })
			myui.Show(func() bool {
				file, _ := a.prefs.Get().BgImageFor(readerThemeGet(a).ID)
				return file != ""
			}, func() {
				kit.PlainButton(locales.RlBgClear()).Label(locales.RlBgClear()).OnClick(func() {
					rs.noteReaderInput()
					rt := readerThemeGet(a)
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
						_, alpha := p.BgImageFor(rt.ID)
						p.setBgImageFor(rt.ID, "", alpha)
						return p
					})
					rs.bg.Reset()
					a.removeUnusedReaderBg()
				})
			})
		})
		// A stepper grows along its parent, so it needs a row to keep its height.
		myui.Row().Style(s.Width(s.Fill)).Children(func() {
			a.readerStep(locales.RlBgAlphaLabel(), locales.RlBgAlphaDec(), locales.RlBgAlphaInc(), "%.0f%%",
				func(p ReaderPrefs) float32 {
					_, alpha := p.BgImageFor(readerThemeGet(a).ID)
					return float32(alpha)
				},
				func(p *ReaderPrefs, dir float32) {
					rtID := readerThemeGet(a).ID
					file, alpha := p.BgImageFor(rtID)
					p.setBgImageFor(rtID, file, alpha+int(dir)*5)
				},
			)
		})
	})
	return col
}
