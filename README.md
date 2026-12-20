# Legado MyGo

A novel reader for Android and Linux, written in Go with the [MyGo](https://github.com/egoist/mygo) UI framework. It is a rewrite of the Android app [Legado](https://github.com/CCSSNE/legado) and uses the same book-source rules and backup files. The app's interface is in Simplified Chinese.

**Status:** version 0.1.0, not released. Milestone 1 (all 21 items) and the UI/UX redesign are complete and verified on a Linux desktop, an Android 16 emulator, and a real Android (arm64) phone. Milestone 2 is currently paused while focusing on real book source testing and fixes. See [docs/progress.md](docs/progress.md) for what is done, untested, and deferred.

## What it does

- **Book sources:** runs Legado rules (CSS, XPath, JSONPath, regex, JavaScript with `java.*` methods), with login, human verification, grouping, batch actions and a debug page
- **Finding books:** search across sources, explore pages, and switching a book to another source
- **Reading:** page turning or continuous scrolling, fonts, spacing, day and night themes, tap zones, replacement rules, Simplified/Traditional conversion, bookmarks, dictionary
- **Local books:** TXT (with custom TOC rules and long-chapter splitting) and EPUB (including embedded illustrations with tap-to-preview)
- **Offline:** download chapters for reading without a network
- **Languages:** Simplified Chinese, English, or follow the system; switch live in Settings
- **Sync:** back up and restore through WebDAV or a file, and sync reading progress with the Android app

Differences from the Android app are listed in [docs/differences.md](docs/differences.md).

## Build

You need Go 1.27.5 or later and the MyGo command. Pin this version, because `@latest` installs an older one:

```sh
go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.14
```

On Linux, the hidden web pages need WebKitGTK 6.0. Android builds need JDK 21, and Android SDK 36 with NDK 29.

```sh
mygo build -platform linux/amd64   -o dist .
mygo build -platform android/arm64 -o dist .   # phones, Android 10 or later
mygo build -platform android/amd64 -o dist .   # emulator
```

## Automatic builds

`.github/workflows/build.yml` tests, then builds Linux, Windows, macOS (universal) and Android arm64 on every push to `main`, and attaches the packages to a GitHub release when a `v*` tag is pushed. Not yet verified on GitHub. The macOS app is unsigned and the Android APK uses a fresh debug key, so it cannot update over the one on your phone. iOS is not built: it needs an Apple signing certificate and an untested iOS port of the web-page plugin.

## Run and test

```sh
go run .                                   # desktop app
LEGADO_DATA_DIR=/some/empty/dir go run .   # with separate data, so yours is untouched
go run ./cmd/legado                        # command-line rule debugger; prints its help

go vet ./... && go test ./...
go test -race ./core/... ./app/ui
```

Tests use local fake websites and need no network.

| Variable | Effect |
|---|---|
| `LEGADO_DATA_DIR` | Keep the database and files in this folder |
| `LEGADO_SCREENSHOT` | Save a picture of the window to this path |
| `LEGADO_QUIT_AFTER_SHOT` | Quit after that picture |

## Layout

| Path | Contents |
|---|---|
| `main.go`, `mygo.json` | Start-up and packaging |
| `app/ui`, `app/typeset` | Screens; page layout of text |
| `core/` | Rule engine, network, storage, downloads, backup. Does not import MyGo |
| `platform/` | Hidden web pages, fonts and other parts that differ by system |
| `cmd/legado` | Command-line rule debugger |
| `cmd/webfetch-e2e` | App that tests hidden web pages on a device |
| `assets/` | App icon (`icon.svg` is the source of `icon.png`) |
| `testdata/` | Sample books and sources, and answers from the original Java libraries |
| `locales/` | zh-Hans and English UI text catalogs (MyGo i18n) |
| `docs/` | Progress and differences from Android |

Working on the code, by hand or with an AI agent: read [AGENTS.md](AGENTS.md) first.

## Licence

GPL-3.0. Projects this one is based on are credited in [NOTICE.md](NOTICE.md).
