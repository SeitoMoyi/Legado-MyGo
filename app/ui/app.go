// Package ui implements the responsive MyGo native UI for Legado (Linux desktop & Android).
package ui

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/backup"
	"legado-mygo/core/download"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	corenet "legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/core/update"
	"legado-mygo/locales"
)

// Tab identifies a top-level section of the app.
type Tab int

const (
	TabShelf Tab = iota
	TabExplore
	TabSearch
	TabSources
	TabSettings
)

// sidebarWidth is the navigation's, which windows at least 720 wide show.
const sidebarWidth = 204

// Screen identifies the currently displayed screen.
type Screen int

const (
	ScreenMain Screen = iota
	ScreenDetail
	ScreenReader
	ScreenWebLogin
	ScreenQRScan
	ScreenReadRecords
	ScreenSourceDebug
	ScreenCache
	ScreenBackup
	ScreenRemoteBooks
	ScreenSourceEdit
)

// Config wires engine, storage, and platform callbacks into the UI.
type Config struct {
	Store       *store.Store
	Engine      *source.Engine
	DBPath      string
	UserDataDir string
	PickFiles   func(title string, exts []string) ([]string, error)
	Clipboard   func(text string)
	// SaveFile asks where to put a new file and returns "" when canceled.
	SaveFile func(name string, data []byte) (string, error)
	// SaveFilePath asks where to put the file at srcPath and returns ""
	// when canceled. It streams from disk instead of loading into memory.
	SaveFilePath func(name string, srcPath string) (string, error)
	// OpenFile opens a file in an external application. It is not called on the UI thread.
	OpenFile func(path string) error
	// SetThemeSource asks the platform to follow the saved theme mode.
	SetThemeSource func(mode string)
	// SystemDark reports whether the platform currently prefers dark mode.
	SystemDark func() bool
	// ChosenLocale reports the user's explicit language tag ("zh-Hans", "en"),
	// or "" when following the system language.
	ChosenLocale func() string
	// SetLocale changes and persists the app language ("" to follow system).
	SetLocale   func(tag string)
	SplitDash   bool
	FontFamily  func() string
	SecretsNote func() string
	// OpenLoginPage shows a web page for logging in. It is not called on the
	// UI thread, and nil turns web logins off.
	OpenLoginPage func(context.Context, *source.WebLogin, LoginPageEvents) (LoginPage, error)
	// OpenBrowserPage shows a source verification page. It is not called on
	// the UI thread, and nil turns source verification pages off.
	OpenBrowserPage func(context.Context, BrowserPageOptions, LoginPageEvents) (BrowserPage, error)
	// OpenURL shows an address in the system's browser.
	OpenURL func(url string) error
	// Updates is where to look for newer versions; nil turns that off.
	Updates *update.Source
	// CanScanCamera reports whether live QR scanning is available on this platform.
	CanScanCamera bool
	// OpenQRScanner opens a live camera preview and calls onCode for each QR code.
	// It is called on the UI thread; nil turns live camera scanning off.
	OpenQRScanner func(onCode func(text string)) (QRScanner, error)
	// CanVolumeKeyPage reports whether hardware volume-key page turning is available.
	CanVolumeKeyPage bool
	// SetVolumeKeyPage enables or disables hardware volume-key interception.
	SetVolumeKeyPage func(active bool)
	// SetDarkScreen says whether the page shown is dark, so that a phone draws
	// its clock and battery over it in a color that can be read.
	SetDarkScreen func(dark bool)
}

// App holds all reactive UI state and coordinates background engine operations.
type App struct {
	cfg Config

	update *updateState

	// Active UI context (set when View mounts; protected by mu for background goroutines).
	ctxMu        sync.RWMutex
	uiCtx        *myui.Context
	pendingPosts []func()

	// Navigation
	tab          *myui.Signal[Tab]
	screen       *myui.Signal[Screen]
	prevTab      Tab // where to return from detail/reader
	fromShelf    bool
	settingsPage *myui.Signal[settingsPage]

	// Scroll positions kept per tab while switching tabs.
	shelfScroll       *myui.ScrollState
	searchScroll      *myui.ScrollState
	sourcesScroll     *myui.ScrollState
	settingsScroll    *myui.ScrollState
	settingsSubScroll *myui.ScrollState

	// Preferences & fonts
	customColors *customColorsUI
	prefs        *myui.Signal[ReaderPrefs]
	systemDark   *myui.Signal[bool]
	chosenLocale *myui.Signal[string]
	fontVersion  *myui.Signal[int]

	// Bookshelf
	books            *myui.Signal[[]*model.Book]
	bookGroups       *myui.Signal[[]*model.BookGroup]
	shelf            *shelfUIState
	shelfBusy        *myui.Signal[bool]
	shelfRefreshBusy *myui.Signal[bool]
	shelfStatus      *myui.Signal[string]
	shelfReveal      *myui.Signal[string]

	// Sources
	sources       *myui.Signal[[]*model.BookSource]
	sourceFilter  *myui.Signal[string]
	sourcesStatus *myui.Signal[string]
	sourceManage  *sourceListState
	sourceDebug   *sourceDebugState
	sourceImport  *sourceImportState
	qrScan        *qrScanState
	sourceEdit    *sourceEditState
	sourceCheck   *sourceCheckState

	// Search
	searchQuery       *myui.Signal[string]
	searchResults     *myui.Signal[[]*model.SearchBook]
	searchBusy        *myui.Signal[bool]
	searchStatus      *myui.Signal[string]
	searchErrors      *myui.Signal[[]string]
	keywords          *myui.Signal[[]string]
	searchCancel      context.CancelFunc
	searchCanLoadMore *myui.Signal[bool]
	searchFollows     *myui.Signal[bool] // there is more to load without asking the user
	searchScope       *myui.Signal[string]
	searchScopeDlg    *searchScopeState
	searchAggregate   *myui.Signal[bool]
	searchErrorsOpen  *myui.Signal[bool]
	searchErrDismiss  *myui.Signal[bool]
	searchClearOpen   *myui.Signal[bool]
	searchPickOpen    *myui.Signal[bool]
	searchPickName    string
	searchPickItems   []*model.SearchBook
	searchSources     []*searchSourceState
	searchSeen        map[string]bool
	searchKey         string          // what the results are for, whatever the box says now
	searchSkipped     int             // sources of kinds that are not supported
	searchWantMore    bool            // the end of the results was reached while a page was loading
	searchRun         uint64          // tells the answers of this search from older ones
	searchCtx         context.Context // nil while nothing loads
	searchSlots       chan struct{}
	searchPrompts     *host.PromptScope // the sources whose checks the user canceled
	explore           *exploreState

	// Book detail
	detailBook         *myui.Signal[*model.Book]
	detailChapters     *myui.Signal[[]*model.Chapter]
	detailInShelf      *myui.Signal[bool]
	detailBusy         *myui.Signal[bool]
	detailErr          *myui.Signal[string]
	detailCertErr      *myui.Signal[bool]
	detailShowTOC      *myui.Signal[bool]
	detailOverflowOpen *myui.Signal[bool]
	detailSource       *myui.Signal[*model.BookSource]
	detailReadTime     *myui.Signal[int64]
	detailCancel       context.CancelFunc
	detailRun          uint64
	detailTitles       *myui.Signal[map[string]string]
	detailTitleCancel  context.CancelFunc
	detailTitleRun     uint64
	webFile            *detailWebFileState

	// Source switching
	sourceSwitch           *sourceSwitchState
	sourceSwitchOpen       *myui.Signal[bool]
	sourceSwitchBusy       *myui.Signal[bool]
	sourceSwitchErr        *myui.Signal[string]
	sourceSwitchCandidates *myui.Signal[[]*sourceCandidate]
	sourceSwitchMoving     *myui.Signal[bool] // a source was chosen and its chapters are loading

	// Logins; nil while none is going on
	login *myui.Signal[*loginForm]
	web   *myui.Signal[*webLogin]

	// Source verification, proof-of-work pages and external links
	verify *verifyManager

	// Reader
	reader *readerState
	appBg  *appBgState

	download *download.Manager
	cache    *cacheUI
	remote   *remoteUI
	covers   *coverLoader
	// Reading records
	readRecords *readRecordState
	readTime    *readTimeTracker
	// Reader overlays for tap regions and reading fonts.
	tapZones *tapZoneState
	fonts    *fontState
	// Replacement rules and their management screen.
	replace *replaceState
	// In-book full-text search and chapter content editing.
	chapterEdit   *chapterEditState
	contentSearch *contentSearchState
	// Bookmarks and their dialogs/screens.
	bookmarks *bookmarkState
	// Dictionary rules and the dictionary dialog.
	dictRules *dictState
	// TXT table-of-contents rules for local books.
	txtTocRules *txtTocRuleState
	export      *exportUI
	// Rule subscriptions (book sources and replace rules).
	ruleSubs *ruleSubState
	bookList *bookListState
	extLinks *extLinkState
	// Custom covers and the cover search rule.
	coverVersion  *myui.Signal[int]
	changeCover   *changeCoverState
	coverRuleEdit *coverRuleEditState
	// Backup/restore and WebDAV reading progress sync.
	backup       *backupState
	progressSync *progressSyncState
	// uploads counts the uploads that quitting waits for.
	uploads sync.WaitGroup
}

// New constructs an App initialized from cfg.Store.
func New(cfg Config) *App {
	if cfg.PickFiles == nil {
		cfg.PickFiles = defaultPickFiles
	}
	if cfg.Clipboard == nil {
		cfg.Clipboard = mygo.Clipboard.WriteText
	}
	if cfg.SaveFile == nil {
		cfg.SaveFile = defaultSaveFile
	}
	if cfg.SaveFilePath == nil {
		cfg.SaveFilePath = defaultSaveFilePath
	}
	if cfg.OpenFile == nil {
		cfg.OpenFile = mygo.Shell.OpenPath
	}
	if cfg.FontFamily == nil {
		cfg.FontFamily = func() string { return "Noto Serif CJK SC, Noto Sans CJK SC" }
	}
	systemDark := false
	if cfg.SystemDark != nil {
		systemDark = cfg.SystemDark()
	}
	initialLocale := ""
	if cfg.ChosenLocale != nil {
		initialLocale = normalizeChosenLocale(cfg.ChosenLocale())
	}
	initialPrefs := loadPrefs(cfg.Store)
	if initialPrefs.DarkUI != initialPrefs.EffectiveDark(systemDark) {
		initialPrefs.DarkUI = initialPrefs.EffectiveDark(systemDark)
	}
	a := &App{
		cfg:                cfg,
		tab:                myui.NewSignal(TabShelf),
		screen:             myui.NewSignal(ScreenMain),
		settingsPage:       myui.NewSignal(settingsHome),
		shelfScroll:        myui.NewScrollState(),
		searchScroll:       myui.NewScrollState(),
		sourcesScroll:      myui.NewScrollState(),
		settingsScroll:     myui.NewScrollState(),
		settingsSubScroll:  myui.NewScrollState(),
		prefs:              myui.NewSignal(initialPrefs),
		systemDark:         myui.NewSignal(systemDark),
		chosenLocale:       myui.NewSignal(initialLocale),
		fontVersion:        myui.NewSignal(0),
		books:              myui.NewSignalFunc([]*model.Book(nil), nil),
		bookGroups:         myui.NewSignalFunc([]*model.BookGroup(nil), nil),
		shelfBusy:          myui.NewSignal(false),
		shelfRefreshBusy:   myui.NewSignal(false),
		shelfStatus:        myui.NewSignal(""),
		shelfReveal:        myui.NewSignal(""),
		sources:            myui.NewSignalFunc([]*model.BookSource(nil), nil),
		sourceFilter:       myui.NewSignal(""),
		sourcesStatus:      myui.NewSignal(""),
		sourceManage:       newSourceListState(cfg.Store),
		sourceDebug:        newSourceDebugState(),
		sourceImport:       newSourceImportState(),
		qrScan:             newQRScanState(),
		sourceEdit:         newSourceEditState(),
		sourceCheck:        newSourceCheckState(cfg.Store),
		searchQuery:        myui.NewSignal(""),
		searchResults:      myui.NewSignalFunc([]*model.SearchBook(nil), nil),
		searchBusy:         myui.NewSignal(false),
		searchStatus:       myui.NewSignal(""),
		searchErrors:       myui.NewSignalFunc([]string(nil), nil),
		keywords:           myui.NewSignalFunc([]string(nil), nil),
		searchCanLoadMore:  myui.NewSignal(false),
		searchFollows:      myui.NewSignal(false),
		searchScope:        myui.NewSignal(""),
		searchScopeDlg:     newSearchScopeState(),
		searchAggregate:    myui.NewSignal(true),
		searchErrorsOpen:   myui.NewSignal(false),
		searchErrDismiss:   myui.NewSignal(false),
		searchClearOpen:    myui.NewSignal(false),
		searchPickOpen:     myui.NewSignal(false),
		detailBook:         myui.NewSignalFunc[*model.Book](nil, nil),
		detailChapters:     myui.NewSignalFunc([]*model.Chapter(nil), nil),
		detailInShelf:      myui.NewSignal(false),
		detailBusy:         myui.NewSignal(false),
		detailErr:          myui.NewSignal(""),
		detailCertErr:      myui.NewSignal(false),
		detailShowTOC:      myui.NewSignal(false),
		detailOverflowOpen: myui.NewSignal(false),
		detailSource:       myui.NewSignalFunc[*model.BookSource](nil, nil),
		detailReadTime:     myui.NewSignal(int64(0)),
		detailTitles:       myui.NewSignalFunc(map[string]string(nil), nil),
		webFile:            newDetailWebFileState(),
		explore:            newExploreState(),
		login:              myui.NewSignal[*loginForm](nil),
		web:                myui.NewSignal[*webLogin](nil),
		readRecords:        newReadRecordState(cfg.Store),
	}
	a.sourceSwitch = newSourceSwitchState(a)
	a.sourceSwitchOpen = a.sourceSwitch.open
	a.sourceSwitchBusy = a.sourceSwitch.busy
	a.sourceSwitchErr = a.sourceSwitch.err
	a.sourceSwitchCandidates = a.sourceSwitch.candidates
	a.sourceSwitchMoving = a.sourceSwitch.moving
	if a.cfg.SetThemeSource != nil {
		a.cfg.SetThemeSource(initialPrefs.ThemeMode)
	}
	if initialPrefs.ThemeMode == ThemeModeSystem && a.cfg.SystemDark != nil {
		if dark := a.cfg.SystemDark(); dark != systemDark {
			a.systemDark.Set(dark)
			initialPrefs.DarkUI = initialPrefs.EffectiveDark(dark)
			a.prefs.Set(initialPrefs)
		}
	}
	a.shelf = newShelfState()
	a.readTime = newReadTimeTracker(cfg.Store, a.readRecords.enabled.Peek(), a.readDeviceID, a.readTimeError)
	if cfg.Engine != nil {
		cfg.Engine.SetDebug(a.sourceDebug.dispatch)
	}
	a.tapZones = newTapZoneState()
	a.fonts = newFontState(a)
	a.reader = newReaderState(a)
	a.appBg = newAppBgState(a)
	a.verify = newVerifyManager(a)
	if a.cfg.Engine != nil {
		a.cfg.Engine.Host.Browser = a.verify
	}
	a.fonts.startOnLaunch()
	a.replace = newReplaceState(a)
	a.chapterEdit = newChapterEditState(a)
	a.contentSearch = newContentSearchState(a)
	a.download = download.New(cfg.Store, cfg.Engine, download.Options{
		Threads: a.prefs.Peek().ThreadCount,
		OnChange: func(state download.BookState) {
			if a.cache != nil {
				a.cache.changed(state.BookURL)
			}
		},
	})
	a.cache = newCacheUI(a)
	a.remote = newRemoteUI(a)
	a.covers = newCoverLoader(a)
	a.bookmarks = newBookmarkState()
	a.dictRules = newDictState()
	a.seedDictRulesOnce()
	a.reloadDictRules()
	if a.cfg.Store != nil {
		_ = a.cfg.Store.EnsureDefaultBookGroups()
	}
	a.reloadBookGroups()
	a.initTxtTocRules()
	a.initRuleSubs()
	a.initBookList()
	a.initExtLinks()
	a.initCoverFeatures()
	a.reloadShelf()
	a.reloadSources()
	a.reloadKeywords()
	a.reloadSearchScope()
	a.reloadReplaceRules()
	a.export = newExportUI(a)
	a.backup = newBackupState(a)
	a.progressSync = newProgressSyncState(a)
	a.backup.checkNewBackupOnLaunch()
	a.backup.remindAutoBackup()
	a.progressSync.pullAllOnLaunch()
	a.update = newUpdateState(a)
	return a
}

// NotifyFontReady triggers a reader relayout after an async platform font registration finishes.
func (a *App) NotifyFontReady() {
	a.post(func() {
		a.fontVersion.Update(func(v int) int { return v + 1 })
	})
}

// Toast displays a short notification in the active window (safe from any goroutine).
func (a *App) Toast(msg string, long bool) {
	a.post(func() {
		c := a.context()
		if c == nil {
			return
		}
		timeout := 3 * time.Second
		if long {
			timeout = 6 * time.Second
		}
		c.AddToast(myui.Toast{Title: toastText(msg), Timeout: timeout})
	})
}

// toastText makes msg fit a toast on a phone: it cuts very long messages, and
// lets long unbroken words, such as addresses in errors, wrap. MyGo widens a
// toast to its longest word, past the window.
func toastText(msg string) string {
	const maxRunes, wordPart = 300, 20
	if r := []rune(msg); len(r) > maxRunes {
		msg = string(r[:maxRunes]) + "…"
	}
	var b strings.Builder
	run := 0
	for _, r := range msg {
		if r <= ' ' || r > unicode.MaxLatin1 { // other scripts wrap by themselves
			run = 0
		} else if run++; run > 1 && run%wordPart == 1 {
			b.WriteRune('\u200b') // zero width space: a line may end here
		}
		b.WriteRune(r)
	}
	return b.String()
}

// exitWait is how long quitting waits for uploads still under way.
const exitWait = 3 * time.Second

// FinishUploads waits for progress and backup uploads under way, at most
// exitWait. Call it once, after SaveOnClose and before the database closes.
func (a *App) FinishUploads() {
	done := make(chan struct{})
	go func() {
		a.uploads.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(exitWait):
	}
}

// SaveOnClose persists active reading progress before the app exits.
func (a *App) SaveOnClose() {
	if a.reader != nil {
		a.reader.stopAutoRead()
	}
	if a.bookList != nil {
		a.SaveOnCloseBookList()
	}
	if a.extLinks != nil {
		a.cancelExtLinkBusy()
	}
	if a.sourceCheck != nil {
		a.cancelSourceCheck()
	}
	if a.readTime != nil {
		a.readTime.close()
	}
	if a.reader != nil {
		if a.reader.open {
			a.reader.persistProgress()
		}
		a.reader.cancelBackground()
	}
	if a.progressSync != nil {
		a.progressSync.pushOnClose(exitWait)
		a.progressSync.cancelSession()
	}
	if a.backup != nil {
		a.backup.dailyBackup(exitWait)
	}
	if a.export != nil {
		a.export.cancelAll()
	}
	if a.update != nil {
		a.update.cancel()
	}
	if a.download != nil {
		a.download.Close()
	}
	if a.qrScan != nil {
		if session := a.qrScan.active(); session != nil {
			session.close()
		}
	}
}

func (a *App) context() *myui.Context {
	a.ctxMu.RLock()
	defer a.ctxMu.RUnlock()
	return a.uiCtx
}

func (a *App) post(fn func()) {
	a.ctxMu.Lock()
	c := a.uiCtx
	if c == nil {
		a.pendingPosts = append(a.pendingPosts, fn)
		a.ctxMu.Unlock()
		return
	}
	a.ctxMu.Unlock()
	c.Post(fn)
}

func (a *App) updatePrefs(fn func(p ReaderPrefs) ReaderPrefs) {
	a.applyPrefs(fn(a.prefs.Peek()), true)
}

func (a *App) applyPrefs(next ReaderPrefs, persist bool) {
	next = next.clamped()
	if a.cfg.SetThemeSource != nil {
		a.cfg.SetThemeSource(next.ThemeMode)
	}
	if next.ThemeMode == ThemeModeSystem && a.cfg.SystemDark != nil {
		dark := a.cfg.SystemDark()
		if a.systemDark.Peek() != dark {
			a.systemDark.Set(dark)
		}
	}
	next.DarkUI = next.EffectiveDark(a.systemDark.Peek())
	a.prefs.Set(next)
	if persist {
		savePrefs(a.cfg.Store, next)
	}
	if a.download != nil {
		a.download.SetThreads(next.ThreadCount)
	}
	a.applyTheme(next.DarkUI)
}

// NotifySystemThemeChanged tells the UI the platform day/night appearance
// changed. It is safe to call from any goroutine.
func (a *App) NotifySystemThemeChanged(dark bool) {
	a.post(func() {
		if a.systemDark.Peek() == dark {
			return
		}
		a.systemDark.Set(dark)
		p := a.prefs.Peek()
		if p.ThemeMode == ThemeModeSystem {
			next := p
			next.DarkUI = next.EffectiveDark(dark)
			if next != p {
				a.prefs.Set(next)
				savePrefs(a.cfg.Store, next)
			}
		}
	})
}

func normalizeChosenLocale(tag string) string {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "":
		return ""
	case "en", "en-us", "en-gb":
		return "en"
	case "zh", "zh-cn", "zh-hans", "zh-sg":
		return "zh-Hans"
	default:
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(tag)), "en-") {
			return "en"
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(tag)), "zh-") {
			return "zh-Hans"
		}
		return ""
	}
}

// NotifyLocaleChanged syncs the UI's chosen locale signal when the app locale changes.
func (a *App) NotifyLocaleChanged(_ string) {
	a.post(func() {
		if a.cfg.ChosenLocale != nil {
			a.chosenLocale.Set(normalizeChosenLocale(a.cfg.ChosenLocale()))
		}
	})
}

func (a *App) setLocale(tag string) {
	norm := normalizeChosenLocale(tag)
	a.chosenLocale.Set(norm)
	if a.cfg.SetLocale != nil {
		a.cfg.SetLocale(norm)
	}
}

// applyThemeMode changes only the app UI appearance, never the reader palette.
func applyThemeMode(p ReaderPrefs, mode string) ReaderPrefs {
	switch mode {
	case ThemeModeDark, ThemeModeLight:
		p.ThemeMode = mode
	default:
		p.ThemeMode = ThemeModeSystem
	}
	return p
}

func (a *App) clearRawThemeMode() {
	if a.cfg.Store != nil {
		_ = a.cfg.Store.SetSetting(model.SettingRawThemeMode, "")
	}
}

func (a *App) setThemeMode(mode string) {
	a.clearRawThemeMode()
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		return applyThemeMode(p, mode)
	})
}

func (a *App) toggleDayNight() {
	a.clearRawThemeMode()
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		if p.EffectiveDark(a.systemDark.Peek()) {
			return applyThemeMode(p, ThemeModeLight)
		}
		return applyThemeMode(p, ThemeModeDark)
	})
}

// toggleReaderTheme switches only the reading palette between night and the
// remembered light theme, leaving the app appearance alone.
func (a *App) toggleReaderTheme() {
	a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
		isNight := isNightThemeID(p.ThemeID)
		if p.ThemeID == "" || p.ThemeID == ThemeModeSystem {
			isNight = p.EffectiveReaderTheme(a.systemDark.Peek()).Dark
		}
		if isNight {
			p.ThemeID = p.lightReaderTheme().ID
		} else {
			if p.ThemeID != "" && p.ThemeID != ThemeModeSystem {
				p.LightTheme = p.ThemeID
			} else {
				p.LightTheme = p.lightReaderTheme().ID
			}
			p.ThemeID = p.darkReaderTheme().ID
		}
		return p
	})
}

func (a *App) applyTheme(dark bool) {
	if c := a.context(); c != nil {
		c.SetTheme(a.appWindowTheme(a.prefs.Peek(), dark))
	}
}

// appTheme is the theme without a custom background; the reader builds on it.
func (a *App) appTheme(dark bool) *myui.Theme {
	t := kit.AppTheme(dark)
	t.Font = a.appFontFamily(a.prefs.Peek().AppFontChoice)
	return t
}

// appWindowTheme is the theme of every screen but the reader.
func (a *App) appWindowTheme(p ReaderPrefs, dark bool) *myui.Theme {
	t := kit.AppThemeForBg(dark, p.AppBgColorFor(dark), appPictureActive(p, dark))
	t.Font = a.appFontFamily(p.AppFontChoice)
	return t
}

// View returns the root MyGo UI view function.
func (a *App) View() {
	c := myui.Current()
	a.ctxMu.Lock()
	a.uiCtx = c
	queued := a.pendingPosts
	a.pendingPosts = nil
	a.ctxMu.Unlock()
	for _, fn := range queued {
		c.Post(fn)
	}

	// Apply the effective day/night theme immediately on mount.
	p := a.prefs.Peek()
	a.applyTheme(p.EffectiveDark(a.systemDark.Peek()))
	myui.Effect(func() {
		screen := a.screen.Get()
		prefs := a.prefs.Get()
		systemDark := a.systemDark.Get()
		a.fontVersion.Get()
		a.fonts.list.Get()
		base := a.appTheme(prefs.EffectiveDark(systemDark))
		if screen == ScreenReader {
			rt := prefs.EffectiveReaderTheme(systemDark)
			c.SetTheme(readerWindowTheme(base, rt))
			return
		}
		c.SetTheme(a.appWindowTheme(prefs, prefs.EffectiveDark(systemDark)))
	})
	myui.ToastViewport(func(v myui.Element) {
		// In the layer's flow, not absolute: MyGo sizes an absolute box to the
		// whole window, so a long message would go past the left edge.
		v.Style(
			s.AlignSelf(s.Center),
			s.Dynamic(func() s.Attr {
				size, in := c.Size().Get(), c.SafeArea().Get()
				bottom := float32(20)
				if a.screen.Get() == ScreenReader && a.reader != nil {
					if a.reader.showConfig.Get() {
						bottom = max(bottom, readerPanelHeight(size.Height)+16)
					} else if a.reader.showMenu.Get() {
						bottom = max(bottom, 160)
					}
				} else if size.Width < wideBreakpoint && a.screen.Get() == ScreenMain {
					bottom = 72
				} else if size.Width < wideBreakpoint && a.screen.Get() == ScreenDetail {
					bottom = 84
				}
				return s.Margin(s.AutoMargin, 16+in.Right, bottom+in.Bottom, 16+in.Left)
			}),
		)
	})

	// Keep Android hardware volume-key interception active only while actively
	// reading with the preference enabled and no overlays/dialogs open.
	if a.cfg.SetDarkScreen != nil {
		myui.Watch(func() bool {
			if a.screen.Get() == ScreenReader {
				return readerThemeGet(a).Dark
			}
			return appBgStatusBarDark(a.prefs.Get(), a.systemDark.Get())
		}, func(dark, _ bool) { a.cfg.SetDarkScreen(dark) })
	}
	if a.cfg.SetVolumeKeyPage != nil {
		myui.Effect(func() {
			active := a.volumeKeyCaptureActive()
			a.cfg.SetVolumeKeyPage(active)
		})
		myui.OnCleanup(func() {
			a.cfg.SetVolumeKeyPage(false)
		})
	}

	// Root container filling the window with responsive safe area support.
	root := myui.Box()
	leaveTextOnTap(c, root)
	root.Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Dynamic(func() s.Attr {
			if a.screen.Get() == ScreenReader {
				rt := a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get())
				return s.Of(s.Background(rt.BG), s.TextColor(rt.FG))
			}
			p := a.prefs.Get()
			if appPictureActive(p, p.EffectiveDark(a.systemDark.Get())) {
				return s.Of(s.Background(s.Transparent), s.TextColor(s.Palette.Text))
			}
			return s.Of(s.Background(s.Palette.Background), s.TextColor(s.Palette.Text))
		}),
	).Children(func() {
		myui.Show(func() bool {
			if a.screen.Get() == ScreenReader || a.appBg == nil {
				return false
			}
			p := a.prefs.Get()
			return appPictureActive(p, p.EffectiveDark(a.systemDark.Get()))
		}, func() {
			a.appBackground()
		})
		myui.Dynamic(func() {
			switch a.screen.Get() {
			case ScreenReader:
				a.readerView()
			case ScreenDetail:
				a.detailView()
			case ScreenWebLogin:
				a.webLoginView()
			case ScreenQRScan:
				a.qrScanView()
			case ScreenCache:
				a.cache.screenView()
			case ScreenRemoteBooks:
				a.remote.screenView()
			case ScreenReadRecords:
				a.readRecordsView()
			case ScreenSourceDebug:
				a.sourceDebugView()
			case ScreenSourceEdit:
				a.sourceEditView()
			case ScreenBackup:
				a.backup.screenView()
			default:
				a.mainShellView()
			}
		})
	})
	a.loginDialog()
	a.sourceSwitchDialog()
	a.searchScopeDialogView()
	a.searchSourcePickerView()
	a.searchErrorDialogView()
	a.searchClearHistoryDialog()
	if a.cache != nil {
		a.cache.dialogs()
	}
	if a.remote != nil {
		a.remote.dialogs()
	}
	a.verifyDialog()
	a.viewTapZoneDialog()
	a.customColorDialog()
	a.viewReaderFontDialogs()
	a.replaceDialogs()
	a.bookmarkDialogView()
	a.chapterEditDialogs()
	a.contentSearchDialogs()
	a.dictDialogs()
	a.shelfDialogs()
	a.txtTocDialogs()
	a.ruleSubDialogs()
	a.bookListDialogs()
	a.extLinkDialogs()
	a.update.dialog()
	a.update.reminder()
	a.sourceImportDialog()
	a.readerPayDialog()
	a.webFileDialogs()
	a.changeCoverDialog()
	if a.backup != nil {
		a.backup.dialogs()
	}
	if a.export != nil {
		a.export.dialogs()
	}
	if a.progressSync != nil {
		a.progressSync.dialog()
	}
	a.sourceEditDialogs()
	a.sourceCheckDialogs()
}

// readerWindowTheme colors every control shown over the book, dialogs too, from
// the reading theme, so that no plain white or black stands out on the page.
func readerWindowTheme(base *myui.Theme, rt ReaderTheme) *myui.Theme {
	t := *base
	t.Background = rt.BG
	t.Surface = rt.BarBG
	t.SurfaceHover = rt.FG.Alpha(0.07)
	t.SurfacePressed = rt.FG.Alpha(0.13)
	t.Border = rt.Muted.Alpha(0.30)
	t.BorderStrong = rt.Muted.Alpha(0.60)
	t.Text = rt.FG
	t.TextMuted = rt.Muted
	t.Accent = rt.FG
	t.AccentHover = rt.FG.Alpha(0.90)
	t.AccentPressed = rt.FG.Alpha(0.84)
	t.AccentText = rt.BG
	t.Selection = rt.FG.Alpha(0.22)
	t.Focus = rt.Muted
	t.Inverse = rt.FG
	t.InverseText = rt.BG
	return &t
}

func (a *App) mainShellView() {
	c := myui.Current()
	wide := myui.NewMemo(func() bool {
		return c.Size().Get().Width >= wideBreakpoint
	})

	myui.Show(wide, func() {
		// Wide (desktop / tablet): left sidebar + main content pane.
		myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			a.sidebarView()
			myui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				a.activeTabView()
			})
		})
	}, func() {
		// Narrow (mobile / compact desktop): main content + bottom tab bar.
		myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			myui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				a.activeTabView()
			})
			a.bottomNavView()
		})
	})
}

var (
	sidebarBackground = s.LightDark(kit.LightTokens.Sidebar, kit.DarkTokens.Sidebar)
	navActiveBg       = s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.10))
	navActiveHoverBg  = s.LightDark(s.RGBA(0, 0, 0, 0.10), s.RGBA(255, 255, 255, 0.14))
	navActivePressBg  = s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(255, 255, 255, 0.18))
)

type navEntry struct {
	tab   Tab
	label func() string
	icon  *myui.SVG
}

var navEntries = []navEntry{
	{TabShelf, locales.TabShelf, kit.BookOpen()},
	{TabExplore, locales.TabExplore, kit.Compass()},
	{TabSearch, locales.TabSearch, kit.Search()},
	{TabSources, locales.TabSources, kit.Layers()},
	{TabSettings, locales.TabSettings, kit.Settings()},
}

func (a *App) sidebarView() {
	myui.Column().Style(
		s.Width(sidebarWidth),
		s.NoShrink(true),
		s.Height(s.Fill),
		s.Background(func() s.Color { return kit.SidebarColor(sidebarBackground) }),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.Padding(12, 10),
		s.Gap(3),
	).Children(func() {
		myui.Row().Style(s.Padding(4, 6, 14, 6), s.Gap(10), s.Align(s.Center)).Children(func() {
			myui.Row().Style(
				s.Width(32), s.Height(32), s.MinWidth(32),
				s.Radius(kit.RadiusXL),
				s.Background(func() s.Color { return kit.NavTint(navActiveBg, 0.08) }),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				myui.Icon(kit.BookOpen()).Style(s.Width(18), s.Height(18), s.TextColor(s.Palette.Text))
			})
			myui.Column().Style(s.MinWidth(0), s.Gap(1)).Children(func() {
				myui.Text(locales.AppName()).Style(s.FontSize(17), s.FontWeight(s.Bold), s.SingleLine(true))
				myui.Text(locales.AppSubtitle()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
		})

		for _, item := range navEntries {
			entry := item
			a.navButton(entry)
		}

		myui.Spacer()

		myui.Column().Style(s.Gap(8), s.Padding(8, 4, 0, 4)).Children(func() {
			myui.Text(func() string {
				return locales.ShelfSourceSummary(len(a.books.Get()), len(a.sources.Get()))
			}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))

			themeBtn := myui.ButtonBase().Label(locales.ToggleTheme()).OnClick(func() {
				a.toggleDayNight()
			}).Style(
				s.Width(36), s.Height(36), s.MinWidth(36), s.MinHeight(36),
				s.Padding(0),
				s.Radius(kit.RadiusXL),
				s.Background(s.Transparent),
				s.TextColor(s.Palette.Text),
				s.Cursor(s.CursorPointer),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)
			themeBtn.Children(func() {
				myui.Icon(func() *myui.SVG { return a.themeModeIcon() }).Style(s.Width(17), s.Height(17))
			})
		})
	})
}

func (a *App) navButton(entry navEntry) {
	active := func() bool { return a.tab.Get() == entry.tab }
	btn := myui.ButtonBase().Label(locales.NavPrefix(entry.label())).OnClick(func() {
		a.tab.Set(entry.tab)
	}).Style(
		s.Width(s.Fill),
		s.MinHeight(40),
		s.Padding(8, 10),
		s.Gap(10),
		s.Radius(kit.RadiusXL),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if active() {
				return s.Of(
					s.Background(kit.NavTint(navActiveBg, 0.08)),
					s.TextColor(s.Palette.Accent),
					s.FontWeight(s.Semibold),
					s.Hover(s.Background(kit.NavTint(navActiveHoverBg, 0.12))),
					s.Pressed(s.Background(kit.NavTint(navActivePressBg, 0.16))),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(s.Palette.Text),
				s.FontWeight(s.Medium),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)
		}),
	)
	btn.Children(func() {
		myui.Icon(entry.icon).Style(s.Width(18), s.Height(18))
		myui.Text(entry.label).Style(s.FontSize(14), s.SingleLine(true))
		if entry.tab == TabSettings {
			a.update.dot()
		}
	})
}

// selectedButtonStyle marks the chosen button of a group. It sets the hover
// and pressed backgrounds too: a plain button's are light grey, which hides
// the accent's white label under the pointer.
func selectedButtonStyle() s.Attr {
	return s.Of(
		s.Background(s.Palette.Accent),
		s.TextColor(s.Palette.AccentText),
		s.Hover(s.Background(s.Palette.AccentHover)),
		s.Pressed(s.Background(s.Palette.AccentPressed)),
	)
}

func (a *App) bottomNavView() {
	myui.Row().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.MinHeight(54),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.Padding(4, 6, 5, 6),
		s.Gap(2),
		s.Align(s.Center),
	).Children(func() {
		kit.BottomBarEdge()
		for _, item := range navEntries {
			entry := item
			active := func() bool { return a.tab.Get() == entry.tab }
			btn := myui.ButtonBase().Label(locales.BottomNavPrefix(entry.label())).OnClick(func() {
				a.tab.Set(entry.tab)
			}).Style(
				s.Grow(1),
				s.MinWidth(48),
				s.MinHeight(44),
				s.Padding(3, 2),
				s.Gap(2),
				s.Radius(kit.RadiusXL),
				s.Direction(s.Vertical),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)
			btn.Children(func() {
				myui.Row().Style(
					s.Width(44), s.Height(26), s.MinWidth(44),
					s.Radius(kit.RadiusPill),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(func() s.Color {
						if active() {
							return kit.NavTint(navActiveBg, 0.08)
						}
						return transparentColor
					}),
				).Children(func() {
					myui.Icon(entry.icon).Style(
						s.Width(19), s.Height(19),
						s.TextColor(func() s.Color {
							if active() {
								return s.Palette.Accent
							}
							return s.Palette.TextMuted
						}),
					)
					if entry.tab == TabSettings {
						a.update.dot(s.Position(s.Absolute), s.Top(1), s.Right(8))
					}
				})
				myui.Text(entry.label).Style(
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.TextColor(func() s.Color {
						if active() {
							return s.Palette.Accent
						}
						return s.Palette.TextMuted
					}),
				)
			})
		}
	})
}

var transparentColor = s.RGBA(0, 0, 0, 0)

func (a *App) activeTabView() {
	myui.Dynamic(func() {
		switch a.tab.Get() {
		case TabExplore:
			a.exploreView()
		case TabSearch:
			a.searchView()
		case TabSources:
			a.sourcesView()
		case TabSettings:
			a.settingsView()
		default:
			a.shelfView()
		}
	})
}

// formatError maps typed or sentinel errors from core to the app language and
// falls back to err.Error() for errors it does not know (such as a message a
// source script throws).
func formatError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return locales.ErrCanceled()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return locales.ErrTimeout()
	}
	var restoreStep *backup.RestoreStepError
	if errors.As(err, &restoreStep) {
		return locales.ErrRestoreStep(restoreStepLabel(restoreStep), formatError(restoreStep.Err))
	}
	var entryParse *backup.EntryParseError
	if errors.As(err, &entryParse) {
		if entryParse.Index > 0 {
			return locales.ErrEntryItemParse(entryParse.Entry, strconv.Itoa(entryParse.Index), formatError(entryParse.Err))
		}
		return locales.ErrEntryParse(entryParse.Entry, formatError(entryParse.Err))
	}
	var webdavList *backup.WebDAVListError
	if errors.As(err, &webdavList) {
		return locales.ErrWebDAVListParse(formatError(webdavList.Err))
	}

	var webdavStatus *backup.WebDAVStatusError
	if errors.As(err, &webdavStatus) {
		switch webdavStatus.Code {
		case 401:
			return locales.ErrWebDAVStatus401()
		case 403:
			return locales.ErrWebDAVStatus403()
		case 404:
			return locales.ErrWebDAVStatus404()
		case 409:
			return locales.ErrWebDAVStatus409()
		case 423, 429, 503:
			return locales.ErrWebDAVStatusBusy(webdavStatus.Code)
		default:
			return locales.ErrWebDAVStatusOther(webdavStatus.Code)
		}
	}
	switch {
	case errors.Is(err, backup.ErrWebDAVURL):
		return locales.ErrBackupWebDAVURL()
	case errors.Is(err, backup.ErrWebDAVNotConfigured):
		return locales.ErrBackupWebDAVNotConfigured()
	case errors.Is(err, backup.ErrWebDAVTimeout):
		return locales.ErrBackupWebDAVTimeout()
	case errors.Is(err, backup.ErrWebDAVCert):
		return locales.ErrBackupWebDAVCert()
	case errors.Is(err, backup.ErrWebDAVConnect):
		return locales.ErrBackupWebDAVConnect()
	case errors.Is(err, backup.ErrProgressFormat):
		return locales.ErrBackupProgressFormat()
	case errors.Is(err, backup.ErrInvalidBackup):
		return locales.ErrBackupInvalid()
	case errors.Is(err, backup.ErrBackupUnzip):
		return locales.ErrBackupUnzip()
	case errors.Is(err, backup.ErrBackupRead):
		return locales.ErrBackupRead()
	case errors.Is(err, backup.ErrBackupEntryTooLarge):
		return locales.ErrBackupEntryTooLarge()
	case errors.Is(err, backup.ErrBackupTooLarge):
		return locales.ErrBackupTooLarge()
	case errors.Is(err, backup.ErrBackupAbsPath):
		return locales.ErrBackupAbsPath()
	case errors.Is(err, backup.ErrBackupTraversal):
		return locales.ErrBackupTraversal()
	case errors.Is(err, backup.ErrBackupSymlink):
		return locales.ErrBackupSymlink()
	case errors.Is(err, backup.ErrBackupEmpty):
		return locales.ErrBackupEmpty()
	case errors.Is(err, backup.ErrWrongPassword):
		return locales.ErrBackupWrongPassword()
	case errors.Is(err, backup.ErrCiphertextBase64):
		return locales.ErrBackupCiphertextBase64()
	case errors.Is(err, backup.ErrCiphertextLength):
		return locales.ErrBackupCiphertextLength()
	case errors.Is(err, backup.ErrWebDAVFileTooLarge):
		return locales.ErrBackupWebDAVFileTooLarge()
	case errors.Is(err, backup.ErrTooManyRedirects):
		return locales.ErrWebDAVTooManyRedirects()
	case errors.Is(err, backup.ErrDatabaseNotOpen):
		return locales.ErrDatabaseNotOpen()
	}

	var schemeErr *corenet.SchemeError
	if errors.As(err, &schemeErr) {
		if schemeErr.Missing {
			return locales.ErrSchemeMissing(schemeErr.URL)
		}
		return locales.ErrSchemeInvalid(schemeErr.URL)
	}
	var badHost *corenet.InvalidHostError
	if errors.As(err, &badHost) {
		return locales.ErrInvalidHost(badHost.Host)
	}
	var badPort *corenet.InvalidPortError
	if errors.As(err, &badPort) {
		return locales.ErrInvalidPort(badPort.Port)
	}
	var tooManyRedirects *corenet.TooManyRedirectsError
	if errors.As(err, &tooManyRedirects) {
		return locales.ErrTooManyRedirects(tooManyRedirects.URL)
	}
	switch {
	case errors.Is(err, corenet.ErrMissingHost):
		return locales.ErrMissingHost()
	}
	var bodyTooLarge *corenet.BodyTooLargeError
	if errors.As(err, &bodyTooLarge) {
		if bodyTooLarge.Page {
			return locales.ErrBodyTooLargePage(int(bodyTooLarge.Limit >> 20))
		}
		if bodyTooLarge.Limit < 1<<20 {
			return locales.ErrBodyTooLargeBytes(strconv.FormatInt(bodyTooLarge.Limit, 10))
		}
		return locales.ErrBodyTooLargeMB(int(bodyTooLarge.Limit >> 20))
	}
	switch {
	case errors.Is(err, corenet.ErrBadProxy):
		return locales.ErrBadProxy()
	case errors.Is(err, corenet.ErrProxySocks4):
		return locales.ErrProxySocks4()
	case errors.Is(err, corenet.ErrCertificate):
		return locales.ErrCertificate()
	}

	var loginRejected *source.LoginRejectedError
	if errors.As(err, &loginRejected) {
		return locales.ErrLoginRejectedCode(loginRejected.Code)
	}
	var saveLogin *source.SaveLoginDataError
	if errors.As(err, &saveLogin) {
		return locales.ErrSaveLoginData(formatError(saveLogin.Err))
	}
	var exploreScript *source.ExploreScriptError
	if errors.As(err, &exploreScript) {
		return locales.ErrExploreScript(formatError(exploreScript.Err))
	}
	var badLoginAddr *source.InvalidLoginAddressError
	if errors.As(err, &badLoginAddr) {
		return locales.ErrInvalidLoginAddress(badLoginAddr.URL)
	}
	var bookNotFound *source.BookNotFoundError
	if errors.As(err, &bookNotFound) {
		return locales.ErrBookNotFoundSearch(bookNotFound.Name, bookNotFound.Author)
	}
	var loginCheck *source.LoginCheckError
	if errors.As(err, &loginCheck) {
		if loginCheck.Err != nil {
			return locales.ErrLoginCheckDetail(formatError(loginCheck.Err))
		}
		return locales.ErrLoginCheckResponse()
	}
	var statusErr *source.StatusError
	if errors.As(err, &statusErr) {
		return locales.ErrHTTPStatus(statusErr.Code)
	}
	var httpStatus *script.HTTPStatusError
	if errors.As(err, &httpStatus) {
		return locales.ErrHTTPStatus(httpStatus.Code)
	}
	switch {
	case errors.Is(err, source.ErrLoginRejected):
		return locales.ErrLoginRejected()
	case errors.Is(err, source.ErrNotLoggedIn):
		return locales.ErrNotLoggedIn()
	case errors.Is(err, source.ErrLoginCheck):
		return locales.ErrLoginCheck()
	case errors.Is(err, source.ErrNoSearchURL):
		return locales.ErrNoSearchURL()
	case errors.Is(err, source.ErrUnsupported):
		return locales.ErrUnsupportedSource()
	case errors.Is(err, source.ErrNoChapters):
		return locales.ErrNoChapters()
	case errors.Is(err, source.ErrNoContent):
		return locales.ErrNoContent()
	case errors.Is(err, source.ErrLoginDomainMismatch):
		return locales.ErrLoginDomainMismatch()
	case errors.Is(err, source.ErrLoginHumanVerification):
		return locales.ErrLoginHumanVerification()
	case errors.Is(err, source.ErrNoCookiesKept):
		return locales.ErrNoCookiesKept()
	case errors.Is(err, source.ErrSourceEmpty):
		return locales.ErrSourceEmpty()
	case errors.Is(err, source.ErrExploreNotArray):
		return locales.ErrExploreNotArray()
	}

	switch {
	case errors.Is(err, local.ErrEmptyFile):
		return locales.ErrLocalEmptyFile()
	case errors.Is(err, local.ErrEmptyTXT):
		return locales.ErrLocalEmptyTXT()
	case errors.Is(err, local.ErrImportDir):
		return locales.ErrLocalImportDir()
	case errors.Is(err, local.ErrEPUBNoOPF):
		return locales.ErrEPUBNoOPF()
	case errors.Is(err, local.ErrEPUBNoChapters):
		return locales.ErrEPUBNoChapters()
	case errors.Is(err, local.ErrMOBIDRM):
		return locales.ErrMobiDRM()
	case errors.Is(err, local.ErrMOBICharset):
		return locales.ErrMobiCharset()
	case errors.Is(err, local.ErrMOBICompression):
		return locales.ErrMobiCompression()
	case errors.Is(err, local.ErrMOBINoChapters):
		return locales.ErrMobiNoChapters()
	}
	var unsupFormat *local.UnsupportedFormatError
	if errors.As(err, &unsupFormat) {
		return locales.ErrUnsupportedFormat(unsupFormat.Ext)
	}
	var openFile *local.OpenFileError
	if errors.As(err, &openFile) {
		if openFile.TXT {
			return locales.ErrOpenLocalTXT(formatError(openFile.Err))
		}
		return locales.ErrOpenLocalFile(formatError(openFile.Err))
	}
	var readFile *local.ReadFileError
	if errors.As(err, &readFile) {
		return locales.ErrReadTXT(formatError(readFile.Err))
	}
	var epubErr *local.EPUBError
	if errors.As(err, &epubErr) {
		switch epubErr.Op {
		case "open":
			return locales.ErrEPUBOpen(formatError(epubErr.Err))
		case "read_opf":
			return locales.ErrEPUBReadOPF(formatError(epubErr.Err))
		default:
			return locales.ErrEPUBParseOPF(formatError(epubErr.Err))
		}
	}
	var epubEntry *local.EPUBEntryError
	if errors.As(err, &epubEntry) {
		return locales.ErrEPUBEntry(epubEntry.Path)
	}
	var mobiErr *local.MOBIError
	if errors.As(err, &mobiErr) {
		switch mobiErr.Op {
		case "open":
			return locales.ErrMobiOpen(formatError(mobiErr.Err))
		case "chapter":
			return locales.ErrMobiChapter(formatError(mobiErr.Err))
		case "image":
			return locales.ErrMobiImage(formatError(mobiErr.Err))
		default:
			return locales.ErrMobiCover(formatError(mobiErr.Err))
		}
	}
	var tocRule *local.TOCRuleError
	if errors.As(err, &tocRule) {
		return locales.ErrTOCRule(formatError(tocRule.Err))
	}

	switch {
	case errors.Is(err, store.ErrDuplicateBook):
		return locales.ErrDuplicateBook()
	case errors.Is(err, store.ErrNilGroup):
		return locales.ErrGroupNil()
	case errors.Is(err, store.ErrGroupNameEmpty):
		return locales.ErrGroupNameEmpty()
	case errors.Is(err, store.ErrGroupLimitReached):
		return locales.ErrGroupLimitReached()
	case errors.Is(err, store.ErrDeleteSystemGroup):
		return locales.ErrDeleteSystemGroup()
	case errors.Is(err, store.ErrOldGroupNameEmpty):
		return locales.ErrOldGroupNameEmpty()
	case errors.Is(err, store.ErrNewGroupNameInvalid):
		return locales.ErrNewGroupNameInvalid()
	case errors.Is(err, store.ErrReplaceRuleNotFound):
		return locales.ErrReplaceRuleNotFound()
	case errors.Is(err, store.ErrTxtTocRuleNotFound):
		return locales.ErrTxtTocRuleNotFound()
	case errors.Is(err, host.ErrPromptSilent):
		return locales.ErrPromptSilent()
	case errors.Is(err, host.ErrPromptCanceled):
		return locales.ErrPromptCanceled()
	case errors.Is(err, host.ErrPromptTimeout):
		return locales.ErrPromptTimeout()
	case errors.Is(err, host.ErrUnavailable):
		return locales.ErrHostUnavailable()
	case errors.Is(err, download.ErrStaleCache):
		return locales.ErrStaleCache()
	case errors.Is(err, download.ErrNoEngine):
		return locales.ErrNoEngine()
	case errors.Is(err, download.ErrBookRemoved):
		return locales.ErrBookRemoved()
	}
	var compactErr *download.CompactError
	if errors.As(err, &compactErr) {
		return locales.ErrCompact(formatError(compactErr.Err))
	}
	var unsafeDir *download.UnsafeDirError
	if errors.As(err, &unsafeDir) {
		if unsafeDir.Maybe {
			return locales.ErrUnsafeDirMaybe(unsafeDir.Dir)
		}
		return locales.ErrUnsafeDir(unsafeDir.Dir)
	}

	// Connection-level failures: match syscall and DNS types, never text.
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return locales.ErrConnectFailed()
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return locales.ErrConnectFailed()
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return locales.ErrNetTimeout()
		}
		return locales.ErrNetFailed()
	}
	return err.Error()
}

func restoreStepLabel(e *backup.RestoreStepError) string {
	switch e.Step {
	case backup.RestoreStepSnapshot:
		return locales.StepLabelSnapshot()
	case backup.RestoreStepRevertSnapshot:
		return locales.StepLabelRevertSnapshot()
	case backup.RestoreStepBooks:
		return locales.StepLabelBooks()
	case backup.RestoreStepSources:
		return locales.StepLabelSources()
	case backup.RestoreStepReplaceRules:
		return locales.StepLabelReplaceRules()
	case backup.RestoreStepBookmarks:
		return locales.StepLabelBookmarks()
	case backup.RestoreStepRecords:
		return locales.StepLabelRecords()
	case backup.RestoreStepHistory:
		return locales.StepLabelHistory()
	case backup.RestoreStepDictRules:
		return locales.StepLabelDictRules()
	case backup.RestoreStepTxtTocRules:
		return locales.StepLabelTxtTocRules()
	case backup.RestoreStepRuleSubs:
		return locales.StepLabelRuleSubs()
	case backup.RestoreStepGroups:
		return locales.StepLabelGroups()
	case backup.RestoreStepPassthrough:
		return locales.StepLabelPassthrough(e.Name)
	case backup.RestoreStepConfig:
		return locales.StepLabelConfig()
	case backup.RestoreStepPassword:
		return locales.StepLabelPassword()
	default:
		return e.Step
	}
}

func defaultPickFiles(title string, exts []string) ([]string, error) {
	opts := mygo.OpenDialogOptions{
		Title:    title,
		Multiple: true,
	}
	if len(exts) > 0 {
		opts.Filters = []mygo.FileFilter{{Name: title, Extensions: exts}}
	}
	return mygo.Dialog.Open(opts)
}
