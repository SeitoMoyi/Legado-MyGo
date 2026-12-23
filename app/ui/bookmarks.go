package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

type bookmarkState struct {
	manageOpen *myui.Signal[bool]
	query      *myui.Signal[string]
	all        *myui.Signal[[]*model.Bookmark]
	allErr     *myui.Signal[string]
	allBusy    *myui.Signal[bool]
	allRun     uint64

	dialogOpen    *myui.Signal[bool]
	dialogChapter *myui.Signal[string]
	dialogText    *myui.Signal[string]
	dialogNote    *myui.Signal[string]
	dialogErr     *myui.Signal[string]
	dialogSaving  *myui.Signal[bool]
	editing       *model.Bookmark
	isNew         bool

	// version changes after any bookmark mutation so both bookmark lists reload.
	version *myui.Signal[int]
}

func newBookmarkState() *bookmarkState {
	return &bookmarkState{
		manageOpen:    myui.NewSignal(false),
		query:         myui.NewSignal(""),
		all:           myui.NewSignalFunc([]*model.Bookmark(nil), nil),
		allErr:        myui.NewSignal(""),
		allBusy:       myui.NewSignal(false),
		dialogOpen:    myui.NewSignal(false),
		dialogChapter: myui.NewSignal(""),
		dialogText:    myui.NewSignal(""),
		dialogNote:    myui.NewSignal(""),
		dialogErr:     myui.NewSignal(""),
		dialogSaving:  myui.NewSignal(false),
		version:       myui.NewSignal(0),
	}
}

func (a *App) openAllBookmarks() {
	if a.bookmarks == nil {
		return
	}
	a.bookmarks.query.Set("")
	a.bookmarks.allErr.Set("")
	a.bookmarks.manageOpen.Set(true)
	a.reloadAllBookmarks()
}

func (a *App) closeAllBookmarks() {
	if a.bookmarks == nil {
		return
	}
	a.bookmarks.allRun++
	a.bookmarks.manageOpen.Set(false)
	a.bookmarks.allBusy.Set(false)
	if a.settingsPage != nil {
		a.settingsPage.Set(settingsHome)
	}
}

func (a *App) reloadAllBookmarks() {
	if a.bookmarks == nil || a.cfg.Store == nil {
		return
	}
	st := a.bookmarks
	st.allRun++
	run := st.allRun
	query := strings.TrimSpace(st.query.Peek())
	st.allBusy.Set(true)
	st.allErr.Set("")
	go func() {
		list, err := a.cfg.Store.SearchAllBookmarks(query)
		a.post(func() {
			if run != st.allRun {
				return
			}
			st.allBusy.Set(false)
			if err != nil {
				st.allErr.Set(locales.BookmarkReadFailed(formatError(err)))
				return
			}
			st.all.Set(list)
		})
	}()
}

func (a *App) refreshBookmarks() {
	if a.bookmarks != nil {
		a.bookmarks.version.Update(func(v int) int { return v + 1 })
		if a.bookmarks.manageOpen.Peek() {
			a.reloadAllBookmarks()
		}
	}
}

// openBookmarkEditorAt opens a new bookmark at the given UTF-16 offset in the
// chapter being read. An empty bookText takes the visible page's text.
func (a *App) openBookmarkEditorAt(pos int, bookText string) {
	rs := a.reader
	book := rs.book.Peek()
	if book == nil {
		return
	}
	if strings.TrimSpace(bookText) == "" {
		bookText = rs.currentPageText()
	}
	bm := model.NewBookmark(book.Name, book.Author, rs.chapterIdx.Peek(), pos, rs.chapterTitlePeek(), bookText)
	a.showBookmarkDialog(bm, true)
}

func (a *App) showBookmarkDialog(bm *model.Bookmark, isNew bool) {
	if bm == nil || a.bookmarks == nil {
		return
	}
	cp := *bm
	cp.Time = bm.Time
	st := a.bookmarks
	st.editing = &cp
	st.isNew = isNew
	st.dialogChapter.Set(bm.ChapterName)
	st.dialogText.Set(bm.BookText)
	st.dialogNote.Set(bm.Content)
	st.dialogErr.Set("")
	st.dialogSaving.Set(false)
	st.dialogOpen.Set(true)
}

func (a *App) saveBookmarkDialog() {
	st := a.bookmarks
	if st == nil || st.editing == nil || st.dialogSaving.Peek() {
		return
	}
	bm := *st.editing
	bm.BookText = st.dialogText.Peek()
	bm.Content = st.dialogNote.Peek()
	if strings.TrimSpace(bm.BookText) == "" && strings.TrimSpace(bm.Content) == "" {
		st.dialogErr.Set(locales.BookmarkEmptyBothError())
		return
	}
	if bm.Time <= 0 {
		bm.Time = model.NextBookmarkTime()
	}
	st.dialogErr.Set("")
	st.dialogSaving.Set(true)
	stored := bm
	go func() {
		var err error
		if a.cfg.Store != nil {
			err = a.cfg.Store.SaveBookmark(&stored)
		} else {
			err = fmt.Errorf("%s", locales.BookmarkDatabaseNotReady())
		}
		a.post(func() {
			st.dialogSaving.Set(false)
			if err != nil {
				st.dialogErr.Set(locales.BookmarkSaveFailed(formatError(err)))
				return
			}
			st.dialogOpen.Set(false)
			st.editing = nil
			a.refreshBookmarks()
			a.Toast(locales.BookmarkSaved(), false)
		})
	}()
}

func (a *App) deleteBookmarkDialog() {
	st := a.bookmarks
	if st == nil || st.editing == nil || st.dialogSaving.Peek() {
		return
	}
	t := st.editing.Time
	st.dialogSaving.Set(true)
	go func() {
		var err error
		if a.cfg.Store != nil {
			err = a.cfg.Store.DeleteBookmark(t)
		} else {
			err = fmt.Errorf("%s", locales.BookmarkDatabaseNotReady())
		}
		a.post(func() {
			st.dialogSaving.Set(false)
			if err != nil {
				st.dialogErr.Set(locales.BookmarkDeleteFailed(formatError(err)))
				return
			}
			st.dialogOpen.Set(false)
			st.editing = nil
			a.refreshBookmarks()
			a.Toast(locales.BookmarkDeleted(), false)
		})
	}()
}

func (a *App) bookmarkDialogView() {
	st := a.bookmarks
	if st == nil {
		return
	}
	keyboardDialog(st.dialogOpen, func(panel myui.Element) {
		heading := locales.BookmarkEditTitle()
		if st.isNew {
			heading = locales.BookmarkNewTitle()
		}
		panel.Label(heading).Style(s.Width(560), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(st.dialogChapter).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		myui.TextArea(st.dialogText).Placeholder(locales.BookmarkQuotePlaceholder()).Lines(3, 8).Label(locales.BookmarkQuoteLabel()).Style(s.Width(s.Fill))
		myui.TextArea(st.dialogNote).Placeholder(locales.BookmarkNotePlaceholder()).Lines(2, 6).Label(locales.BookmarkNoteLabel()).Style(s.Width(s.Fill))
		myui.Show(func() bool { return st.dialogErr.Get() != "" }, func() {
			myui.Text(st.dialogErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			if !st.isNew {
				kit.PlainButton(locales.ActionDelete()).Label(locales.BookmarkDeleteThisLabel()).Disabled(st.dialogSaving).OnClick(func() {
					a.deleteBookmarkDialog()
				})
			}
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				if !st.dialogSaving.Peek() {
					st.dialogOpen.Set(false)
					st.editing = nil
				}
			})
			kit.PlainPrimaryButton(locales.BookmarkSave()).Disabled(st.dialogSaving).OnClick(func() {
				a.saveBookmarkDialog()
			})
		})
	})
}

// currentPageText is the visible text used to quote a bookmark added from the
// reader menu, as Android's TextPage.text is.
func (rs *readerState) currentPageText() string {
	lay := rs.currentLayout()
	body := rs.chapterBody.Peek()
	if lay == nil || body == "" {
		return ""
	}
	prefs := rs.app.prefs.Peek()
	if prefs.ScrollMode {
		viewH := float32(700)
		if c := rs.app.context(); c != nil {
			viewH = c.Size().Peek().Height
		}
		top := rs.scrollState.Y() - scrollTextTop(prefs)
		bottom := top + viewH
		start := lay.UTF16AtY(max(top, 0))
		end := lay.UTF16AtY(max(bottom, 0))
		if end <= start {
			end = min(typeset.UTF16Len(body), start+400)
		}
		return text.StripImageTags(typeset.TextRange(body, start, end))
	}
	if len(lay.Pages) == 0 {
		return ""
	}
	idx := rs.alignSpreadIndex(min(max(rs.pageIdx.Peek(), 0), len(lay.Pages)-1))
	pg := lay.Pages[idx]
	end := pg.EndUTF16
	if rs.isDoubleLaid() && idx+1 < len(lay.Pages) {
		end = lay.Pages[idx+1].EndUTF16
	}
	return text.StripImageTags(typeset.TextRange(body, pg.StartUTF16, end))
}

// resolveBookmarkPos finds a bookmark's quoted text near its stored offset,
// so a bookmark still lands in the right place after replacement rules moved
// the chapter text. <img> tags are hidden from matching so clean bookmark
// quotes still match chapter bodies that hold tags.
func resolveBookmarkPos(body, bookText string, pos int) int {
	total := typeset.UTF16Len(body)
	pos = min(max(pos, 0), total)
	needle := strings.TrimSpace(bookText)
	if needle == "" || body == "" {
		return pos
	}
	if clean, orig := text.StripImages(body); orig != nil && len(clean) > 0 {
		cleanRunes := []rune(clean)
		cleanU16 := make([]int, len(cleanRunes)+1)
		for i, r := range cleanRunes {
			cleanU16[i+1] = cleanU16[i] + utf16.RuneLen(r)
		}
		posRune := runeAtUTF16(body, pos)
		cr := 0
		for cr < len(orig) && orig[cr] < posRune {
			cr++
		}
		cleanPos := cleanU16[min(cr, len(cleanRunes))]
		toBody := func(cleanU16Pos int) int {
			sr := runeAtUTF16(clean, cleanU16Pos)
			if sr >= 0 && sr < len(orig) {
				return min(u16AtRuneOffset(body, orig[sr]), total)
			}
			return pos
		}
		if start, ok := findTextNearest(clean, needle, cleanPos); ok {
			return toBody(start)
		}
		if line, _, ok := strings.Cut(needle, "\n"); ok {
			line = strings.TrimSpace(line)
			if line != "" {
				if start, ok := findTextNearest(clean, line, cleanPos); ok {
					return toBody(start)
				}
			}
		}
		return pos
	}
	if start, ok := findTextNearest(body, needle, pos); ok {
		return start
	}
	if line, _, ok := strings.Cut(needle, "\n"); ok {
		line = strings.TrimSpace(line)
		if line != "" {
			if start, ok := findTextNearest(body, line, pos); ok {
				return start
			}
		}
	}
	return pos
}

func runeAtUTF16(s string, pos int) int {
	u16, r := 0, 0
	for _, ch := range s {
		if u16 >= pos {
			return r
		}
		u16 += utf16.RuneLen(ch)
		r++
	}
	return r
}

func u16AtRuneOffset(s string, targetRune int) int {
	if targetRune <= 0 {
		return 0
	}
	u16, r := 0, 0
	for _, ch := range s {
		if r >= targetRune {
			break
		}
		u16 += utf16.RuneLen(ch)
		r++
	}
	return u16
}

func findTextNearest(body, needle string, pos int) (int, bool) {
	if needle == "" {
		return 0, false
	}
	bodyRunes := []rune(body)
	needleRunes := []rune(needle)
	if len(needleRunes) > len(bodyRunes) {
		return 0, false
	}
	u16At := make([]int, len(bodyRunes)+1)
	for i, r := range bodyRunes {
		u16At[i+1] = u16At[i] + utf16.RuneLen(r)
	}
	best, bestDist := -1, -1
	for i := 0; i+len(needleRunes) <= len(bodyRunes); i++ {
		match := true
		for j := range needleRunes {
			if bodyRunes[i+j] != needleRunes[j] {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		start := u16At[i]
		end := u16At[i+len(needleRunes)]
		dist := 0
		if pos < start {
			dist = start - pos
		} else if pos > end {
			dist = pos - end
		}
		if best < 0 || dist < bestDist {
			best, bestDist = start, dist
		}
		if dist == 0 {
			break
		}
	}
	return best, best >= 0
}

// jumpToBookmark moves the reader to a bookmark's chapter and position.
func (rs *readerState) jumpToBookmark(bm *model.Bookmark) {
	if bm == nil {
		return
	}
	if bm.ChapterIndex < 0 || bm.ChapterIndex >= len(rs.chapters.Peek()) {
		rs.app.Toast(locales.BookmarkChapterGone(), true)
		return
	}
	rs.pendingBookmark = bm
	if rs.chapterIdx.Peek() != bm.ChapterIndex || rs.chapterBody.Peek() == "" {
		rs.loadChapter(bm.ChapterIndex, bm.ChapterPos, false)
		return
	}
	pos := resolveBookmarkPos(rs.chapterBody.Peek(), bm.BookText, bm.ChapterPos)
	rs.pendingBookmark = nil
	rs.goToUTF16(pos)
}

func (rs *readerState) goToUTF16(pos int) {
	lay := rs.currentLayout()
	body := rs.chapterBody.Peek()
	pos = min(max(pos, 0), typeset.UTF16Len(body))
	rs.charPos.Set(pos)
	rs.resetAutoReadProgress()
	if lay != nil {
		rs.pageIdx.Set(rs.pageIndexForUTF16(lay, pos))
		if rs.app.prefs.Peek().ScrollMode {
			rs.scrollState.ScrollTo(0, scrollYFor(lay, pos, rs.app.prefs.Peek()))
		}
	}
	rs.persistProgress()
}

// openBookmarkOnShelf opens the shelf book a bookmark belongs to at its place,
// or says why it cannot.
func (a *App) openBookmarkOnShelf(bm *model.Bookmark) {
	if bm == nil || a.cfg.Store == nil {
		return
	}
	name, author := bm.BookName, bm.BookAuthor
	go func() {
		book, err := a.cfg.Store.BookByName(name, author)
		a.post(func() {
			if err != nil {
				a.Toast(locales.BookmarkFindBookFailed(formatError(err)), true)
				return
			}
			if book == nil {
				a.Toast(locales.BookmarkBookNotOnShelf(name), true)
				return
			}
			a.bookmarks.manageOpen.Set(false)
			a.openReaderFromShelf(book)
			if a.screen.Peek() == ScreenReader {
				a.reader.jumpToBookmark(bm)
			}
		})
	}()
}

func (a *App) deleteBookmarkByTime(t int64) {
	if a.bookmarks == nil {
		return
	}
	if a.cfg.Store == nil {
		a.Toast(locales.BookmarkDeleteFailed(locales.BookmarkDatabaseNotReady()), true)
		return
	}
	go func() {
		err := a.cfg.Store.DeleteBookmark(t)
		a.post(func() {
			if err != nil {
				a.Toast(locales.BookmarkDeleteFailed(formatError(err)), true)
				return
			}
			a.refreshBookmarks()
			a.Toast(locales.BookmarkDeleted(), false)
		})
	}()
}

func (a *App) bookmarkActionButton(icon *myui.SVG, label string, danger bool, onClick func()) myui.Element {
	el := myui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(40), s.Height(40), s.MinWidth(40), s.MinHeight(40),
		s.Padding(0), s.Radius(kit.RadiusPill), s.Background(s.Transparent),
		s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			color := s.Palette.Text
			if danger {
				color = s.Palette.Danger
			}
			return s.Of(
				s.TextColor(color),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
			)
		}),
	)
	el.Children(func() {
		myui.Icon(icon).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
			if danger {
				return s.TextColor(s.Palette.Danger)
			}
			return s.TextColor(s.Palette.Text)
		}))
	})
	return el
}

func (a *App) bookmarkRowView(item *model.Bookmark, onJump func()) myui.Element {
	row := myui.Row().Style(
		s.Width(s.Fill), s.Padding(4, 6), s.Gap(2),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
	).Children(func() {
		jump := myui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.Padding(6, 6), s.Gap(4), s.Radius(kit.RadiusXL),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
		).OnClick(func() {
			if onJump != nil {
				onJump()
			}
		})
		jump.Children(func() {
			myui.Text(item.ChapterName).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
			if strings.TrimSpace(item.BookText) != "" {
				myui.Text(strings.TrimSpace(item.BookText)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxLines(2), s.Width(s.Fill))
			}
			if strings.TrimSpace(item.Content) != "" {
				myui.Text(item.Content).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.Width(s.Fill))
			}
			myui.Text(func() string {
				return time.UnixMilli(item.Time).Format("2006-01-02 15:04")
			}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		myui.Row().Style(s.NoShrink(true), s.Gap(2), s.Align(s.Center)).Children(func() {
			a.bookmarkActionButton(kit.Edit(), locales.BookmarkEditLabel(item.ChapterName), false, func() {
				a.showBookmarkDialog(item, false)
			})
			a.bookmarkActionButton(kit.Trash2(), locales.BookmarkDeleteLabel(item.ChapterName), true, func() {
				a.deleteBookmarkByTime(item.Time)
			})
		})
	})
	return row
}

// tocBookmarksView is the 书签 tab of the TOC panel.
func (a *App) tocBookmarksView(book *model.Book, onJump func(*model.Bookmark)) {
	if book == nil {
		myui.Text(locales.BookmarkNoBookInfo()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		return
	}
	query := myui.NewSignal("")
	list := myui.NewSignalFunc([]*model.Bookmark(nil), nil)
	errMsg := myui.NewSignal("")
	busy := myui.NewSignal(false)
	var run uint64
	reload := func() {
		run++
		myRun := run
		q := strings.TrimSpace(query.Peek())
		busy.Set(true)
		errMsg.Set("")
		go func() {
			var found []*model.Bookmark
			var err error
			if a.cfg.Store != nil {
				found, err = a.cfg.Store.SearchBookmarks(book.Name, book.Author, q)
			}
			a.post(func() {
				if myRun != run {
					return
				}
				busy.Set(false)
				if err != nil {
					errMsg.Set(locales.BookmarkReadFailed(formatError(err)))
					return
				}
				list.Set(found)
			})
		}()
	}
	myui.Watch(func() string {
		return fmt.Sprintf("%d|%s", a.bookmarks.version.Get(), query.Get())
	}, func(now, was string) {
		if now != was {
			reload()
		}
	})

	myui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12, 16), s.Gap(8)).Children(func() {
		myui.TextInput(query).Placeholder(locales.BookmarkSearchPlaceholder()).Label(locales.BookmarkSearchLabel()).Style(kit.SearchField(), s.Width(s.Fill))
		myui.Show(func() bool { return errMsg.Get() != "" }, func() {
			myui.Text(errMsg).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return len(list.Get()) == 0 && !busy.Get() && errMsg.Get() == "" }, func() {
			myui.Text(func() string {
				if strings.TrimSpace(query.Get()) != "" {
					return locales.BookmarkNoMatches()
				}
				return locales.BookmarkEmptyBookHint()
			}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Padding(12))
		})
		myui.List(list, func(bm *model.Bookmark) string {
			return fmt.Sprintf("%d", bm.Time)
		}, func(bm *model.Bookmark, _ myui.ListRow) {
			item := bm
			a.bookmarkRowView(item, func() {
				if onJump != nil {
					onJump(item)
				}
			})
		}).Style(s.Grow(1), s.Width(s.Fill))
	})
}

type bookmarkEntry struct {
	key      string
	header   string
	bookmark *model.Bookmark
}

func groupBookmarkEntries(list []*model.Bookmark) []bookmarkEntry {
	out := make([]bookmarkEntry, 0, len(list))
	name, author := "", ""
	for i, bm := range list {
		if bm == nil {
			continue
		}
		if bm.BookName != name || bm.BookAuthor != author {
			name, author = bm.BookName, bm.BookAuthor
			out = append(out, bookmarkEntry{
				key:    fmt.Sprintf("h%d", i),
				header: fmt.Sprintf("%s(%s)", bm.BookName, localAuthorLabel(bm.BookAuthor)),
			})
		}
		out = append(out, bookmarkEntry{key: fmt.Sprintf("b%d", i), bookmark: bm})
	}
	return out
}

func (a *App) allBookmarksView() {
	st := a.bookmarks
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeAllBookmarks() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeAllBookmarks() })
	myui.Watch(st.query.Get, func(now, was string) {
		if now != was {
			a.reloadAllBookmarks()
		}
	})
	entries := myui.NewMemoFunc(func() []bookmarkEntry {
		st.version.Get()
		return groupBookmarkEntries(st.all.Get())
	}, nil)

	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.BookmarkAllTitle(), nil, locales.SettingsBack(), func() { a.closeAllBookmarks() }, func() {
			overflowMenu(locales.BookmarkExport(), func(m *myui.Menu) {
				empty := len(st.all.Peek()) == 0
				m.Item(locales.BookmarkExportJSON()).Disabled(empty).OnClick(func() { a.exportBookmarksJSON() })
				m.Item(locales.BookmarkExportMarkdown()).Disabled(empty).OnClick(func() { a.exportBookmarksMarkdown() })
			})
		})

		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(12, 16), s.Gap(8)).Children(func() {
			myui.TextInput(st.query).Placeholder(locales.BookmarkSearchAllPlaceholder()).Label(locales.BookmarkSearchAllLabel()).Style(kit.SearchField(), s.Width(s.Fill))
			myui.Show(func() bool { return st.allErr.Get() != "" }, func() {
				myui.Text(st.allErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			myui.Show(func() bool { return len(entries.Get()) == 0 && !st.allBusy.Get() }, func() {
				myui.Text(func() string {
					if strings.TrimSpace(st.query.Get()) != "" {
						return locales.BookmarkNoMatches()
					}
					return locales.BookmarkNoneYet()
				}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Padding(12))
			})
			myui.List(entries, func(e bookmarkEntry) string { return e.key }, func(e bookmarkEntry, _ myui.ListRow) {
				if e.header != "" {
					myui.Text(e.header).Style(
						s.Width(s.Fill), s.Padding(8, 10), s.Background(s.Palette.Surface),
						s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
					)
					return
				}
				item := e.bookmark
				a.bookmarkRowView(item, func() {
					a.openBookmarkOnShelf(item)
				})
			}).Style(s.Grow(1), s.Width(s.Fill))
		})
	})
}

func bookmarkFileName(ext string) string {
	return "bookmark-" + time.Now().Format("060102150405") + ext
}

func (a *App) exportBookmarksJSON() {
	a.exportBookmarks(".json", func(list []*model.Bookmark) []byte {
		return []byte(model.BookmarksJSON(list))
	})
}

func (a *App) exportBookmarksMarkdown() {
	a.exportBookmarks(".md", func(list []*model.Bookmark) []byte {
		return []byte(model.BookmarksMarkdown(list))
	})
}

func (a *App) exportBookmarks(ext string, encode func([]*model.Bookmark) []byte) {
	if a.cfg.Store == nil {
		a.Toast(locales.BookmarkDatabaseNotReady(), true)
		return
	}
	go func() {
		list, err := a.cfg.Store.Bookmarks()
		if err != nil {
			a.post(func() { a.Toast(locales.BookmarkReadFailed(formatError(err)), true) })
			return
		}
		if len(list) == 0 {
			a.post(func() { a.Toast(locales.BookmarkNoExportable(), true) })
			return
		}
		data := encode(list)
		a.saveExport(bookmarkFileName(ext), data, locales.BookmarkExported(len(list)))
	}()
}

// saveExport asks where to put a finished file. It waits for the user, so it
// is not called on the UI goroutine. The place is not told: on a phone it is
// not a path the user knows.
func (a *App) saveExport(name string, data []byte, done string) {
	path, err := a.cfg.SaveFile(name, data)
	switch {
	case err != nil:
		a.Toast(locales.BookmarkExportFailed(formatError(err)), true)
	case path != "":
		a.Toast(done, false)
	}
}
