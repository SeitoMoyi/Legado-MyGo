package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/backup"
	"legado-mygo/core/content"
	"legado-mygo/core/download"
	"legado-mygo/core/export"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

type exportUI struct {
	app *App

	open         *myui.Signal[bool]
	book         *model.Book // UI goroutine only
	summary      *myui.Signal[string]
	format       *myui.Signal[string]
	charset      *myui.Signal[string]
	useReplace   *myui.Signal[bool]
	includeTitle *myui.Signal[bool]
	custom       *myui.Signal[bool]
	scope        *myui.Signal[string]
	epubSize     *myui.Signal[string]
	fileRule     *myui.Signal[string]
	episodeRule  *myui.Signal[string]
	toWebDAV     *myui.Signal[bool]
	errText      *myui.Signal[string]

	missingOpen *myui.Signal[bool]
	missingBody *myui.Signal[string]
	pending     *exportPlan // UI goroutine only

	progressOpen *myui.Signal[bool]
	status       *myui.Signal[string]
	ratio        *myui.Signal[float64]
	saving       *myui.Signal[bool]

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	runID   int
}

type exportPlan struct {
	book       *model.Book
	selected   []*model.Chapter
	all        []*model.Chapter
	opts       export.Options
	missingIdx []int // zero-based positions in book.selected of uncached non-volume chapters
}

func newExportUI(a *App) *exportUI {
	return &exportUI{
		app:          a,
		open:         myui.NewSignal(false),
		summary:      myui.NewSignal(""),
		format:       myui.NewSignal(export.FormatTXT),
		charset:      myui.NewSignal(export.DefaultCharset),
		useReplace:   myui.NewSignal(true),
		includeTitle: myui.NewSignal(true),
		custom:       myui.NewSignal(false),
		scope:        myui.NewSignal(""),
		epubSize:     myui.NewSignal("100"),
		fileRule:     myui.NewSignal(""),
		episodeRule:  myui.NewSignal(""),
		toWebDAV:     myui.NewSignal(false),
		errText:      myui.NewSignal(""),
		missingOpen:  myui.NewSignal(false),
		missingBody:  myui.NewSignal(""),
		progressOpen: myui.NewSignal(false),
		status:       myui.NewSignal(""),
		ratio:        myui.NewSignal(0.0),
		saving:       myui.NewSignal(false),
	}
}

func exportBoolSetting(get func(string) (string, bool), key string, def bool) bool {
	v, ok := get(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return parsed
}

func (e *exportUI) openForBook(b *model.Book) {
	if b == nil || e.app.cfg.Store == nil {
		return
	}
	e.mu.Lock()
	already := e.running
	e.mu.Unlock()
	if already {
		e.progressOpen.Set(true)
		return
	}
	book := b.Clone()
	e.book = book
	st := e.app.cfg.Store
	get := func(key string) (string, bool) {
		v, ok, _ := st.Setting(key)
		return v, ok
	}
	if v, ok := get(model.SettingExportType); ok && v == "1" {
		e.format.Set(export.FormatEPUB)
	} else {
		e.format.Set(export.FormatTXT)
	}
	cs := export.DefaultCharset
	if v, ok := get(model.SettingExportCharset); ok && strings.TrimSpace(v) != "" {
		cs = strings.TrimSpace(v)
	}
	e.charset.Set(cs)
	e.useReplace.Set(exportBoolSetting(get, model.SettingExportUseReplace, true))
	e.includeTitle.Set(!exportBoolSetting(get, model.SettingExportNoChapterName, false))
	e.custom.Set(exportBoolSetting(get, model.SettingEnableCustomExport, false))
	e.scope.Set("")
	if v, ok := get(model.SettingExportScope); ok {
		e.scope.Set(v)
	}
	e.epubSize.Set("100")
	if v, ok := get(model.SettingExportEpubSize); ok && strings.TrimSpace(v) != "" {
		e.epubSize.Set(strings.TrimSpace(v))
	}
	e.fileRule.Set("")
	if v, ok := get(model.SettingBookExportFileName); ok {
		e.fileRule.Set(v)
	}
	e.episodeRule.Set("")
	if v, ok := get(model.SettingEpisodeExportFileName); ok {
		e.episodeRule.Set(v)
	}
	e.toWebDAV.Set(exportBoolSetting(get, model.SettingExportToWebDAV, false))
	e.errText.Set("")
	e.summary.Set(locales.ExportBookSummaryLoading())
	e.open.Set(true)

	var detailChs []*model.Chapter
	if cur := e.app.detailBook.Peek(); cur != nil && cur.URL == book.URL {
		for _, ch := range e.app.detailChapters.Peek() {
			detailChs = append(detailChs, ch.Clone())
		}
	}
	go func() {
		chs := e.loadChapters(book, detailChs)
		cached, total := 0, 0
		for _, ch := range chs {
			if ch.IsVolume {
				continue
			}
			total++
			if raw, ok, _ := st.Content(ch); ok && strings.TrimSpace(raw) != "" {
				cached++
			}
		}
		a := e.app
		a.post(func() {
			if e.book != book {
				return
			}
			if local.IsLocal(book) {
				e.summary.Set(locales.ExportBookSummaryLocal(len(chs)))
			} else {
				e.summary.Set(locales.ExportBookSummary(len(chs), cached, total-cached))
			}
		})
	}()
}

func (e *exportUI) loadChapters(book *model.Book, detailChs []*model.Chapter) []*model.Chapter {
	if e.app.cfg.Store != nil {
		if chs, err := e.app.cfg.Store.Chapters(book.URL); err == nil && len(chs) > 0 {
			return chs
		}
	}
	return detailChs
}

func (e *exportUI) options() export.Options {
	return export.Options{
		Format:              e.format.Peek(),
		Charset:             strings.TrimSpace(e.charset.Peek()),
		UseReplace:          e.useReplace.Peek(),
		NoChapterName:       !e.includeTitle.Peek(),
		ParagraphIndent:     export.DefaultParagraphIndent,
		FileNameRule:        strings.TrimSpace(e.fileRule.Peek()),
		EpisodeFileNameRule: strings.TrimSpace(e.episodeRule.Peek()),
		CustomExport:        e.custom.Peek(),
		Scope:               strings.TrimSpace(e.scope.Peek()),
		EpubSize:            parsePositiveInt(e.epubSize.Peek(), 0),
		ToWebDAV:            e.toWebDAV.Peek(),
	}
}

func parsePositiveInt(v string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func (e *exportUI) submitOptions() {
	if e.book == nil || e.app.cfg.Store == nil {
		return
	}
	opts := e.options()
	if opts.CustomExport && strings.TrimSpace(opts.Scope) != "" {
		if _, err := export.ParseScope(opts.Scope); err != nil {
			e.errText.Set(locales.ExportBookScopeInvalid())
			return
		}
	}
	if opts.Format == export.FormatEPUB && opts.CustomExport && opts.EpubSize < 1 {
		e.errText.Set(locales.ExportBookEpubSizeInvalid())
		return
	}
	if opts.Format == export.FormatTXT {
		if err := export.ValidateCharset(opts.Charset); err != nil {
			e.errText.Set(locales.ExportBookCharsetInvalid(opts.Charset))
			return
		}
	}
	e.errText.Set("")
	book := e.book.Clone()
	var detailChs []*model.Chapter
	if cur := e.app.detailBook.Peek(); cur != nil && cur.URL == book.URL {
		for _, ch := range e.app.detailChapters.Peek() {
			detailChs = append(detailChs, ch.Clone())
		}
	}
	st := e.app.cfg.Store
	e.open.Set(false)
	go func() {
		chs := e.loadChapters(book, detailChs)
		sel, err := export.SelectChapters(chs, opts)
		if err != nil || len(sel) == 0 {
			e.app.post(func() { e.app.Toast(locales.ExportBookNoChapters(), true) })
			return
		}
		var missingIdx []int
		for i, ch := range sel {
			if ch.IsVolume {
				continue
			}
			raw, ok, _ := st.Content(ch)
			if !ok || strings.TrimSpace(raw) == "" {
				missingIdx = append(missingIdx, i)
			}
		}
		plan := &exportPlan{book: book, selected: sel, all: chs, opts: opts, missingIdx: missingIdx}
		e.app.post(func() {
			e.pending = plan
			if len(missingIdx) > 0 && !local.IsLocal(book) {
				e.missingBody.Set(locales.ExportBookMissingBody(len(missingIdx)))
				e.missingOpen.Set(true)
			} else {
				e.startRun(plan, false)
			}
		})
	}()
}

func (e *exportUI) startRun(plan *exportPlan, downloadFirst bool) {
	if plan == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		cancel()
		return
	}
	e.running = true
	e.runID++
	id := e.runID
	e.cancel = cancel
	e.mu.Unlock()

	e.missingOpen.Set(false)
	e.open.Set(false)
	e.saving.Set(false)
	e.ratio.Set(0)
	e.status.Set(locales.ExportBookProgressPrepare())
	e.progressOpen.Set(true)
	go e.runExport(ctx, id, plan, downloadFirst)
}

func (e *exportUI) cancelRun() {
	e.mu.Lock()
	cancel := e.cancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *exportUI) cancelAll() {
	e.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *exportUI) finishRun(id int) {
	e.mu.Lock()
	if e.runID != id {
		e.mu.Unlock()
		return
	}
	e.running = false
	e.cancel = nil
	e.mu.Unlock()
	e.progressOpen.Set(false)
	e.saving.Set(false)
}

func (e *exportUI) persistSettings(opts export.Options) {
	st := e.app.cfg.Store
	if st == nil {
		return
	}
	exportType := "0"
	if opts.Format == export.FormatEPUB {
		exportType = "1"
	}
	pairs := [][2]string{
		{model.SettingExportType, exportType},
		{model.SettingExportCharset, opts.Charset},
		{model.SettingExportUseReplace, strconv.FormatBool(opts.UseReplace)},
		{model.SettingExportNoChapterName, strconv.FormatBool(opts.NoChapterName)},
		{model.SettingEnableCustomExport, strconv.FormatBool(opts.CustomExport)},
		{model.SettingExportToWebDAV, strconv.FormatBool(opts.ToWebDAV)},
		{model.SettingBookExportFileName, opts.FileNameRule},
		{model.SettingEpisodeExportFileName, opts.EpisodeFileNameRule},
		{model.SettingExportScope, opts.Scope},
		{model.SettingExportEpubSize, strconv.Itoa(opts.EpubSize)},
	}
	for _, kv := range pairs {
		_ = st.SetSetting(kv[0], kv[1])
	}
}

var errExportSaveCanceled = errors.New("export save canceled by user")

func (e *exportUI) runExport(ctx context.Context, id int, plan *exportPlan, downloadFirst bool) {
	a := e.app
	st := a.cfg.Store
	e.persistSettings(plan.opts)
	book := plan.book.Clone()
	opts := plan.opts

	tmpDir, err := e.makeTempDir()
	if err != nil {
		e.finishWithError(id, err)
		return
	}
	defer os.RemoveAll(tmpDir)

	extraFiles := map[string]string{}
	if downloadFirst && !local.IsLocal(book) && len(plan.missingIdx) > 0 {
		if err := e.downloadMissing(ctx, id, plan, tmpDir, extraFiles); err != nil {
			if errors.Is(err, context.Canceled) {
				e.finishCanceled(id)
			} else {
				e.finishWithError(id, err)
			}
			return
		}
	}
	if err := ctx.Err(); err != nil {
		e.finishCanceled(id)
		return
	}

	var src *model.BookSource
	if st != nil {
		src, _ = st.Source(book.Origin)
	}
	var ruleSet content.RuleSet
	if opts.UseReplace && book.UseReplaceRule() && st != nil {
		ruleSet.Content, _ = st.EnabledReplaceRulesForContent(book.Name, book.Origin)
		ruleSet.Title, _ = st.EnabledReplaceRulesForTitle(book.Name, book.Origin)
	}
	deps := export.Deps{
		Content: func(ch *model.Chapter) (string, bool, error) {
			if p, ok := extraFiles[ch.URL]; ok {
				data, err := os.ReadFile(p)
				if err == nil {
					return string(data), true, nil
				}
			}
			if st != nil {
				return st.Content(ch)
			}
			return "", false, nil
		},
		Cover: func(ctx context.Context) ([]byte, error) {
			if a.covers == nil {
				return nil, nil
			}
			return a.covers.getRaw(ctx, coverRefForBook(book))
		},
		Image: func(ctx context.Context, ch *model.Chapter, absURL string) ([]byte, error) {
			if a.cfg.Engine == nil || a.reader == nil {
				return nil, nil
			}
			return a.reader.images.imageStore().Get(ctx, src, book, absURL)
		},
		Rules: ruleSet,
		DisableRule: func(rule *model.ReplaceRule) error {
			if st != nil && rule != nil {
				return st.SetReplaceRuleEnabled(rule.ID, false)
			}
			return nil
		},
	}
	if local.IsLocal(book) {
		deps.Local = func(ch *model.Chapter) (string, error) { return local.Content(book, ch) }
	}
	parts, err := export.PlanParts(book, plan.selected, opts)
	if err != nil {
		e.finishWithError(id, err)
		return
	}

	var (
		savedCount     int
		webdavErr      string
		webdavNotSetup bool
	)
	suffix := export.FormatTXT
	if opts.Format == export.FormatEPUB {
		suffix = export.FormatEPUB
	}

	for pi, part := range parts {
		if err := ctx.Err(); err != nil {
			e.finishCanceled(id)
			return
		}
		partIdx, totalParts, partChapters := pi+1, len(parts), len(part.Chapters)
		partPath := filepath.Join(tmpDir, fmt.Sprintf("part_%d.%s", partIdx, suffix))
		f, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			e.finishWithError(id, err)
			return
		}
		writeDeps := deps
		writeDeps.Progress = func(done, total int) {
			if total > 50 && done%10 != 0 && done != total {
				return
			}
			if total < 1 {
				total = 1
			}
			ratio := (float64(partIdx-1) + float64(done)/float64(total)) / float64(totalParts)
			e.postProgress(id, locales.ExportBookProgressPart(partIdx, totalParts, done, partChapters), ratio, false)
		}
		if opts.Format == export.FormatEPUB {
			err = export.WriteEPUB(ctx, f, book, part.Chapters, opts, writeDeps)
		} else {
			err = export.WriteTXT(ctx, f, book, part.Chapters, opts, writeDeps)
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(partPath)
			if errors.Is(err, context.Canceled) {
				e.finishCanceled(id)
			} else {
				e.finishWithError(id, err)
			}
			return
		}

		e.postProgress(id, locales.ExportBookProgressSaving(), float64(partIdx-1)/float64(totalParts), true)
		saveFn := a.cfg.SaveFilePath
		if saveFn == nil {
			err = errors.New("save dialog unavailable")
		} else {
			var savedTo string
			savedTo, err = saveFn(part.FileName, partPath)
			if err == nil && savedTo == "" {
				err = errExportSaveCanceled
			}
		}
		if err != nil {
			_ = os.Remove(partPath)
			if errors.Is(err, errExportSaveCanceled) || errors.Is(err, context.Canceled) {
				e.finishCanceled(id)
			} else {
				e.finishWithError(id, err)
			}
			return
		}
		savedCount++

		if opts.ToWebDAV {
			if ctx.Err() != nil {
				_ = os.Remove(partPath)
				e.finishCanceled(id)
				return
			}
			e.postProgress(id, locales.ExportBookProgressWebDAV(), float64(partIdx-1)/float64(totalParts), true)
			uerr := e.uploadToWebDAV(ctx, part.FileName, partPath)
			if uerr != nil {
				if errors.Is(uerr, backup.ErrWebDAVNotConfigured) {
					webdavNotSetup = true
				} else {
					webdavErr = formatError(uerr)
				}
			}
		}
		_ = os.Remove(partPath)
	}

	// Count missing chapters written as "null" without holding text in memory.
	missingCount := 0
	for _, ch := range plan.selected {
		if ch.IsVolume || local.IsLocal(book) {
			continue
		}
		if _, ok := extraFiles[ch.URL]; ok {
			continue
		}
		if st != nil {
			if raw, ok, _ := st.Content(ch); ok && strings.TrimSpace(raw) != "" {
				continue
			}
		}
		missingCount++
	}

	e.mu.Lock()
	current := e.runID == id
	if current {
		e.running = false
		e.cancel = nil
	}
	e.mu.Unlock()
	if !current {
		return
	}
	savedN, missN := savedCount, missingCount
	webdavErrMsg, notSetup := webdavErr, webdavNotSetup
	a.post(func() {
		e.progressOpen.Set(false)
		e.saving.Set(false)
		switch {
		case webdavErrMsg != "":
			a.Toast(locales.ExportBookWebDAVFailed(webdavErrMsg), true)
		case notSetup:
			a.Toast(locales.ExportBookWebDAVNotConfigured(), true)
		case missN > 0:
			a.Toast(locales.ExportBookDoneWithMissing(savedN, missN), false)
		default:
			a.Toast(locales.ExportBookDone(savedN), false)
		}
	})
}

func (e *exportUI) makeTempDir() (string, error) {
	base := strings.TrimSpace(e.app.cfg.UserDataDir)
	if base == "" && strings.TrimSpace(e.app.cfg.DBPath) != "" {
		base = filepath.Dir(e.app.cfg.DBPath)
	}
	if base != "" {
		if err := os.MkdirAll(base, 0o755); err != nil {
			return "", err
		}
	}
	// Only one export runs at a time: older folders are left from a crash.
	if old, err := filepath.Glob(filepath.Join(base, "export-tmp-*")); err == nil && base != "" {
		for _, dir := range old {
			_ = os.RemoveAll(dir)
		}
	}
	return os.MkdirTemp(base, "export-tmp-")
}

func (e *exportUI) postProgress(id int, text string, ratio float64, saving bool) {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	e.app.post(func() {
		if e.runID != id {
			return
		}
		e.status.Set(text)
		e.ratio.Set(ratio)
		e.saving.Set(saving)
	})
}

func (e *exportUI) finishCanceled(id int) {
	e.app.post(func() {
		if e.runID != id {
			return
		}
		e.finishRun(id)
		e.app.Toast(locales.ExportBookCanceled(), false)
	})
}

func (e *exportUI) finishWithError(id int, err error) {
	msg := formatError(err)
	e.app.post(func() {
		if e.runID != id {
			return
		}
		e.finishRun(id)
		e.app.Toast(locales.ExportBookFailed(msg), true)
	})
}

func (e *exportUI) uploadToWebDAV(ctx context.Context, fileName, path string) error {
	bs := e.app.backup
	if bs == nil {
		bs = &backupState{app: e.app}
	}
	if !bs.isWebDAVConfigured() {
		return backup.ErrWebDAVNotConfigured
	}
	client, err := bs.clientFromStore()
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return client.UploadBookExport(ctx, fileName, f, st.Size())
}

// downloadMissing downloads uncached chapters before exporting. For books in
// the store (bookshelf / cache page) it drives core/download's manager. For a
// detail-page book not in the store it fetches chapters straight to temporary
// files on disk so nothing touches the bookshelf or SQLite, and memory stays flat.
func (e *exportUI) downloadMissing(ctx context.Context, id int, plan *exportPlan, tmpDir string, extraFiles map[string]string) error {
	a := e.app
	book := plan.book
	if inStore, _ := a.cfg.Store.Book(book.URL); inStore != nil && a.download != nil {
		startPos, endPos := 0, -1
		// Selected chapters are pointers or clones of `all`; map via URL.
		firstPos, lastPos := -1, -1
		selectedURLs := map[string]bool{}
		for _, ch := range plan.selected {
			selectedURLs[ch.URL] = true
		}
		for i, ch := range plan.all {
			if selectedURLs[ch.URL] {
				if firstPos < 0 {
					firstPos = i
				}
				lastPos = i
			}
		}
		if firstPos >= 0 {
			startPos, endPos = firstPos, lastPos
		}
		a.download.StartRange(book.URL, startPos, endPos)
		total := len(plan.missingIdx)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			st, ok := a.download.State(book.URL)
			if ctx.Err() != nil {
				a.download.Pause(book.URL)
				return ctx.Err()
			}
			if !ok || (st.Status != download.StatusRunning && st.Pending == 0 && st.Active == 0) {
				return nil
			}
			done := total - st.Pending
			if done < 0 {
				done = 0
			}
			if done > total {
				done = total
			}
			ratio := float64(0)
			if total > 0 {
				ratio = float64(done) / float64(total) * 0.5
			}
			e.postProgress(id, locales.ExportBookProgressDownloading(done, total), ratio, false)
			select {
			case <-ctx.Done():
				a.download.Pause(book.URL)
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}

	// Non-shelf book: fetch directly into temp files on disk with 4 workers.
	if a.cfg.Engine == nil {
		return nil
	}
	src, _ := a.cfg.Store.Source(book.Origin)
	if src == nil {
		return nil
	}
	nextURLs := make(map[string]string, len(plan.all))
	for i, ch := range plan.all {
		if i+1 < len(plan.all) {
			nextURLs[ch.URL] = plan.all[i+1].URL
		}
	}
	dlDir := filepath.Join(tmpDir, "dl")
	if err := os.MkdirAll(dlDir, 0o700); err != nil {
		return err
	}
	missingSet := make([]*model.Chapter, 0, len(plan.missingIdx))
	for _, idx := range plan.missingIdx {
		missingSet = append(missingSet, plan.selected[idx])
	}
	total := len(missingSet)
	var completed atomic.Int64
	var cursor atomic.Int64
	var wg sync.WaitGroup
	var mu sync.Mutex
	workers := min(4, total)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(cursor.Add(1)) - 1
				if i >= len(missingSet) {
					return
				}
				ch := missingSet[i]
				body, err := a.cfg.Engine.Content(host.WithSilent(ctx), src, book.Clone(), ch.Clone(), nextURLs[ch.URL])
				if err != nil || strings.TrimSpace(body) == "" {
					continue
				}
				p := filepath.Join(dlDir, fmt.Sprintf("%d.txt", i))
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					continue
				}
				mu.Lock()
				extraFiles[ch.URL] = p
				mu.Unlock()
				done := int(completed.Add(1))
				e.postProgress(id, locales.ExportBookProgressDownloading(done, total), float64(done)/float64(total)*0.5, false)
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func defaultSaveFilePath(name, srcPath string) (string, error) {
	if runtime.GOOS == "android" {
		return mygo.Dialog.SaveCopy(srcPath, name)
	}
	to, err := mygo.Dialog.Save(mygo.SaveDialogOptions{DefaultPath: name})
	if err != nil || to == "" {
		return "", err
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, cpErr := io.Copy(out, in)
	clErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(to)
		return "", cpErr
	}
	if clErr != nil {
		return "", clErr
	}
	return to, nil
}

func (e *exportUI) dialogs() {
	keyboardDialog(e.open, func(panel myui.Element) {
		panel.Label(locales.ExportBookTitle()).Style(s.Width(500), s.MaxWidth(s.Percent(94)), s.Gap(10))
		myui.Text(locales.ExportBookTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			if e.book != nil {
				return e.book.Name + "\n" + e.summary.Get()
			}
			return e.summary.Get()
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(380)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				myui.Text(locales.ExportBookFormatLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				kit.SegmentedLabeled([]string{export.FormatTXT, export.FormatEPUB}, []string{"TXT", "EPUB"}, func() int {
					if e.format.Get() == export.FormatEPUB {
						return 1
					}
					return 0
				}, func(i int) {
					if i == 1 {
						e.format.Set(export.FormatEPUB)
					} else {
						e.format.Set(export.FormatTXT)
					}
				}).Label(locales.ExportBookFormatLabel())

				myui.Show(func() bool { return e.format.Get() == export.FormatTXT }, func() {
					myui.Text(locales.ExportBookCharsetLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
						for _, cs := range export.Charsets {
							cs := cs
							kit.PlainButton(cs).Label(cs).OnClick(func() { e.charset.Set(cs) }).Style(
								s.Dynamic(func() s.Attr {
									if e.charset.Get() == cs {
										return s.Of(s.TextColor(s.Palette.Accent), s.FontWeight(s.Bold))
									}
									return s.Of()
								}),
							)
						}
					})
				})

				kit.Switch(e.useReplace, locales.ExportBookUseReplace()).Label(locales.ExportBookUseReplace())
				myui.Show(func() bool { return e.format.Get() == export.FormatTXT }, func() {
					kit.Switch(e.includeTitle, locales.ExportBookIncludeTitle()).Label(locales.ExportBookIncludeTitle())
				})
				kit.Switch(e.custom, locales.ExportBookCustom()).Label(locales.ExportBookCustom())
				myui.Show(func() bool { return e.custom.Get() }, func() {
					myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						myui.Text(locales.ExportBookScopeLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						myui.TextInput(e.scope).Placeholder(locales.ExportBookScopePlaceholder()).Label(locales.ExportBookScopeInputA11y()).Style(s.Width(s.Fill))
					})
					myui.Show(func() bool { return e.format.Get() == export.FormatEPUB }, func() {
						myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							myui.Text(locales.ExportBookEpubSizeLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							myui.TextInput(e.epubSize).Placeholder("100").Label(locales.ExportBookEpubSizeInputA11y()).Style(s.Width(s.Fill))
						})
					})
				})

				myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					myui.Text(locales.ExportBookFileNameRuleLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					myui.TextInput(e.fileRule).Placeholder(`name + " 作者：" + author`).Label(locales.ExportBookFileRuleInputA11y()).Style(s.Width(s.Fill))
				})
				myui.Show(func() bool { return e.custom.Get() && e.format.Get() == export.FormatEPUB }, func() {
					myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						myui.Text(locales.ExportBookEpisodeRuleLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						myui.TextInput(e.episodeRule).Label(locales.ExportBookEpisodeRuleInputA11y()).Style(s.Width(s.Fill))
					})
				})
				kit.Switch(e.toWebDAV, locales.ExportBookToWebDAV()).Label(locales.ExportBookToWebDAV())
				myui.Show(func() bool { return e.errText.Get() != "" }, func() {
					myui.Text(e.errText).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
				})
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(func() { e.open.Set(false) })
			kit.PlainPrimaryButton(locales.ExportBookStart()).Label(locales.ExportBookStart()).OnClick(e.submitOptions)
		})
	})

	keyboardDialog(e.missingOpen, func(panel myui.Element) {
		panel.Label(locales.ExportBookMissingTitle()).Style(s.Width(440), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.ExportBookMissingTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(e.missingBody).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(locales.ExportBookDownloadFirst()).Label(locales.ExportBookDownloadFirst()).OnClick(func() {
				p := e.pending
				e.missingOpen.Set(false)
				e.startRun(p, true)
			})
			kit.PlainButton(locales.ExportBookExportAnyway()).Label(locales.ExportBookExportAnyway()).OnClick(func() {
				p := e.pending
				e.missingOpen.Set(false)
				e.startRun(p, false)
			})
			kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).OnClick(func() {
				e.pending = nil
				e.missingOpen.Set(false)
			})
		})
	})

	keyboardDialog(e.progressOpen, func(panel myui.Element) {
		panel.Label(locales.ExportBookProgressTitle()).Style(s.Width(440), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.ExportBookProgressTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ProgressBar(e.ratio).Label(locales.ExportBookProgressTitle()).Style(s.Width(s.Fill), s.Height(8))
		myui.Text(e.status).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			kit.PlainButton(locales.KitCancel()).Label(locales.KitCancel()).Disabled(e.saving).OnClick(e.cancelRun)
		})
	})
}
