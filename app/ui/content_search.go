package ui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
	"legado-mygo/app/ui/kit"
	"legado-mygo/core/content"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

const (
	maxContentSearchResults    = 20000
	maxContentSearchPerChapter = 2000
	contentSearchSnippetRunes  = 20
)

type literalHit struct {
	byteStart int
	posUTF16  int
}

// findLiteralHits finds non-overlapping, case-sensitive literal matches, like
// Android's indexOf(pattern, index + pattern.length). Offsets are UTF-16.
func findLiteralHits(text, query string, maxCount int) []literalHit {
	if query == "" || maxCount <= 0 {
		return nil
	}
	var out []literalHit
	bytePos, u16Pos := 0, 0
	for len(out) < maxCount {
		idx := strings.Index(text[bytePos:], query)
		if idx < 0 {
			break
		}
		mByte := bytePos + idx
		for _, r := range text[bytePos:mByte] {
			u16Pos += utf16.RuneLen(r)
		}
		startU16 := u16Pos
		for _, r := range text[mByte : mByte+len(query)] {
			u16Pos += utf16.RuneLen(r)
		}
		out = append(out, literalHit{byteStart: mByte, posUTF16: startU16})
		bytePos = mByte + len(query)
	}
	return out
}

// snippetAround returns context runes before and after the literal match so a
// row can mark the query without re-searching the snippet.
func snippetAround(s string, matchByte int, query string, pad int) (before, after string) {
	from, to := matchByte, matchByte+len(query)
	end := to
	for range pad {
		_, n := utf8.DecodeLastRuneInString(s[:from])
		from -= n
		_, n = utf8.DecodeRuneInString(s[end:])
		end += n
	}
	return s[from:matchByte], s[to:end]
}

// findChapterHits is findLiteralHits with snippets, blind to <img> tags: the
// reader shows pictures there, not text.
func findChapterHits(body, query string, maxCount int) (hits []literalHit, snippets [][2]string) {
	tags := text.FindImageTags(body)
	from, u16 := 0, 0 // the text after the previous picture
	for i := 0; i <= len(tags) && len(hits) < maxCount; i++ {
		to := len(body)
		if i < len(tags) {
			to = tags[i].Start
		}
		part := body[from:to]
		for _, h := range findLiteralHits(part, query, maxCount-len(hits)) {
			before, after := snippetAround(part, h.byteStart, query, contentSearchSnippetRunes)
			snippets = append(snippets, [2]string{before, after})
			hits = append(hits, literalHit{byteStart: from + h.byteStart, posUTF16: u16 + h.posUTF16})
		}
		if i < len(tags) {
			u16 += typeset.UTF16Len(body[from:tags[i].End])
			from = tags[i].End
		}
	}
	return hits, snippets
}

type contentSearchHit struct {
	ID           int
	ChapterURL   string
	ChapterIndex int // position in reader chapter list when found
	ChapterTitle string
	Query        string
	Before       string
	After        string
	OffsetUTF16  int
	Ordinal      int // 0-based match ordinal inside the chapter body
}

type searchMatchRange struct {
	chapterURL string
	chapterIdx int
	query      string
	hintStart  int
	hintEnd    int
	ordinal    int
}

type contentSearchState struct {
	app *App

	open        *myui.Signal[bool]
	query       *myui.Signal[string]
	replaceOn   *myui.Signal[bool]
	running     *myui.Signal[bool]
	stopped     *myui.Signal[bool]
	started     *myui.Signal[bool]
	results     *myui.Signal[[]contentSearchHit]
	searched    *myui.Signal[int]
	total       *myui.Signal[int]
	skipped     *myui.Signal[int]
	truncated   *myui.Signal[bool]
	scrollVer   *myui.Signal[int]
	scrollToRow int

	modeOpen    *myui.Signal[bool]
	current     *myui.Signal[int]
	hlStart     *myui.Signal[int]
	hlEnd       *myui.Signal[int]
	restoreOpen *myui.Signal[bool]

	run          uint64
	cancel       context.CancelFunc
	savedValid   bool
	savedIdx     int
	savedPos     int
	pendingMatch *searchMatchRange
}

func newContentSearchState(a *App) *contentSearchState {
	return &contentSearchState{
		app:         a,
		open:        myui.NewSignal(false),
		query:       myui.NewSignal(""),
		replaceOn:   myui.NewSignal(false),
		running:     myui.NewSignal(false),
		stopped:     myui.NewSignal(false),
		started:     myui.NewSignal(false),
		results:     myui.NewSignalFunc([]contentSearchHit(nil), nil),
		searched:    myui.NewSignal(0),
		total:       myui.NewSignal(0),
		skipped:     myui.NewSignal(0),
		truncated:   myui.NewSignal(false),
		scrollVer:   myui.NewSignal(0),
		modeOpen:    myui.NewSignal(false),
		current:     myui.NewSignal(-1),
		hlStart:     myui.NewSignal(-1),
		hlEnd:       myui.NewSignal(-1),
		restoreOpen: myui.NewSignal(false),
	}
}

func (st *contentSearchState) stopWorker() {
	st.run++
	st.cancelWorker()
}

// cancelWorker stops the current scan without advancing run so its final batch
// and searched count still flush through a.post. A later start() or reset()
// advances run and drops any late posts.
func (st *contentSearchState) cancelWorker() {
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

// reset clears book-scoped search and navigation state (reader closed/switched).
func (st *contentSearchState) reset() {
	st.stopWorker()
	st.open.Set(false)
	st.running.Set(false)
	st.stopped.Set(false)
	st.started.Set(false)
	st.results.Set(nil)
	st.searched.Set(0)
	st.total.Set(0)
	st.skipped.Set(0)
	st.truncated.Set(false)
	st.modeOpen.Set(false)
	st.current.Set(-1)
	st.hlStart.Set(-1)
	st.hlEnd.Set(-1)
	st.restoreOpen.Set(false)
	st.savedValid = false
	st.pendingMatch = nil
}

func (a *App) openContentSearch(prefill string, autoSearch bool) {
	st := a.contentSearch
	rs := a.reader
	if st == nil || rs.book.Peek() == nil {
		return
	}
	if prefill != "" {
		st.query.Set(prefill)
	}
	st.reopenIdxFromCurrent()
	rs.showMenu.Set(false)
	rs.overflowOpen.Set(false)
	rs.showConfig.Set(false)
	rs.clearSelection()
	st.open.Set(true)
	if autoSearch && strings.TrimSpace(st.query.Peek()) != "" {
		st.start(st.query.Peek())
	}
}

func (st *contentSearchState) reopenIdxFromCurrent() {
	st.scrollToRow = st.current.Peek()
	st.scrollVer.Update(func(v int) int { return v + 1 })
}

func (st *contentSearchState) start(rawQuery string) {
	query := strings.TrimSpace(rawQuery)
	rs := st.app.reader
	book := rs.book.Peek()
	if query == "" || book == nil {
		return
	}
	st.stopWorker()
	st.query.Set(query)
	st.results.Set(nil)
	st.searched.Set(0)
	st.total.Set(0)
	st.skipped.Set(0)
	st.truncated.Set(false)
	st.stopped.Set(false)
	st.started.Set(true)
	st.running.Set(true)
	st.current.Set(-1)
	st.hlStart.Set(-1)
	st.hlEnd.Set(-1)
	st.pendingMatch = nil
	st.modeOpen.Set(false)
	st.savedValid = false
	st.open.Set(true)
	rs.showMenu.Set(false)
	rs.overflowOpen.Set(false)

	chs := rs.chapters.Peek()
	positions := make([]int, 0, len(chs))
	for i, ch := range chs {
		if ch != nil && !ch.IsVolume {
			positions = append(positions, i)
		}
	}
	bookSnap := book.Clone()
	isLocal := local.IsLocal(bookSnap)
	useReplace := st.replaceOn.Peek() && bookSnap.UseReplaceRule()
	converter := st.app.prefs.Peek().ChineseConverter
	keepSameTitle := rs.sameTitleDisabled.Peek()
	store := st.app.cfg.Store

	run := st.run
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel

	go func() {
		defer cancel()
		searchable := positions
		skippedCount := 0
		if !isLocal {
			cached := map[string]bool{}
			if store != nil {
				m, err := store.CachedChapterURLs(bookSnap.URL)
				if err != nil {
					st.app.post(func() {
						if run == st.run {
							st.running.Set(false)
							st.app.Toast(locales.ChapterEditLoadFailed(formatError(err)), true)
						}
					})
					return
				}
				cached = m
			}
			searchable = searchable[:0]
			for _, idx := range positions {
				if cached[chs[idx].URL] {
					searchable = append(searchable, idx)
				}
			}
			skippedCount = len(positions) - len(searchable)
		}
		totalChapters := len(searchable)
		st.app.post(func() {
			if run == st.run {
				st.total.Set(totalChapters)
				st.skipped.Set(skippedCount)
			}
		})

		var rules content.RuleSet
		opts := content.Options{
			UseReplaceRule:   useReplace,
			ChineseConverter: converter,
			KeepSameTitle:    keepSameTitle,
			Notify:           func(msg string) { st.app.Toast(msg, true) },
		}
		if useReplace && store != nil {
			rules.Content, _ = store.EnabledReplaceRulesForContent(bookSnap.Name, bookSnap.Origin)
		}
		if useReplace && store != nil {
			opts.DisableRule = func(rule *model.ReplaceRule) error {
				err := store.SetReplaceRuleEnabled(rule.ID, false)
				if err == nil {
					st.app.post(func() {
						if st.app.replace != nil {
							st.app.reloadReplaceRules()
						}
					})
				}
				return err
			}
		}

		batch := make([]contentSearchHit, 0, 64)
		totalFound := 0
		searchedCount := 0
		truncated := false
		lastFlush := time.Now()

		flush := func(done, cancelled bool) {
			if len(batch) > 0 || done {
				out := make([]contentSearchHit, len(batch))
				copy(out, batch)
				sc, tc, sk, tr := searchedCount, totalChapters, skippedCount, truncated
				st.app.post(func() {
					if run != st.run {
						return
					}
					if len(out) > 0 {
						cur := st.results.Peek()
						merged := make([]contentSearchHit, 0, len(cur)+len(out))
						merged = append(merged, cur...)
						merged = append(merged, out...)
						st.results.Set(merged)
					}
					st.searched.Set(sc)
					st.total.Set(tc)
					st.skipped.Set(sk)
					st.truncated.Set(tr)
					if done {
						st.running.Set(false)
						st.stopped.Set(cancelled)
					}
				})
				batch = batch[:0]
				lastFlush = time.Now()
			}
		}

		for _, idx := range searchable {
			if ctx.Err() != nil {
				flush(true, true)
				return
			}
			chOrig := chs[idx]
			if chOrig == nil {
				continue
			}
			chCopy := chOrig.Clone()
			var raw string
			if store != nil {
				if t, ok, err := store.Content(chCopy); err == nil && ok && strings.TrimSpace(t) != "" {
					raw = t
				}
			}
			if raw == "" {
				if isLocal {
					t, err := local.Content(bookSnap, chCopy)
					if err != nil {
						continue
					}
					raw = t
				} else {
					// Cached row vanished or was empty: treat as skipped.
					skippedCount++
					continue
				}
			}
			res, err := content.Process(ctx, raw, bookSnap, chCopy, rules, opts)
			if err != nil {
				if ctx.Err() != nil {
					flush(true, true)
					return
				}
				searchedCount++
				continue
			}
			searchedCount++
			title := res.Title
			if title == "" {
				title = chCopy.Title
			}
			perCap := maxContentSearchPerChapter
			hits, snippets := findChapterHits(res.Text, query, perCap+1)
			if len(hits) > perCap {
				hits = hits[:perCap]
				truncated = true
			}
			for ordinal, h := range hits {
				if totalFound >= maxContentSearchResults {
					truncated = true
					break
				}
				before, after := snippets[ordinal][0], snippets[ordinal][1]
				batch = append(batch, contentSearchHit{
					ID:           totalFound,
					ChapterURL:   chCopy.URL,
					ChapterIndex: idx,
					ChapterTitle: title,
					Query:        query,
					Before:       before,
					After:        after,
					OffsetUTF16:  h.posUTF16,
					Ordinal:      ordinal,
				})
				totalFound++
			}
			if totalFound >= maxContentSearchResults {
				truncated = true
				flush(true, false)
				return
			}
			if len(batch) >= 50 || time.Since(lastFlush) >= 150*time.Millisecond {
				flush(false, false)
			}
		}
		flush(true, false)
	}()
}

// resolveMatchPos picks the UTF-16 span in the displayed body for a pending jump.
func resolveMatchPos(body string, m *searchMatchRange) (int, int) {
	bodyLen := typeset.UTF16Len(body)
	qlen := typeset.UTF16Len(m.query)
	if m.query != "" && m.hintStart >= 0 && m.hintStart+qlen <= bodyLen &&
		typeset.TextRange(body, m.hintStart, m.hintStart+qlen) == m.query {
		return m.hintStart, m.hintStart + qlen
	}
	if m.query != "" {
		if start, ok := findTextNearest(body, m.query, max(m.hintStart, 0)); ok {
			return start, start + qlen
		}
	}
	p := min(max(m.hintStart, 0), bodyLen)
	return p, p
}

// applyPendingRelayout resolves a cross-chapter match once chapterBody exists;
// called from reader relayout before it computes page and scroll position.
func (st *contentSearchState) applyPendingRelayout(rs *readerState) {
	m := st.pendingMatch
	if m == nil {
		return
	}
	if rs.chapterIdx.Peek() != m.chapterIdx {
		st.pendingMatch = nil
		st.hlStart.Set(-1)
		st.hlEnd.Set(-1)
		return
	}
	if rs.loading.Peek() || rs.chapterBody.Peek() == "" {
		return
	}
	start, end := resolveMatchPos(rs.chapterBody.Peek(), m)
	st.pendingMatch = nil
	st.hlStart.Set(start)
	st.hlEnd.Set(end)
	rs.charPos.Set(start)
	rs.persistProgress()
}

func (st *contentSearchState) jumpToResult(i int) {
	list := st.results.Peek()
	if i < 0 || i >= len(list) {
		return
	}
	hit := list[i]
	rs := st.app.reader
	if !st.savedValid {
		st.savedIdx = rs.chapterIdx.Peek()
		st.savedPos = rs.charPos.Peek()
		st.savedValid = true
	}
	if st.running.Peek() {
		st.cancelWorker()
		st.running.Set(false)
		st.stopped.Set(true)
	}
	st.current.Set(i)
	st.modeOpen.Set(true)
	st.open.Set(false)
	rs.showMenu.Set(false)
	rs.overflowOpen.Set(false)
	rs.showConfig.Set(false)
	rs.showTOC.Set(false)
	rs.clearSelection()
	rs.noteReaderInput()

	targetIdx := -1
	for idx, ch := range rs.chapters.Peek() {
		if ch != nil && ch.URL == hit.ChapterURL {
			targetIdx = idx
			break
		}
	}
	if targetIdx < 0 && hit.ChapterIndex >= 0 && hit.ChapterIndex < len(rs.chapters.Peek()) {
		targetIdx = hit.ChapterIndex
	}
	if targetIdx < 0 {
		st.app.Toast(locales.BookmarkChapterGone(), true)
		return
	}
	st.pendingMatch = &searchMatchRange{
		chapterURL: hit.ChapterURL,
		chapterIdx: targetIdx,
		query:      hit.Query,
		hintStart:  hit.OffsetUTF16,
		hintEnd:    hit.OffsetUTF16 + typeset.UTF16Len(hit.Query),
		ordinal:    hit.Ordinal,
	}
	if rs.chapterIdx.Peek() != targetIdx || rs.chapterBody.Peek() == "" || rs.loading.Peek() {
		st.hlStart.Set(-1)
		st.hlEnd.Set(-1)
		rs.loadChapter(targetIdx, hit.OffsetUTF16, false)
		return
	}
	start, end := resolveMatchPos(rs.chapterBody.Peek(), st.pendingMatch)
	st.pendingMatch = nil
	st.hlStart.Set(start)
	st.hlEnd.Set(end)
	rs.goToUTF16(start)
}

func (st *contentSearchState) stepResult(delta int) {
	n := len(st.results.Peek())
	if n == 0 {
		return
	}
	next := st.current.Peek() + delta
	if st.current.Peek() < 0 {
		next = 0
	}
	next = min(max(next, 0), n-1)
	st.jumpToResult(next)
}

func (st *contentSearchState) reopenResults() {
	st.reopenIdxFromCurrent()
	st.open.Set(true)
}

// exitMode hides search navigation and clears the highlight. When prompt is
// true and a pre-search position was saved, it offers restoring that position.
func (st *contentSearchState) exitMode(prompt bool) {
	st.modeOpen.Set(false)
	st.current.Set(-1)
	st.hlStart.Set(-1)
	st.hlEnd.Set(-1)
	st.pendingMatch = nil
	if st.savedValid && prompt {
		st.restoreOpen.Set(true)
	} else if !prompt {
		st.savedValid = false
	}
}

func (st *contentSearchState) restoreSavedPosition() {
	idx, pos := st.savedIdx, st.savedPos
	st.savedValid = false
	rs := st.app.reader
	if idx < 0 || idx >= len(rs.chapters.Peek()) {
		return
	}
	if rs.chapterIdx.Peek() != idx || rs.chapterBody.Peek() == "" {
		rs.loadChapter(idx, pos, false)
		return
	}
	rs.goToUTF16(pos)
}

func (st *contentSearchState) searchHighlightRects(prefs ReaderPrefs) []myui.Rect {
	if !st.modeOpen.Peek() {
		return nil
	}
	s0, s1 := st.hlStart.Peek(), st.hlEnd.Peek()
	if s0 < 0 || s1 <= s0 {
		return nil
	}
	rs := st.app.reader
	lay, lines, originX, originY := rs.selectionLines(prefs)
	if lay == nil || len(lines) == 0 {
		return nil
	}
	rects := lay.SelectionRects(lines, s0, s1)
	out := make([]myui.Rect, 0, len(rects))
	for _, rc := range rects {
		out = append(out, myui.Rect{X: originX + rc.X, Y: originY + rc.Y, W: rc.W, H: rc.H})
	}
	return out
}

func (a *App) readerContentSearchHighlight() {
	st := a.contentSearch
	if st == nil {
		return
	}
	var canvas myui.Element
	myui.Effect(func() {
		st.modeOpen.Get()
		st.hlStart.Get()
		st.hlEnd.Get()
		a.reader.pageIdx.Get()
		a.reader.layoutVer.Get()
		a.reader.scrollState.Y()
		a.prefs.Get()
		canvas.Repaint()
	})
	myui.Box().Ref(&canvas).Label(locales.ContentSearchBarLabel()).PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.ZIndex(5),
	).Draw(func(p *myui.Painter, r myui.Rect) {
		prefs := a.prefs.Peek()
		rects := st.searchHighlightRects(prefs)
		paint := s.Palette.Accent.Alpha(0.28)
		for _, rc := range rects {
			p.Fill(myui.Rect{X: r.X + rc.X, Y: r.Y + rc.Y, W: rc.W, H: rc.H}, paint, 2)
		}
	})
}

func (a *App) readerContentSearchBar() {
	st := a.contentSearch
	c := myui.Current()
	rs := a.reader
	bar := myui.Column().Label(locales.ContentSearchBarLabel()).Style(
		s.Position(s.Absolute), s.ZIndex(12), s.Gap(4),
		s.Dynamic(func() s.Attr {
			rt := readerThemeGet(a)
			in := c.SafeArea().Get()
			return s.Of(
				s.Bottom(-in.Bottom), s.Left(-in.Left), s.Right(-in.Right),
				s.Padding(6, 10+in.Right, 8+in.Bottom, 10+in.Left),
				s.Background(rt.BarBG), s.TextColor(rt.FG),
				s.BorderWidth(1), s.BorderColor(rt.Muted.Alpha(0.25)),
			)
		}),
	)
	bar.Children(func() {
		myui.Text(func() string {
			n := len(st.results.Get())
			cur := st.current.Get()
			pos := cur + 1
			if cur < 0 {
				pos = 0
			}
			title := ""
			if cur >= 0 && cur < n {
				title = st.results.Peek()[cur].ChapterTitle
			} else {
				title = rs.chapterTitle()
			}
			return locales.ContentSearchNavInfo(pos, n, title)
		}).Style(s.FontSize(12), s.SingleLine(true))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			kit.Button(locales.ContentSearchPrev(), kit.Ghost, kit.SM, func() {
				rs.noteReaderInput()
				st.stepResult(-1)
			}).Label(locales.ContentSearchPrev())
			kit.Button(locales.ContentSearchNext(), kit.Ghost, kit.SM, func() {
				rs.noteReaderInput()
				st.stepResult(1)
			}).Label(locales.ContentSearchNext())
			kit.Button(locales.ContentSearchResults(), kit.Ghost, kit.SM, func() {
				rs.noteReaderInput()
				st.reopenResults()
			}).Label(locales.ContentSearchResults())
			kit.Button(locales.ContentSearchMenu(), kit.Ghost, kit.SM, func() {
				rs.noteReaderInput()
				rs.showMenu.Set(true)
			}).Label(locales.ContentSearchMenu())
			kit.Button(locales.ContentSearchExit(), kit.Ghost, kit.SM, func() {
				rs.noteReaderInput()
				st.exitMode(true)
			}).Label(locales.ContentSearchExit())
		})
	})
}

func (a *App) contentSearchDialogs() {
	st := a.contentSearch
	if st == nil {
		return
	}

	myui.Watch(func() bool { return st.open.Get() }, func(open, was bool) {
		if was && !open && st.running.Peek() {
			st.cancelWorker()
			st.running.Set(false)
			st.stopped.Set(true)
		}
	})
	myui.Watch(func() bool { return st.restoreOpen.Get() }, func(open, was bool) {
		if was && !open {
			st.savedValid = false
		}
	})

	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Label(locales.ContentSearchTitle()).Style(
			s.Width(680), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(90)),
			s.Gap(8), s.Padding(12),
		)
		panel.Children(func() {
			myui.Text(locales.ContentSearchTitle()).Style(s.FontSize(16), s.FontWeight(s.Bold))
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				myui.TextInput(st.query).Placeholder(locales.ContentSearchPlaceholder()).
					ReturnKey(myui.ReturnSearch).
					OnSubmit(func() { st.start(st.query.Peek()) }).
					Label(locales.ContentSearchInputLabel()).
					Style(kit.SearchField(), s.Grow(1), s.MinWidth(0))
				kit.PlainPrimaryButton(locales.ContentSearchSubmit()).Label(locales.ContentSearchSubmit()).
					OnClick(func() { st.start(st.query.Peek()) })
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				myui.Checkbox(st.replaceOn, locales.ContentSearchUseReplace()).Label(locales.ContentSearchUseReplace())
				myui.Show(st.running, func() {
					kit.Button(locales.ContentSearchStop(), kit.Outline, kit.SM, func() {
						st.cancelWorker()
						st.running.Set(false)
						st.stopped.Set(true)
					}).Label(locales.ContentSearchStop())
				})
			})
			myui.Text(func() string {
				if st.total.Get() == 0 && !st.running.Get() {
					return "" // nothing searched yet
				}
				parts := []string{locales.ContentSearchResultCount(len(st.results.Get()))}
				parts = append(parts, locales.ContentSearchProgress(st.searched.Get(), st.total.Get()))
				if st.running.Get() {
					parts = append(parts, locales.ContentSearchRunningTag())
				} else if st.stopped.Get() {
					parts = append(parts, locales.ContentSearchStoppedTag())
				}
				return strings.Join(parts, " · ")
			}).Style(s.FontSize(12))

			myui.Show(func() bool { return st.skipped.Get() > 0 || st.truncated.Get() }, func() {
				myui.Text(func() string {
					var parts []string
					if st.skipped.Get() > 0 {
						parts = append(parts, locales.ContentSearchSkippedCount(st.skipped.Get()))
					}
					if st.truncated.Get() {
						parts = append(parts, locales.ContentSearchTruncated(maxContentSearchResults))
					}
					return strings.Join(parts, " · ")
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})

			myui.Show(func() bool { return !st.running.Get() && st.started.Get() && len(st.results.Get()) == 0 }, func() {
				myui.Text(locales.ContentSearchEmpty()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Padding(12, 0))
			})

			var listRef *myui.ListElement[contentSearchHit, string]
			myui.Effect(func() {
				st.scrollVer.Get()
				if listRef != nil && listRef.Valid() && st.open.Get() {
					if rows := st.results.Peek(); len(rows) > 0 {
						listRef.ScrollTo(min(max(st.scrollToRow, 0), len(rows)-1), s.Start)
					}
				}
			})

			list := myui.List(st.results, func(item contentSearchHit) string {
				return fmt.Sprintf("%d", item.ID)
			}, func(item contentSearchHit, _ myui.ListRow) {
				cur := item
				myui.Column().Label(cur.ChapterTitle+"\n"+cur.Before+cur.Query+cur.After).OnClick(func() {
					for i, it := range st.results.Peek() {
						if it.ID == cur.ID {
							st.jumpToResult(i)
							return
						}
					}
				}).Style(
					s.Width(s.Fill), s.Padding(8, 6), s.Gap(3),
					s.Background(s.Transparent), s.Cursor(s.CursorPointer),
				).Children(func() {
					myui.Text(cur.ChapterTitle).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
					myui.RichText(func() {
						myui.Text(cur.Before)
						myui.Text(cur.Query).Style(s.TextColor(s.Palette.Accent), s.FontWeight(s.Bold), s.Underline(true))
						myui.Text(cur.After)
					}).Style(s.FontSize(13))
				})
			})
			list.Label(locales.ContentSearchResultsListLabel()).Style(s.Width(s.Fill), s.MaxHeight(380), s.MinHeight(140))
			listRef = list
		})
	})

	myui.AlertDialog(st.restoreOpen,
		locales.ContentSearchRestoreTitle(),
		locales.ContentSearchRestoreMessage(),
		myui.AlertButton{Label: locales.ContentSearchRestoreNo()},
		myui.AlertButton{Label: locales.ContentSearchRestoreYes(), OnClick: st.restoreSavedPosition},
	)
}
