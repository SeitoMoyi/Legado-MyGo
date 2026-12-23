package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type webFileItem struct {
	URL  string
	Name string
}

type detailWebFileState struct {
	files      *myui.Signal[[]webFileItem]
	resolving  *myui.Signal[bool]
	choiceOpen *myui.Signal[bool]

	zipOpen    *myui.Signal[bool]
	zipName    *myui.Signal[string]
	zipEntries *myui.Signal[[]local.ZipBookEntry]

	unsupOpen *myui.Signal[bool]
	unsupName *myui.Signal[string]

	downloading *myui.Signal[bool]
	progress    *myui.Signal[string]

	run         uint64
	resolveRun  uint64
	cancel      context.CancelFunc
	resolveStop context.CancelFunc
	onlineBook  *model.Book
	openAfter   bool
	workDir     string
	zipPath     string
	unsupPath   string
}

func newDetailWebFileState() *detailWebFileState {
	return &detailWebFileState{
		files:       myui.NewSignalFunc([]webFileItem(nil), nil),
		resolving:   myui.NewSignal(false),
		choiceOpen:  myui.NewSignal(false),
		zipOpen:     myui.NewSignal(false),
		zipName:     myui.NewSignal(""),
		zipEntries:  myui.NewSignalFunc([]local.ZipBookEntry(nil), nil),
		unsupOpen:   myui.NewSignal(false),
		unsupName:   myui.NewSignal(""),
		downloading: myui.NewSignal(false),
		progress:    myui.NewSignal(""),
	}
}

func isWebFileBook(b *model.Book) bool {
	return b != nil && !local.IsLocal(b) && b.Type&model.BookWebFile != 0
}

func (a *App) webFileDataDir() string {
	if strings.TrimSpace(a.cfg.UserDataDir) != "" {
		return a.cfg.UserDataDir
	}
	if strings.TrimSpace(a.cfg.DBPath) != "" {
		return filepath.Dir(a.cfg.DBPath)
	}
	return "."
}

func (a *App) webFileSource(b *model.Book) *model.BookSource {
	if b == nil || a.cfg.Store == nil {
		return nil
	}
	src, err := a.cfg.Store.Source(b.Origin)
	if err != nil || src == nil || src.Unsupported() != "" {
		return nil
	}
	return src
}

// startWebFileResolve resolves display file names for a web-file book's
// download URLs in the background. Detail load calls this after Info fills
// DownloadURLs.
func (a *App) startWebFileResolve(b *model.Book) {
	wf := a.webFile
	if wf == nil {
		return
	}
	wf.resolveRun++
	if wf.resolveStop != nil {
		wf.resolveStop()
		wf.resolveStop = nil
	}
	if !isWebFileBook(b) || len(b.DownloadURLs) == 0 {
		wf.files.Set(nil)
		wf.resolving.Set(false)
		return
	}
	urls := append([]string(nil), b.DownloadURLs...)
	items := make([]webFileItem, len(urls))
	for i, u := range urls {
		name := webFileURLFallbackLabel(u)
		items[i] = webFileItem{URL: u, Name: name}
	}
	wf.files.Set(items)
	wf.resolving.Set(true)
	run := wf.resolveRun
	ctx, cancel := context.WithTimeout(context.Background(), bookLoadTimeout)
	wf.resolveStop = cancel
	bSnap := b.Clone()

	go func() {
		defer cancel()
		resolved := make([]webFileItem, len(urls))
		copy(resolved, items)
		src := a.webFileSource(bSnap)
		if src == nil || a.cfg.Engine == nil {
			a.post(func() {
				if run == wf.resolveRun {
					wf.resolving.Set(false)
				}
			})
			return
		}
		for i, u := range urls {
			if ctx.Err() != nil {
				break
			}
			name, err := a.cfg.Engine.ResolveWebFileName(ctx, src, bSnap, u)
			if err == nil && strings.TrimSpace(name) != "" {
				resolved[i].Name = source.SanitizeFileName(name)
			}
		}
		a.post(func() {
			if run != wf.resolveRun || !isWebFileBook(a.detailBook.Peek()) {
				return
			}
			wf.files.Set(resolved)
			wf.resolving.Set(false)
		})
	}()
}

func webFileURLFallbackLabel(raw string) string {
	s := strings.SplitN(raw, ",", 2)[0]
	if i := strings.LastIndex(s, "/"); i >= 0 && i+1 < len(s) {
		s = s[i+1:]
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if s = source.SanitizeFileName(s); s != "" {
		return s
	}
	return raw
}

// resetWebFileForDetail resets stale dialogs/work when the detail book changes.
func (a *App) resetWebFileForDetail() {
	wf := a.webFile
	if wf == nil {
		return
	}
	a.cancelWebFileWork()
	wf.resolveRun++
	if wf.resolveStop != nil {
		wf.resolveStop()
		wf.resolveStop = nil
	}
	wf.files.Set(nil)
	wf.resolving.Set(false)
	wf.choiceOpen.Set(false)
	wf.zipOpen.Set(false)
	wf.unsupOpen.Set(false)
	wf.zipEntries.Set(nil)
	wf.zipPath = ""
	wf.unsupPath = ""
}

func (a *App) cleanupWebFileWorkDir() {
	wf := a.webFile
	if wf == nil || wf.workDir == "" {
		return
	}
	dir := wf.workDir
	wf.workDir = ""
	wf.zipPath = ""
	_ = os.RemoveAll(dir)
}

func (a *App) cancelWebFileWork() {
	wf := a.webFile
	if wf == nil {
		return
	}
	wf.run++
	if wf.cancel != nil {
		wf.cancel()
		wf.cancel = nil
	}
	wf.downloading.Set(false)
	wf.progress.Set("")
	wf.openAfter = false
	wf.onlineBook = nil
	a.cleanupWebFileWorkDir()
}

func (a *App) openWebFileChoices(openAfter bool, forceDialog bool) {
	wf := a.webFile
	if wf == nil || wf.downloading.Peek() {
		return
	}
	b := a.detailBook.Peek()
	if !isWebFileBook(b) {
		return
	}
	items := wf.files.Peek()
	if len(items) == 0 {
		if len(b.DownloadURLs) > 0 {
			wf.openAfter = openAfter
			wf.choiceOpen.Set(true)
			return
		}
		a.Toast(locales.WebFileNoDownloadURL(), true)
		return
	}
	if len(items) == 1 && !forceDialog {
		a.startWebFileDownload(items[0], openAfter)
		return
	}
	wf.openAfter = openAfter
	wf.choiceOpen.Set(true)
}

func (a *App) startWebFileDownload(item webFileItem, openAfter bool) {
	wf := a.webFile
	if wf == nil || a.cfg.Engine == nil || a.cfg.Store == nil {
		return
	}
	b := a.detailBook.Peek()
	if !isWebFileBook(b) {
		return
	}
	src := a.webFileSource(b)
	if src == nil {
		a.Toast(locales.DetailSourceNotFound(), true)
		return
	}
	a.cancelWebFileWork()
	ctx, cancel := context.WithCancel(context.Background())
	wf.cancel = cancel
	wf.run++
	run := wf.run
	wf.onlineBook = b.Clone()
	wf.openAfter = openAfter
	wf.downloading.Set(true)
	wf.progress.Set(locales.WebFileDownloading())
	wf.choiceOpen.Set(false)
	wf.zipOpen.Set(false)
	wf.unsupOpen.Set(false)

	baseDir := filepath.Join(a.webFileDataDir(), "webfiles")
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		wf.downloading.Set(false)
		wf.progress.Set("")
		a.Toast(locales.WebFileSaveFailed(formatError(err)), true)
		return
	}
	// Only one download runs at a time: older folders are left from a crash.
	if old, err := filepath.Glob(filepath.Join(baseDir, "dl-*")); err == nil {
		for _, dir := range old {
			_ = os.RemoveAll(dir)
		}
	}
	workDir, err := os.MkdirTemp(baseDir, "dl-")
	if err != nil {
		wf.downloading.Set(false)
		wf.progress.Set("")
		a.Toast(locales.WebFileSaveFailed(formatError(err)), true)
		return
	}
	wf.workDir = workDir
	bSnap := b.Clone()

	go func() {
		name := source.SanitizeFileName(item.Name)
		var err error
		if name == "" {
			name, err = a.cfg.Engine.ResolveWebFileName(ctx, src, bSnap, item.URL)
			if err != nil {
				a.failWebFileRun(run, workDir, err)
				return
			}
			name = source.SanitizeFileName(name)
		}
		if name == "" {
			name = "download.bin"
		}
		dst := filepath.Join(workDir, name)

		var mu sync.Mutex
		lastPost := time.Time{}
		_, err = a.cfg.Engine.DownloadFile(ctx, src, bSnap, item.URL, dst, source.DefaultWebFileMaxBytes, func(done, total int64) {
			mu.Lock()
			now := time.Now()
			if done != total && now.Sub(lastPost) < 150*time.Millisecond {
				mu.Unlock()
				return
			}
			lastPost = now
			mu.Unlock()
			label := webFileProgressLabel(name, done, total)
			a.post(func() {
				if run == wf.run && wf.downloading.Peek() {
					wf.progress.Set(label)
				}
			})
		})
		if err != nil {
			a.failWebFileRun(run, workDir, err)
			return
		}

		switch {
		case local.IsSupportedFile(name):
			lb, _, err := local.ImportToStorePersistent(a.cfg.Store, dst, a.webFileDataDir())
			if err != nil {
				a.failWebFileRun(run, workDir, err)
				return
			}
			merged, chs, err := mergeWebFileLocalBook(a.cfg.Store, lb, bSnap)
			_ = os.RemoveAll(workDir)
			if err != nil {
				a.failWebFileRun(run, workDir, err)
				return
			}
			a.post(func() {
				if run != wf.run {
					return
				}
				wf.downloading.Set(false)
				wf.progress.Set("")
				wf.workDir = ""
				a.finishWebFileImported(merged, chs)
			})
		case local.IsArchiveFile(name):
			entries, zerr := local.ListZipBookEntries(dst)
			if zerr != nil {
				a.failWebFileRun(run, workDir, zerr)
				return
			}
			if len(entries) == 0 {
				_ = os.RemoveAll(workDir)
				a.post(func() {
					if run != wf.run {
						return
					}
					wf.downloading.Set(false)
					wf.progress.Set("")
					a.Toast(locales.ArchiveZipNoBooks(), true)
				})
				return
			}
			if len(entries) == 1 {
				lb, err := local.ImportZipEntryToStore(ctx, a.cfg.Store, dst, entries[0].Name, a.webFileDataDir())
				if err != nil {
					a.failWebFileRun(run, workDir, err)
					return
				}
				merged, chs, err := mergeWebFileLocalBook(a.cfg.Store, lb, bSnap)
				_ = os.RemoveAll(workDir)
				if err != nil {
					a.failWebFileRun(run, workDir, err)
					return
				}
				a.post(func() {
					if run != wf.run {
						return
					}
					wf.downloading.Set(false)
					wf.progress.Set("")
					wf.workDir = ""
					a.finishWebFileImported(merged, chs)
				})
				return
			}
			a.post(func() {
				if run != wf.run {
					return
				}
				wf.downloading.Set(false)
				wf.progress.Set("")
				wf.zipPath = dst
				wf.zipName.Set(name)
				wf.zipEntries.Set(entries)
				wf.zipOpen.Set(true)
			})
		default:
			a.post(func() {
				if run != wf.run {
					return
				}
				wf.downloading.Set(false)
				wf.progress.Set("")
				wf.unsupPath = dst
				wf.unsupName.Set(name)
				wf.unsupOpen.Set(true)
			})
		}
	}()
}

func webFileProgressLabel(name string, done, total int64) string {
	prog := humanBytes(done)
	if total > 0 {
		prog += " / " + humanBytes(total)
	}
	return locales.WebFileDownloadProgress(name, prog)
}

func (a *App) failWebFileRun(run uint64, workDir string, err error) {
	_ = os.RemoveAll(workDir)
	wf := a.webFile
	a.post(func() {
		if run != wf.run {
			return
		}
		wf.downloading.Set(false)
		wf.progress.Set("")
		wf.openAfter = false
		if !errors.Is(err, context.Canceled) {
			a.Toast(formatError(err), true)
		}
	})
}

func mergeWebFileLocalBook(db *store.Store, lb, online *model.Book) (*model.Book, []*model.Chapter, error) {
	if online == nil {
		chs, err := db.Chapters(lb.URL)
		return lb, chs, err
	}
	merged := lb.Clone()
	if strings.TrimSpace(online.Name) != "" {
		merged.Name = online.Name
	}
	if strings.TrimSpace(online.Author) != "" {
		merged.Author = online.Author
	}
	merged.CoverURL = online.CoverURL
	if strings.TrimSpace(online.Intro) != "" {
		merged.Intro = online.Intro
	}
	chs, err := db.Chapters(merged.URL)
	if err != nil {
		return nil, nil, err
	}
	merged.TotalChapterNum = len(chs)
	if len(chs) > 0 && merged.DurChapterTitle == "" {
		merged.LatestChapterTitle = chs[len(chs)-1].Title
	}
	existing, err := db.BookByName(merged.Name, merged.Author)
	if err != nil {
		return nil, nil, err
	}
	if existing != nil && existing.URL != merged.URL && !local.IsLocal(existing) {
		merged.DurChapterIndex = existing.DurChapterIndex
		merged.DurChapterPos = existing.DurChapterPos
		merged.DurChapterTitle = existing.DurChapterTitle
		if err := db.DeleteBook(existing.URL); err != nil {
			return nil, nil, err
		}
		if err := db.SaveBook(merged); err != nil {
			_ = db.SaveBook(existing)
			return nil, nil, err
		}
	} else if err := db.SaveBook(merged); err != nil {
		return nil, nil, err
	}
	chs, err = db.Chapters(merged.URL)
	if err != nil {
		return nil, nil, err
	}
	return merged, chs, nil
}

func (a *App) finishWebFileImported(b *model.Book, chs []*model.Chapter) {
	if b == nil {
		return
	}
	openAfter := a.webFile.openAfter
	a.webFile.onlineBook = nil
	a.detailBook.Set(b.Clone())
	a.detailChapters.Set(chs)
	a.detailInShelf.Set(true)
	a.detailBusy.Set(false)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)
	a.refreshDetailTitles()
	a.reloadShelf()
	a.Toast(locales.WebFileImported(), false)
	if openAfter && len(chs) > 0 {
		a.openReader(b.Clone(), chs, b.DurChapterIndex, b.DurChapterPos, true)
	}
}

func (a *App) importWebFileZipEntry(entryName string) {
	wf := a.webFile
	if wf == nil || wf.zipPath == "" || a.cfg.Store == nil {
		return
	}
	zipPath := wf.zipPath
	workDir := wf.workDir
	online := wf.onlineBook
	if online == nil {
		online = a.detailBook.Peek()
	}
	wf.zipOpen.Set(false)
	wf.downloading.Set(true)
	wf.progress.Set(locales.WebFileImporting())
	run := wf.run

	go func() {
		lb, err := local.ImportZipEntryToStore(context.Background(), a.cfg.Store, zipPath, entryName, a.webFileDataDir())
		if err != nil {
			a.failWebFileRun(run, workDir, err)
			return
		}
		merged, chs, err := mergeWebFileLocalBook(a.cfg.Store, lb, online)
		_ = os.RemoveAll(workDir)
		if err != nil {
			a.failWebFileRun(run, workDir, err)
			return
		}
		a.post(func() {
			if run != wf.run {
				return
			}
			wf.downloading.Set(false)
			wf.progress.Set("")
			wf.workDir = ""
			a.finishWebFileImported(merged, chs)
		})
	}()
}

func (a *App) webFileSaveUnsupported() {
	wf := a.webFile
	if wf == nil || wf.unsupPath == "" || a.cfg.SaveFilePath == nil {
		return
	}
	path, name := wf.unsupPath, wf.unsupName.Peek()
	wf.unsupOpen.Set(false)
	go func() {
		saved, err := a.cfg.SaveFilePath(name, path)
		if err != nil {
			a.Toast(locales.WebFileSaveFailed(formatError(err)), true)
			return
		}
		if strings.TrimSpace(saved) != "" {
			a.Toast(locales.WebFileSavedTo(saved), true)
		}
	}()
}

func (a *App) webFileOpenUnsupportedExternal() {
	wf := a.webFile
	if wf == nil || wf.unsupPath == "" || a.cfg.OpenFile == nil {
		return
	}
	path := wf.unsupPath
	wf.unsupOpen.Set(false)
	go func() {
		if err := a.cfg.OpenFile(path); err != nil {
			a.Toast(locales.WebFileOpenFailed(formatError(err)), true)
		}
	}()
}

// detailWebFilePanel replaces the chapter directory for web-file books.
func (a *App) detailWebFilePanel() {
	wf := a.webFile
	if wf == nil {
		return
	}
	kit.Card(false, func() {
		myui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(10)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Text(locales.WebFilePanelTitle()).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1))
				myui.Show(wf.resolving, func() {
					myui.Text(locales.WebFileResolving()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				}, func() {
					myui.Text(func() string {
						return locales.WebFileFileCount(len(wf.files.Get()))
					}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
			myui.Show(func() bool { return len(wf.files.Get()) > 0 }, func() {
				myui.Dynamic(func() {
					for _, it := range wf.files.Get() {
						item := it
						label := item.Name + " · " + item.URL
						myui.ButtonBase().Label(label).OnClick(func() {
							a.startWebFileDownload(item, false)
						}).Disabled(func() bool { return wf.downloading.Get() }).Style(
							s.Width(s.Fill), s.Padding(10, 12), s.Radius(kit.RadiusXL),
							s.Background(s.Palette.Surface), s.Cursor(s.CursorPointer),
						).Children(func() {
							myui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
								myui.Text(item.Name).Style(s.FontSize(13), s.TextColor(s.Palette.Text), s.SingleLine(true))
								myui.Text(item.URL).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							})
						})
					}
				})
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.WebFileChooseAndDownload()).Label(locales.WebFileChooseAndDownload()).
					Disabled(func() bool { return wf.downloading.Get() }).
					OnClick(func() { a.openWebFileChoices(false, true) })
			})
			myui.Show(wf.downloading, func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						myui.Spinner().Label(locales.WebFileDownloading()).Style(s.Width(14), s.Height(14), s.NoShrink(true))
						myui.Text(func() string { return wf.progress.Get() }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
					})
					kit.PlainButton(locales.WebFileCancel()).Label(locales.WebFileCancel()).OnClick(a.cancelWebFileWork)
				})
			})
		})
	})
}

func (a *App) webFileDialogs() {
	wf := a.webFile
	if wf == nil {
		return
	}
	keyboardDialog(wf.choiceOpen, func(panel myui.Element) {
		panel.Style(s.Width(420), s.MaxWidth(s.Percent(92)))
		myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			myui.Text(locales.WebFileChooseTitle()).Style(s.FontSize(17), s.FontWeight(s.Semibold))
			myui.Text(locales.WebFileChooseBody()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			myui.Show(func() bool { return len(wf.files.Get()) == 0 }, func() {
				myui.Text(locales.WebFileResolving()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			})
			myui.Dynamic(func() {
				for _, it := range wf.files.Get() {
					item := it
					kit.ListRowLabeled(kit.FileText(), item.Name, item.URL, nil, item.Name, func() {
						wf.choiceOpen.Set(false)
						a.startWebFileDownload(item, wf.openAfter)
					})
				}
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(func() {
					wf.choiceOpen.Set(false)
				})
			})
		})
	})

	keyboardDialog(wf.zipOpen, func(panel myui.Element) {
		panel.Style(s.Width(420), s.MaxWidth(s.Percent(92)))
		myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			myui.Text(locales.ArchiveZipChooseTitle()).Style(s.FontSize(17), s.FontWeight(s.Semibold))
			myui.Text(func() string { return locales.ArchiveZipChooseBody(wf.zipName.Get()) }).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			myui.Dynamic(func() {
				for _, e := range wf.zipEntries.Get() {
					entry := e
					label := locales.ArchiveZipEntryA11y(entry.Name)
					kit.ListRowLabeled(kit.FileText(), entry.Name, humanBytes(int64(entry.Size)), nil, label, func() {
						a.importWebFileZipEntry(entry.Name)
					})
				}
			})
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(func() {
					wf.zipOpen.Set(false)
					wf.run++
					a.cleanupWebFileWorkDir()
				})
			})
		})
	})

	keyboardDialog(wf.unsupOpen, func(panel myui.Element) {
		panel.Style(s.Width(420), s.MaxWidth(s.Percent(92)))
		myui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			myui.Text(locales.WebFileUnsupportedTitle()).Style(s.FontSize(16), s.FontWeight(s.Semibold))
			myui.Text(func() string { return locales.WebFileUnsupportedBody(wf.unsupName.Get()) }).Style(s.FontSize(14))
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(func() {
					wf.unsupOpen.Set(false)
				})
				kit.PlainButton(locales.WebFileOpenExternal()).Label(locales.WebFileOpenExternal()).OnClick(a.webFileOpenUnsupportedExternal)
				kit.PlainPrimaryButton(locales.WebFileSaveToLocal()).Label(locales.WebFileSaveToLocal()).OnClick(a.webFileSaveUnsupported)
			})
		})
	})
}
