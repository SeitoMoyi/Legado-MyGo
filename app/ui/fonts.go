package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/locales"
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
	targetApp   *myui.Signal[bool]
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
		targetApp:   myui.NewSignal(false),
		deleteOpen:  myui.NewSignal(false),
		deleteID:    myui.NewSignal(""),
		deleteLabel: myui.NewSignal(""),
	}
}

func (fs *fontState) startOnLaunch() {
	p := fs.app.prefs.Peek()
	readerImport := strings.HasPrefix(p.FontChoice, readerFontImportPrefix)
	appImport := strings.HasPrefix(p.AppFontChoice, readerFontImportPrefix)
	dir := fs.app.fontsDir()
	if dir == "" {
		if readerImport || appImport {
			fs.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
				if strings.HasPrefix(p.FontChoice, readerFontImportPrefix) {
					p.FontChoice = readerFontDefault
				}
				if strings.HasPrefix(p.AppFontChoice, readerFontImportPrefix) {
					p.AppFontChoice = ""
				}
				return p
			})
			if readerImport {
				fs.app.Toast(locales.FontMissingFallback(), true)
			}
			if appImport {
				fs.app.Toast(locales.AppFontMissingFallback(), true)
			}
		}
		return
	}
	if readerImport || appImport || fontDirHasFonts(dir) {
		fs.app.refreshFontsAsync(nil, "")
	}
}

func (fs *fontState) openDialog() {
	fs.targetApp.Set(false)
	fs.openDialogView()
}

func (fs *fontState) openAppDialog() {
	fs.targetApp.Set(true)
	fs.openDialogView()
}

func (fs *fontState) openDialogView() {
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
		fs.setError(locales.FontNoDataDirImport())
		return
	}
	go func() { // the dialog is waited for
		paths, err := fs.app.cfg.PickFiles(locales.FontPickTitle(), []string{"ttf", "otf", "ttc"})
		fs.app.post(func() {
			switch {
			case err != nil && !isPickerCancel(err):
				fs.setError(locales.FontPickFailed(formatError(err)))
			case len(paths) > 0:
				fs.status.Set("")
				fs.app.refreshFontsAsync(paths, "")
			}
		})
	}()
}

func (fs *fontState) askDelete(f readerFont) {
	fs.deleteID.Set(f.ID)
	fs.deleteLabel.Set(locales.FontDisplayWithFile(f.Family, f.FileName()))
	fs.deleteOpen.Set(true)
}

func (fs *fontState) confirmDelete() {
	id := fs.deleteID.Peek()
	if id == "" || !storedFontFileName(id) || fs.busy.Peek() {
		return
	}
	key := readerFontImportPrefix + id
	prefs := fs.app.prefs.Peek()
	if prefs.FontChoice == key || prefs.AppFontChoice == key {
		fs.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
			if p.FontChoice == key {
				p.FontChoice = readerFontDefault
			}
			if p.AppFontChoice == key {
				p.AppFontChoice = ""
			}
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
		fs.setError(locales.FontNoDataDirRead())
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
				messages = append(messages, locales.FontDeleteFailed(fontErrorText(res.removeErr)))
			}
			messages = append(messages, res.importErrors...)
			if res.loadErr != nil {
				messages = append(messages, locales.FontReadDirFailed(fontErrorText(res.loadErr)))
			}
			if len(res.invalid) > 0 {
				messages = append(messages, locales.FontInvalidList(strings.Join(res.invalid, locales.FontNameSeparator())))
			}
			fs.status.Set(strings.Join(messages, locales.FontListSeparator()))

			if res.loadErr != nil {
				a.Toast(locales.FontReadDirFailed(fontErrorText(res.loadErr)), true)
			}
			if len(res.importErrors) > 0 && !fs.dialog.Peek() {
				a.Toast(strings.Join(res.importErrors, locales.FontListSeparator()), true)
			}
			if res.removeErr != nil {
				a.Toast(locales.FontDeleteFailed(fontErrorText(res.removeErr)), true)
			}
			if len(res.imported) > 0 {
				names := make([]string, 0, len(res.imported))
				for _, f := range res.imported {
					names = append(names, f.Family)
				}
				a.Toast(locales.FontImported(strings.Join(names, locales.FontNameSeparator())), false)
			}

			current := a.prefs.Peek()
			_, readerFound := findReaderFont(res.fonts, current.FontChoice)
			_, appFound := findReaderFont(res.fonts, current.AppFontChoice)
			readerMissing := strings.HasPrefix(current.FontChoice, readerFontImportPrefix) && !readerFound
			appMissing := strings.HasPrefix(current.AppFontChoice, readerFontImportPrefix) && !appFound
			if readerMissing || appMissing {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					if readerMissing {
						p.FontChoice = readerFontDefault
					}
					if appMissing {
						p.AppFontChoice = ""
					}
					return p
				})
				if readerMissing {
					a.Toast(locales.FontMissingFallback(), true)
				}
				if appMissing {
					a.Toast(locales.AppFontMissingFallback(), true)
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
			res.importErrors = append(res.importErrors, locales.FontCreateDirFailed())
		} else {
			for _, path := range paths {
				id, _, err := importFontFile(dir, path)
				if err != nil {
					res.importErrors = append(res.importErrors, locales.FontFileError(filepath.Base(path), fontErrorText(err)))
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
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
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
		if err := platfonts.RegisterFile(path, data, alias); err != nil {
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
			res.importErrors = append(res.importErrors, locales.FontRegisterFailed(p.source))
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
		return locales.FontErrorUnsupportedExt()
	case errors.Is(err, errFontTooLarge):
		return locales.FontErrorTooLarge()
	case errors.Is(err, errFontNotFile):
		return locales.FontErrorNotFile()
	case errors.Is(err, errFontInvalid), errors.Is(err, platfonts.ErrInvalidFont):
		return locales.FontErrorInvalid()
	default:
		return locales.FontErrorReadWrite()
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

func (a *App) appFontFamily(choice string) string {
	return appFontFamilyIn(a.fonts.list.Peek(), choice)
}

// appFontFamilyIn resolves the interface font. system-ui falls back to the
// desktop's interface font on Linux (and system sans on Android), never the
// reader's serif chain. "" leaves Theme.Font at MyGo's system default.
func appFontFamilyIn(list []readerFont, choice string) string {
	switch choice {
	case readerFontSans:
		return "sans-serif"
	case readerFontMono:
		return "monospace"
	case readerFontDefault, "":
		return ""
	}
	if strings.HasPrefix(choice, readerFontImportPrefix) {
		if f, ok := findReaderFont(list, choice); ok {
			return f.Registered + ", system-ui"
		}
	}
	return ""
}

// readerHeaderFont is the font of the chapter title above a page: the chosen
// interface font, or the default book font.
func (a *App) readerHeaderFont(prefs ReaderPrefs) string {
	if family := a.appFontFamily(prefs.AppFontChoice); family != "" {
		return family
	}
	return a.cfg.FontFamily()
}

func (a *App) appFontLabel(choice string) string {
	switch choice {
	case readerFontSans:
		return locales.FontSystemSans()
	case readerFontMono:
		return locales.FontMono()
	case readerFontDefault, "":
		return locales.FontDefault()
	}
	if strings.HasPrefix(choice, readerFontImportPrefix) {
		if f, ok := findReaderFont(a.fonts.list.Get(), choice); ok {
			return f.Family
		}
	}
	return locales.FontDefault()
}

func (a *App) readerFontLabel(choice string) string {
	switch choice {
	case readerFontSans:
		return locales.FontSystemSans()
	case readerFontMono:
		return locales.FontMono()
	case readerFontDefault, "":
		return locales.FontDefault()
	}
	if strings.HasPrefix(choice, readerFontImportPrefix) {
		if f, ok := findReaderFont(a.fonts.list.Get(), choice); ok {
			return f.Family
		}
	}
	return locales.FontDefault()
}

func (a *App) chooseReaderFont(key string) {
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		p.FontChoice = key
		return p
	})
	a.fonts.dialog.Set(false)
}

func (a *App) dialogFontChoiceGet() string {
	p := a.prefs.Get()
	if a.fonts.targetApp.Get() {
		return p.AppFontChoice
	}
	return p.FontChoice
}

func (a *App) dialogFontSelected(key string) bool {
	choice := a.dialogFontChoiceGet()
	if a.fonts.targetApp.Get() && choice == "" {
		choice = readerFontDefault
	}
	return choice == key
}

func (a *App) chooseDialogFont(key string) {
	if a.fonts.targetApp.Peek() {
		if key == readerFontDefault {
			key = ""
		}
		a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
			p.AppFontChoice = key
			return p
		})
		a.fonts.dialog.Set(false)
		return
	}
	a.chooseReaderFont(key)
}

func (a *App) viewReaderFontDialogs() {
	a.readerFontDialogView()
	myui.AlertDialog(
		a.fonts.deleteOpen,
		locales.FontDeleteConfirmTitle(),
		func() string {
			key := readerFontImportPrefix + a.fonts.deleteID.Get()
			p := a.prefs.Get()
			readerUsed := p.FontChoice == key
			appUsed := p.AppFontChoice == key
			effect := locales.FontDeleteEffectNone()
			switch {
			case readerUsed && appUsed:
				effect = locales.FontDeleteEffectBoth()
			case readerUsed:
				effect = locales.FontDeleteEffectReader()
			case appUsed:
				effect = locales.FontDeleteEffectApp()
			}
			return locales.FontDeleteConfirmBody(a.fonts.deleteLabel.Get(), effect)
		},
		myui.AlertButton{Label: locales.KitCancel()},
		myui.AlertButton{Label: locales.FontDeleteConfirmDelete(), Destructive: true, OnClick: func() {
			a.fonts.confirmDelete()
		}},
	)
}

func (a *App) readerFontDialogView() {
	keyboardDialog(a.fonts.dialog, func(panel myui.Element) {
		title := func() string {
			if a.fonts.targetApp.Get() {
				return locales.AppFontTitle()
			}
			return locales.FontReaderFontTitle()
		}
		panel.Label(title).Style(s.Width(500), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			choice := a.dialogFontChoiceGet()
			if a.fonts.targetApp.Get() {
				return locales.FontCurrent(a.appFontLabel(choice))
			}
			return locales.FontCurrent(a.readerFontLabel(choice))
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

		myui.Dynamic(func() {
			preview := a.cfg.FontFamily()
			if a.fonts.targetApp.Get() {
				preview = "system-ui"
			}
			a.fontChoiceButton(readerFontDefault, locales.FontDefault(), preview)
		})
		myui.Show(func() bool { return !a.fonts.targetApp.Get() }, func() {
			a.fontChoiceButton(readerFontSans, locales.FontSystemSans(), "sans-serif")
			a.fontChoiceButton(readerFontMono, locales.FontMono(), "monospace")
		})

		myui.Divider()
		myui.Text(locales.FontImportedSection()).Style(s.FontSize(13), s.FontWeight(s.Semibold))
		myui.Show(func() bool { return !a.fonts.busy.Get() && len(a.fonts.list.Get()) == 0 }, func() {
			myui.Text(locales.FontNoImported()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.List(a.fonts.list, func(f readerFont) string {
			return f.ID
		}, func(f readerFont, _ myui.ListRow) {
			font := f
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(4, 0)).Children(func() {
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					// The text of myui.Button(label) never shrinks, so a long name
					// needs its own text to end in "…".
					kit.PlainButton("").Children(func() {
						myui.Text(func() string {
							if a.dialogFontSelected(font.Key()) {
								return locales.FontInUseSuffix(font.Family)
							}
							return font.Family
						}).Style(s.SingleLine(true))
					}).Label(locales.FontSelectLabel(font.Key())).OnClick(func() {
						a.chooseDialogFont(font.Key())
					}).Style(
						s.Width(s.Fill),
						s.Font(font.Registered),
						s.Justify(s.Start),
						s.Dynamic(func() s.Attr {
							if a.dialogFontSelected(font.Key()) {
								return selectedButtonStyle()
							}
							return s.Of()
						}),
					)
					myui.Text(font.FileName()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
				kit.PlainButton(locales.ActionDelete()).Label(locales.FontDeleteLabelWithID(font.ID)).Disabled(a.fonts.busy).OnClick(func() {
					a.fonts.askDelete(font)
				})
			})
		}).Style(s.Width(s.Fill), s.MaxHeight(300))

		myui.Show(a.fonts.busy, func() {
			myui.Text(locales.FontLoading()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return a.fonts.status.Get() != "" }, func() {
			myui.Text(a.fonts.status).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			kit.PlainButton(func() string {
				if a.fonts.busy.Get() {
					return locales.FontImporting()
				}
				return locales.FontImportButton()
			}).Label(locales.FontImportButton()).Disabled(a.fonts.busy).OnClick(func() {
				a.fonts.pickAndImport()
			})
			kit.PlainButton(locales.FontDone()).Label(locales.FontCloseLabel()).OnClick(func() {
				a.fonts.dialog.Set(false)
			})
		})
	})
}

func (a *App) fontChoiceButton(key, label, preview string) {
	kit.PlainButton(func() string {
		if a.dialogFontSelected(key) {
			return locales.FontInUseSuffix(label)
		}
		return label
	}).Label(locales.FontSelectLabel(key)).OnClick(func() {
		a.chooseDialogFont(key)
	}).Style(
		s.Width(s.Fill),
		s.Font(preview),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			if a.dialogFontSelected(key) {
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
			s.MinHeight(kit.ControlHeight), s.Padding(4, 14), s.Radius(kit.RadiusPill), s.FontSize(13), s.BorderWidth(0),
			s.NoShrink(true), s.SingleLine(true),
		)
		if family != "" {
			base = s.Of(base, s.Font(family))
		}
		if selected {
			return s.Of(base, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
		}
		return s.Of(base, s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))
	}
	choice := func(key, label, family string) myui.Element {
		return kit.PlainButton(label).Label(locales.FontSelectLabel(key)).OnClick(func() {
			a.chooseReaderFont(key)
		}).Style(s.Dynamic(func() s.Attr {
			return chipStyle(a.prefs.Get().FontChoice == key || (key == readerFontDefault && a.prefs.Get().FontChoice == ""), family)
		}))
	}
	myui.ScrollView().Label(locales.FontListLabel()).Style(
		s.Width(s.Fill), s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MaxHeight(kit.ControlHeight),
	).Children(func() {
		myui.Row().Style(s.Wrap(false), s.NoWrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			choice(readerFontDefault, locales.FontDefault(), a.cfg.FontFamily())
			choice(readerFontSans, locales.FontSystemSans(), "sans-serif")
			choice(readerFontMono, locales.FontMono(), "monospace")
			myui.Show(func() bool { return a.fonts != nil }, func() {
				myui.For(a.fonts.list, func(f readerFont) string { return f.ID }, func(f readerFont) {
					font := f
					kit.PlainButton(func() string {
						if a.prefs.Get().FontChoice == font.Key() {
							return font.Family + " ·"
						}
						return font.Family
					}).Label(locales.FontSelectLabel(font.Key())).OnClick(func() {
						a.chooseReaderFont(font.Key())
					}).Style(s.Dynamic(func() s.Attr {
						return chipStyle(a.prefs.Get().FontChoice == font.Key(), font.Registered)
					}))
				})
			})
			kit.PlainButton(func() string {
				if a.fonts != nil && a.fonts.busy.Get() {
					return locales.FontImporting()
				}
				return locales.FontImportButton()
			}).Label(locales.FontImportButton()).Disabled(func() bool {
				return a.fonts != nil && a.fonts.busy.Get()
			}).OnClick(func() {
				if a.fonts != nil {
					a.fonts.pickAndImport()
				}
			}).Style(s.Of(chipStyle(false, ""), s.NoShrink(true)))
			kit.PlainButton(locales.FontManage()).Label(locales.FontChooseReaderFont()).OnClick(func() {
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
