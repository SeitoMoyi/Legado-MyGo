package ui

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf16"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/app/typeset"
	"legado-mygo/core/content"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

type readerContentState struct {
	app *App

	rawBody       string
	ruby          []text.Ruby // readings of the shown chapterBody
	processRun    uint64
	processCancel context.CancelFunc
	titleRun      uint64
	titleCancel   context.CancelFunc

	currentTitle *myui.Signal[string]
	titles       *myui.Signal[map[string]string]
	effective    *myui.Signal[[]*model.ReplaceRule]
	useReplace   *myui.Signal[bool]
	converted    *myui.Signal[bool] // the Chinese conversion applies to this chapter
}

func newReaderContentState(app *App) *readerContentState {
	return &readerContentState{
		app:          app,
		currentTitle: myui.NewSignal(""),
		titles:       myui.NewSignalFunc(map[string]string(nil), nil),
		effective:    myui.NewSignalFunc([]*model.ReplaceRule(nil), nil),
		useReplace:   myui.NewSignal(true),
		converted:    myui.NewSignal(false),
	}
}

func (rs *readerState) bindReaderBook(book *model.Book) {
	rs.content.useReplace.Set(book.UseReplaceRule())
}

func (rs *readerState) beginChapter(ch *model.Chapter) {
	cs := rs.content
	if cs.processCancel != nil {
		cs.processCancel()
		cs.processCancel = nil
	}
	cs.processRun++
	cs.rawBody = ""
	cs.currentTitle.Set(ch.Title)
	rs.content.effective.Set(nil)
	rs.sameTitleRemoved.Set(false)
	rs.sameTitleDisabled.Set(rs.sameTitleDisabledFor(rs.book.Peek(), ch))
}

func sameTitleMemKey(bookURL string, ch *model.Chapter) string {
	return bookURL + "\x00" + chapterTitleKey(ch)
}

func (rs *readerState) sameTitleDisabledFor(book *model.Book, ch *model.Chapter) bool {
	if book == nil || ch == nil {
		return false
	}
	if rs.inShelf && rs.app.cfg.Store != nil {
		disabled, err := rs.app.cfg.Store.SameTitleDisabled(book.URL, chapterTitleKey(ch))
		if err != nil {
			rs.app.Toast(locales.ReaderSameTitleReadFailed(formatError(err)), true)
			return false
		}
		return disabled
	}
	return rs.sameTitleMem[sameTitleMemKey(book.URL, ch)]
}

func (a *App) toggleReaderSameTitle() {
	rs := a.reader
	book := rs.book.Peek()
	ch := rs.currentChapter()
	if book == nil || ch == nil || rs.content.rawBody == "" {
		return
	}
	removed := rs.sameTitleRemoved.Peek()
	disabled := rs.sameTitleDisabled.Peek()
	if !removed && !disabled {
		a.Toast(locales.ReaderSameTitleNotFoundToast(), false)
		return
	}
	next := !disabled
	if rs.inShelf && a.cfg.Store != nil {
		if err := a.cfg.Store.SetSameTitleDisabled(book.URL, chapterTitleKey(ch), next); err != nil {
			a.Toast(locales.ReaderSameTitleSaveFailed(formatError(err)), true)
			return
		}
	} else {
		key := sameTitleMemKey(book.URL, ch)
		if next {
			rs.sameTitleMem[key] = true
		} else {
			delete(rs.sameTitleMem, key)
		}
	}
	rs.sameTitleDisabled.Set(next)
	rs.reprocessCurrent()
}

func (rs *readerState) receiveRaw(body string, book *model.Book, ch *model.Chapter) {
	rs.content.rawBody = body
	rs.startContentProcessing(book.Clone(), ch.Clone(), "")
}

func (rs *readerState) reprocessCurrent() {
	rs.content.reprocess()
}

func (cs *readerContentState) reprocess() {
	rs := cs.app.reader
	rs.dropNextChapter()
	book := rs.book.Peek()
	ch := rs.currentChapter()
	if book == nil || ch == nil || cs.rawBody == "" {
		return
	}
	old := rs.chapterBody.Peek()
	rs.clearSelection()
	rs.loading.Set(true)
	rs.errMsg.Set("")
	rs.chapterBody.Set("")
	cs.currentTitle.Set(ch.Title)
	rs.content.effective.Set(nil)
	rs.startContentProcessing(book.Clone(), ch.Clone(), old)
}

func (rs *readerState) startContentProcessing(book *model.Book, ch *model.Chapter, oldBody string) {
	cs := rs.content
	if cs.processCancel != nil {
		cs.processCancel()
		cs.processCancel = nil
	}
	cs.processRun++
	run := cs.processRun
	ctx, cancel := context.WithCancel(context.Background())
	cs.processCancel = cancel
	raw := cs.rawBody
	converter := rs.app.prefs.Peek().ChineseConverter
	keepSameTitle := rs.sameTitleDisabled.Peek()

	type outcome struct {
		res content.Result
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		defer cancel()
		res, err := rs.processText(ctx, raw, book, ch, converter, keepSameTitle)
		done <- outcome{res, err}
	}()

	apply := func(out outcome) {
		if run != cs.processRun || rs.chapterIdx.Peek() != ch.Index ||
			rs.book.Peek() == nil || rs.book.Peek().URL != book.URL {
			return
		}
		if err := out.err; err != nil {
			rs.loading.Set(false)
			if !errors.Is(err, context.Canceled) {
				rs.errMsg.Set(locales.ReaderContentProcessFailed(formatError(err)))
			}
			return
		}
		rs.showContent(out.res, oldBody)
	}
	// Most chapters take a few milliseconds. Waiting that long shows the text in
	// the same frame, so turning to a cached chapter does not flash a spinner.
	select {
	case out := <-done:
		apply(out)
	case <-time.After(contentProcessGrace):
		go func() {
			out := <-done
			rs.app.post(func() { apply(out) })
		}()
	}
}

// processText applies the replacement rules and the Chinese conversion to the
// text of a chapter. It blocks, so call it off the UI goroutine.
func (rs *readerState) processText(ctx context.Context, raw string, book *model.Book, ch *model.Chapter, converter int, keepSameTitle bool) (content.Result, error) {
	var rules content.RuleSet
	opts := content.Options{
		UseReplaceRule:   book.UseReplaceRule(),
		ChineseConverter: converter,
		KeepSameTitle:    keepSameTitle,
	}
	if rs.app.cfg.Store != nil {
		opts.DisableRule = func(rule *model.ReplaceRule) error {
			err := rs.app.cfg.Store.SetReplaceRuleEnabled(rule.ID, false)
			if err == nil {
				rs.app.post(func() {
					if rs.app.replace != nil {
						rs.app.reloadReplaceRules()
					}
				})
			}
			return err
		}
	}
	opts.Notify = func(message string) { rs.app.Toast(message, true) }
	if opts.UseReplaceRule && rs.app.cfg.Store != nil {
		var err error
		rules.Content, err = rs.app.cfg.Store.EnabledReplaceRulesForContent(book.Name, book.Origin)
		if err != nil {
			rs.app.Toast(locales.ReaderContentReplaceReadFailed(formatError(err)), true)
		}
		rules.Title, err = rs.app.cfg.Store.EnabledReplaceRulesForTitle(book.Name, book.Origin)
		if err != nil {
			rs.app.Toast(locales.ReaderTitleReplaceReadFailed(formatError(err)), true)
		}
	}
	return content.Process(ctx, raw, book, ch, rules, opts)
}

// showContent shows the processed text of the chapter being read. oldBody is
// the text it takes the place of, if the reader was in it.
func (rs *readerState) showContent(res content.Result, oldBody string) {
	pos := rs.charPos.Peek()
	if oldBody != "" && oldBody != res.Text {
		pos = remapUTF16Position(oldBody, res.Text, pos)
	}
	pos = max(0, min(pos, typeset.UTF16Len(res.Text)))
	rs.charPos.Set(pos)
	rs.content.ruby = res.Ruby
	rs.chapterBody.Set(res.Text)
	rs.content.currentTitle.Set(res.Title)
	rs.content.effective.Set(res.Applied)
	rs.content.converted.Set(res.Converted)
	rs.sameTitleRemoved.Set(res.SameTitleRemoved)
	rs.loading.Set(false)
	rs.errMsg.Set("")
	rs.textVersion.Update(func(v int) int { return v + 1 })
	rs.persistProgress()
}

// contentProcessGrace is how long opening a chapter waits for its processing.
const contentProcessGrace = 50 * time.Millisecond

func (cs *readerContentState) rulesChanged() {
	rs := cs.app.reader
	if cs.app.screen.Peek() != ScreenReader || cs.rawBody == "" {
		return
	}
	rs.reprocessCurrent()
	rs.refreshReaderTitles()
}

func (a *App) readerContentSettingsChanged() {
	rs := a.reader
	if a.screen.Peek() == ScreenReader && rs.content.rawBody != "" {
		rs.reprocessCurrent()
		rs.refreshReaderTitles()
	}
	a.refreshDetailTitles()
}

func (rs *readerState) stopContentWork() {
	cs := rs.content
	cs.processRun++
	if cs.processCancel != nil {
		cs.processCancel()
		cs.processCancel = nil
	}
	cs.titleRun++
	if cs.titleCancel != nil {
		cs.titleCancel()
		cs.titleCancel = nil
	}
	cs.rawBody = ""
	cs.titles.Set(nil)
}

func (rs *readerState) refreshReaderTitles() {
	cs := rs.content
	book := rs.book.Peek()
	chs := rs.chapters.Peek()
	if book == nil || len(chs) == 0 {
		cs.titles.Set(nil)
		return
	}
	cs.titleRun++
	run := cs.titleRun
	if cs.titleCancel != nil {
		cs.titleCancel()
		cs.titleCancel = nil
	}
	converter := rs.app.prefs.Peek().ChineseConverter
	useReplace := book.UseReplaceRule()
	if !useReplace && converter == content.ChineseOff {
		cs.titles.Set(nil)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	cs.titleCancel = cancel
	bookSnap := book.Clone()
	list := append([]*model.Chapter(nil), chs...)
	go func() {
		defer cancel()
		var rules []*model.ReplaceRule
		if useReplace && rs.app.cfg.Store != nil {
			var err error
			rules, err = rs.app.cfg.Store.EnabledReplaceRulesForTitle(bookSnap.Name, bookSnap.Origin)
			if err != nil {
				rs.app.Toast(locales.ReaderTitleReplaceReadFailed(formatError(err)), true)
			}
		}
		opts := content.Options{
			UseReplaceRule:   useReplace,
			ChineseConverter: converter,
			Notify:           func(message string) { rs.app.Toast(message, true) },
		}
		if rs.app.cfg.Store != nil {
			opts.DisableRule = func(rule *model.ReplaceRule) error {
				err := rs.app.cfg.Store.SetReplaceRuleEnabled(rule.ID, false)
				if err == nil {
					rs.app.post(func() {
						if rs.app.replace != nil {
							rs.app.reloadReplaceRules()
						}
					})
				}
				return err
			}
		}
		rawTitles := make([]string, len(list))
		for i, ch := range list {
			rawTitles[i] = ch.Title
		}
		processed, err := content.ProcessTitles(ctx, bookSnap, rawTitles, rules, opts)
		if err != nil {
			return
		}
		out := make(map[string]string, len(list))
		for i, ch := range list {
			out[chapterTitleKey(ch)] = processed[i]
		}
		rs.app.post(func() {
			if run != cs.titleRun || rs.book.Peek() == nil || rs.book.Peek().URL != bookSnap.URL {
				return
			}
			cs.titles.Set(out)
		})
	}()
}

func (a *App) cancelDetailTitles() {
	a.detailTitleRun++
	if a.detailTitleCancel != nil {
		a.detailTitleCancel()
		a.detailTitleCancel = nil
	}
	a.detailTitles.Set(nil)
}

func (a *App) refreshDetailTitles() {
	if a.cfg.Store == nil || a.detailBook.Peek() == nil || len(a.detailChapters.Peek()) == 0 {
		return
	}
	a.detailTitleRun++
	run := a.detailTitleRun
	if a.detailTitleCancel != nil {
		a.detailTitleCancel()
		a.detailTitleCancel = nil
	}
	book := a.detailBook.Peek().Clone()
	chs := append([]*model.Chapter(nil), a.detailChapters.Peek()...)
	converter := a.prefs.Peek().ChineseConverter
	useReplace := book.UseReplaceRule()
	if !useReplace && converter == content.ChineseOff {
		a.detailTitles.Set(nil)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.detailTitleCancel = cancel
	go func() {
		defer cancel()
		var rules []*model.ReplaceRule
		if useReplace {
			var err error
			rules, err = a.cfg.Store.EnabledReplaceRulesForTitle(book.Name, book.Origin)
			if err != nil {
				a.Toast(locales.ReaderTitleReplaceReadFailed(formatError(err)), true)
			}
		}
		opts := content.Options{
			UseReplaceRule:   useReplace,
			ChineseConverter: converter,
			Notify:           func(message string) { a.Toast(message, true) },
			DisableRule: func(rule *model.ReplaceRule) error {
				err := a.cfg.Store.SetReplaceRuleEnabled(rule.ID, false)
				if err == nil {
					a.post(func() {
						if a.replace != nil {
							a.reloadReplaceRules()
						}
					})
				}
				return err
			},
		}
		rawTitles := make([]string, len(chs))
		for i, ch := range chs {
			rawTitles[i] = ch.Title
		}
		processed, err := content.ProcessTitles(ctx, book, rawTitles, rules, opts)
		if err != nil {
			return
		}
		out := make(map[string]string, len(chs))
		for i, ch := range chs {
			out[chapterTitleKey(ch)] = processed[i]
		}
		a.post(func() {
			if run != a.detailTitleRun || a.detailBook.Peek() == nil || a.detailBook.Peek().URL != book.URL {
				return
			}
			a.detailTitles.Set(out)
		})
	}()
}

func chapterTitleKey(ch *model.Chapter) string {
	if ch == nil {
		return ""
	}
	if ch.URL != "" {
		return ch.URL
	}
	return fmt.Sprintf("#%d", ch.Index)
}

func (a *App) readerContentControls() {
	rs := a.reader
	cs := rs.content
	saved := cs.useReplace.Peek()
	myui.Watch(func() bool { return cs.useReplace.Get() }, func(on, _ bool) {
		if on == saved {
			return
		}
		saved = on
		a.applyReaderUseReplace(on)
	})

	myui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(10, 0)).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Text(locales.ReaderReplacePurify()).Style(s.Width(72), s.FontSize(13))
			kit.Switch(cs.useReplace, locales.ReaderUseReplaceRule())
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Text(locales.ReaderDuplicateTitle()).Style(s.Width(72), s.FontSize(13))
			kit.PlainButton(func() string {
				if rs.sameTitleDisabled.Get() {
					return locales.ReaderSameTitleKept()
				}
				if rs.sameTitleRemoved.Get() {
					return locales.ReaderSameTitleRemoved()
				}
				return locales.ReaderSameTitleNotFound()
			}).Label(locales.ReaderToggleSameTitle()).OnClick(func() {
				a.toggleReaderSameTitle()
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Text(locales.ReaderScriptConversion()).Style(s.Width(72), s.FontSize(13))
			for _, option := range []struct {
				label string
				mode  int
			}{
				{locales.ReaderClose(), content.ChineseOff},
				{locales.ReaderTradToSimp(), content.ChineseTraditionalToSimplified},
				{locales.ReaderSimpToTrad(), content.ChineseSimplifiedToTraditional},
			} {
				o := option
				kit.PlainButton(o.label).Label(locales.ReaderScriptConversionA11y(o.label)).OnClick(func() {
					if a.prefs.Peek().ChineseConverter == o.mode {
						return
					}
					a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
						p.ChineseConverter = o.mode
						return p
					})
					a.readerContentSettingsChanged()
				}).Style(s.Dynamic(func() s.Attr {
					if a.prefs.Get().ChineseConverter == o.mode {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			}
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			myui.Text(func() string {
				return locales.ReaderEffectiveRulesCount(len(cs.effective.Get()))
			}).Style(s.FontSize(13), s.FontWeight(s.Semibold))
			myui.Show(cs.converted.Get, func() {
				myui.Badge(locales.ReaderScriptConversionActive())
			})
		})

		myui.Show(func() bool { return len(cs.effective.Get()) == 0 }, func() {
			myui.Text(locales.ReaderNoEffectiveRules()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}, func() {
			myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(118)).Children(func() {
				myui.List(cs.effective, func(rule *model.ReplaceRule) string {
					return fmt.Sprintf("%d:%s:%s:%s", rule.ID, rule.Name, rule.Pattern, rule.Replacement)
				}, func(rule *model.ReplaceRule, _ myui.ListRow) {
					label := replaceRuleLabel(rule)
					kit.PlainButton(label).Label(locales.ReaderEditEffectiveRule(label)).OnClick(func() {
						a.openReplaceEditor(rule, false)
					}).Style(s.Width(s.Fill), s.Justify(s.Start))
				}).Style(s.Width(s.Fill))
			})
		})
	})
}

func (a *App) applyReaderUseReplace(on bool) {
	rs := a.reader
	book := rs.book.Peek()
	if book == nil {
		return
	}
	previous := book.UseReplaceRule()
	if previous == on {
		return
	}
	if rs.inShelf && a.cfg.Store != nil {
		if err := a.saveUseReplace(book.URL, on); err != nil {
			rs.content.useReplace.Set(previous)
			a.Toast(locales.ReaderSaveUseReplaceFailed(formatError(err)), true)
			return
		}
	}
	book.SetUseReplaceRule(on)
	if detail := a.detailBook.Peek(); detail != nil && detail.URL == book.URL {
		detail.SetUseReplaceRule(on)
	}
	rs.content.useReplace.Set(on)
	rs.reprocessCurrent()
	rs.refreshReaderTitles()
}

// saveUseReplace changes only this setting of the book on the shelf: the
// reader's own copy may be older than what a shelf refresh has stored.
func (a *App) saveUseReplace(url string, on bool) error {
	book, err := a.cfg.Store.Book(url)
	if err != nil || book == nil {
		return err
	}
	book.SetUseReplaceRule(on)
	return a.cfg.Store.SaveBook(book)
}

func (a *App) toggleReaderUseReplace() {
	book := a.reader.book.Peek()
	if book == nil {
		return
	}
	on := !book.UseReplaceRule()
	a.applyReaderUseReplace(on)
	if book.UseReplaceRule() == on {
		message := locales.ReaderReplaceDisabled()
		if on {
			message = locales.ReaderReplaceEnabled()
		}
		a.Toast(message, false)
	}
}

func remapUTF16Position(oldText, newText string, pos int) int {
	oldLen := typeset.UTF16Len(oldText)
	newLen := typeset.UTF16Len(newText)
	if pos < 0 {
		pos = 0
	}
	if pos > oldLen {
		pos = oldLen
	}
	if oldText == newText {
		return min(pos, newLen)
	}
	oldRunes, newRunes := []rune(oldText), []rune(newText)
	prefix := 0
	for prefix < len(oldRunes) && prefix < len(newRunes) && oldRunes[prefix] == newRunes[prefix] {
		prefix++
	}
	oldSuffix, newSuffix := len(oldRunes), len(newRunes)
	for oldSuffix > prefix && newSuffix > prefix && oldRunes[oldSuffix-1] == newRunes[newSuffix-1] {
		oldSuffix--
		newSuffix--
	}
	prefixUTF16 := utf16Length(oldRunes[:prefix])
	oldSuffixUTF16 := utf16Length(oldRunes[oldSuffix:])
	newSuffixUTF16 := utf16Length(newRunes[newSuffix:])
	if pos <= prefixUTF16 {
		return min(pos, newLen)
	}
	if pos >= oldLen-oldSuffixUTF16 {
		return newLen - (oldLen - pos)
	}
	oldMiddle := oldLen - prefixUTF16 - oldSuffixUTF16
	newMiddle := newLen - prefixUTF16 - newSuffixUTF16
	if oldMiddle <= 0 {
		return min(prefixUTF16, newLen)
	}
	out := prefixUTF16 + (pos-prefixUTF16)*newMiddle/oldMiddle
	return min(max(out, 0), newLen)
}

func utf16Length(runes []rune) int {
	n := 0
	for _, r := range runes {
		n += utf16.RuneLen(r)
	}
	return n
}

func (rs *readerState) chapterTitlePeek() string {
	if title := rs.content.currentTitle.Peek(); title != "" {
		return title
	}
	if ch := rs.currentChapter(); ch != nil {
		return ch.Title
	}
	return ""
}

func (a *App) readerPurifyTab() myui.Element {
	rs := a.reader
	cs := rs.content
	saved := cs.useReplace.Peek()
	myui.Watch(func() bool { return cs.useReplace.Get() }, func(on, _ bool) {
		if on == saved {
			return
		}
		saved = on
		a.applyReaderUseReplace(on)
	})

	col := myui.Column().Style(s.Width(s.Fill), s.Gap(8))
	col.Children(func() {
		seg := myui.Box().Style(s.Width(s.Fill))
		seg.Children(func() {
			kit.Segmented([]string{locales.ReaderScriptOriginal(), locales.ReaderScriptTradToSimpShort(), locales.ReaderScriptSimpToTradShort()}, func() int {
				return a.prefs.Get().ChineseConverter
			}, func(i int) {
				if a.prefs.Peek().ChineseConverter == i {
					return
				}
				a.updatePrefs(func(p ReaderPrefs) ReaderPrefs {
					p.ChineseConverter = i
					return p
				})
				a.readerContentSettingsChanged()
			}).Style(s.Width(s.Fill))
		})

		row2 := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center))
		row2.Children(func() {
			kit.Switch(cs.useReplace, locales.ReaderUseReplaceRule())
			btn := myui.ButtonBase().Label(locales.ReaderToggleSameTitle()).OnClick(func() {
				a.toggleReaderSameTitle()
			}).Style(s.Dynamic(func() s.Attr {
				rt := readerThemeGet(a)
				return s.Of(
					readerPanelButtonStyle(rt, false),
					s.Padding(4, 12), s.FontSize(12),
				)
			}))
			btn.Children(func() {
				myui.Text(func() string {
					if rs.sameTitleDisabled.Get() {
						return locales.ReaderSameTitleKept()
					}
					if rs.sameTitleRemoved.Get() {
						return locales.ReaderSameTitleRemoved()
					}
					return locales.ReaderSameTitleNotFound()
				}).Style(s.FontSize(12), s.SingleLine(true))
			})
		})

		row3 := myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
		row3.Children(func() {
			effectiveLabel := func() string {
				return locales.ReaderViewEffectiveRules(len(cs.effective.Get()))
			}
			viewBtn := myui.ButtonBase().Label(effectiveLabel).OnClick(func() {
				rs.effectiveOpen.Set(true)
			}).Style(s.Dynamic(func() s.Attr {
				rt := readerThemeGet(a)
				return s.Of(
					readerPanelButtonStyle(rt, false),
					s.Grow(1), s.MinWidth(0),
				)
			}))
			viewBtn.Children(func() {
				myui.Text(effectiveLabel).Style(s.FontSize(12), s.SingleLine(true))
			})
			manage := myui.ButtonBase().Label(locales.ReaderManageReplaceRules()).OnClick(func() {
				rs.noteReaderInput()
				a.openReplaceManage()
			}).Style(s.Dynamic(func() s.Attr {
				rt := readerThemeGet(a)
				return s.Of(
					readerPanelButtonStyle(rt, false),
					s.Grow(1), s.MinWidth(0),
				)
			}))
			manage.Children(func() {
				myui.Text(locales.ReaderManageReplaceRules()).Style(s.FontSize(12), s.SingleLine(true))
			})
		})
	})
	return col
}

func (a *App) readerEffectiveRulesDialog() {
	rs := a.reader
	cs := rs.content
	keyboardDialog(rs.effectiveOpen, func(panel myui.Element) {
		panel.Label(locales.ReaderEffectiveRulesTitle()).Style(s.Width(520), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(82)), s.Gap(10))
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.Text(locales.ReaderEffectiveRulesTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
			myui.Show(cs.converted.Get, func() {
				myui.Badge(locales.ReaderScriptConversionActive())
			})
			kit.PlainButton(locales.ReaderClose()).Label(locales.ReaderCloseEffectiveRules()).OnClick(func() { rs.effectiveOpen.Set(false) })
		})
		myui.Text(func() string {
			return locales.ReaderEffectiveRulesTotal(len(cs.effective.Get()))
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Show(func() bool { return len(cs.effective.Get()) == 0 }, func() {
			myui.Text(locales.ReaderNoEffectiveRules()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		}, func() {
			myui.List(cs.effective, func(rule *model.ReplaceRule) string {
				return fmt.Sprintf("%d:%s:%s:%s", rule.ID, rule.Name, rule.Pattern, rule.Replacement)
			}, func(rule *model.ReplaceRule, _ myui.ListRow) {
				label := replaceRuleLabel(rule)
				kit.PlainButton(label).Label(locales.ReaderEditEffectiveRule(label)).OnClick(func() {
					rs.effectiveOpen.Set(false)
					a.openReplaceEditor(rule, false)
				}).Style(s.Width(s.Fill), s.Justify(s.Start))
			}).Style(s.Width(s.Fill), s.MaxHeight(340))
		})
	})
}
