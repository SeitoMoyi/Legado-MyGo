package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	platfonts "legado-mygo/platform/fonts"
)

const (
	readerFontDefault      = "default"
	readerFontSans         = "sans"
	readerFontMono         = "mono"
	readerFontImportPrefix = "import:"
	maxImportedFontBytes   = 128 << 20
)

var (
	errFontExtension = errors.New("unsupported font extension")
	errFontTooLarge  = errors.New("font file too large")
	errFontNotFile   = errors.New("font path is not a regular file")
	errFontInvalid   = errors.New("invalid font data")
)

type readerFont struct {
	ID         string // safe file name under UserDataDir/fonts
	Family     string // family name read from the font
	Registered string // unique MyGo family alias for this file's contents
}

func (f readerFont) Key() string {
	return readerFontImportPrefix + f.ID
}

func (f readerFont) FileName() string {
	return storedFontDisplayName(f.ID)
}

type fontState struct {
	app         *App
	list        *myui.Signal[[]readerFont]
	busy        *myui.Signal[bool]
	status      *myui.Signal[string]
	dialog      *myui.Signal[bool]
	deleteOpen  *myui.Signal[bool]
	deleteID    *myui.Signal[string]
	deleteLabel *myui.Signal[string]
	run         uint64
	loaded      bool
}

func newFontState(app *App) *fontState {
	return &fontState{
		app:         app,
		list:        myui.NewSignalFunc([]readerFont(nil), nil),
		busy:        myui.NewSignal(false),
		status:      myui.NewSignal(""),
		dialog:      myui.NewSignal(false),
		deleteOpen:  myui.NewSignal(false),
		deleteID:    myui.NewSignal(""),
		deleteLabel: myui.NewSignal(""),
	}
}

func (fs *fontState) startOnLaunch() {
	dir := fs.app.fontsDir()
	if dir == "" {
		if strings.HasPrefix(fs.app.prefs.Peek().FontChoice, readerFontImportPrefix) {
			fs.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				p.FontChoice = readerFontDefault
				return p
			})
			fs.app.Toast("所选阅读字体已丢失或损坏，已恢复默认字体", true)
		}
		return
	}
	if strings.HasPrefix(fs.app.prefs.Peek().FontChoice, readerFontImportPrefix) || fontDirHasFonts(dir) {
		fs.app.refreshFontsAsync(nil, "")
	}
}

func (fs *fontState) openDialog() {
	fs.dialog.Set(true)
	if !fs.loaded && !fs.busy.Peek() {
		fs.app.refreshFontsAsync(nil, "")
	}
}

func (fs *fontState) pickAndImport() {
	if fs.busy.Peek() {
		return
	}
	if fs.app.fontsDir() == "" {
		fs.setError("无法确定数据目录，不能导入字体")
		return
	}
	go func() { // the dialog is waited for
		paths, err := fs.app.cfg.PickFiles("选择字体文件", []string{"ttf", "otf", "ttc"})
		fs.app.post(func() {
			switch {
			case err != nil && !strings.Contains(strings.ToLower(err.Error()), "cancel"):
				fs.setError("选择字体文件失败：" + err.Error())
			case len(paths) > 0:
				fs.status.Set("")
				fs.app.refreshFontsAsync(paths, "")
			}
		})
	}()
}

func (fs *fontState) askDelete(f readerFont) {
	fs.deleteID.Set(f.ID)
	fs.deleteLabel.Set(f.Family + "（" + f.FileName() + "）")
	fs.deleteOpen.Set(true)
}

func (fs *fontState) confirmDelete() {
	id := fs.deleteID.Peek()
	if id == "" || !storedFontFileName(id) || fs.busy.Peek() {
		return
	}
	if fs.app.prefs.Peek().FontChoice == readerFontImportPrefix+id {
		fs.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
			p.FontChoice = readerFontDefault
			return p
		})
	}
	fs.app.refreshFontsAsync(nil, id)
}

func (fs *fontState) setError(msg string) {
	fs.status.Set(msg)
	fs.app.Toast(msg, true)
}

type fontScanResult struct {
	fonts         []readerFont
	imported      []readerFont
	importErrors  []string
	invalid       []string
	loadErr       error
	removeErr     error
	registeredAny bool
}

func (a *App) refreshFontsAsync(paths []string, removeID string) {
	fs := a.fonts
	if fs.busy.Peek() {
		return
	}
	dir := a.fontsDir()
	if dir == "" {
		fs.setError("无法确定数据目录，不能读取字体")
		return
	}
	fs.run++
	run := fs.run
	fs.busy.Set(true)
	if len(paths) > 0 || removeID != "" {
		fs.status.Set("")
	}
	go func() {
		res := scanAndImportFonts(dir, paths, removeID)
		a.post(func() {
			if run != fs.run {
				return
			}
			fs.busy.Set(false)
			fs.loaded = true
			fs.list.Set(res.fonts)

			var messages []string
			if res.removeErr != nil {
				messages = append(messages, "删除字体失败："+fontErrorText(res.removeErr))
			}
			messages = append(messages, res.importErrors...)
			if res.loadErr != nil {
				messages = append(messages, "读取字体目录失败："+fontErrorText(res.loadErr))
			}
			if len(res.invalid) > 0 {
				messages = append(messages, "无法解析的字体："+strings.Join(res.invalid, "、"))
			}
			fs.status.Set(strings.Join(messages, "；"))

			if res.loadErr != nil {
				a.Toast("读取字体目录失败："+fontErrorText(res.loadErr), true)
			}
			if len(res.importErrors) > 0 && !fs.dialog.Peek() {
				a.Toast(strings.Join(res.importErrors, "；"), true)
			}
			if res.removeErr != nil {
				a.Toast("删除字体失败："+fontErrorText(res.removeErr), true)
			}
			if len(res.imported) > 0 {
				names := make([]string, 0, len(res.imported))
				for _, f := range res.imported {
					names = append(names, f.Family)
				}
				a.Toast("已导入字体："+strings.Join(names, "、"), false)
			}

			current := a.prefs.Peek()
			if strings.HasPrefix(current.FontChoice, readerFontImportPrefix) {
				if _, ok := findReaderFont(res.fonts, current.FontChoice); !ok {
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
						p.FontChoice = readerFontDefault
						return p
					})
					a.Toast("所选阅读字体已丢失或损坏，已恢复默认字体", true)
				}
			}
			if res.registeredAny {
				a.fontVersion.Update(func(v int) int { return v + 1 })
			}
		})
	}()
}

func scanAndImportFonts(dir string, paths []string, removeID string) fontScanResult {
	var res fontScanResult
	if removeID != "" && storedFontFileName(removeID) {
		if err := os.Remove(filepath.Join(dir, removeID)); err != nil && !os.IsNotExist(err) {
			res.removeErr = err
		}
	}

	type pendingImport struct {
		id     string
		source string
	}
	var pending []pendingImport
	if len(paths) > 0 {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			res.importErrors = append(res.importErrors, "无法创建字体目录")
		} else {
			for _, path := range paths {
				id, _, err := importFontFile(dir, path)
				if err != nil {
					res.importErrors = append(res.importErrors, filepath.Base(path)+"："+fontErrorText(err))
					continue
				}
				pending = append(pending, pendingImport{id: id, source: filepath.Base(path)})
			}
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			res.loadErr = err
		}
		return res
	}

	importedIDs := make(map[string]bool, len(pending))
	for _, p := range pending {
		importedIDs[p.id] = true
	}
	var fonts []readerFont
	for _, entry := range entries {
		name := entry.Name()
		if !storedFontFileName(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxImportedFontBytes {
			res.invalid = append(res.invalid, storedFontDisplayName(name))
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(data) > maxImportedFontBytes {
			res.invalid = append(res.invalid, storedFontDisplayName(name))
			continue
		}
		parsed, err := platfonts.Inspect(data)
		if err != nil {
			res.invalid = append(res.invalid, storedFontDisplayName(name))
			continue
		}
		alias := importedFontFamily(data)
		if err := myui.RegisterFont(data, alias); err != nil {
			res.invalid = append(res.invalid, storedFontDisplayName(name))
			continue
		}
		font := readerFont{ID: name, Family: parsed.Family, Registered: alias}
		fonts = append(fonts, font)
		res.registeredAny = true
		if importedIDs[name] {
			res.imported = append(res.imported, font)
		}
	}
	sort.Slice(fonts, func(i, j int) bool {
		a, b := strings.ToLower(fonts[i].Family), strings.ToLower(fonts[j].Family)
		if a == b {
			return fonts[i].ID < fonts[j].ID
		}
		return a < b
	})
	sort.Strings(res.invalid)
	res.fonts = fonts

	for _, p := range pending {
		if _, ok := findReaderFont(fonts, readerFontImportPrefix+p.id); !ok {
			res.importErrors = append(res.importErrors, p.source+"：系统无法注册此字体文件")
		}
	}
	return res
}

func importFontFile(dir, source string) (string, platfonts.Info, error) {
	ext := strings.ToLower(filepath.Ext(source))
	if !validFontExtension(ext) {
		return "", platfonts.Info{}, errFontExtension
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", platfonts.Info{}, err
	}
	if !info.Mode().IsRegular() {
		return "", platfonts.Info{}, errFontNotFile
	}
	if info.Size() > maxImportedFontBytes {
		return "", platfonts.Info{}, errFontTooLarge
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return "", platfonts.Info{}, err
	}
	if len(data) > maxImportedFontBytes {
		return "", platfonts.Info{}, errFontTooLarge
	}
	parsed, err := platfonts.Inspect(data)
	if err != nil {
		return "", platfonts.Info{}, errFontInvalid
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:8]) + "-" + safeFontBase(source) + ext
	if err := writeFontFile(dir, id, data); err != nil {
		return "", platfonts.Info{}, err
	}
	return id, parsed, nil
}

func writeFontFile(dir, name string, data []byte) error {
	if !storedFontFileName(name) {
		return errFontInvalid
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".font-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o644); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		return err
	}
	ok = true
	return nil
}

func importedFontFamily(data []byte) string {
	sum := sha256.Sum256(data)
	return "LegadoImport_" + hex.EncodeToString(sum[:8])
}

func safeFontBase(source string) string {
	base := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	var b strings.Builder
	count := 0
	for _, r := range base {
		if count >= 32 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		count++
	}
	out := strings.Trim(b.String(), "._-")
	if out == "" {
		return "font"
	}
	return out
}

func validFontExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".ttf", ".otf", ".ttc":
		return true
	}
	return false
}

func storedFontFileName(name string) bool {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `\\/`) || strings.HasPrefix(name, ".") {
		return false
	}
	return validFontExtension(filepath.Ext(name))
}

func storedFontDisplayName(id string) string {
	if len(id) > 17 && id[16] == '-' {
		if _, err := hex.DecodeString(id[:16]); err == nil {
			return id[17:]
		}
	}
	return id
}

func fontErrorText(err error) string {
	switch {
	case errors.Is(err, errFontExtension):
		return "仅支持 .ttf、.otf、.ttc 字体文件"
	case errors.Is(err, errFontTooLarge):
		return "字体文件过大（最大 128 MB）"
	case errors.Is(err, errFontNotFile):
		return "不是普通文件"
	case errors.Is(err, errFontInvalid), errors.Is(err, platfonts.ErrInvalidFont):
		return "不是有效的 TTF/OTF/TTC 字体文件"
	default:
		return "读取或保存失败"
	}
}

func (a *App) fontsDir() string {
	base := a.cfg.UserDataDir
	if base == "" && a.cfg.DBPath != "" && a.cfg.DBPath != ":memory:" {
		base = filepath.Dir(a.cfg.DBPath)
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "fonts")
}

func fontDirHasFonts(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	for _, entry := range entries {
		if storedFontFileName(entry.Name()) {
			return true
		}
	}
	return false
}

func findReaderFont(list []readerFont, key string) (readerFont, bool) {
	for _, f := range list {
		if f.Key() == key {
			return f, true
		}
	}
	return readerFont{}, false
}

func (a *App) fontFamilyForChoice(choice string) string {
	switch choice {
	case readerFontSans:
		return "sans-serif"
	case readerFontMono:
		return "monospace"
	case readerFontDefault, "":
		return a.cfg.FontFamily()
	}
	if strings.HasPrefix(choice, readerFontImportPrefix) {
		if f, ok := findReaderFont(a.fonts.list.Get(), choice); ok {
			return f.Registered + ", " + a.cfg.FontFamily() // for characters it lacks
		}
	}
	return a.cfg.FontFamily()
}

func (a *App) readerFontFamily(prefs ReaderPrefs) string {
	return a.fontFamilyForChoice(prefs.FontChoice)
}

func (a *App) readerFontLabel(choice string) string {
	switch choice {
	case readerFontSans:
		return "系统黑体"
	case readerFontMono:
		return "等宽"
	case readerFontDefault, "":
		return "默认"
	}
	if strings.HasPrefix(choice, readerFontImportPrefix) {
		if f, ok := findReaderFont(a.fonts.list.Get(), choice); ok {
			return f.Family
		}
	}
	return "默认"
}

func (a *App) chooseReaderFont(key string) {
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.FontChoice = key
		return p
	})
	a.fonts.dialog.Set(false)
}

func (a *App) readerFontControls() {
	myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("字体").Style(s.Width(64), s.FontSize(13))
			myui.Button(func() string {
				return a.readerFontLabel(a.prefs.Get().FontChoice)
			}).Label("选择阅读字体").OnClick(func() {
				a.fonts.openDialog()
			}).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Justify(s.Start))
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("字重").Style(s.Width(64), s.FontSize(13))
			for _, option := range []struct {
				label  string
				value  bool
				access string
			}{
				{"普通", false, "字重:普通"},
				{"加粗", true, "字重:加粗"},
			} {
				option := option
				myui.Button(option.label).Label(option.access).OnClick(func() {
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
						p.FontBold = option.value
						return p
					})
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().FontBold == option.value {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("字间距").Style(s.Width(64), s.FontSize(13))
			myui.Button("紧").Label("减小字间距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LetterSpacing = float32(math.Round(float64(p.LetterSpacing-0.2)*10) / 10)
					return p
				})
			})
			myui.Text(func() string {
				return fmt.Sprintf("%.1f", a.prefs.Get().LetterSpacing)
			}).Style(s.Width(42), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Button("松").Label("增大字间距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LetterSpacing = float32(math.Round(float64(p.LetterSpacing+0.2)*10) / 10)
					return p
				})
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("段距").Style(s.Width(64), s.FontSize(13))
			myui.Button("小").Label("减小段距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ParaGap -= 2; return p })
			})
			myui.Text(func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().ParaGap)
			}).Style(s.Width(42), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Button("大").Label("增大段距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ParaGap += 2; return p })
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("上下边距").Style(s.Width(64), s.FontSize(13))
			myui.Button("窄").Label("减小上下边距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginY -= 4; return p })
			})
			myui.Text(func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().MarginY)
			}).Style(s.Width(42), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Button("宽").Label("增大上下边距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginY += 4; return p })
			})
		})
	})
}

func (a *App) viewReaderFontDialogs() {
	a.readerFontDialogView()
	myui.AlertDialog(
		a.fonts.deleteOpen,
		"删除字体？",
		func() string {
			return "将从设备删除“" + a.fonts.deleteLabel.Get() + "”。如果正在使用，阅读字体会恢复为默认。"
		},
		myui.AlertButton{Label: "取消"},
		myui.AlertButton{Label: "删除字体", Destructive: true, OnClick: func() {
			a.fonts.confirmDelete()
		}},
	)
}

func (a *App) readerFontDialogView() {
	keyboardDialog(a.fonts.dialog, func(panel myui.Element) {
		panel.Label("阅读字体").Style(s.Width(500), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("阅读字体").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return "当前：" + a.readerFontLabel(a.prefs.Get().FontChoice)
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

		a.fontChoiceButton(readerFontDefault, "默认", a.cfg.FontFamily())
		a.fontChoiceButton(readerFontSans, "系统黑体", "sans-serif")
		a.fontChoiceButton(readerFontMono, "等宽", "monospace")

		myui.Divider()
		myui.Text("导入的字体").Style(s.FontSize(13), s.FontWeight(s.Semibold))
		myui.Show(func() bool { return !a.fonts.busy.Get() && len(a.fonts.list.Get()) == 0 }, func() {
			myui.Text("还没有导入字体").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.List(a.fonts.list, func(f readerFont) string {
			return f.ID
		}, func(f readerFont, _ myui.ListRow) {
			font := f
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(4, 0)).Children(func() {
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					myui.Button(func() string {
						if a.prefs.Get().FontChoice == font.Key() {
							return font.Family + "（使用中）"
						}
						return font.Family
					}).Label("选择字体:"+font.Key()).OnClick(func() {
						a.chooseReaderFont(font.Key())
					}).Style(
						s.Width(s.Fill),
						s.Font(font.Registered),
						s.SingleLine(true),
						s.Justify(s.Start),
						s.Dynamic(func() s.Attr {
							if a.prefs.Get().FontChoice == font.Key() {
								return selectedButtonStyle()
							}
							return s.Of()
						}),
					)
					myui.Text(font.FileName()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
				myui.Button("删除").Label("删除字体:" + font.ID).Disabled(a.fonts.busy).OnClick(func() {
					a.fonts.askDelete(font)
				})
			})
		}).Style(s.Width(s.Fill), s.MaxHeight(300))

		myui.Show(a.fonts.busy, func() {
			myui.Text("正在载入字体...").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return a.fonts.status.Get() != "" }, func() {
			myui.Text(a.fonts.status).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			myui.Button(func() string {
				if a.fonts.busy.Get() {
					return "正在导入..."
				}
				return "导入字体"
			}).Label("导入字体").Disabled(a.fonts.busy).OnClick(func() {
				a.fonts.pickAndImport()
			})
			myui.Button("完成").Label("关闭字体设置").OnClick(func() {
				a.fonts.dialog.Set(false)
			})
		})
	})
}

func (a *App) fontChoiceButton(key, label, preview string) {
	myui.Button(func() string {
		if a.prefs.Get().FontChoice == key {
			return label + "（使用中）"
		}
		return label
	}).Label("选择字体:"+key).OnClick(func() {
		a.chooseReaderFont(key)
	}).Style(
		s.Width(s.Fill),
		s.Font(preview),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			if a.prefs.Get().FontChoice == key {
				return selectedButtonStyle()
			}
			return s.Of()
		}),
	)
}

// readerFontChips is the compact horizontal font picker in the reader appearance panel.
func (a *App) readerFontChips() {
	chipStyle := func(selected bool, family string) s.Attr {
		base := s.Of(
			s.MinHeight(30), s.Padding(4, 10), s.Radius(14), s.FontSize(12),
			s.NoShrink(true), s.SingleLine(true),
		)
		if family != "" {
			base = s.Of(base, s.Font(family))
		}
		if selected {
			return s.Of(base, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
		}
		return s.Of(base, s.Background(s.Palette.Background), s.TextColor(s.Palette.Text), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	}
	choice := func(key, label, family string) myui.Element {
		return myui.Button(label).Label("选择字体:" + key).OnClick(func() {
			a.chooseReaderFont(key)
		}).Style(s.Dynamic(func() s.Attr {
			return chipStyle(a.prefs.Get().FontChoice == key || (key == readerFontDefault && a.prefs.Get().FontChoice == ""), family)
		}))
	}
	myui.ScrollView().Label("阅读字体列表").Style(
		s.Width(s.Fill), s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MaxHeight(36),
	).Children(func() {
		myui.Row().Style(s.Wrap(false), s.NoWrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			choice(readerFontDefault, "默认", a.cfg.FontFamily())
			choice(readerFontSans, "系统黑体", "sans-serif")
			choice(readerFontMono, "等宽", "monospace")
			myui.Show(func() bool { return a.fonts != nil }, func() {
				myui.For(a.fonts.list, func(f readerFont) string { return f.ID }, func(f readerFont) {
					font := f
					myui.Button(func() string {
						if a.prefs.Get().FontChoice == font.Key() {
							return font.Family + " ·"
						}
						return font.Family
					}).Label("选择字体:" + font.Key()).OnClick(func() {
						a.chooseReaderFont(font.Key())
					}).Style(s.Dynamic(func() s.Attr {
						return chipStyle(a.prefs.Get().FontChoice == font.Key(), font.Registered)
					}))
				})
			})
			myui.Button(func() string {
				if a.fonts != nil && a.fonts.busy.Get() {
					return "正在导入..."
				}
				return "导入字体"
			}).Label("导入字体").Disabled(func() bool {
				return a.fonts != nil && a.fonts.busy.Get()
			}).OnClick(func() {
				if a.fonts != nil {
					a.fonts.pickAndImport()
				}
			}).Style(s.Of(chipStyle(false, ""), s.NoShrink(true)))
			myui.Button("管理").Label("选择阅读字体").OnClick(func() {
				if a.fonts != nil {
					a.fonts.openDialog()
				}
			}).Style(s.Of(chipStyle(false, ""), s.NoShrink(true)))
		})
	})
	myui.Show(func() bool { return a.fonts != nil && a.fonts.status.Get() != "" }, func() {
		myui.Text(func() string { return a.fonts.status.Get() }).Style(
			s.FontSize(11), s.TextColor(s.Palette.Danger), s.MaxLines(2),
		)
	})
}
