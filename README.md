<p align="center">
  <img src="assets/icon.png" alt="Legado MyGo" width="128" height="128">
</p>

<h1 align="center">Legado MyGo</h1>

<p align="center">
  <b>English</b> | <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <img alt="Android" src="https://img.shields.io/badge/Android-10%2B-3DDC84?logo=android&logoColor=white">
  <img alt="Linux" src="https://img.shields.io/badge/Linux-amd64-FCC624?logo=linux&logoColor=black">
  <img alt="Windows" src="https://img.shields.io/badge/Windows-amd64-0078D4?logo=windows&logoColor=white">
  <img alt="iOS" src="https://img.shields.io/badge/iOS-experimental-lightgrey?logo=apple&logoColor=white">
  <img alt="macOS" src="https://img.shields.io/badge/macOS-universal-000000?logo=apple&logoColor=white">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white">
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/License-GPL--3.0-blue"></a>
  <a href="https://github.com/SeitoMoyi/Legado-MyGo/actions/workflows/build.yml"><img alt="Build" src="https://github.com/SeitoMoyi/Legado-MyGo/actions/workflows/build.yml/badge.svg"></a>
</p>

A novel reader written in Go with the [MyGo](https://github.com/egoist/mygo) UI framework. It is a rewrite of the Android app [Legado](https://github.com/CCSSNE/legado) and uses the same book-source rules and backup files. The interface is in Simplified Chinese or English.

**Status:** version 0.3.0. Milestone 1 (all 21 items) and the UI/UX redesign are complete and verified on a Linux desktop, an Android 16 emulator, and a real Android (arm64) phone. Milestone 2 (19 items) was checked on an Android 16 emulator and a real Android 15 phone, with test sites rather than real ones. Windows and macOS packages are built by CI but have not been run by the author. An unsigned iOS `.ipa` is built by CI as an experiment; it is untested and the web-page features probably do not work on it. See [docs/progress.md](docs/progress.md) for what is done, untested, and deferred.

## Download

Packages for Android, Linux, Windows and macOS are on the [Releases](https://github.com/SeitoMoyi/Legado-MyGo/releases) page.

## What it does

- **Book sources:** runs Legado rules (CSS, XPath, JSONPath, regex, JavaScript with `java.*` methods), with login, human verification, grouping, batch actions, an editor, a source check, rule subscriptions and a debug page
- **Finding books:** search across sources, explore pages, switching a book to another source, changing covers, and importing book lists
- **Reading:** page turning or continuous scrolling, fonts, spacing, day and night themes, tap zones, replacement rules, Simplified/Traditional conversion, bookmarks, dictionary, search in the book, chapter editing, auto reading, two pages, background pictures
- **Local books:** TXT (with custom TOC rules and long-chapter splitting), EPUB (with furigana, and embedded illustrations with tap-to-preview), and MOBI/AZW3 without DRM; also from a ZIP or RAR, or a WebDAV folder
- **Offline:** download chapters for reading without a network; export books as TXT or EPUB
- **Languages:** Simplified Chinese, English, or follow the system; switch live in Settings
- **Sync:** back up and restore through WebDAV or a file, and sync reading progress with the Android app
- **Updates:** tells you when a new version is out; it asks GitHub at most once a day and can be turned off

Differences from the Android app are listed in [docs/differences.md](docs/differences.md).

## Build

You need Go 1.27.5 or later and the MyGo command. Pin this version, because `@latest` installs an older one:

```sh
go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.16
```

On Linux, the hidden web pages need WebKitGTK 6.0. Android builds need JDK 21, and Android SDK 36 with NDK 29.

```sh
mygo build -platform linux/amd64   -o dist .
mygo build -platform android/arm64 -o dist .   # phones, Android 10 or later
mygo build -platform android/amd64 -o dist .   # emulator
```

## Automatic builds

`.github/workflows/build.yml` tests, then builds Linux, Windows, macOS (universal) and Android arm64 on every push to `main`, and attaches the packages to a GitHub release when a `v*` tag is pushed. The tag must match the version in `mygo.json`; the release text is `docs/releases/<tag>.md`. The macOS app is unsigned. Android releases are signed with the project's key, kept in the repository secret `ANDROID_KEYSTORE_BASE64`, so a new version installs over an older one. Version 0.1.0 was signed with a temporary key: back up in the app, uninstall it once, install the new version and restore. In a fork without the secret, the APK gets a temporary key. The iOS `.ipa` is unsigned, so it must be re-signed by a sideloading tool, and it is untested: the web-page plugin has no iOS version, so web login and some sources probably fail.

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
