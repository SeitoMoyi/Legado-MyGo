// Legado-MyGo desktop and Android native reading application.
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"

	appui "legado-mygo/app/ui"
	"legado-mygo/core/local"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/core/update"
	"legado-mygo/locales"
	_ "legado-mygo/platform/cleartext"
	"legado-mygo/platform/fonts"
	platHost "legado-mygo/platform/host"
	"legado-mygo/platform/qrscan"
	"legado-mygo/platform/volumekeys"
	"legado-mygo/platform/webfetch"
)

func resolveDirs() (dataDir, cacheDir string) {
	if custom := strings.TrimSpace(os.Getenv("LEGADO_DATA_DIR")); custom != "" {
		dataDir = custom
		cacheDir = filepath.Join(custom, "cache")
	} else {
		var err error
		if dataDir, err = mygo.App.Path(mygo.PathUserData); err != nil || dataDir == "" {
			home, _ := os.UserHomeDir()
			dataDir = filepath.Join(home, ".local", "share", "legado-mygo")
		}
		if cacheDir, err = mygo.App.Path(mygo.PathCache); err != nil || cacheDir == "" {
			cacheDir = filepath.Join(dataDir, "cache")
		}
	}
	// For the user alone: the database has the cookies of logins.
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(cacheDir, 0o700)
	return dataDir, cacheDir
}

// registerLinks makes this app the user's handler of legado:// and yuedu://
// links, which unpackaged programs on Linux and Windows need. It does so once
// for each place the program runs from, so that a handler the user picks later
// stays, and never for runs with test data.
func registerLinks(db *store.Store) {
	exe, err := os.Executable()
	if err != nil || os.Getenv("LEGADO_DATA_DIR") != "" {
		return
	}
	const key = "url_schemes_registered_for"
	if last, _, err := db.Setting(key); err != nil || last == exe {
		return
	}
	for _, scheme := range []string{"legado", "yuedu"} {
		if err := mygo.App.RegisterURLScheme(scheme); err != nil {
			return
		}
	}
	_ = db.SetSetting(key, exe)
}

func main() {
	mygo.App.SetName("Legado")
	mygo.App.SetOpenFileExtensions("txt", "epub", "mobi", "azw3", "azw", "json")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	var (
		db     *store.Store
		app    *appui.App
		win    *mygo.Window
		appPtr atomic.Pointer[appui.App]
	)

	// Deep links, shares and files can arrive before the app is constructed.
	// Queue them until WhenReady runs, then deliver on the main thread.
	var pendingMu sync.Mutex
	var pendingFns []func(*appui.App)
	dispatchToApp := func(fn func(*appui.App)) {
		pendingMu.Lock()
		defer pendingMu.Unlock()
		if a := appPtr.Load(); a != nil {
			fn(a)
			return
		}
		pendingFns = append(pendingFns, fn)
	}

	// Register URL and share handlers before Run: MyGo delivers cold-start
	// events after WhenReady for URLs/files, and at launch for shares.
	mygo.App.OnOpenURL(func(u string) {
		dispatchToApp(func(a *appui.App) { a.HandleExternalURL(u) })
	})
	mygo.App.OnOpenShare(func(share mygo.IncomingShare) {
		text := strings.TrimSpace(share.Text)
		if text == "" {
			text = strings.TrimSpace(share.URL)
		}
		if text == "" {
			return
		}
		dispatchToApp(func(a *appui.App) { a.HandleSharedText(text) })
	})

	mygo.App.WhenReady(func() {
		dataDir, cacheDir := resolveDirs()
		dbPath := filepath.Join(dataDir, "legado.db")

		// SQLite gives its other files the mode of this one.
		if f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
			_ = f.Chmod(0o600)
			_ = f.Close()
		}
		var err error
		db, err = store.Open(dbPath)
		if err != nil {
			log.Fatalf("打开数据库失败：%v", err)
		}

		if err := local.MigrateLegacyBooks(db, dataDir); err != nil {
			log.Printf("整理旧版本导入的本地书失败：%v", err)
		}

		eng := source.New(db)
		eng.CacheDir = cacheDir
		eng.Host.WebView = webfetch.New(eng.Net)

		notifier := &platHost.Notifier{}
		eng.Host.Notifier = notifier

		secrets := &platHost.Secrets{}
		eng.Host.Secrets = secrets

		app = appui.New(appui.Config{
			Store:       db,
			Engine:      eng,
			DBPath:      dbPath,
			UserDataDir: dataDir,
			SplitDash:   fonts.NeedsDashSplit(),
			FontFamily:  fonts.ReaderFont,
			SetThemeSource: func(mode string) {
				switch mode {
				case appui.ThemeModeLight:
					mygo.Theme.SetSource(mygo.ThemeLight)
				case appui.ThemeModeDark:
					mygo.Theme.SetSource(mygo.ThemeDark)
				default:
					mygo.Theme.SetSource(mygo.ThemeSystem)
				}
			},
			SystemDark:   mygo.Theme.IsDark,
			ChosenLocale: mygo.App.ChosenLocale,
			SetLocale:    mygo.App.SetLocale,
			SecretsNote: func() string {
				if secrets.MemoryOnly() {
					return locales.MainSecretsMemoryOnly()
				}
				return locales.MainSecretsKeyring()
			},
			OpenURL:       mygo.Shell.OpenExternal,
			Updates:       &update.GitHub,
			CanScanCamera: qrscan.Supported(),
			OpenQRScanner: func(onCode func(string)) (appui.QRScanner, error) {
				s, err := qrscan.Open(win, onCode)
				if err != nil {
					return nil, err
				}
				return s, nil
			},
			CanVolumeKeyPage: volumekeys.Supported(),
			SetVolumeKeyPage: volumekeys.SetActive,
			SetDarkScreen: func(dark bool) {
				style := mygo.BarStyleDark // dark icons
				if dark {
					style = mygo.BarStyleLight
				}
				mygo.SystemBars.SetStyle(style)
			},
			OpenLoginPage: func(ctx context.Context, w *source.WebLogin, ev appui.LoginPageEvents) (appui.LoginPage, error) {
				p, err := webfetch.OpenLogin(ctx, win, webfetch.LoginOptions{
					SourceURL:    w.SourceURL,
					URL:          w.URL,
					UserAgent:    w.UserAgent,
					AllowBadCert: w.AllowBadCert,
					OnURL:        ev.OnURL,
					OnFinish:     ev.OnFinish,
					OnFail:       ev.OnFail,
				})
				if err != nil {
					return nil, err // not a nil *LoginPage, which is not a nil LoginPage
				}
				return p, nil
			},
			OpenBrowserPage: func(ctx context.Context, o appui.BrowserPageOptions, ev appui.LoginPageEvents) (appui.BrowserPage, error) {
				p, err := webfetch.OpenPage(ctx, win, webfetch.PageOptions{
					SourceURL:    o.SourceURL,
					URL:          o.URL,
					UserAgent:    o.UserAgent,
					Cookies:      o.Cookies,
					AllowBadCert: o.AllowBadCert,
					OnURL:        ev.OnURL,
					OnFinish:     ev.OnFinish,
					OnFail:       ev.OnFail,
				})
				if err != nil {
					return nil, err
				}
				return p, nil
			},
		})
		mygo.Theme.OnUpdated(func() {
			app.NotifySystemThemeChanged(mygo.Theme.IsDark())
		})
		app.NotifySystemThemeChanged(mygo.Theme.IsDark())
		volumekeys.SetHandler(app.HandleVolumeKey)
		notifier.SetHandler(app.Toast)
		secrets.OnMemoryFallback = func() {
			app.Toast(locales.MainSecretsFallbackToast(), true)
		}

		// File associations and command-line arguments can describe the same file.
		// De-duplicate by canonical path while an import is active, then forget
		// paths after completion so the same file can be opened again later.
		seenFiles := make(map[string]struct{})
		var seenMu sync.Mutex
		importLocalBatch := func(paths []string) {
			var unique []string
			var keys []string
			seenMu.Lock()
			for _, path := range paths {
				if strings.TrimSpace(path) == "" {
					continue
				}
				abs, err := filepath.Abs(path)
				if err != nil {
					abs = path
				}
				if _, ok := seenFiles[abs]; ok {
					continue
				}
				seenFiles[abs] = struct{}{}
				unique = append(unique, abs)
				keys = append(keys, abs)
			}
			seenMu.Unlock()
			if len(unique) == 0 {
				return
			}
			target := appPtr.Load()
			if target == nil {
				return
			}
			target.ImportLocalFilesDone(unique, func() {
				seenMu.Lock()
				for _, key := range keys {
					delete(seenFiles, key)
				}
				seenMu.Unlock()
			})
		}

		fonts.InitAsync(app.NotifyFontReady)

		// Handle files opened via OS file associations / Android share and CLI
		// launch arguments (SetOpenFileExtensions + MyGo's launchArgs deliver
		// them here). JSON files always open an import preview first.
		mygo.App.OnOpenFile(func(path string) {
			lower := strings.ToLower(path)
			switch {
			case strings.HasSuffix(lower, ".json"):
				if a := appPtr.Load(); a != nil {
					a.OpenSourceJSONFile(path)
				}
			case local.IsSupportedFile(path):
				importLocalBatch([]string{path})
			}
		})

		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     locales.AppName(),
			Width:     1040,
			Height:    740,
			MinWidth:  360,
			MinHeight: 540,
			Content:   myui.View(app.View),
		})

		registerLinks(db)
		mygo.App.OnSecondInstance(func(_ []string, _ string) {
			win.Show()
			win.Focus()
		})

		// Flush links/shares received before the app object existed.
		appPtr.Store(app)
		pendingMu.Lock()
		queued := pendingFns
		pendingFns = nil
		pendingMu.Unlock()
		for _, fn := range queued {
			fn(app)
		}
		mygo.App.OnLocaleChanged(func(lang string) {
			app.NotifyLocaleChanged(lang)
			win.SetTitle(locales.AppName())
		})
		win.OnClose(func(_ *mygo.CloseEvent) {
			if app != nil {
				app.SaveOnClose()
			}
		})
		win.OnFocus(func() { app.SetWindowFocused(true) })
		win.OnBlur(func() { app.SetWindowFocused(false) })
		mygo.App.OnDidBecomeActive(func() { app.SetAppActive(true) })
		mygo.App.OnDidResignActive(func() { app.SetAppActive(false) })
		mygo.Power.OnSuspend(func() { app.SetSuspended(true) })
		mygo.Power.OnResume(func() { app.SetSuspended(false) })

		// CLI initial files and links arrive through MyGo's launchArgs into
		// OnOpenFile and OnOpenURL above, with de-duplication in place.

		// Optional automated desktop screenshot hook for verification scripts.
		if shotPath := strings.TrimSpace(os.Getenv("LEGADO_SCREENSHOT")); shotPath != "" {
			go func() {
				time.Sleep(1200 * time.Millisecond)
				if png, err := win.CapturePage(); err == nil {
					_ = os.WriteFile(shotPath, png, 0o644)
				} else {
					log.Printf("截图失败：%v", err)
				}
				if os.Getenv("LEGADO_QUIT_AFTER_SHOT") != "" {
					mygo.App.Quit()
				}
			}()
		}
	})

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		if app != nil {
			app.SaveOnClose()
			app.FinishUploads()
		}
		if db != nil {
			_ = db.Close()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
