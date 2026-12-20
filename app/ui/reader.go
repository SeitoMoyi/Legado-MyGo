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

	"legado-mygo/app/typeset"
	"legado-mygo/core/download"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	corenet "legado-mygo/core/net"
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

	loading    *myui.Signal[bool]
	errMsg     *myui.Signal[string]
	certErr    *myui.Signal[bool]
	fromCache  *myui.Signal[bool]
	showMenu   *myui.Signal[bool]
	showTOC    *myui.Signal[bool]
	showConfig *myui.Signal[bool]

	// Computed layout for current viewport & prefs.
	layoutMu    sync.RWMutex
	layout      *typeset.ChapterLayout
	layoutVer   *myui.Signal[int]
	scrollState *myui.ScrollState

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

	// A bookmark whose quoted text should refine its place once the chapter
	// text has been processed and laid out again.
	pendingBookmark *model.Bookmark
	prefetchCancel  context.CancelFunc
}

func newReaderState(app *App) *readerState {
	return &readerState{
		app:         app,
		book:        myui.NewSignalFunc[*model.Book](nil, nil),
		chapters:    myui.NewSignalFunc([]*model.Chapter(nil), nil),
		chapterIdx:  myui.NewSignal(0),
		chapterBody: myui.NewSignal(""),
		textVersion: myui.NewSignal(0),
		charPos:     myui.NewSignal(0),
		pageIdx:     myui.NewSignal(0),
		loading:     myui.NewSignal(false),
		errMsg:      myui.NewSignal(""),
		certErr:     myui.NewSignal(false),
		fromCache:   myui.NewSignal(false),
		showMenu:    myui.NewSignal(false),
		showTOC:     myui.NewSignal(false),
		showConfig:  myui.NewSignal(false),
		layoutVer:   myui.NewSignal(0),
		scrollState: myui.NewScrollState(),
		content:     newReaderContentState(app),
		sel:         newSelectionState(),
		images:      newReaderImageCache(app),
		preview:     myui.NewSignal(readerImagePreview{}),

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
			a.Toast("读取本地书籍目录失败："+formatError(err), true)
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
	bookCopy := cloneBook(b)
	rs := a.reader
	rs.inShelf = inShelf
	rs.open = true
	rs.book.Set(bookCopy)
	rs.chapters.Set(chs)
	rs.bindReaderBook(bookCopy)
	rs.showMenu.Set(false)
	rs.showTOC.Set(false)
	rs.showConfig.Set(false)
	rs.images.Reset()
	rs.preview.Set(readerImagePreview{})
	rs.pendingEndOfChapter = false
	rs.pendingBookmark = nil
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
		rs.errMsg.Set("没有匹配到章节，请调整目录规则")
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
	a.detailBook.Set(cloneBook(book))
	a.detailChapters.Set(chs)
	if len(chs) == 0 {
		a.detailErr.Set("没有匹配到章节，请调整目录规则")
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
	rs.load(idx, pos, goToEnd, false)
}

// refreshChapter asks the site again for the chapter being read, whose kept
// text may be from before a login. The kept text stays until that works.
func (rs *readerState) refreshChapter() {
	rs.noteReaderInput()
	rs.load(rs.chapterIdx.Peek(), rs.charPos.Peek(), false, true)
}

func (rs *readerState) load(idx, pos int, goToEnd, fresh bool) {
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
	rs.beginChapter(ch)
	rs.loading.Set(true)
	rs.chapterBody.Set("")

	// Persist target chapter immediately when on shelf.
	rs.persistProgress()

	// Fast-path: check offline SQLite cache first for online books!
	if !fresh && !local.IsLocal(book) && rs.app.cfg.Store != nil {
		if cached, ok, err := rs.app.cfg.Store.Content(ch); err == nil && ok && strings.TrimSpace(cached) != "" {
			rs.fromCache.Set(true)
			rs.receiveRaw(cached, book, ch)
			rs.prefetchAhead(book, chs, idx)
			return
		}
	}

	ctx, cancel := host.WithTimeout(context.Background(), 35*time.Second)
	rs.loadCancel = cancel

	bookSnap := cloneBook(book)
	chSnap := cloneChapter(ch)
	nextURL := ""
	if idx+1 < len(chs) {
		nextURL = chs[idx+1].URL
	}

	go func() {
		defer cancel()
		var (
			body    string
			saveErr error
			err     error
		)
		if local.IsLocal(bookSnap) {
			body, err = local.Content(bookSnap, chSnap)
		} else {
			if rs.app.cfg.Store == nil || rs.app.cfg.Engine == nil {
				err = errors.New("引擎未就绪")
			} else {
				src, serr := rs.app.cfg.Store.Source(bookSnap.Origin)
				if serr != nil || src == nil {
					err = errors.New("找不到该书对应的书源，无法在线加载未缓存章节")
				} else {
					if rs.app.download != nil {
						var res download.ContentResult
						res, err = rs.app.download.ReaderContent(ctx, src, bookSnap, chSnap, nextURL)
						body, saveErr = res.Text, res.SaveErr
					} else {
						body, err = rs.app.cfg.Engine.Content(ctx, src, bookSnap, chSnap, nextURL)
						if err == nil && strings.TrimSpace(body) != "" {
							saveErr = rs.app.cfg.Store.SaveContent(chSnap, body)
						}
					}
				}
			}
		}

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
				rs.app.Toast("章节已读取，但写入离线缓存失败："+saveErr.Error(), true)
			}
			rs.prefetchAhead(bookSnap, chs, idx)
		})
	}()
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
	rs.app.download.Prefetch(ctx, cloneBook(book), chs, curIdx, count)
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

func (rs *readerState) relayout(viewW, viewH float32, prefs ReaderPrefs) {
	if viewW < 120 || viewH < 120 {
		return
	}
	body := rs.chapterBody.Peek()
	title := rs.chapterTitlePeek()
	// Reserve room for header (28) + footer (26) + margins.
	contentW := max(viewW-2*prefs.MarginX, 80)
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
	}
	if b := rs.book.Peek(); b != nil && local.IsLocal(b) && !local.IsLocalTXT(b) {
		bookURL := b.URL
		images := rs.images
		cfg.ImageSize = func(src string) (int, int, bool) {
			return images.ImageSize(bookURL, src)
		}
	}
	lay := typeset.Layout(title, body, cfg)

	rs.layoutMu.Lock()
	rs.layout = lay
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
	if rs.pendingEndOfChapter && len(lay.Pages) > 0 {
		rs.pendingEndOfChapter = false
		last := len(lay.Pages) - 1
		rs.pageIdx.Set(last)
		rs.charPos.Set(lay.Pages[last].StartUTF16)
		if prefs.ScrollMode {
			rs.scrollState.ScrollTo(0, scrollYFor(lay, lay.Pages[last].StartUTF16, prefs))
		}
		rs.persistProgress()
	} else {
		anchor := rs.charPos.Peek()
		pg := lay.PageForUTF16(anchor)
		rs.pageIdx.Set(pg)
		if prefs.ScrollMode {
			rs.scrollState.ScrollTo(0, scrollYFor(lay, anchor, prefs))
		}
	}
	rs.layoutVer.Update(func(v int) int { return v + 1 })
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
	cur := rs.pageIdx.Peek()
	next := cur + delta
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
		rs.app.Toast("已经是最后一章了", false)
		return
	}
	rs.loadChapter(cur+1, 0, false)
}

func (rs *readerState) prevChapter(toLastPage bool) {
	rs.noteReaderInput()
	cur := rs.chapterIdx.Peek()
	if cur-1 < 0 {
		rs.app.Toast("已经是第一章了", false)
		return
	}
	rs.loadChapter(cur-1, 0, toLastPage)
}

func (rs *readerState) closeReader() {
	rs.clearSelection()
	rs.preview.Set(readerImagePreview{})
	rs.images.Reset()
	rs.cancelBackground()
	rs.stopContentWork()
	rs.persistProgress()
	if rs.app.progressSync != nil {
		rs.app.progressSync.pushOnClose(10 * time.Second)
		rs.app.progressSync.cancelSession()
	}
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
	rs.app.Toast("已信任此书源证书，正在重新加载本章", false)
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
			prefs:        a.prefs.Get(),
			fontVer:      a.fontVersion.Get(),
			textVer:      rs.textVersion.Get(),
			chapterIdx:   rs.chapterIdx.Get(),
			imageDimsVer: rs.images.dimsVer.Get(),
		}
	}, func(k, _ layoutKey) {
		if k.w > 0 && k.h > 0 {
			rs.relayout(float32(k.w), float32(k.h), k.prefs)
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
		switch {
		case rs.showTOC.Peek():
			rs.showTOC.Set(false)
		case rs.showConfig.Peek():
			rs.showConfig.Set(false)
		case rs.showMenu.Peek():
			rs.showMenu.Set(false)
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
			rs.scrollPage(dir, c.Size().Peek().Height-ins.Top-ins.Bottom)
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
			rs.showMenu.Set(true)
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
		// Main reading surface (either TOC, Error, Loading, Continuous Scroll, or Paged Canvas)
		myui.Show(rs.showTOC, func() {
			title := "目录"
			if b := rs.book.Peek(); b != nil {
				title = b.Name + " · 目录"
			}
			a.tocPanelView(title, rs.chapters, rs.content.titles, func() int {
				return rs.chapterIdx.Get()
			}, func() {
				rs.noteReaderInput()
				rs.showTOC.Set(false)
			}, func(ch *model.Chapter) {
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
			})
		}, func() {
			// Body surface
			myui.Show(func() bool { return rs.errMsg.Get() != "" }, func() {
				a.readerErrorView()
			}, func() {
				myui.Show(rs.loading, func() {
					myui.Column().Label("正文加载中").OnClick(func() {
						rs.noteReaderInput()
						rs.showMenu.Update(func(v bool) bool { return !v })
					}).Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(10),
					).Children(func() {
						myui.Text("正在加载章节...").Style(s.FontSize(16))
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
			myui.Show(rs.showMenu, func() {
				a.readerOverlaysView()
			})

			myui.Show(func() bool {
				return rs.sel.active.Get() && !rs.showTOC.Get() && !rs.loading.Get() && rs.errMsg.Get() == ""
			}, func() {
				a.readerSelectionOverlay()
			})

			myui.Show(func() bool {
				return rs.preview.Get().Open
			}, func() {
				a.readerImagePreviewView()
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
		myui.Text("章节加载失败").Style(s.FontSize(18), s.FontWeight(s.Bold))
		myui.Text(rs.errMsg).Style(s.FontSize(14), s.TextColor(s.Palette.Danger), s.MaxWidth(460))
		myui.Row().Style(s.Wrap(true), s.Gap(8), s.Justify(s.Center)).Children(func() {
			myui.PrimaryButton("重试").OnClick(func() {
				rs.loadChapter(rs.chapterIdx.Peek(), rs.charPos.Peek(), false)
			})
			myui.Show(rs.certErr, func() {
				myui.Button("信任此书源证书并重试").OnClick(func() {
					rs.trustCertAndRetry()
				})
			})
			myui.Button("打开目录").OnClick(func() {
				rs.showTOC.Set(true)
			})
			myui.Button("返回书架").OnClick(func() {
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
		canvas.Repaint()
	})

	myui.Box().Ref(&canvas).Label("阅读正文").Style(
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
				if img := rs.imageAtViewPoint(e.X, e.Y, prefs); img != nil {
					rs.openImagePreview(img)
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
		p.Fill(r, rt.BG, 0)

		lay := rs.currentLayout()
		if lay == nil || len(lay.Pages) == 0 {
			return
		}
		pgIdx := min(max(rs.pageIdx.Peek(), 0), len(lay.Pages)-1)
		pg := lay.Pages[pgIdx]

		leftX := r.X + prefs.MarginX
		topHeaderY := r.Y + 6
		bodyTopY := r.Y + prefs.MarginY + 26

		// Top subtle header (chapter title)
		if title := rs.chapterTitlePeek(); title != "" {
			hdr := p.ShapeText(title, s.Of(s.FontSize(11), s.Font(a.cfg.FontFamily())), max(r.W-2*prefs.MarginX-80, 60))
			p.Text(hdr, leftX, topHeaderY, rt.Muted)
		}
		if rs.fromCache.Peek() {
			badge := p.ShapeText("离线缓存", s.FontSize(10), 0)
			p.Text(badge, r.X+r.W-prefs.MarginX-badge.Width, topHeaderY+1, rt.Muted)
		}

		// Body lines
		for _, l := range pg.Lines {
			if l.IsImage {
				rect := myui.Rect{X: leftX + l.ImageX, Y: bodyTopY + l.Y, W: l.ImageW, H: l.ImageH}
				rs.drawImageLine(p, l, rect, rt)
				continue
			}
			if l.Layout == nil || l.LineIndex < 0 || l.LineIndex >= len(l.Layout.Lines) {
				continue
			}
			ln := l.Layout.Lines[l.LineIndex]
			y := bodyTopY + l.Y
			p.Clip(myui.Rect{X: r.X, Y: y, W: r.W, H: ln.Height + 1}, 0, func() {
				p.Text(l.Layout, leftX, y-ln.Y, rt.FG)
			})
		}

		// Bottom footer (page progress & chapter progress)
		totalChs := len(rs.chapters.Peek())
		chNum := rs.chapterIdx.Peek() + 1
		footerText := fmt.Sprintf("第 %d/%d 页 · 第 %d/%d 章", pgIdx+1, len(lay.Pages), chNum, totalChs)
		foot := p.ShapeText(footerText, s.FontSize(11), 0)
		p.Text(foot, r.X+r.W-prefs.MarginX-foot.Width, r.Y+r.H-20, rt.Muted)
	})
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

	myui.ScrollView().TrackScroll(rs.scrollState).Label("连续滚动正文").OnPointer(func(e myui.PointerEvent) {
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
				return
			}
			if rs.selectionPointerUp(prefs, viewH) {
				return
			}
			if e.Button != 0 || dragged || math.Abs(float64(rs.scrollState.Y()-downScrollY)) > 0.5 {
				return
			}
			if img := rs.imageAtViewPoint(e.X, e.Y, prefs); img != nil {
				rs.openImagePreview(img)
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
		s.Height(s.Fill),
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
				myui.Button("菜单").OnClick(func() {
					rs.noteReaderInput()
					rs.showMenu.Update(func(v bool) bool { return !v })
				}).TabStop(false).KeepFocus().Style(s.Padding(4, 10), s.FontSize(12))
			})

			// Custom-drawn virtualized scroll text block
			myui.Box().Ref(&scrollCanvas).Label("滚动内容区").Style(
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

				for _, l := range lay.ScrollLines {
					if l.Y+l.Height < visTop {
						continue
					}
					if l.Y > visBot {
						break
					}
					if l.IsImage {
						rect := myui.Rect{X: r.X + l.ImageX, Y: r.Y + l.Y, W: l.ImageW, H: l.ImageH}
						rs.drawImageLine(p, l, rect, rt)
						continue
					}
					if l.Layout == nil || l.LineIndex < 0 || l.LineIndex >= len(l.Layout.Lines) {
						continue
					}
					ln := l.Layout.Lines[l.LineIndex]
					y := r.Y + l.Y
					p.Clip(myui.Rect{X: r.X, Y: y, W: r.W, H: ln.Height + 1}, 0, func() {
						p.Text(l.Layout, r.X, y-ln.Y, rt.FG)
					})
				}
			})

			// Chapter navigation buttons at bottom of continuous scroll
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(12), s.Padding(12, 0)).Children(func() {
				myui.Button("上一章").Disabled(func() bool { return rs.chapterIdx.Get() <= 0 }).OnClick(func() {
					rs.prevChapter(false)
				}).TabStop(false).KeepFocus().Style(s.Grow(1))
				myui.PrimaryButton("下一章").Disabled(func() bool {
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
}

func (a *App) readerOverlaysView() {
	c := myui.Current()
	rs := a.reader
	sliderVal := myui.NewSignal(float64(rs.chapterIdx.Peek()))

	myui.Watch(func() int { return rs.chapterIdx.Get() }, func(idx, _ int) {
		sliderVal.Set(float64(idx))
	})
	myui.Watch(sliderVal.Get, func(value, previous float64) {
		if value != previous {
			rs.noteReaderInput()
		}
	})

	// Top overlay bar
	myui.Row().Style(
		s.Position(s.Absolute),
		s.Top(0),
		s.Left(0),
		s.Right(0),
		s.ZIndex(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
		s.Padding(10, 14),
		s.Gap(10),
	).Children(func() {
		myui.Button("返回").Label("退出阅读").OnClick(func() {
			rs.closeReader()
		})
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			myui.Text(func() string {
				if b := rs.book.Get(); b != nil {
					return b.Name
				}
				return ""
			}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
			myui.Text(rs.chapterTitle).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		if !local.IsLocal(rs.book.Peek()) {
			myui.Button("刷新").Label("刷新本章").Disabled(rs.loading).OnClick(func() {
				rs.refreshChapter()
			})
		}
		myui.Button(func() string {
			if a.prefs.Get().EffectiveDark(a.systemDark.Get()) {
				return "日间"
			}
			return "夜间"
		}).Label("阅读器日夜切换").OnClick(func() {
			rs.noteReaderInput()
			a.toggleDayNight()
		})
	})

	// Bottom overlay bar (+ optional typography settings sheet)
	myui.Column().Style(
		s.Position(s.Absolute),
		s.Bottom(0),
		s.Left(0),
		s.Right(0),
		s.ZIndex(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.Padding(12, 16),
		s.Gap(10),
	).Children(func() {
		// Settings sheet when toggled open
		myui.Show(rs.showConfig, func() {
			myui.ScrollView().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				h := c.Size().Get().Height * 0.55
				if h < 220 {
					h = 220
				}
				return s.MaxHeight(h)
			})).Children(func() {
				a.readerTypographyControls(true)
				myui.Divider()
				a.readerContentControls()
				myui.Divider()
			})
		})

		// Chapter progress bar
		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Button("上一章").Disabled(func() bool { return rs.chapterIdx.Get() <= 0 }).OnClick(func() {
				rs.prevChapter(false)
			})
			maxIdx := float64(max(len(rs.chapters.Peek())-1, 1))
			myui.StepSlider(sliderVal, 0, maxIdx, 1).Label("章节进度").Style(s.Grow(1))
			myui.Button("跳转").OnClick(func() {
				rs.noteReaderInput()
				target := int(math.Round(sliderVal.Peek()))
				if target != rs.chapterIdx.Peek() {
					rs.loadChapter(target, 0, false)
				}
			})
			myui.Button("下一章").Disabled(func() bool {
				return rs.chapterIdx.Get()+1 >= len(rs.chapters.Get())
			}).OnClick(func() {
				rs.nextChapter()
			})
		})

		// Primary action buttons
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			myui.Button("目录").OnClick(func() {
				rs.noteReaderInput()
				rs.showTOC.Set(true)
			}).Style(s.Grow(1), s.MinWidth(60))

			myui.Show(func() bool {
				b := rs.book.Get()
				return b != nil && !local.IsLocal(b)
			}, func() {
				myui.Button("单章换源").Label("单章换源").OnClick(func() {
					rs.noteReaderInput()
					rs.showMenu.Set(false)
					a.openReaderChapterSourceSwitch()
				}).Style(s.Grow(1), s.MinWidth(84))
				myui.Button("整书换源").Label("整书换源").OnClick(func() {
					rs.noteReaderInput()
					rs.showMenu.Set(false)
					a.openReaderBookSourceSwitch()
				}).Style(s.Grow(1), s.MinWidth(84))
			})

			myui.Button("书签").Label("添加书签").OnClick(func() {
				rs.noteReaderInput()
				rs.showMenu.Set(false)
				a.openBookmarkEditorAt(rs.charPos.Peek(), "")
			}).Style(s.Grow(1), s.MinWidth(60))

			myui.Button(func() string {
				if a.prefs.Get().ScrollMode {
					return "切至翻页"
				}
				return "切至滚动"
			}).Label("切换阅读模式").OnClick(func() {
				rs.noteReaderInput()
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.ScrollMode = !p.ScrollMode
					return p
				})
			}).Style(s.Grow(1), s.MinWidth(88))

			myui.Button(func() string {
				if rs.showConfig.Get() {
					return "收起排版"
				}
				return "排版设置"
			}).OnClick(func() {
				rs.noteReaderInput()
				rs.showConfig.Update(func(v bool) bool { return !v })
			}).Style(s.Grow(1), s.MinWidth(72))

			myui.Show(func() bool {
				b := rs.book.Get()
				return rs.inShelf && b != nil && !local.IsLocal(b) && len(rs.chapters.Get()) > 0
			}, func() {
				myui.Button("离线缓存").Label("缓存这本书").OnClick(func() {
					b := rs.book.Peek()
					chs := rs.chapters.Peek()
					if b != nil && len(chs) > 0 {
						rs.showMenu.Set(false)
						a.cache.openChoices(b.URL, b.Name, rs.chapterIdx.Peek(), len(chs))
					}
				}).Style(s.Grow(1))
			})

			myui.Show(func() bool {
				b := rs.book.Get()
				return rs.inShelf && b != nil && a.backup != nil && a.backup.isWebDAVConfigured()
			}, func() {
				myui.Button("拉取进度").OnClick(func() {
					rs.noteReaderInput()
					a.progressSync.pullManual()
				}).Style(s.Grow(1))
				myui.Button("上传进度").OnClick(func() {
					rs.noteReaderInput()
					a.progressSync.pushManual()
				}).Style(s.Grow(1))
			})
		})
	})
}

// readerTypographyControls is shared between the reader settings sheet and the global Settings tab.
func (a *App) readerTypographyControls(showSystemToggle bool) {
	myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Font size
		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("字号").Style(s.Width(64), s.FontSize(13))
			myui.Button("A-").Label("减小字号").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontSize -= 1; return p })
			})
			myui.Text(func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().FontSize)
			}).Style(s.Width(42), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Button("A+").Label("增大字号").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.FontSize += 1; return p })
			})
		})

		// Line height
		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("行距").Style(s.Width(64), s.FontSize(13))
			myui.Button("窄").Label("减小行距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LineHeight = float32(math.Round(float64(p.LineHeight-0.1)*10) / 10)
					return p
				})
			})
			myui.Text(func() string {
				return fmt.Sprintf("%.1f", a.prefs.Get().LineHeight)
			}).Style(s.Width(42), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Button("宽").Label("增大行距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.LineHeight = float32(math.Round(float64(p.LineHeight+0.1)*10) / 10)
					return p
				})
			})
		})

		// Horizontal margin
		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("边距").Style(s.Width(64), s.FontSize(13))
			myui.Button("边距-").Label("减小边距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginX -= 4; return p })
			})
			myui.Text(func() string {
				return fmt.Sprintf("%.0f", a.prefs.Get().MarginX)
			}).Style(s.Width(42), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Button("边距+").Label("增大边距").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.MarginX += 4; return p })
			})
		})

		// Flip mode
		myui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.Text("模式").Style(s.Width(64), s.FontSize(13))
			myui.Button("左右翻页").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = false; return p })
			}).Style(s.Dynamic(func() s.Attr {
				if !a.prefs.Get().ScrollMode {
					return selectedButtonStyle()
				}
				return s.Of()
			}))
			myui.Button("连续滚动").OnClick(func() {
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = true; return p })
			}).Style(s.Dynamic(func() s.Attr {
				if a.prefs.Get().ScrollMode {
					return selectedButtonStyle()
				}
				return s.Of()
			}))
		})

		// Theme swatches
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			myui.Text("配色").Style(s.Width(64), s.FontSize(13))
			for _, th := range ReaderThemes {
				theme := th
				myui.Button(theme.Label).Label("配色:"+theme.Label).OnClick(func() {
					a.clearRawThemeMode()
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
						p.ThemeID = theme.ID
						if theme.Dark {
							p.ThemeMode = ThemeModeDark
						} else {
							p.ThemeMode = ThemeModeLight
							p.LightTheme = theme.ID
						}
						return p
					})
				}).Style(
					s.Background(theme.BG),
					s.TextColor(theme.FG),
					s.Hover(s.Background(theme.BG)),
					s.Pressed(s.Background(theme.BG)),
					s.BorderWidth(2),
					s.Dynamic(func() s.Attr {
						if a.prefs.Get().EffectiveReaderTheme(a.systemDark.Get()).ID == theme.ID {
							return s.BorderColor(s.Palette.Accent)
						}
						return s.BorderColor(s.Palette.Border)
					}),
				)
			}
			if showSystemToggle {
				myui.Button("跟随系统").Label("配色:跟随系统").OnClick(func() {
					a.setThemeMode(ThemeModeSystem)
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().ThemeMode == ThemeModeSystem {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})

		a.readerFontControls()
		a.readerTapControls()
	})
}

type readerImagePreview struct {
	Open    bool
	BookURL string
	Src     string
	Alt     string
	W, H    int
}

func (rs *readerState) imageAtViewPoint(px, py float32, prefs ReaderPrefs) *typeset.Line {
	lay, lines, originX, originY := rs.selectionLines(prefs)
	if lay == nil {
		return nil
	}
	return lay.HitImage(lines, px-originX, py-originY)
}

func (rs *readerState) openImagePreview(l *typeset.Line) {
	if l == nil || !l.IsImage {
		return
	}
	book := rs.book.Peek()
	if book == nil {
		return
	}
	rs.clearSelection()
	rs.showMenu.Set(false)
	rs.showConfig.Set(false)
	w, h, _ := rs.images.cachedDims(book.URL, l.ImageSrc)
	rs.preview.Set(readerImagePreview{
		Open:    true,
		BookURL: book.URL,
		Src:     l.ImageSrc,
		Alt:     l.ImageAlt,
		W:       w,
		H:       h,
	})
}

func (rs *readerState) closePreview() {
	rs.preview.Set(readerImagePreview{})
}

func (rs *readerState) drawImageLine(p *myui.Painter, l typeset.Line, rect myui.Rect, rt ReaderTheme) {
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	book := rs.book.Peek()
	bookURL := ""
	if book != nil {
		bookURL = book.URL
	}
	bm, st, _ := rs.images.lookup(bookURL, l.ImageSrc)
	switch {
	case st == readerImageReady && bm != nil:
		p.Image(bm, rect, myui.Contain)
		p.Border(rect, rt.Muted.Alpha(0.28), 1, 4)
	case st == readerImageFailed:
		rs.drawImagePlaceholder(p, rect, rt, fallbackImageLabel(l.ImageAlt))
	default:
		rs.drawImagePlaceholder(p, rect, rt, "图片加载中...")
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
	myui.Box().Ref(&canvas).Label("图片预览").OnPointer(func(e myui.PointerEvent) {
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
			rs.drawImagePlaceholder(p, box, rt, fallbackImageLabel(preview.Alt)+"\n图片无法显示")
		default:
			rs.drawImagePlaceholder(p, box, rt, "图片加载中...")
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
					return "插图预览"
				}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
				myui.Show(func() bool {
					p := rs.preview.Get()
					return p.W > 0 && p.H > 0
				}, func() {
					myui.Text(func() string {
						p := rs.preview.Get()
						return fmt.Sprintf("%d × %d", p.W, p.H)
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
			})
			myui.Button("关闭").Label("关闭图片预览").OnClick(func() {
				rs.noteReaderInput()
				rs.closePreview()
			})
		})
	})
}
