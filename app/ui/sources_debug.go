package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/locales"
)

const debugLogLimit = 20000

type debugLogLine struct {
	ID    uint64
	Text  string
	Error bool
}

type debugEvent struct {
	message source.Message
	at      time.Duration
}

type sourceDebugState struct {
	source        *myui.Signal[*model.BookSource]
	key           *myui.Signal[string]
	busy          *myui.Signal[bool]
	status        *myui.Signal[string]
	statusErr     *myui.Signal[bool]
	logs          *myui.Signal[[]debugLogLine]
	exploreChoice *myui.Signal[string]
	exploreOption *myui.Signal[[]string]
	presetErr     *myui.Signal[string]
	searchPage    *myui.Signal[string]
	infoPage      *myui.Signal[string]
	tocPage       *myui.Signal[string]
	contentPage   *myui.Signal[string]
	pageOpen      *myui.Signal[bool]
	pageTitle     *myui.Signal[string]
	pageText      *myui.Signal[string]

	collector    atomic.Pointer[debugCollector]
	run          uint64
	presetRun    uint64
	nextLog      uint64
	cancel       context.CancelFunc
	presetCancel context.CancelFunc
}

type debugCollector struct {
	app       *App
	run       uint64
	source    string
	start     time.Time
	cancelled atomic.Bool

	mu      sync.Mutex
	pending []debugEvent
	queued  bool
}

func newSourceDebugState() *sourceDebugState {
	return &sourceDebugState{
		source:        myui.NewSignalFunc[*model.BookSource](nil, nil),
		key:           myui.NewSignal(""),
		busy:          myui.NewSignal(false),
		status:        myui.NewSignal(""),
		statusErr:     myui.NewSignal(false),
		logs:          myui.NewSignalFunc([]debugLogLine(nil), nil),
		exploreChoice: myui.NewSignal(""),
		exploreOption: myui.NewSignalFunc([]string(nil), nil),
		presetErr:     myui.NewSignal(""),
		searchPage:    myui.NewSignal(""),
		infoPage:      myui.NewSignal(""),
		tocPage:       myui.NewSignal(""),
		contentPage:   myui.NewSignal(""),
		pageOpen:      myui.NewSignal(false),
		pageTitle:     myui.NewSignal(""),
		pageText:      myui.NewSignal(""),
	}
}

func (d *sourceDebugState) dispatch(m source.Message) {
	if c := d.collector.Load(); c != nil {
		c.add(m)
	}
}

func (c *debugCollector) add(m source.Message) {
	if c.cancelled.Load() || m.Source != c.source {
		return
	}
	c.mu.Lock()
	c.pending = append(c.pending, debugEvent{message: m, at: time.Since(c.start)})
	schedule := false
	if !c.queued {
		c.queued = true
		schedule = true
	}
	c.mu.Unlock()
	if schedule {
		c.app.post(c.drain)
	}
}

func (c *debugCollector) take() []debugEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	batch := c.pending
	c.pending = nil
	c.queued = false
	return batch
}

func (c *debugCollector) drain() {
	batch := c.take()
	if len(batch) > 0 {
		c.app.applyDebugBatch(c.run, batch)
	}
}

func (a *App) openSourceDebug(src *model.BookSource) {
	d := a.sourceDebug
	if src == nil || a.cfg.Engine == nil || a.cfg.Store == nil {
		return
	}
	if d.busy.Peek() {
		a.Toast(locales.SourceDebugStopFirst(), false)
		return
	}
	d.presetRun++
	d.run++
	if d.presetCancel != nil {
		d.presetCancel()
		d.presetCancel = nil
	}
	d.source.Set(src)
	d.key.Set("")
	d.status.Set("")
	d.statusErr.Set(false)
	d.logs.Set(nil)
	d.presetErr.Set("")
	d.exploreChoice.Set("")
	d.exploreOption.Set(nil)
	d.searchPage.Set("")
	d.infoPage.Set("")
	d.tocPage.Set("")
	d.contentPage.Set("")
	d.pageOpen.Set(false)
	d.pageTitle.Set("")
	d.pageText.Set("")
	a.screen.Set(ScreenSourceDebug)

	run := d.presetRun
	ctx, cancel := context.WithTimeout(host.WithSilent(context.Background()), 15*time.Second)
	d.presetCancel = cancel
	go func() {
		defer cancel()
		kinds, err := a.cfg.Engine.ExploreKinds(ctx, src, false)
		options := make([]string, 0, len(kinds))
		seen := map[string]bool{}
		for _, kind := range kinds {
			title := strings.TrimSpace(kind.Title)
			url := strings.TrimSpace(kind.URL)
			if url == "" {
				continue
			}
			if title == "" {
				title = locales.SourceDebugDiscoverFallback()
			}
			value := title + "::" + url
			if !seen[value] {
				seen[value] = true
				options = append(options, value)
			}
		}
		a.post(func() {
			if run != d.presetRun || a.screen.Peek() != ScreenSourceDebug {
				return
			}
			d.presetCancel = nil
			if err != nil {
				d.presetErr.Set(locales.SourceDebugExploreFailedPrefix() + err.Error())
				return
			}
			d.exploreOption.Set(options)
			if len(options) > 0 {
				d.exploreChoice.Set(options[0])
			}
		})
	}()
}

func (a *App) closeSourceDebug() {
	d := a.sourceDebug
	d.presetRun++
	if d.presetCancel != nil {
		d.presetCancel()
		d.presetCancel = nil
	}
	if c := d.collector.Load(); c != nil {
		c.cancelled.Store(true)
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.pageOpen.Set(false)
	a.screen.Set(ScreenMain)
}

func (a *App) stopSourceDebug() {
	d := a.sourceDebug
	if !d.busy.Peek() {
		return
	}
	if c := d.collector.Load(); c != nil {
		c.cancelled.Store(true)
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.status.Set(locales.SourceDebugStopping())
	d.statusErr.Set(false)
}

func (a *App) runSourceDebug(raw string) {
	d := a.sourceDebug
	src := d.source.Peek()
	key := strings.TrimSpace(raw)
	if src == nil || a.cfg.Engine == nil || a.cfg.Store == nil || d.busy.Peek() {
		return
	}
	if key == "" {
		d.status.Set(locales.SourceDebugInputRequired())
		d.statusErr.Set(true)
		return
	}
	d.run++
	run := d.run
	d.logs.Set(nil)
	d.searchPage.Set("")
	d.infoPage.Set("")
	d.tocPage.Set("")
	d.contentPage.Set("")
	d.status.Set(locales.SourceDebugRunning())
	d.statusErr.Set(false)
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	collector := &debugCollector{app: a, run: run, source: src.URL, start: time.Now()}
	d.collector.Store(collector)
	d.busy.Set(true)
	go func() {
		_, err := a.cfg.Engine.DebugSource(ctx, src, key)
		stopped := collector.cancelled.Load() || ctx.Err() != nil
		cancel()
		a.post(func() {
			batch := collector.take()
			a.applyDebugBatch(run, batch)
			d.collector.CompareAndSwap(collector, nil)
			d.cancel = nil
			d.busy.Set(false)
			if stopped {
				d.status.Set(locales.SourceDebugStopped())
				d.statusErr.Set(false)
				return
			}
			if err != nil {
				d.status.Set(locales.SourceDebugFailedPrefix() + formatError(err))
				d.statusErr.Set(true)
				return
			}
			d.status.Set(locales.SourceDebugDone())
			d.statusErr.Set(false)
		})
	}()
}

func (a *App) applyDebugBatch(run uint64, batch []debugEvent) {
	d := a.sourceDebug
	if run != d.run || len(batch) == 0 {
		return
	}
	var lines []debugLogLine
	for _, event := range batch {
		msg := event.message
		switch msg.State {
		case source.StateSearchPage:
			d.searchPage.Set(msg.Text)
			continue
		case source.StateInfoPage:
			d.infoPage.Set(msg.Text)
			continue
		case source.StateTocPage:
			d.tocPage.Set(msg.Text)
			continue
		case source.StateContentPage:
			d.contentPage.Set(msg.Text)
			continue
		}
		d.nextLog++
		stamp := debugTime(event.at)
		lines = append(lines, debugLogLine{
			ID:    d.nextLog,
			Text:  stamp + msg.Text,
			Error: msg.State == source.StateError,
		})
	}
	if len(lines) == 0 {
		return
	}
	d.logs.Update(func(old []debugLogLine) []debugLogLine {
		next := append(old, lines...)
		if len(next) > debugLogLimit {
			next = next[len(next)-debugLogLimit:]
		}
		return next
	})
}

func debugTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	ms := d.Milliseconds()
	return fmt.Sprintf("[%02d:%02d.%03d] ", ms/60000, (ms/1000)%60, ms%1000)
}

func (a *App) copyDebugLogs() {
	logs := a.sourceDebug.logs.Peek()
	if len(logs) == 0 {
		return
	}
	var b strings.Builder
	for i, line := range logs {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line.Text)
	}
	if a.cfg.Clipboard != nil {
		a.cfg.Clipboard(b.String())
	}
	a.Toast(locales.SourceDebugCopiedLogs(), false)
}

func (a *App) openDebugPage(title, text string) {
	d := a.sourceDebug
	d.pageTitle.Set(title)
	d.pageText.Set(text)
	d.pageOpen.Set(true)
}

func debugExploreLabel(value string) string {
	if title, _, ok := strings.Cut(value, "::"); ok && strings.TrimSpace(title) != "" {
		return title
	}
	return value
}

func (a *App) debugPrefixAndRun(prefix string) {
	d := a.sourceDebug
	key := strings.TrimSpace(d.key.Peek())
	if key == "" || key == "++" || key == "--" {
		d.key.Set(prefix)
		return
	}
	if !strings.HasPrefix(key, prefix) {
		key = prefix + key
	}
	d.key.Set(key)
	a.runSourceDebug(key)
}

func (a *App) sourceDebugView() {
	d := a.sourceDebug
	src := d.source.Get()
	if src == nil {
		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
			myui.Text(locales.SourceDebugNoSource()).Style(s.FontSize(15))
			kit.PlainButton(locales.SourceDebugBack()).Label(locales.SourceDebugBackLabel()).OnClick(func() { a.screen.Set(ScreenMain) })
		})
		return
	}
	narrow := narrowList()
	myui.Shortcut(0, myui.KeyEscape, a.closeSourceDebug)
	myui.Shortcut(0, myui.KeyBack, a.closeSourceDebug)
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.SourceDebugTitlePrefix()+src.Name, nil, locales.SourceDebugBackLabel(), a.closeSourceDebug, nil)
		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(8), s.Padding(2, 16)).Children(func() {
			kit.WithMenu(kit.PlainButton(locales.SourceDebugViewSource()), func(menu *myui.Menu) {
				for _, item := range []struct {
					label string
					sig   *myui.Signal[string]
				}{
					{locales.SourceDebugSearchPage(), d.searchPage},
					{locales.SourceDebugInfoPage(), d.infoPage},
					{locales.SourceDebugTocPage(), d.tocPage},
					{locales.SourceDebugContentPage(), d.contentPage},
				} {
					label, sig := item.label, item.sig
					menu.Item(label).Disabled(sig.Peek() == "").OnClick(func() { a.openDebugPage(label, sig.Peek()) })
				}
			}).Label(locales.SourceDebugViewSource())
			kit.PlainButton(locales.SourceDebugCopyLogs()).Disabled(func() bool { return len(d.logs.Get()) == 0 }).OnClick(func() { a.copyDebugLogs() })
		})

		myui.Row().Style(
			s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8), s.Padding(10, 16, 6, 16),
			s.Dynamic(func() s.Attr {
				if narrow() {
					return s.Of(s.Direction(s.Vertical), s.Align(s.Stretch))
				}
				return s.Of()
			}),
		).Children(func() {
			myui.TextInput(d.key).
				Placeholder(locales.SourceDebugInputPlaceholder()).
				Label(locales.SourceDebugInputLabel()).
				Style(s.Grow(1), s.MinWidth(200))
			myui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				kit.PlainPrimaryButton(locales.SourceDebugRun()).Disabled(d.busy).OnClick(func() { a.runSourceDebug(d.key.Peek()) })
				kit.PlainButton(locales.SourceDebugStop()).Disabled(func() bool { return !d.busy.Get() }).OnClick(func() { a.stopSourceDebug() })
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6), s.Padding(0, 16, 6, 16)).Children(func() {
			myWord := strings.TrimSpace(src.SearchRule().CheckKeyword)
			if myWord == "" {
				myWord = locales.SourceDebugDefaultKeyword()
			}
			kit.PlainButton(myWord).Label(locales.SourceDebugUseMyKeyword()).Tooltip(myWord).Style(s.MaxWidth(240)).OnClick(func() {
				d.key.Set(myWord)
				a.runSourceDebug(myWord)
			})
			kit.PlainButton(locales.SourceDebugSystem()).OnClick(func() {
				key := locales.SourceDebugSystem()
				d.key.Set(key)
				a.runSourceDebug(key)
			})
			myui.Show(func() bool { return len(d.exploreOption.Get()) > 0 }, func() {
				myui.SelectNamed(d.exploreChoice, d.exploreOption, debugExploreLabel).Label(locales.SourceDebugExploreKindLabel()).Style(s.MinWidth(120))
				kit.PlainButton(locales.SourceDebugRunExplore()).Disabled(d.busy).OnClick(func() {
					key := d.exploreChoice.Peek()
					d.key.Set(key)
					a.runSourceDebug(key)
				})
			})
			kit.PlainButton(locales.SourceDebugDetailShort()).Label(locales.SourceDebugDetailLabel()).OnClick(func() { a.runSourceDebug(d.key.Peek()) })
			kit.PlainButton(locales.SourceDebugTocPreset()).OnClick(func() { a.debugPrefixAndRun("++") })
			kit.PlainButton(locales.SourceDebugContentPreset()).OnClick(func() { a.debugPrefixAndRun("--") })
		})

		myui.Show(func() bool { return d.presetErr.Get() != "" }, func() {
			myui.Text(d.presetErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger), s.Padding(0, 16, 6, 16))
		})
		myui.Show(func() bool { return d.status.Get() != "" }, func() {
			myui.Text(d.status).Style(s.FontSize(13), s.Padding(0, 16, 6, 16), s.Dynamic(func() s.Attr {
				if d.statusErr.Get() {
					return s.Of(s.TextColor(s.Palette.Danger))
				}
				return s.Of(s.TextColor(s.Palette.TextMuted))
			}))
		})

		myui.Show(func() bool { return len(d.logs.Get()) == 0 }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).Children(func() {
				myui.Text(locales.SourceDebugEmptyLogs()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			})
		}, func() {
			myui.List(d.logs, func(line debugLogLine) uint64 { return line.ID }, func(line debugLogLine, _ myui.ListRow) {
				myui.Text(line.Text).Selectable().Style(
					s.FontSize(12),
					s.Padding(5, 8),
					s.Dynamic(func() s.Attr {
						if line.Error {
							return s.Of(s.TextColor(s.Palette.Danger))
						}
						return s.Of(s.TextColor(s.Palette.Text))
					}),
				)
			}).FollowEnd().Style(s.Grow(1), s.Width(s.Fill), s.Padding(6, 16, 12, 16))
		})
	})

	a.sourceDebugPageDialog()
}

func (a *App) sourceDebugPageDialog() {
	d := a.sourceDebug
	keyboardDialog(d.pageOpen, func(panel myui.Element) {
		panel.Label(locales.SourceDebugPageTitle()).Style(s.Width(840), s.MaxWidth(s.Percent(94)), s.Height(s.Percent(88)), s.Gap(10))
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.Text(func() string { return locales.SourceDebugPageTitlePrefix() + d.pageTitle.Get() }).Style(s.FontSize(16), s.FontWeight(s.Bold))
			myui.Spacer()
			kit.PlainButton(locales.SourceDebugCopySource()).OnClick(func() {
				if a.cfg.Clipboard != nil {
					a.cfg.Clipboard(d.pageText.Peek())
				}
				a.Toast(locales.SourceDebugSourceCopied(), false)
			})
			kit.PlainButton(locales.SourceClose()).OnClick(func() { d.pageOpen.Set(false) })
		})
		myui.TextArea(d.pageText).
			ReadOnly(true).
			Label(locales.SourceDebugSourceLabel()).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	})
}
