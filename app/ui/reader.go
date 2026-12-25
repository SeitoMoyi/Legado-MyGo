package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/app/typeset"
	"legado-mygo/core/download"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	corenet "legado-mygo/core/net"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

type readerState struct {
	app *App

	book        *myui.Signal[*model.Book]
	chapters    *myui.Signal[[]*model.Chapter]
	inShelf     bool
	open        bool // from openReader to closeReader
	chapterIdx  *myui.Signal[int]
	chapterBody *myui.Signal[string]
	textVersion *myui.Signal[int]

	// Exact UTF-16 offset in current chapter (matches Android DurChapterPos).
	charPos *myui.Signal[int]
	pageIdx *myui.Signal[int]

	loading       *myui.Signal[bool]
	errMsg        *myui.Signal[string]
	certErr       *myui.Signal[bool]
	fromCache     *myui.Signal[bool]
	showMenu      *myui.Signal[bool]
	showTOC       *myui.Signal[bool]
	showConfig    *myui.Signal[bool]
	configTab     *myui.Signal[int]
	overflowOpen  *myui.Signal[bool]
	effectiveOpen *myui.Signal[bool]

	// Computed layout for current viewport & prefs.
	layoutMu    sync.RWMutex
	layout      *typeset.ChapterLayout
	layoutVer   *myui.Signal[int]
	scrollState *myui.ScrollState
	viewportH   float32
	laidDouble  bool
	colStep     float32

	// Jump to last page when moving backward to previous chapter.
	pendingEndOfChapter bool

	loadCancel context.CancelFunc
	loadRun    uint64
	content    *readerContentState

	// Whether duplicate-title removal applied to the current chapter and
	// whether it is turned off for it. Unshelved books keep this in memory.
	sameTitleRemoved  *myui.Signal[bool]
	sameTitleDisabled *myui.Signal[bool]
	sameTitleMem      map[string]bool

	// Text selection in the reading surface.
	sel *selectionState

	// EPUB illustrations: decoded bitmap cache and the preview overlay.
	images  *readerImageCache
	preview *myui.Signal[readerImagePreview]

	auto      *autoReadState
	next      *nextChapter // made ready by auto reading
	laidFor   layoutKey    // what the layout shown was made for
	bg        *readerBgCache
	bgPicking *myui.Signal[bool]

	// A bookmark whose quoted text should refine its place once the chapter
	// text has been processed and laid out again.
	pendingBookmark *model.Bookmark
	prefetchCancel  context.CancelFunc
	pay             *readerPayState
}

func newReaderState(app *App) *readerState {
	return &readerState{
		app:           app,
		book:          myui.NewSignalFunc[*model.Book](nil, nil),
		chapters:      myui.NewSignalFunc([]*model.Chapter(nil), nil),
		chapterIdx:    myui.NewSignal(0),
		chapterBody:   myui.NewSignal(""),
		textVersion:   myui.NewSignal(0),
		charPos:       myui.NewSignal(0),
		pageIdx:       myui.NewSignal(0),
		loading:       myui.NewSignal(false),
		errMsg:        myui.NewSignal(""),
		certErr:       myui.NewSignal(false),
		fromCache:     myui.NewSignal(false),
		showMenu:      myui.NewSignal(false),
		showTOC:       myui.NewSignal(false),
		showConfig:    myui.NewSignal(false),
		configTab:     myui.NewSignal(0),
		overflowOpen:  myui.NewSignal(false),
		effectiveOpen: myui.NewSignal(false),
		layoutVer:     myui.NewSignal(0),
		scrollState:   myui.NewScrollState(),
		content:       newReaderContentState(app),
		sel:           newSelectionState(),
		images:        newReaderImageCache(app),
		preview:       myui.NewSignal(readerImagePreview{}),
		auto:          newAutoReadState(),
		bg:            newReaderBgCache(app),
		bgPicking:     myui.NewSignal(false),
		pay:           newReaderPayState(),

		sameTitleRemoved:  myui.NewSignal(false),
		sameTitleDisabled: myui.NewSignal(false),
		sameTitleMem:      map[string]bool{},
	}
}

func (a *App) openReaderFromShelf(b *model.Book) {
	if b == nil {
		return
	}
	var chs []*model.Chapter
	if a.cfg.Store != nil {
		chs, _ = a.cfg.Store.Chapters(b.URL)
	}
	if len(chs) == 0 && local.IsLocal(b) {
		var err error
		chs, err = local.Chapters(b)
		if err != nil {
			a.Toast(locales.ReaderLocalChaptersError(formatError(err)), true)
			return
		}
		if a.cfg.Store != nil && len(chs) > 0 {
			_ = a.cfg.Store.ReplaceChapters(b.URL, chs)
		}
	}
	if len(chs) == 0 {
		// Online book without chapters yet: open Detail to fetch TOC.
		a.openDetail(b, true)
		return
	}
	a.prevTab = a.tab.Peek()
	a.openReader(b, chs, b.DurChapterIndex, b.DurChapterPos, true)
}

func (a *App) openReader(b *model.Book, chs []*model.Chapter, idx, pos int, inShelf bool) {
	if b == nil || len(chs) == 0 {
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(chs) {
		idx = len(chs) - 1
	}
	if pos < 0 {
		pos = 0
	}
	bookCopy := b.Clone()
	rs := a.reader
	rs.inShelf = inShelf
	rs.open = true
	rs.book.Set(bookCopy)
	rs.chapters.Set(chs)
	rs.bindReaderBook(bookCopy)
	rs.showMenu.Set(false)
	rs.showTOC.Set(false)
	rs.showConfig.Set(false)
	rs.configTab.Set(0)
	rs.overflowOpen.Set(false)
	rs.effectiveOpen.Set(false)
	rs.images.Reset()
	rs.stopAutoRead()
	rs.bg.Reset()
	rs.preview.Set(readerImagePreview{})
	rs.pendingEndOfChapter = false
	rs.pendingBookmark = nil
	a.resetReaderPay()
	if a.contentSearch != nil {
		a.contentSearch.reset()
	}
	a.screen.Set(ScreenReader)
	a.readTime.enter(bookCopy.Name)
	rs.loadChapter(idx, pos, false)
	rs.refreshReaderTitles()
	if a.progressSync != nil {
		a.progressSync.syncOnOpen()
	}
}

func (rs *readerState) applyTXTTocReparsed(book *model.Book, chs []*model.Chapter) {
	if book == nil {
		return
	}
	if !rs.open {
		rs.app.reloadShelf()
		return
	}
	if cur := rs.book.Peek(); cur != nil && cur.URL != book.URL {
		return
	}
	rs.book.Set(book)
	rs.bindReaderBook(book)
	rs.chapters.Set(chs)
	if len(chs) == 0 {
		rs.clearSelection()
		rs.cancelBackground()
		rs.stopContentWork()
		rs.loadRun++
		rs.loading.Set(false)
		rs.errMsg.Set(locales.ReaderNoMatchingChapters())
		rs.chapterBody.Set("")
		rs.content.currentTitle.Set("")
		rs.chapterIdx.Set(0)
		rs.charPos.Set(0)
		rs.pageIdx.Set(0)
		rs.app.syncDetailAfterReparse(book, chs)
		return
	}
	idx := book.DurChapterIndex
	pos := book.DurChapterPos
	if idx < 0 {
		idx = 0
		pos = 0
	}
	if idx >= len(chs) {
		idx = len(chs) - 1
		pos = 0
	}
	rs.loadChapter(idx, pos, false)
	rs.refreshReaderTitles()
	rs.app.syncDetailAfterReparse(book, chs)
}

func (a *App) syncDetailAfterReparse(book *model.Book, chs []*model.Chapter) {
	if book == nil {
		return
	}
	cur := a.detailBook.Peek()
	if cur == nil || cur.URL != book.URL {
		return
	}
	a.detailBook.Set(book.Clone())
	a.detailChapters.Set(chs)
	if len(chs) == 0 {
		a.detailErr.Set(locales.ReaderNoMatchingChapters())
	} else {
		a.detailErr.Set("")
	}
	a.refreshDetailTitles()
}

func (rs *readerState) currentChapter() *model.Chapter {
	chs := rs.chapters.Peek()
	idx := rs.chapterIdx.Peek()
	if idx < 0 || idx >= len(chs) {
		return nil
	}
	return chs[idx]
}

// chapterTitle is the title of the chapter being read. Bindings reading it
// follow the chapter.
func (rs *readerState) chapterTitle() string {
	if title := rs.content.currentTitle.Get(); title != "" {
		return title
	}
	chs, idx := rs.chapters.Get(), rs.chapterIdx.Get()
	if idx < 0 || idx >= len(chs) || chs[idx] == nil {
		return ""
	}
	return chs[idx].Title
}

func (rs *readerState) currentLayout() *typeset.ChapterLayout {
	rs.layoutMu.RLock()
	defer rs.layoutMu.RUnlock()
	return rs.layout
}

func (rs *readerState) loadChapter(idx, pos int, goToEnd bool) {
	rs.noteReaderInput()
	rs.load(idx, pos, goToEnd, false, nil)
}

// refreshChapter asks the site again for the chapter being read, whose kept
// text may be from before a login. The kept text stays until that works.
func (rs *readerState) refreshChapter() {
	rs.noteReaderInput()
	rs.load(rs.chapterIdx.Peek(), rs.charPos.Peek(), false, true, nil)
}

// load opens chapter idx. A chapter made ready before shows at once.
func (rs *readerState) load(idx, pos int, goToEnd, fresh bool, ready *nextChapter) {
	rs.dropNextChapter()
	chs := rs.chapters.Peek()
	if idx < 0 || idx >= len(chs) {
		return
	}
	if rs.loadCancel != nil {
		rs.loadCancel()
		rs.loadCancel = nil
	}
	rs.cancelPrefetch()
	rs.loadRun++
	run := rs.loadRun
	rs.clearSelection()
	if bm := rs.pendingBookmark; bm != nil && bm.ChapterIndex != idx {
		rs.pendingBookmark = nil
	}
	rs.chapterIdx.Set(idx)
	rs.charPos.Set(pos)
	rs.pageIdx.Set(0)
	rs.pendingEndOfChapter = goToEnd
	rs.errMsg.Set("")
	rs.certErr.Set(false)
	rs.fromCache.Set(false)

	book := rs.book.Peek()
	ch := chs[idx]
	if book == nil || ch == nil {
		return
	}
	rs.app.refreshReaderPaySource()
	rs.beginChapter(ch)
	rs.loading.Set(true)
	rs.chapterBody.Set("")

	// Persist target chapter immediately when on shelf.
	rs.persistProgress()

	if ready != nil {
		rs.fromCache.Set(ready.cached)
		rs.content.rawBody = ready.raw
		rs.showContent(ready.res, "")
		rs.prefetchAhead(book, chs, idx)
		return
	}

	// Fast-path: offline SQLite cache for online books, or the user's edit of a
	// local chapter, which only 恢复原文 removes.
	if (!fresh || local.IsLocal(book)) && rs.app.cfg.Store != nil {
		if cached, ok, err := rs.app.cfg.Store.Content(ch); err == nil && ok && strings.TrimSpace(cached) != "" {
			rs.fromCache.Set(true)
			rs.receiveRaw(cached, book, ch)
			rs.prefetchAhead(book, chs, idx)
			return
		}
	}

	ctx, cancel := host.WithTimeout(context.Background(), bookLoadTimeout)
	rs.loadCancel = cancel

	bookSnap := book.Clone()
	chSnap := ch.Clone()
	nextURL := ""
	if idx+1 < len(chs) {
		nextURL = chs[idx+1].URL
	}

	go func() {
		defer cancel()
		body, saveErr, err := rs.fetchChapter(ctx, bookSnap, chSnap, nextURL)
		rs.app.post(func() {
			if run != rs.loadRun || rs.chapterIdx.Peek() != idx {
				return
			}
			if err != nil {
				rs.loading.Set(false)
				if errors.Is(err, context.Canceled) {
					return
				}
				rs.certErr.Set(errors.Is(err, corenet.ErrCertificate))
				rs.errMsg.Set(formatError(err))
				return
			}
			rs.receiveRaw(body, bookSnap, chSnap)
			if saveErr != nil {
				rs.app.Toast(locales.ReaderCacheWriteFailed(formatError(saveErr)), true)
			}
			rs.prefetchAhead(bookSnap, chs, idx)
		})
	}()
}

// fetchChapter reads a chapter from its file or its site. It blocks, so call it
// off the UI goroutine. saveErr is about keeping the text for offline reading.
func (rs *readerState) fetchChapter(ctx context.Context, book *model.Book, ch *model.Chapter, nextURL string) (body string, saveErr, err error) {
	if local.IsLocal(book) {
		body, err = local.Content(book, ch)
		return body, nil, err
	}
	if rs.app.cfg.Store == nil || rs.app.cfg.Engine == nil {
		return "", nil, errors.New(locales.ReaderEngineNotReady())
	}
	src, err := rs.app.cfg.Store.Source(book.Origin)
	if err != nil || src == nil {
		return "", nil, errors.New(locales.ReaderSourceNotFound())
	}
	if rs.app.download != nil {
		var res download.ContentResult
		res, err = rs.app.download.ReaderContent(ctx, src, book, ch, nextURL)
		return res.Text, res.SaveErr, err
	}
	body, err = rs.app.cfg.Engine.Content(ctx, src, book, ch, nextURL)
	if err == nil && strings.TrimSpace(body) != "" {
		saveErr = rs.app.cfg.Store.SaveContent(ch, body)
	}
	return body, saveErr, err
}

// prefetchAhead silently caches the next chapters. The manager makes this
// cancellable and shares work with active downloads.
func (rs *readerState) prefetchAhead(book *model.Book, chs []*model.Chapter, curIdx int) {
	if local.IsLocal(book) || rs.app.cfg.Store == nil || rs.app.cfg.Engine == nil || rs.app.download == nil {
		return
	}
	count := rs.app.prefs.Peek().PreDownloadNum
	if count <= 0 || curIdx+1 >= len(chs) {
		return
	}
	rs.cancelPrefetch()
	ctx, cancel := context.WithCancel(context.Background())
	rs.prefetchCancel = cancel
	rs.app.download.Prefetch(ctx, book.Clone(), chs, curIdx, count)
}

func (rs *readerState) cancelPrefetch() {
	if rs.prefetchCancel != nil {
		rs.prefetchCancel()
		rs.prefetchCancel = nil
	}
}

func (rs *readerState) cancelBackground() {
	if rs.loadCancel != nil {
		rs.loadCancel()
		rs.loadCancel = nil
	}
	rs.cancelPrefetch()
}

func (rs *readerState) persistProgress() {
	book := rs.book.Peek()
	if book == nil {
		return
	}
	idx := rs.chapterIdx.Peek()
	pos := rs.charPos.Peek()
	title := ""
	if ch := rs.currentChapter(); ch != nil {
		title = ch.Title
	}
	book.DurChapterIndex = idx
	book.DurChapterPos = pos
	book.DurChapterTitle = title

	if rs.inShelf && rs.app.cfg.Store != nil {
		_ = rs.app.cfg.Store.SaveProgress(book.URL, idx, pos, title)
	}
}

const (
	scrollKeyLine      = 40 // what an arrow key scrolls
	scrollHeaderHeight = 32
	scrollHeaderGap    = 16
)

// scrollTextTop is how far the text starts below the top of the scroll content.
func scrollTextTop(prefs ReaderPrefs) float32 {
	return prefs.MarginY + scrollHeaderHeight + scrollHeaderGap
}

// scrollYFor is the scroll offset that puts the line holding pos at the top.
func scrollYFor(lay *typeset.ChapterLayout, pos int, prefs ReaderPrefs) float32 {
	y := lay.YForUTF16(pos)
	if y <= 0 {
		return 0
	}
	return y + scrollTextTop(prefs)
}

// layoutText lays out a chapter for a view of the given size, and reports
// whether it is in two pages side by side.
func (rs *readerState) layoutText(title, body string, ruby []text.Ruby, viewW, viewH float32, prefs ReaderPrefs) (*typeset.ChapterLayout, bool) {
	// Reserve room for header (28) + footer (26) + margins.
	dbl := doublePageFor(viewW, viewH, prefs)
	colW := viewW - 2*prefs.MarginX
	if dbl {
		colW = viewW/2 - 2*prefs.MarginX
	}
	contentW := max(colW, 80)
	contentH := max(viewH-2*prefs.MarginY-54, 80)

	cfg := typeset.Config{
		Width:         contentW,
		Height:        contentH,
		FontSize:      prefs.FontSize,
		LineHeight:    prefs.LineHeight,
		ParaGap:       prefs.ParaGap,
		IndentChars:   2,
		Font:          rs.app.readerFontFamily(prefs),
		Bold:          prefs.FontBold,
		LetterSpacing: prefs.LetterSpacing,
		SplitDash:     rs.app.cfg.SplitDash,
		Ruby:          ruby,
	}
	if b := rs.book.Peek(); b != nil {
		bookURL := b.URL
		images := rs.images
		cfg.ImageSize = func(src string) (int, int, bool) {
			return images.ImageSize(bookURL, src)
		}
		cfg.ImageStyle = images.imageStyle(b)
	}
	return typeset.Layout(title, body, cfg), dbl
}

func (rs *readerState) relayout(viewW, viewH float32, prefs ReaderPrefs) {
	if viewW < 120 || viewH < 120 {
		return
	}
	lay, dbl := rs.layoutText(rs.chapterTitlePeek(), rs.chapterBody.Peek(), rs.content.ruby, viewW, viewH, prefs)

	rs.layoutMu.Lock()
	rs.layout = lay
	rs.laidDouble = dbl
	rs.colStep = viewW
	if dbl {
		rs.colStep = viewW / 2
	}
	rs.viewportH = viewH
	rs.layoutMu.Unlock()

	if rs.loading.Peek() {
		// The chapter changed and its text is still to come: the place to
		// open it at waits for the text.
		rs.layoutVer.Update(func(v int) int { return v + 1 })
		return
	}
	if bm := rs.pendingBookmark; bm != nil && rs.chapterIdx.Peek() == bm.ChapterIndex && rs.chapterBody.Peek() != "" {
		rs.pendingBookmark = nil
		pos := resolveBookmarkPos(rs.chapterBody.Peek(), bm.BookText, bm.ChapterPos)
		rs.charPos.Set(pos)
		rs.persistProgress()
	}
	if st := rs.app.contentSearch; st != nil {
		st.applyPendingRelayout(rs)
	}
	if rs.pendingEndOfChapter && len(lay.Pages) > 0 {
		rs.pendingEndOfChapter = false
		last := len(lay.Pages) - 1
		if dbl {
			last = last &^ 1
		}
		rs.pageIdx.Set(last)
		rs.charPos.Set(lay.Pages[last].StartUTF16)
		if prefs.ScrollMode {
			rs.scrollState.ScrollTo(0, scrollYFor(lay, lay.Pages[last].StartUTF16, prefs))
		}
		rs.persistProgress()
	} else {
		anchor := rs.charPos.Peek()
		pg := lay.PageForUTF16(anchor)
		if dbl {
			pg = pg &^ 1
		}
		rs.pageIdx.Set(pg)
		if prefs.ScrollMode {
			rs.scrollState.ScrollTo(0, scrollYFor(lay, anchor, prefs))
		}
	}
	rs.layoutVer.Update(func(v int) int { return v + 1 })
}

// HandleVolumeKey turns a page when a hardware volume key is pressed (-1 = up/prev, +1 = down/next).
// Safe to call from any goroutine.
func (a *App) HandleVolumeKey(dir int) {
	if dir == 0 {
		return
	}
	a.post(func() {
		if !a.volumeKeyCaptureActivePeek() {
			return
		}
		rs := a.reader
		rs.noteReaderInput()
		if !a.prefs.Peek().ScrollMode {
			rs.turnPage(dir)
			return
		}
		h := rs.viewportH
		if h <= 0 {
			if c := a.currentUIContext(); c != nil {
				ins := c.SafeArea().Peek()
				h = c.Size().Peek().Height - ins.Top - ins.Bottom
			}
		}
		if h <= 0 {
			h = 600
		}
		rs.scrollPage(dir, h)
	})
}

func (a *App) currentUIContext() *myui.Context {
	a.ctxMu.RLock()
	defer a.ctxMu.RUnlock()
	return a.uiCtx
}

func (a *App) volumeKeyCaptureActive() bool {
	if a.screen.Get() != ScreenReader || !a.prefs.Get().VolumeKeyPage || a.reader == nil {
		return false
	}
	if a.login.Get() != nil {
		return false
	}
	rs := a.reader
	return !rs.showMenu.Get() && !rs.showTOC.Get() && !rs.showConfig.Get() &&
		!rs.loading.Get() && rs.errMsg.Get() == "" && !rs.preview.Get().Open &&
		(rs.pay == nil || !rs.pay.open.Get()) &&
		(rs.sel == nil || !rs.sel.active.Get())
}

func (a *App) volumeKeyCaptureActivePeek() bool {
	if a.screen.Peek() != ScreenReader || !a.prefs.Peek().VolumeKeyPage || a.reader == nil {
		return false
	}
	if a.login.Peek() != nil {
		return false
	}
	rs := a.reader
	return !rs.showMenu.Peek() && !rs.showTOC.Peek() && !rs.showConfig.Peek() &&
		!rs.loading.Peek() && rs.errMsg.Peek() == "" && !rs.preview.Peek().Open &&
		(rs.pay == nil || !rs.pay.open.Peek()) &&
		(rs.sel == nil || !rs.sel.active.Peek())
}

func (rs *readerState) turnPage(delta int) {
	rs.noteReaderInput()
	if rs.sel.active.Peek() {
		rs.clearSelection()
		return
	}
	lay := rs.currentLayout()
	if lay == nil || len(lay.Pages) == 0 {
		return
	}
	rs.resetAutoReadProgress()
	cur := rs.alignSpreadIndex(rs.pageIdx.Peek())
	next := cur + delta*rs.spreadStep()
	if next >= 0 && next < len(lay.Pages) {
		rs.pageIdx.Set(next)
		rs.charPos.Set(lay.Pages[next].StartUTF16)
		rs.persistProgress()
		return
	}
	if next >= len(lay.Pages) {
		rs.nextChapter()
	} else {
		rs.prevChapter(true)
	}
}

// scrollBy scrolls the text in continuous scroll mode and reports whether it
// could move that way.
func (rs *readerState) scrollBy(dy float32) bool {
	rs.noteReaderInput()
	y := rs.scrollState.Y()
	to := max(0, min(y+dy, rs.scrollState.MaxY()))
	if to == y {
		return false
	}
	rs.scrollState.ScrollTo(0, to)
	return true
}

// scrollPage scrolls by the viewH in view, less a line to read on from, and
// goes on to the chapter beyond at either end.
func (rs *readerState) scrollPage(dir int, viewH float32) {
	lay := rs.currentLayout()
	if lay == nil {
		return
	}
	keep := max(scrollKeyLine, lay.Config.FontSize*lay.Config.LineHeight)
	switch {
	case rs.scrollBy(float32(dir) * max(viewH-keep, viewH/2)):
	case dir > 0:
		rs.nextChapter()
	default:
		rs.prevChapter(true)
	}
}

func (rs *readerState) nextChapter() {
	rs.noteReaderInput()
	chs := rs.chapters.Peek()
	cur := rs.chapterIdx.Peek()
	if cur+1 >= len(chs) {
		rs.app.Toast(locales.ReaderLastChapter(), false)
		return
	}
	rs.loadChapter(cur+1, 0, false)
}

func (rs *readerState) prevChapter(toLastPage bool) {
	rs.noteReaderInput()
	cur := rs.chapterIdx.Peek()
	if cur-1 < 0 {
		rs.app.Toast(locales.ReaderFirstChapter(), false)
		return
	}
	rs.loadChapter(cur-1, 0, toLastPage)
}

func (rs *readerState) closeReader() {
	rs.stopAutoRead()
	if rs.bg != nil {
		rs.bg.Reset()
	}
	rs.app.resetReaderPay()
	if rs.app.contentSearch != nil {
		rs.app.contentSearch.reset()
	}
	if rs.app.chapterEdit != nil {
		rs.app.chapterEdit.closeNow()
	}
	rs.clearSelection()
	rs.preview.Set(readerImagePreview{})
	rs.images.Reset()
	rs.cancelBackground()
	rs.stopContentWork()
	rs.persistProgress()
	if rs.app.progressSync != nil {
		rs.app.progressSync.pushOnClose(pushOnCloseTimeout)
		rs.app.progressSync.cancelSession()
	}
	rs.overflowOpen.Set(false)
	rs.effectiveOpen.Set(false)
	rs.showConfig.Set(false)
	// The book stays in rs.book; from here on its progress is the database's.
	rs.open = false
	rs.app.backup.dailyBackup(180 * time.Second)
	rs.app.readTime.leave()
	rs.app.reloadShelf()
	rs.app.screen.Set(ScreenMain)
}

func (rs *readerState) trustCertAndRetry() {
	b := rs.book.Peek()
	if b == nil || rs.app.cfg.Store == nil {
		return
	}
	_ = rs.app.cfg.Store.SetAllowBadCert(b.Origin, true)
	rs.app.reloadSources()
	rs.app.Toast(locales.ReaderCertTrustedReloading(), false)
	rs.loadChapter(rs.chapterIdx.Peek(), rs.charPos.Peek(), false)
}

type layoutKey struct {
	w, h         int
	prefs        ReaderPrefs
	fontVer      int
	textVer      int
	chapterIdx   int
	imageDimsVer int
}

// layoutPrefs keeps the settings that place text. The others, such as colors,
// must not lay the chapter out again while the user drags one.
func layoutPrefs(p ReaderPrefs) ReaderPrefs {
	return ReaderPrefs{
		FontSize: p.FontSize, LineHeight: p.LineHeight, MarginX: p.MarginX, MarginY: p.MarginY,
		ParaGap: p.ParaGap, ScrollMode: p.ScrollMode, FontChoice: p.FontChoice, FontBold: p.FontBold,
		LetterSpacing: p.LetterSpacing, DoublePage: p.DoublePage,
	}
}

func (a *App) readerView() {
	c := myui.Current()
	rs := a.reader

	// Relayout cleanly whenever viewport size, prefs, font, or chapter text changes.
	myui.Watch(func() layoutKey {
		sz := c.Size().Get()
		ins := c.SafeArea().Get()
		return layoutKey{
			w:            int(math.Round(float64(sz.Width - ins.Left - ins.Right))),
			h:            int(math.Round(float64(sz.Height - ins.Top - ins.Bottom))),
			prefs:        layoutPrefs(a.prefs.Get()),
			fontVer:      a.fontVersion.Get(),
			textVer:      rs.textVersion.Get(),
			chapterIdx:   rs.chapterIdx.Get(),
			imageDimsVer: rs.images.dimsVer.Get(),
		}
	}, func(k, _ layoutKey) {
		if k.w > 0 && k.h > 0 {
			rs.relayout(float32(k.w), float32(k.h), k.prefs)
			rs.laidFor = k
			rs.layoutNextChapter()
		}
	})

	// Track scroll position in continuous scroll mode to keep UTF-16 offset synced & saved.
	myui.Watch(func() int {
		if !a.prefs.Get().ScrollMode {
			return -1
		}
		return int(rs.scrollState.Y())
	}, func(sy, prev int) {
		if sy < 0 || prev < 0 || sy == prev || rs.loading.Peek() {
			return
		}
		rs.noteReaderInput()
		if lay := rs.currentLayout(); lay != nil {
			// If scroll landed on the exact line already containing charPos (e.g. programmatic
			// ScrollTo after mode switch or font resize), keep the finer charPos intact.
			curPos := rs.charPos.Peek()
			prefs := a.prefs.Peek()
			if sy >= int(rs.scrollState.MaxY())-1 && len(lay.Pages) > 0 && curPos >= lay.Pages[len(lay.Pages)-1].StartUTF16 {
				return
			}
			if math.Abs(float64(scrollYFor(lay, curPos, prefs)-float32(sy))) < 2.0 {
				return
			}
			pos := lay.UTF16AtY(float32(sy) - scrollTextTop(prefs))
			if pos != curPos {
				rs.charPos.Set(pos)
				rs.persistProgress()
			}
		}
	})

	// Keyboard shortcuts for desktop reading.
	myui.Shortcut(0, myui.KeyRight, func() {
		rs.noteReaderInput()
		if !a.prefs.Peek().ScrollMode && !rs.showTOC.Peek() && !rs.preview.Peek().Open {
			rs.turnPage(1)
		}
	})
	myui.Shortcut(0, myui.KeyLeft, func() {
		rs.noteReaderInput()
		if !a.prefs.Peek().ScrollMode && !rs.showTOC.Peek() && !rs.preview.Peek().Open {
			rs.turnPage(-1)
		}
	})
	back := func() {
		rs.noteReaderInput()
		if rs.preview.Peek().Open {
			rs.closePreview()
			return
		}
		if rs.sel.active.Peek() {
			rs.clearSelection()
			return
		}
		if a.replace.closeDialogs() {
			return
		}
		if a.sourceSwitchOpen.Peek() {
			a.sourceSwitchOpen.Set(false)
			return
		}
		if rs.auto != nil && rs.auto.running.Peek() && !rs.showMenu.Peek() && !rs.showConfig.Peek() && !rs.showTOC.Peek() {
			rs.stopAutoRead()
			return
		}
		switch {
		case rs.showTOC.Peek():
			rs.showTOC.Set(false)
		case rs.overflowOpen.Peek():
			rs.overflowOpen.Set(false)
		case rs.effectiveOpen.Peek():
			rs.effectiveOpen.Set(false)
		case rs.showConfig.Peek():
			rs.showConfig.Set(false)
		case rs.showMenu.Peek():
			rs.showMenu.Set(false)
		case rs.pay != nil && rs.pay.open.Peek():
			a.closeReaderPayDialog()
		case a.contentSearch != nil && a.contentSearch.modeOpen.Peek():
			a.contentSearch.exitMode(true)
		default:
			rs.closeReader()
		}
	}
	myui.Shortcut(0, myui.KeyEscape, back)
	myui.Shortcut(0, myui.KeyBack, back)
	myui.Shortcut(myui.Cmd, myui.KeyC, func() {
		if rs.sel.active.Peek() {
			if text := rs.selectionText(); text != "" {
				a.cfg.Clipboard(text)
			}
		}
	})
	myui.Show(func() bool {
		return !rs.showTOC.Get() && !rs.showMenu.Get() && !rs.loading.Get() && rs.errMsg.Get() == "" && !rs.preview.Get().Open
	}, func() {
		// Continuous scroll needs these too: MyGo scrolls by the keys only a
		// container around the focus or under a mouse, and a touch screen with
		// a page turner or keyboard has neither.
		page := func(dir int) {
			rs.noteReaderInput()
			if !a.prefs.Peek().ScrollMode {
				rs.turnPage(dir)
				return
			}
			ins := c.SafeArea().Peek()
			h := c.Size().Peek().Height - ins.Top - ins.Bottom
			rs.viewportH = h
			rs.scrollPage(dir, h)
		}
		line := func(dir int) {
			rs.noteReaderInput()
			if !a.prefs.Peek().ScrollMode {
				rs.turnPage(dir)
				return
			}
			rs.scrollBy(float32(dir) * scrollKeyLine)
		}
		myui.Shortcut(0, myui.KeyPageDown, func() { page(1) })
		myui.Shortcut(0, myui.KeySpace, func() { page(1) })
		myui.Shortcut(0, myui.KeyPageUp, func() { page(-1) })
		myui.Shortcut(myui.Shift, myui.KeySpace, func() { page(-1) })
		myui.Shortcut(0, myui.KeyDown, func() { line(1) })
		myui.Shortcut(0, myui.KeyUp, func() { line(-1) })
		// Tab reaches nothing in the text, so the menu has a key of its own.
		myui.Shortcut(0, myui.KeyEnter, func() {
			rs.noteReaderInput()
			rs.runClickAction(clickActionMenu, 0)
		})
		myui.Box().Style(s.Width(0), s.Height(0))
	})

	myui.Box().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Dynamic(func() s.Attr {
			rt := a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get())
			return s.Of(s.Background(rt.BG), s.TextColor(rt.FG))
		}),
	).Children(func() {
		a.readerBackground()
		// Reading body stays mounted behind the TOC overlay.
		myui.Show(func() bool { return rs.errMsg.Get() != "" }, func() {
			a.readerErrorView()
		}, func() {
			myui.Show(rs.loading, func() {
				myui.Column().Label(locales.ReaderBodyLoading()).OnClick(func() {
					rs.noteReaderInput()
					rs.showMenu.Update(func(v bool) bool { return !v })
				}).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(10),
				).Children(func() {
					myui.Spinner().Label(locales.ReaderLoading())
					myui.Text(locales.ReaderLoadingChapter()).Style(s.FontSize(16))
					myui.Text(rs.chapterTitle).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
			}, func() {
				myui.Show(func() bool { return a.prefs.Get().ScrollMode }, func() {
					a.readerScrollSurface()
				}, func() {
					a.readerPagedSurface()
				})
			})
		})

		// Top & Bottom Menu Overlays
		myui.Show(func() bool { return rs.showMenu.Get() && !rs.showTOC.Get() }, func() {
			a.readerOverlaysView()
		})
		a.readerEffectiveRulesDialog()

		myui.Show(func() bool {
			return rs.sel.active.Get() && !rs.showTOC.Get() && !rs.showMenu.Get() && !rs.loading.Get() && rs.errMsg.Get() == ""
		}, func() {
			a.readerSelectionOverlay()
		})
		a.readerContentSearchHighlight()
		myui.Show(func() bool {
			return a.contentSearch.modeOpen.Get() && !rs.showMenu.Get()
		}, func() {
			a.readerContentSearchBar()
		})

		myui.Show(func() bool {
			return rs.preview.Get().Open
		}, func() {
			a.readerImagePreviewView()
		})

		myui.Show(func() bool {
			return rs.auto != nil && rs.auto.running.Get() && rs.auto.panel.Get() && !rs.showMenu.Get() && !rs.showConfig.Get() &&
				!rs.showTOC.Get() && !rs.loading.Get() && rs.errMsg.Get() == "" && !rs.preview.Get().Open &&
				(a.contentSearch == nil || !a.contentSearch.modeOpen.Get())
		}, func() {
			a.readerAutoReadPanel()
		})

		myui.Show(rs.showTOC, func() {
			overlay := myui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(20),
				s.Width(s.Fill), s.Height(s.Fill),
			)
			overlay.Children(func() {
				buildTOC := func(drawer bool) {
					title := locales.ReaderToc()
					if b := rs.book.Peek(); b != nil {
						title = locales.ReaderTocForBook(b.Name)
					}
					closeTOC := func() {
						rs.noteReaderInput()
						rs.showTOC.Set(false)
					}
					a.tocPanelView(title, rs.chapters, rs.content.titles, func() int {
						return rs.chapterIdx.Get()
					}, closeTOC, func(ch *model.Chapter) {
						rs.showTOC.Set(false)
						rs.showMenu.Set(false)
						rs.loadChapter(ch.Index, 0, false)
					}, rs.book, func(bm *model.Bookmark) {
						rs.showMenu.Set(false)
						rs.jumpToBookmark(bm)
					}, func(book *model.Book, chs []*model.Chapter) {
						rs.applyTXTTocReparsed(book, chs)
					}, func(snap *model.Book) {
						rs.persistProgress()
						if cur := rs.book.Peek(); cur != nil {
							snap.DurChapterIndex = cur.DurChapterIndex
							snap.DurChapterPos = cur.DurChapterPos
							snap.DurChapterTitle = cur.DurChapterTitle
						}
					}, drawer)
				}
				myui.Dynamic(func() {
					if sz := c.Size().Get(); sz.Width >= wideBreakpoint {
						myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
							buildTOC(true)
							myui.Box().Label(locales.ReaderTapBlankToCloseToc()).OnClick(func() {
								rs.noteReaderInput()
								rs.showTOC.Set(false)
							}).Style(
								s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
								s.Background(s.RGBA(0, 0, 0, 0.42)),
								s.Cursor(s.CursorPointer),
							)
						})
						return
					}
					buildTOC(false)
				})
			})
		})
	})
}

func (a *App) readerErrorView() {
	rs := a.reader
	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(28),
		s.Gap(12),
	).Children(func() {
		myui.Text(locales.ReaderChapterLoadFailed()).Style(s.FontSize(18), s.FontWeight(s.Bold))
		myui.Text(rs.errMsg).Style(s.FontSize(14), s.TextColor(s.Palette.Danger), s.MaxWidth(460))
		myui.Row().Style(s.Wrap(true), s.Gap(8), s.Justify(s.Center)).Children(func() {
			kit.PlainPrimaryButton(locales.ReaderRetry()).OnClick(func() {
				rs.loadChapter(rs.chapterIdx.Peek(), rs.charPos.Peek(), false)
			})
			myui.Show(rs.certErr, func() {
				kit.PlainButton(locales.ReaderTrustCertRetry()).OnClick(func() {
					rs.trustCertAndRetry()
				})
			})
			kit.PlainButton(locales.ReaderOpenToc()).OnClick(func() {
				rs.showTOC.Set(true)
			})
			kit.PlainButton(locales.ReaderBackToShelf()).OnClick(func() {
				rs.closeReader()
			})
		})
	})
}

func (a *App) readerPagedSurface() {
	c := myui.Current()
	rs := a.reader
	var canvas myui.Element
	var downX, downY float32
	var wheel pageWheel

	// MyGo Draw does not track signals: trigger Repaint reactively via Effect.
	myui.Effect(func() {
		rs.layoutVer.Get()
		rs.pageIdx.Get()
		a.prefs.Get()
		a.systemDark.Get()
		a.fontVersion.Get()
		rs.images.ver.Get()
		if rs.auto != nil {
			rs.auto.running.Get()
			rs.auto.progress.Get()
		}
		canvas.Repaint()
	})

	myui.Box().Ref(&canvas).Label(locales.ReaderReadingBody()).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
	).OnPointer(func(e myui.PointerEvent) {
		prefs := a.prefs.Peek()
		viewH := c.Size().Peek().Height
		if e.Kind == myui.PointerPress || e.Kind == myui.PointerRelease {
			rs.noteReaderInput()
		}
		switch e.Kind {
		case myui.PointerPress:
			downX, downY = e.X, e.Y
			if rs.showMenu.Peek() {
				// The press only closes the menu.
				rs.overflowOpen.Set(false)
				rs.selectionPointerCancel()
				return
			}
			rs.selectionPointerDown(c, e, prefs, viewH)
		case myui.PointerMove:
			rs.selectionPointerMove(e, prefs, true)
		case myui.PointerCancel:
			rs.selectionPointerCancel()
		case myui.PointerRelease:
			if rs.showMenu.Peek() {
				rs.showMenu.Set(false)
				rs.showConfig.Set(false)
				rs.overflowOpen.Set(false)
				return
			}
			if rs.selectionPointerUp(prefs, viewH) {
				return
			}
			if e.Button != 0 {
				return
			}
			dx := e.X - downX
			dy := e.Y - downY
			switch {
			case dx < -40 && math.Abs(float64(dx)) > math.Abs(float64(dy)):
				rs.turnPage(1)
			case dx > 40 && math.Abs(float64(dx)) > math.Abs(float64(dy)):
				rs.turnPage(-1)
			case math.Abs(float64(dx)) < 14 && math.Abs(float64(dy)) < 14:
				if src, alt, ok := rs.imageTargetAtViewPoint(e.X, e.Y, prefs); ok {
					rs.openImagePreviewSrc(src, alt)
					return
				}
				if zone := readingTapZone(e, c.Size().Peek(), c.SafeArea().Peek()); zone >= 0 {
					rs.runClickAction(a.prefs.Peek().ClickActions[zone], 0)
				}
			}
		}
	}).OnScroll(func(e myui.ScrollEvent) bool {
		rs.noteReaderInput()
		if dir := wheel.step(e, time.Now()); dir != 0 {
			rs.turnPage(dir)
		}
		return true
	}).Draw(func(p *myui.Painter, r myui.Rect) {
		prefs := a.prefs.Peek()
		rt := prefs.EffectiveReaderTheme(a.systemDark.Peek())
		lay := rs.currentLayout()
		if lay == nil || len(lay.Pages) == 0 {
			return
		}
		pgIdx := rs.alignSpreadIndex(min(max(rs.pageIdx.Peek(), 0), len(lay.Pages)-1))
		leftX := r.X + prefs.MarginX
		topHeaderY := r.Y + 6
		bodyTopY := r.Y + prefs.MarginY + 26

		if next, h := rs.autoReveal(lay, r.H); h > 0 {
			rs.drawAutoSweep(p, r, lay, pgIdx, next, h, leftX, bodyTopY, rt)
		} else {
			rs.drawSpreadAt(p, r, lay, pgIdx, leftX, bodyTopY, rt)
		}

		// Top subtle header (chapter title)
		header := func(title string) {
			if title == "" {
				return
			}
			hdr := p.ShapeText(title, s.Of(s.FontSize(11), s.Font(a.readerHeaderFont(prefs))), max(r.W-2*prefs.MarginX-80, 60))
			p.Text(hdr, leftX, topHeaderY, rt.Muted)
		}
		if next, h := rs.autoRevealChapter(lay, r.H); next != nil {
			p.Clip(myui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}, 0, func() { header(next.title()) })
			p.Clip(myui.Rect{X: r.X, Y: r.Y + h, W: r.W, H: r.H - h}, 0, func() { header(rs.chapterTitlePeek()) })
		} else {
			header(rs.chapterTitlePeek())
		}
		if rs.fromCache.Peek() {
			badge := p.ShapeText(locales.ReaderOfflineCache(), s.FontSize(10), 0)
			p.Text(badge, r.X+r.W-prefs.MarginX-badge.Width, topHeaderY+1, rt.Muted)
		}

		// Bottom footer (page progress & chapter progress)
		totalChs := len(rs.chapters.Peek())
		chNum := rs.chapterIdx.Peek() + 1
		pageNum, pageTotal := rs.pageFooterNumbers(lay, pgIdx)
		footerText := locales.ReaderPageChapterProgress(pageNum, pageTotal, chNum, totalChs)
		foot := p.ShapeText(footerText, s.FontSize(11), 0)
		p.Text(foot, r.X+r.W-prefs.MarginX-foot.Width, r.Y+r.H-20, rt.Muted)
	})
}

// drawReadings draws the readings above a line of text, whose top left corner
// is at (x, y). They reach into the space of the line before.
func drawReadings(p *myui.Painter, l typeset.Line, x, y float32, rt ReaderTheme) {
	for _, m := range l.Ruby {
		p.Text(m.Layout, x+m.X, y+m.Y, rt.FG)
	}
}

func (a *App) readerScrollSurface() {
	c := myui.Current()
	rs := a.reader
	var scrollCanvas myui.Element
	var downX, downY, downScrollY float32
	var dragged bool

	myui.Effect(func() {
		rs.layoutVer.Get()
		a.prefs.Get()
		a.systemDark.Get()
		a.fontVersion.Get()
		rs.scrollState.Y()
		rs.images.ver.Get()
		scrollCanvas.Repaint()
	})

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		myui.ScrollView().TrackScroll(rs.scrollState).Label(locales.ReaderContinuousScrollBody()).OnPointer(func(e myui.PointerEvent) {
			prefs := a.prefs.Peek()
			viewH := c.Size().Peek().Height
			if e.Kind == myui.PointerPress || e.Kind == myui.PointerRelease {
				rs.noteReaderInput()
			}
			switch e.Kind {
			case myui.PointerPress:
				downX, downY = e.X, e.Y
				downScrollY = rs.scrollState.Y()
				dragged = false
				if rs.showMenu.Peek() {
					// The press only closes the menu.
					rs.overflowOpen.Set(false)
					rs.selectionPointerCancel()
					return
				}
				rs.selectionPointerDown(c, e, prefs, viewH)
			case myui.PointerMove:
				if math.Hypot(float64(e.X-downX), float64(e.Y-downY)) >= 10 {
					dragged = true
				}
				rs.selectionPointerMove(e, prefs, false)
			case myui.PointerCancel:
				dragged = true
				rs.selectionPointerCancel()
			case myui.PointerRelease:
				if rs.showMenu.Peek() {
					rs.showMenu.Set(false)
					rs.showConfig.Set(false)
					rs.overflowOpen.Set(false)
					return
				}
				if rs.selectionPointerUp(prefs, viewH) {
					return
				}
				if e.Button != 0 || dragged || math.Abs(float64(rs.scrollState.Y()-downScrollY)) > 0.5 {
					return
				}
				if src, alt, ok := rs.imageTargetAtViewPoint(e.X, e.Y, prefs); ok {
					rs.openImagePreviewSrc(src, alt)
					return
				}
				size := c.Size().Peek()
				ins := c.SafeArea().Peek()
				if zone := readingTapZone(e, size, ins); zone >= 0 {
					rs.runClickAction(a.prefs.Peek().ClickActions[zone], max(size.Height-ins.Top-ins.Bottom, 0))
				}
			}
			// Without an axis the surface would follow a finger going down too,
			// and the text would never scroll by touch.
		}).DragAxis(s.Horizontal).Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(0),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					prefs := a.prefs.Get()
					return s.Padding(prefs.MarginY, prefs.MarginX, prefs.MarginY+24, prefs.MarginX)
				}),
				s.Gap(scrollHeaderGap),
			).Children(func() {
				// Chapter header bar in scroll mode
				myui.Row().Style(s.Width(s.Fill), s.Height(scrollHeaderHeight), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					myui.Text(rs.chapterTitle).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
						return s.TextColor(a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get()).Muted)
					}))
					// The buttons in the text take no focus: it would scroll to
					// them, losing the reader's place, and then take Space.
					kit.PlainButton(locales.ReaderMenu()).OnClick(func() {
						rs.noteReaderInput()
						rs.showMenu.Update(func(v bool) bool { return !v })
					}).TabStop(false).KeepFocus().Style(
						s.Padding(2, 10), s.MinHeight(0), s.FontSize(12), s.BorderWidth(0))
				})

				// Custom-drawn virtualized scroll text block
				myui.Box().Ref(&scrollCanvas).Label(locales.ReaderScrollContentArea()).Style(
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						rs.layoutVer.Get()
						h := float32(200)
						if lay := rs.currentLayout(); lay != nil && lay.TotalHeight > h {
							h = lay.TotalHeight
						}
						return s.Height(h)
					}),
				).Draw(func(p *myui.Painter, r myui.Rect) {
					prefs := a.prefs.Peek()
					rt := prefs.EffectiveReaderTheme(a.systemDark.Peek())
					lay := rs.currentLayout()
					if lay == nil {
						return
					}
					// Paint only lines near the visible scroll window for high performance.
					scrollY := rs.scrollState.Y()
					viewH := c.Size().Peek().Height
					if viewH <= 0 {
						viewH = 900
					}
					visTop := scrollY - 200
					visBot := scrollY + viewH + 200
					first := 0
					for first < len(lay.ScrollLines) && lay.ScrollLines[first].Y+lay.ScrollLines[first].Height < visTop {
						first++
					}
					last := first
					for last < len(lay.ScrollLines) && lay.ScrollLines[last].Y <= visBot {
						last++
					}
					rs.drawLines(p, lay.ScrollLines[first:last], r.X, r.Y, r.X, r.W, rt)
				})

				// Chapter navigation buttons at bottom of continuous scroll
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(12), s.Padding(12, 0)).Children(func() {
					kit.PlainButton(locales.ReaderPrevChapter()).Disabled(func() bool { return rs.chapterIdx.Get() <= 0 }).OnClick(func() {
						rs.prevChapter(false)
					}).TabStop(false).KeepFocus().Style(s.Grow(1))
					kit.PlainPrimaryButton(locales.ReaderNextChapter()).Disabled(func() bool {
						return rs.chapterIdx.Get()+1 >= len(rs.chapters.Get())
					}).OnClick(func() {
						rs.nextChapter()
					}).TabStop(false).KeepFocus().Style(s.Grow(1))
				})
			})
			myui.Show(rs.sel.capture, func() {
				a.selectionDragLayer()
			})
		})
		// Lightweight fixed progress footer while scrolling continuously.
		footer := myui.Row().Label(locales.ReaderScrollProgress()).Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(3, 14), s.Gap(8), s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr {
				rt := a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get())
				return s.Of(
					s.Background(rt.BarBG),
					s.BorderColor(rt.Muted.Alpha(0.22)),
				)
			}),
		)
		footer.Children(func() {
			myui.Text(rs.chapterTitle).Style(
				s.FontSize(11), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get()).Muted)
				}),
			)
			myui.Text(func() string {
				maxY := float64(rs.scrollState.MaxY())
				if maxY <= 0 {
					return "0%"
				}
				pct := float64(rs.scrollState.Y()) / maxY * 100
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				return fmt.Sprintf("%d%%", int(math.Round(pct)))
			}).Label(locales.ReaderScrollProgressPercent()).Style(
				s.FontSize(11), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get()).Muted)
				}),
			)
		})
	})
}

func (a *App) readerOverlaysView() {
	rs := a.reader
	sliderVal := myui.NewSignal(float64(rs.chapterIdx.Peek()))
	dragging := myui.NewSignal(false)

	myui.Watch(func() int { return rs.chapterIdx.Get() }, func(idx, _ int) {
		sliderVal.Set(float64(idx))
	})
	myui.Watch(sliderVal.Get, func(value, previous float64) {
		if value != previous {
			rs.noteReaderInput()
		}
	})

	a.readerTopBar()
	myui.Show(rs.overflowOpen, func() {
		a.readerOverflowMenu()
	})
	myui.Show(rs.showConfig, func() {
		a.readerCompactSettings()
	}, func() {
		a.readerBottomBar(sliderVal, dragging)
	})
}

// readerTypographyControls is the reader's settings on the Settings tab.
func (a *App) readerTypographyControls() {
	myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		a.readerTypographyGrid(locales.SettingsPageModeSwipe(), locales.SettingsPageModeScroll())
		a.readerThemeSwatches(false)
		settingsValueRow(locales.ReaderFontSetting(), locales.FontChooseReaderFont(), func() string {
			return a.readerFontLabel(a.prefs.Get().FontChoice)
		}, func() { a.fonts.openDialog() })
		settingsValueRow(locales.ReaderTapZoneSetting(), locales.ReaderAdjustTapZones(), func() string { return locales.ReaderAdjust() }, func() { a.openTapZoneDialog() })
		a.readerCustomColorsEntry()
	})
}

// settingsValueRow is a tappable capsule: a name, its value and a chevron.
func settingsValueRow(name, label string, value func() string, onClick func()) {
	myui.ButtonBase().Label(label).OnClick(onClick).Style(
		kit.ButtonStyle(kit.Secondary, kit.MD), s.Width(s.Fill), s.Padding(4, 14), s.Gap(8),
	).Children(func() {
		myui.Text(name).Style(s.Grow(1), s.FontSize(13))
		myui.Text(value).Style(s.MinWidth(0), s.SingleLine(true), s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Icon(kit.ChevronRight()).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
	})
}

type readerImagePreview struct {
	Open    bool
	BookURL string
	Src     string
	Alt     string
	W, H    int
}

// imageTargetAtViewPoint finds a block or inline picture at view coordinates.
// Auto reading has none: its taps are for the controls, which a page that is
// all picture would hide, and the sweep shows parts of two pages.
func (rs *readerState) imageTargetAtViewPoint(px, py float32, prefs ReaderPrefs) (src, alt string, ok bool) {
	if rs.auto != nil && rs.auto.running.Peek() {
		return "", "", false
	}
	lay, lines, originX, originY := rs.selectionLines(prefs)
	if lay == nil {
		return "", "", false
	}
	x, y := px-originX, py-originY
	if im := typeset.InlineImageAt(lines, x, y); im != nil {
		return im.Src, im.Alt, true
	}
	if l := lay.HitImage(lines, x, y); l != nil && l.IsImage {
		return l.ImageSrc, l.ImageAlt, true
	}
	return "", "", false
}

func (rs *readerState) openImagePreviewSrc(src, alt string) {
	if src == "" {
		return
	}
	book := rs.book.Peek()
	if book == nil {
		return
	}
	rs.clearSelection()
	rs.showMenu.Set(false)
	rs.showConfig.Set(false)
	w, h, _ := rs.images.cachedDims(book.URL, src)
	rs.preview.Set(readerImagePreview{
		Open:    true,
		BookURL: book.URL,
		Src:     src,
		Alt:     alt,
		W:       w,
		H:       h,
	})
}

func (rs *readerState) closePreview() {
	rs.preview.Set(readerImagePreview{})
}

func (rs *readerState) drawImageLine(p *myui.Painter, l typeset.Line, rect myui.Rect, rt ReaderTheme) {
	rs.drawImageRect(p, l.ImageSrc, l.ImageAlt, rect, rt)
}

func (rs *readerState) drawInlineImages(p *myui.Painter, l typeset.Line, originX, lineTopY float32, rt ReaderTheme) {
	for _, im := range l.InlineImages {
		rect := myui.Rect{X: originX + im.X, Y: lineTopY + im.Y, W: im.W, H: im.H}
		rs.drawImageRect(p, im.Src, im.Alt, rect, rt)
	}
}

func (rs *readerState) drawImageRect(p *myui.Painter, src, alt string, rect myui.Rect, rt ReaderTheme) {
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	book := rs.book.Peek()
	bookURL := ""
	if book != nil {
		bookURL = book.URL
	}
	bm, st, _ := rs.images.lookup(bookURL, src)
	switch {
	case st == readerImageReady && bm != nil:
		p.Image(bm, rect, myui.Contain)
		p.Border(rect, rt.Muted.Alpha(0.28), 1, 4)
	case st == readerImageFailed:
		rs.drawImagePlaceholder(p, rect, rt, fallbackImageLabel(alt))
	default:
		rs.drawImagePlaceholder(p, rect, rt, locales.ReaderImageLoading())
	}
}

func (rs *readerState) drawImagePlaceholder(p *myui.Painter, rect myui.Rect, rt ReaderTheme, label string) {
	p.Fill(rect, rt.BarBG, 6)
	p.Border(rect, rt.Muted.Alpha(0.3), 1, 6)
	textW := max(rect.W-16, 40)
	tl := p.ShapeText(label, s.Of(s.FontSize(12)), textW)
	x := rect.X + max((rect.W-tl.Width)/2, 4)
	y := rect.Y + max((rect.H-tl.Height)/2, 4)
	p.Text(tl, x, y, rt.Muted)
}

func (a *App) readerImagePreviewView() {
	rs := a.reader
	var canvas myui.Element
	myui.Effect(func() {
		rs.preview.Get()
		rs.images.ver.Get()
		a.prefs.Get()
		a.systemDark.Get()
		canvas.Repaint()
	})
	myui.Box().Ref(&canvas).Label(locales.ReaderImagePreview()).OnPointer(func(e myui.PointerEvent) {
		if e.Kind == myui.PointerPress || e.Kind == myui.PointerRelease {
			rs.noteReaderInput()
		}
	}).Style(
		s.Position(s.Absolute),
		s.Top(0),
		s.Left(0),
		s.Right(0),
		s.Bottom(0),
		s.ZIndex(20),
		s.Dynamic(func() s.Attr {
			rt := a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get())
			return s.Background(rt.BG)
		}),
	).Draw(func(p *myui.Painter, r myui.Rect) {
		prefs := a.prefs.Peek()
		rt := prefs.EffectiveReaderTheme(a.systemDark.Peek())
		preview := rs.preview.Peek()
		p.Fill(r, rt.BG, 0)
		box := myui.Rect{
			X: r.X + 16,
			Y: r.Y + 64,
			W: max(r.W-32, 0),
			H: max(r.H-64-20, 0),
		}
		if box.W <= 0 || box.H <= 0 {
			return
		}
		bm, st, _ := rs.images.lookup(preview.BookURL, preview.Src)
		switch {
		case st == readerImageReady && bm != nil:
			p.Image(bm, box, myui.Contain)
		case st == readerImageFailed:
			rs.drawImagePlaceholder(p, box, rt, fallbackImageLabel(preview.Alt)+"\n"+locales.ReaderImageCannotDisplay())
		default:
			rs.drawImagePlaceholder(p, box, rt, locales.ReaderImageLoading())
		}
	}).Children(func() {
		myui.Row().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Left(0),
			s.Right(0),
			s.ZIndex(21),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Padding(10, 14),
			s.Gap(10),
			s.Align(s.Center),
		).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Text(func() string {
					if p := rs.preview.Get(); p.Alt != "" {
						return p.Alt
					}
					return locales.ReaderIllustrationPreview()
				}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
				myui.Show(func() bool {
					rs.images.ver.Get()
					p := rs.preview.Get()
					w, h, ok := rs.images.cachedDims(p.BookURL, p.Src)
					return ok && w > 0 && h > 0
				}, func() {
					myui.Text(func() string {
						rs.images.ver.Get()
						p := rs.preview.Get()
						w, h, _ := rs.images.cachedDims(p.BookURL, p.Src)
						return fmt.Sprintf("%d × %d", w, h)
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
			})
			myui.Show(func() bool {
				rs.images.ver.Get()
				p := rs.preview.Get()
				if !p.Open {
					return false
				}
				_, failed := rs.images.failedMessage(p.BookURL, p.Src)
				return failed
			}, func() {
				kit.PlainButton(locales.ReaderImageRetry()).Label(locales.ReaderImageRetry()).OnClick(func() {
					rs.noteReaderInput()
					p := rs.preview.Peek()
					rs.images.retry(p.BookURL, p.Src)
				}).Style(s.Padding(4, 10), s.MinHeight(0))
			})
			kit.PlainButton(locales.ReaderClose()).Label(locales.ReaderCloseImagePreview()).OnClick(func() {
				rs.noteReaderInput()
				rs.closePreview()
			})
		})
	})
}
