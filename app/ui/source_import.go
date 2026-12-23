package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const (
	maxSourceURLs           = 20
	maxSourceImportDepth    = 3
	sourceImportTimeout     = 3 * importTimeout
	sourceImportStateNew    = "new"
	sourceImportStateSame   = "same"
	sourceImportStateUpdate = "update"
)

func sourceImportStateLabel(state string) string {
	switch state {
	case sourceImportStateNew:
		return locales.SourceImportStateNew()
	case sourceImportStateSame:
		return locales.SourceImportStateSame()
	case sourceImportStateUpdate:
		return locales.SourceImportStateUpdate()
	default:
		return state
	}
}

type sourceImportItem struct {
	source   *model.BookSource
	existing *model.BookSource
	state    string
	selected *myui.Signal[bool]
}

type sourceImportState struct {
	open        *myui.Signal[bool]
	text        *myui.Signal[string]
	err         *myui.Signal[string]
	busy        *myui.Signal[bool]
	items       *myui.Signal[[]*sourceImportItem]
	summary     *myui.Signal[string]
	keepName    *myui.Signal[bool]
	keepGroup   *myui.Signal[bool]
	keepEnabled *myui.Signal[bool]

	run     int // UI goroutine only
	cancel  context.CancelFunc
	skipped int
}

func newSourceImportState() *sourceImportState {
	return &sourceImportState{
		open:        myui.NewSignal(false),
		text:        myui.NewSignal(""),
		err:         myui.NewSignal(""),
		busy:        myui.NewSignal(false),
		items:       myui.NewSignalFunc([]*sourceImportItem(nil), nil),
		summary:     myui.NewSignal(""),
		keepName:    myui.NewSignal(false),
		keepGroup:   myui.NewSignal(false),
		keepEnabled: myui.NewSignal(false),
	}
}

func (a *App) closeSourceImportRun() {
	st := a.sourceImport
	if st == nil {
		return
	}
	st.run++
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

func (a *App) closeSourceImport() {
	st := a.sourceImport
	if st == nil {
		return
	}
	a.closeSourceImportRun()
	st.open.Set(false)
	st.busy.Set(false)
	st.text.Set("")
	st.err.Set("")
	st.summary.Set("")
	st.items.Set(nil)
	st.skipped = 0
}

func (a *App) openSourceImport(text string) {
	a.closeSourceImportRun()
	st := a.sourceImport
	st.text.Set(text)
	st.err.Set("")
	st.summary.Set("")
	st.items.Set(nil)
	st.busy.Set(false)
	st.skipped = 0
	st.open.Set(true)
	if strings.TrimSpace(text) != "" {
		a.parseSourceImport()
	}
}

func (a *App) parseSourceImport() {
	st := a.sourceImport
	raw := strings.TrimSpace(st.text.Peek())
	if raw == "" {
		st.err.Set(locales.SourceImportPrompt())
		return
	}
	st.run++
	run := st.run
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), sourceImportTimeout)
	st.cancel = cancel
	st.busy.Set(true)
	st.err.Set("")
	st.summary.Set("")
	st.items.Set(nil)
	go func() {
		defer cancel()
		sources, skipped, err := parseSourceImportText(ctx, raw, 0, make(map[string]bool))
		var existing []*model.BookSource
		if err == nil && a.cfg.Store != nil {
			existing, err = a.cfg.Store.Sources()
			if err != nil {
				err = fmt.Errorf("%s%w", locales.SourceReadExistingFailedPrefix(), err)
			}
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		a.post(func() {
			if run != st.run {
				return
			}
			st.busy.Set(false)
			st.cancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				st.err.Set(locales.SourceImportFailedPrefix() + formatError(err))
				return
			}
			a.finishSourceImport(run, sources, existing, skipped)
		})
	}()
}

func (a *App) finishSourceImport(run int, sources, existing []*model.BookSource, skipped int) {
	st := a.sourceImport
	if run != st.run {
		return
	}
	st.skipped = skipped
	byURL := make(map[string]*model.BookSource, len(existing))
	for _, old := range existing {
		byURL[old.URL] = old
	}
	newCount, updateCount, sameCount := 0, 0, 0
	items := make([]*sourceImportItem, 0, len(sources))
	for _, src := range sources {
		old := byURL[src.URL]
		state, selected := sourceImportStateNew, true
		switch {
		case old == nil:
			newCount++
		case sourceContentSame(src, old):
			state, selected = sourceImportStateSame, false
			sameCount++
		default:
			state = sourceImportStateUpdate
			updateCount++
		}
		items = append(items, &sourceImportItem{
			source:   src,
			existing: old,
			state:    state,
			selected: myui.NewSignal(selected),
		})
	}
	st.items.Set(items)
	a.hideKeyboard()
	st.summary.Set(locales.SourceImportSummary(newCount, updateCount, sameCount, skipped))
	if len(items) == 0 {
		msg := locales.SourceImportNothing()
		if skipped > 0 {
			msg += locales.SourceImportSkippedParen(skipped)
		}
		st.err.Set(msg)
	}
}

func sourceContentSame(a, b *model.BookSource) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.JSON() == b.JSON()
}

func parseSourceImportText(ctx context.Context, raw string, depth int, seen map[string]bool) ([]*model.BookSource, int, error) {
	if depth > maxSourceImportDepth {
		return nil, 0, fmt.Errorf("%s", locales.ImportNetLinkTooDeep())
	}
	body, err := resolveImportContent(ctx, raw, importKindBookSource)
	if err != nil {
		return nil, 0, err
	}
	return parseSourceImportBody(ctx, body, depth, seen)
}

func parseSourceImportBody(ctx context.Context, body string, depth int, seen map[string]bool) ([]*model.BookSource, int, error) {
	text := strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	if text == "" {
		return nil, 0, fmt.Errorf("%s", locales.ImportNetEmpty())
	}
	if strings.HasPrefix(text, "{") {
		urls, isWrapper, err := parseSourceURLsWrapper(text)
		if err != nil {
			return nil, 0, err
		}
		if isWrapper {
			if depth >= maxSourceImportDepth {
				return nil, 0, fmt.Errorf("%s", locales.SourceImportURLsNestTooDeep())
			}
			if len(urls) == 0 {
				return nil, 0, fmt.Errorf("%s", locales.SourceImportURLsNoURL())
			}
			if len(urls) > maxSourceURLs {
				return nil, 0, fmt.Errorf("%s", locales.SourceImportURLsTooMany(maxSourceURLs))
			}
			var combined []*model.BookSource
			skippedTotal := 0
			fetched := false
			for _, rawURL := range urls {
				u := strings.TrimSpace(rawURL)
				if u == "" || seen[u] {
					continue
				}
				if !isHTTPImportURL(stripImportNoUASuffix(u)) {
					return nil, 0, fmt.Errorf("%s", locales.SourceImportURLsInvalid(u))
				}
				seen[u] = true
				fetched = true
				content, err := fetchImportURL(ctx, u)
				if err != nil {
					return nil, 0, fmt.Errorf("%s%w", locales.SourceImportFetchFailedPrefix(u), err)
				}
				list, skipped, err := parseSourceImportBody(ctx, content, depth+1, seen)
				if err != nil {
					return nil, 0, fmt.Errorf("%s%w", locales.SourceImportParseURLFailedPrefix(u), err)
				}
				combined = append(combined, list...)
				skippedTotal += skipped
			}
			if !fetched {
				return nil, 0, fmt.Errorf("%s", locales.SourceImportURLsNoUsable())
			}
			if len(combined) == 0 {
				return nil, skippedTotal, fmt.Errorf("%s", locales.SourceNoValid())
			}
			return combined, skippedTotal, nil
		}
	}
	list, parseErr := model.ParseSources(text)
	if len(list) == 0 {
		if parseErr != nil {
			return nil, 0, parseErr
		}
		return nil, 0, fmt.Errorf("%s", locales.SourceNoValid())
	}
	skipped := 0
	if parseErr != nil {
		if v, err := jre.ParseJSON(text); err == nil {
			if items, ok := v.([]any); ok {
				skipped = len(items) - len(list)
			} else {
				skipped = 1
			}
		} else {
			skipped = 1
		}
		if skipped < 0 {
			skipped = 0
		}
	}
	return list, skipped, nil
}

func parseSourceURLsWrapper(text string) ([]string, bool, error) {
	v, err := jre.ParseJSON(text)
	if err != nil {
		return nil, false, nil
	}
	obj, ok := v.(*jre.Object)
	if !ok {
		return nil, false, nil
	}
	raw, exists := obj.Get("sourceUrls")
	if !exists {
		return nil, false, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, true, fmt.Errorf("%s", locales.SourceImportURLsNotArray())
	}
	urls := make([]string, 0, len(arr))
	for i, item := range arr {
		u, ok := item.(string)
		if !ok {
			return nil, true, fmt.Errorf("%s", locales.SourceImportURLsItemNotURL(i+1))
		}
		urls = append(urls, u)
	}
	return urls, true, nil
}

// OpenSourceJSONFile opens a .json file from a file association or external
// intent. It never saves directly: after sniffing the JSON type it opens the
// matching import preview (or a clear unsupported/error notice).
func (a *App) OpenSourceJSONFile(path string) {
	go func() {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			msg := locales.SourceImportReadFileFailedPrefix() + formatError(rerr)
			a.post(func() {
				a.sourcesStatus.Set(msg)
				a.showExtNotice(locales.ExtLinkNoticeTitle(), msg)
			})
			return
		}
		kind, kerr := detectImportJSONKind(string(raw))
		a.post(func() {
			if kerr != nil {
				msg := locales.SourceImportFailedPrefix() + formatError(kerr)
				a.sourcesStatus.Set(msg)
				a.showExtNotice(locales.ExtLinkNoticeTitle(), msg)
				return
			}
			if !a.openImportPreviewForKind(kind, string(raw)) {
				msg := locales.ExtLinkUnsupportedBody(unsupportedKindLabel(kind))
				a.sourcesStatus.Set(msg)
				a.showExtNotice(locales.ExtLinkNoticeTitle(), msg)
				return
			}
			a.sourcesStatus.Set("")
		})
	}()
}

func (a *App) pickSourceFiles() {
	go func() {
		paths, err := a.cfg.PickFiles(locales.SourceImportPickTitle(), []string{"json", "txt"})
		if err != nil {
			if !isPickerCancel(err) {
				a.Toast(locales.SourceImportPickFailedPrefix()+formatError(err), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		if len(paths) == 1 {
			data, err := os.ReadFile(paths[0])
			if err != nil {
				msg := locales.SourceImportReadFileFailedPrefix() + formatError(err)
				a.post(func() {
					if a.sourceImport.open.Peek() {
						a.sourceImport.err.Set(msg)
					} else {
						a.sourcesStatus.Set(msg)
					}
					a.Toast(msg, true)
				})
				return
			}
			a.post(func() { a.openSourceImport(string(data)) })
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), sourceImportTimeout)
		defer cancel()
		seen := make(map[string]bool)
		var (
			sources   []*model.BookSource
			skipped   int
			firstText string
			firstErr  error
		)
		for i, p := range paths {
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s%w", locales.SourceImportReadFileFailedPrefix(), rerr)
				}
				continue
			}
			if i == 0 {
				firstText = string(data)
			}
			list, sk, perr := parseSourceImportText(ctx, string(data), 0, seen)
			if perr != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s%s%w", filepath.Base(p), locales.SourceImportFileSeparator(), perr)
				}
				continue
			}
			sources = append(sources, list...)
			skipped += sk
		}
		var existing []*model.BookSource
		if len(sources) > 0 && a.cfg.Store != nil {
			existing, err = a.cfg.Store.Sources()
			if err != nil {
				firstErr = fmt.Errorf("%s%w", locales.SourceReadExistingFailedPrefix(), err)
				sources = nil
			}
		}
		if len(sources) == 0 {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s", locales.SourceNoValid())
			}
			msg := locales.SourceImportFailedPrefix() + formatError(firstErr)
			a.post(func() {
				if a.sourceImport.open.Peek() {
					a.sourceImport.err.Set(msg)
				} else {
					a.sourcesStatus.Set(msg)
				}
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() {
			a.closeSourceImportRun()
			st := a.sourceImport
			st.text.Set(firstText)
			st.err.Set("")
			st.summary.Set("")
			st.items.Set(nil)
			st.busy.Set(false)
			st.open.Set(true)
			a.finishSourceImport(st.run, sources, existing, skipped)
		})
	}()
}

func (a *App) selectedSourceImportItems() []*sourceImportItem {
	var out []*sourceImportItem
	for _, item := range a.sourceImport.items.Get() {
		if item.selected.Get() {
			out = append(out, item)
		}
	}
	return out
}

func (a *App) setSourceImportSelection(mode string) {
	for _, item := range a.sourceImport.items.Peek() {
		switch mode {
		case "all":
			item.selected.Set(true)
		case "none":
			item.selected.Set(false)
		case "changed":
			item.selected.Set(item.state != sourceImportStateSame)
		}
	}
}

func (a *App) confirmSourceImport() {
	st := a.sourceImport
	if st == nil || st.busy.Peek() {
		return
	}
	items := a.selectedSourceImportItems()
	if len(items) == 0 {
		a.Toast(locales.SourceImportSelectFirst(), true)
		return
	}
	if a.cfg.Store == nil {
		st.err.Set(locales.SourceImportFailedDB())
		return
	}
	st.busy.Set(true)
	st.err.Set("")
	run := st.run
	keepName, keepGroup, keepEnabled := st.keepName.Peek(), st.keepGroup.Peek(), st.keepEnabled.Peek()
	skipped := st.skipped
	toSave := make([]*model.BookSource, 0, len(items))
	for _, item := range items {
		cp := *item.source
		src := &cp
		if old := item.existing; old != nil {
			if keepName {
				src.Name = old.Name
			}
			if keepGroup {
				src.Group = old.Group
			}
			if keepEnabled {
				src.Enabled = old.Enabled
				src.EnabledExplore = old.EnabledExplore
			}
			src.CustomOrder = old.CustomOrder
		}
		toSave = append(toSave, src)
	}
	store := a.cfg.Store
	go func() {
		err := store.SaveSources(toSave...)
		var (
			unsupported int
			reloaded    []*model.BookSource
		)
		if err == nil {
			for _, src := range toSave {
				if src.Unsupported() != "" {
					unsupported++
				}
			}
			reloaded, err = store.Sources()
			if err != nil {
				err = fmt.Errorf("%s%w", locales.SourceReadFailedPrefix(), err)
			}
		}
		a.post(func() {
			if run != st.run {
				return
			}
			st.busy.Set(false)
			st.cancel = nil
			if err != nil {
				st.err.Set(locales.SourceImportFailedPrefix() + formatError(err))
				return
			}
			st.open.Set(false)
			st.items.Set(nil)
			st.summary.Set("")
			st.err.Set("")
			st.skipped = 0
			a.sources.Set(reloaded)
			msg := locales.SourceImportDoneTitle(len(toSave))
			if unsupported > 0 {
				msg += locales.SourceImportDoneUnsupported(unsupported)
			}
			if skipped > 0 {
				msg += locales.SourceImportDoneSkipped(skipped)
			}
			a.sourcesStatus.Set(msg)
			a.Toast(msg, false)
		})
	}()
}

func (a *App) sourceImportDialog() {
	st := a.sourceImport
	if st == nil {
		return
	}
	keyboardDialog(st.open, func(panel myui.Element) {
		panel.Label(locales.SourceImportTitle()).Style(
			s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10),
		)
		myui.Text(locales.SourceImportTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.SourceImportDialogDesc()).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		)
		textArea(st.text).
			Placeholder(locales.SourceImportInputPlaceholder()).
			Lines(4, 8).
			Label(locales.SourceImportInputLabel()).
			Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton(locales.SourceImportPreview()).Disabled(st.busy).OnClick(func() {
				a.parseSourceImport()
			})
			kit.PlainButton(locales.SourceImportFromFile()).OnClick(func() { a.pickSourceFiles() })
			kit.PlainButton(locales.QrPickFromImage()).Label(locales.QrPickFromImage()).OnClick(func() {
				a.pickSourceQRImage(false)
			})
			if a.canScanCamera() {
				kit.PlainButton(locales.SourceImportScanQR()).Label(locales.SourceImportCameraScanLabel()).OnClick(func() {
					a.openSourceScanner()
				})
			}
			myui.Spacer()
			kit.PlainButton(locales.KitCancel()).OnClick(func() { a.closeSourceImport() })
			kit.PlainPrimaryButton(locales.SourceImportConfirm()).Label(locales.SourceImportConfirmLabel()).Disabled(func() bool {
				return st.busy.Get() || len(a.selectedSourceImportItems()) == 0
			}).OnClick(func() { a.confirmSourceImport() })
		})
		myui.Show(st.busy, func() {
			myui.Text(locales.SourceImportParsing()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return st.err.Get() != "" }, func() {
			myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return len(st.items.Get()) > 0 }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(st.summary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return locales.SourceImportSelectedCount(len(a.selectedSourceImportItems()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				kit.PlainButton(locales.SourceSelectAll()).Label(locales.SourceImportSelectAllLabel()).OnClick(func() { a.setSourceImportSelection("all") })
				kit.PlainButton(locales.SourceImportClearAll()).Label(locales.SourceImportClearAllLabel()).OnClick(func() { a.setSourceImportSelection("none") })
				kit.PlainButton(locales.SourceImportSelectChanged()).Label(locales.SourceImportSelectChangedLabel()).OnClick(func() {
					a.setSourceImportSelection("changed")
				})
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(12)).Children(func() {
				myui.Checkbox(st.keepName, locales.SourceImportKeepName()).Label(locales.SourceImportKeepNameLabel())
				myui.Checkbox(st.keepGroup, locales.SourceImportKeepGroup()).Label(locales.SourceImportKeepGroupLabel())
				myui.Checkbox(st.keepEnabled, locales.SourceImportKeepEnabled()).Label(locales.SourceImportKeepEnabledLabel())
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(st.items, func(item *sourceImportItem) string {
				return fmt.Sprintf("%s:%s:%p", item.source.URL, item.state, item)
			}, func(item *sourceImportItem, _ myui.ListRow) {
				src := item.source
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					label := locales.SourceImportItemTitle(sourceImportStateLabel(item.state), src.Name)
					myui.Checkbox(item.selected, label).Label(locales.SourceImportItemLabelPrefix() + src.Name)
					meta := src.URL
					if src.Group != "" {
						meta = src.Group + " · " + meta
					}
					if unsup := src.Unsupported(); unsup != "" {
						meta += " · " + locales.SourceImportMetaUnsupported(unsup)
					}
					myui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
