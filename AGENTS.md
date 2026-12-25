# Working on Legado MyGo

Read first: [docs/progress.md](docs/progress.md) (done, missing, next) and [docs/differences.md](docs/differences.md) (deliberate differences from Android; do not "fix" these).

## Decisions already made

- The Android app (CCSSNE/legado, commit `aa8819f`) is the standard for behaviour. When unsure, read its code. Do not translate it line by line.
- These must stay compatible with Android: source rules, URL rules, `java.*` methods, backup files, progress files.
- For a new part, prefer in this order: MyGo component or official plugin, a Go library with a suitable licence, own code.
- No code for one particular website. If a source is badly written, change the source. If the engine differs from Android, fix the engine.
- Do not build features listed under 不做 in progress.md. Keep their data when restoring and writing backups.
- Login secrets go to the system credential store, never into SQLite, logs or error texts.
- Never commit tokens, accounts, cookies or real backups.
- Do not copy code from Philogag/legado-go or arickxuan/legado-go: they have no licence.

## Code map

- `core/model` data types; `core/store` SQLite; `core/source` search, details, contents and text flow; `core/rule` CSS, XPath, JSONPath, regex; `core/script` JavaScript (goja) and the `java.*` bridge; `core/jre` Java-compatible regex, JSON and URL; `core/net` requests, cookies, rate limits; `core/host` interfaces to the platform; `core/content` replacement rules and Simplified/Traditional; `core/local` TXT, EPUB, MOBI/AZW3 and picking books out of a ZIP or RAR; `core/archive` safe unpacking; `core/ttf` font parsing for `queryTTF`; `core/export` TXT and EPUB export; `core/remote` books on WebDAV; `core/download` offline cache; `core/backup` backup files, WebDAV, progress sync.
- `app/ui` has one `*App` holding signals. `app.go` is the shell and tabs; `reader.go` is the reader; `prefs.go` holds reader settings, saved as JSON under `reader_prefs_v1`; `source_switch.go` is a good example of a dialog with cancellable work. The reader is split further: `reader_autoread.go`, `reader_double.go`, `reader_bg.go`, `reader_pay.go`, `reader_next.go` (next chapter for auto reading), `reader_anim.go` (page turns), `reader_colors.go`. `app_bg.go` and `kit/surface.go` make the colors for a custom interface background.
- `main.go` connects platform parts to `appui.Config`.

## Rules for the code

1. Touch signals only on the UI goroutine. Background work returns through `a.post(func(){...})`, with a run counter or context so that late answers are dropped.
2. Slow database or network work must not block the UI goroutine.
3. SQLite has one connection. Inside an `s.tx` callback use only the `tx`, or it deadlocks.
4. Never edit a shipped migration in `core/store/schema.go`; append one.
5. Keep unknown JSON fields (the `extra` columns) and write them back.
6. Show errors to the user in the app language (Chinese source text, English via the catalog). No dead buttons and no placeholder features.
7. Layout must work at 360 px wide and on a wide window (720 or more). Touch comes first. Give controls a `Label`.
8. Dialogs with text fields use `keyboardDialog`, so the phone keyboard does not cover them. Wrap form fields in `myui.Field(label, ...)`: a placeholder alone disappears once the field is filled. Make text boxes with `textInput`/`textArea`, so that the keyboard's Enter key does not miss the word still being typed, and call `leaveTextOnTap` in any other overlay that has one, or the keyboard stays open after a tap on a button that goes away.
9. App text is written in Simplified Chinese and wrapped for i18n; add the English entry in `locales/en.json` and regenerate `locales/catalog_gen.go` (`mygo i18n check -generated` must pass). Code, comments and commit messages are short plain English.

## Known traps

- **MyGo:** locked to v1.0.0-beta.16; `@latest` gives v0.11.1. Read its source in the module cache and do not guess an API. After an upgrade, check fonts, hidden web pages, layout and drawing on a real phone again. Never set `MYGO_PARTIAL=1`: the Adreno 730 draws partial frames wrong.
- **Drawing:** `Draw` does not follow signals. Use `Peek` inside it and call `Repaint` from an `Effect`.
- **goja:** running top-level `let`/`const` twice in one runtime fails. A stuck regex stops only through regexp2's match timeout. Sources often swallow errors in `try/catch`, so unsupported Java calls must also go to the debug log.
- **Android web pages:** MyGo's hidden page cannot read cookies there, so `platform/webfetch` has its own Kotlin plugin.
- **Android fonts:** the system serif font is not found by name, and loading the whole TTC picks Japanese shapes. `platform/fonts` picks "Noto Serif CJK SC" by its index and has its own Kotlin plugin register it by file: `ui.RegisterFont` takes the bytes, copies them several times and keeps 24 MB. The plugin reads a private field of MyGo's `Text`; a test fails when an upgrade changes it.
- **Dashes on Android:** the second half of “——” (U+2014) or “――” (U+2015, common in Japanese books) overlaps the next letter unless it is split into runs of different styles before layout (`typeset.BuildSpans`).
- **Hidden failures:** automatic progress sync does not show errors; the daily backup shows them through `backupState.noteAutoBackup`. When changing them, test a missing folder, a slow server and closing the app.
- **Builds:** `mygo build` ignores `GOFLAGS=-overlay`.
- **Updates on Android:** they need the same signing key, now `~/.android/debug.keystore`. Do not delete it. GitHub builds take the same key from the secret `ANDROID_KEYSTORE_BASE64`; `.github/scripts/android-key.sh` puts it in place and checks the signature.

## Testing

- A feature needs tests of its logic and UI tests that click what a user clicks, then check the screen and the database. See `newTestApp`, `click`, `fill`, `settle`, `waitUntil` in `app/ui/ui_test.go` and `search_switch_test.go`.
- Break the code briefly to see that a new test can fail.
- GitHub runs the tests with fewer cores and other fonts (DejaVu Sans and Noto CJK). Before a release, run the UI tests that way too: `GOMAXPROCS=2` and a `FONTCONFIG_FILE` that lists only those fonts.
- Before finishing: `gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `go test -race ./core/... ./app/ui`.
- Look at UI changes on the Linux app and in an Android emulator. Passing tests is not enough.
- Run the app with `LEGADO_DATA_DIR` set to an empty folder, so the user's own data is untouched.
- Start the emulator with `-gpu host` when judging smoothness. Software drawing freezes for seconds and looks like a scrolling bug.

## Finishing

Update progress.md in the same commit, and differences.md (short, in Chinese) when behaviour differs from Android on purpose. Commit locally; push or publish only when the user asks.
