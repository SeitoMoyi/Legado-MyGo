package ui

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

type sourceCheckState struct {
	running *myui.Signal[bool]
	done    *myui.Signal[int]
	total   *myui.Signal[int]
	current *myui.Signal[string]

	promptOpen    *myui.Signal[bool]
	keywordInput  *myui.Signal[string]
	promptCount   *myui.Signal[int]
	promptSkipped *myui.Signal[int]

	configOpen        *myui.Signal[bool]
	cfgTimeout        *myui.Signal[string]
	cfgSearch         *myui.Signal[bool]
	cfgDiscovery      *myui.Signal[bool]
	cfgInfo           *myui.Signal[bool]
	cfgCategory       *myui.Signal[bool]
	cfgContent        *myui.Signal[bool]
	cfgErr            *myui.Signal[string]
	disableFailedOpen *myui.Signal[bool]

	// UI-goroutine-only fields below.
	prefs              sourceCheckConfig
	cancel             context.CancelFunc
	run                uint64
	promptURLs         []string
	configReturnPrompt bool
}

func newSourceCheckState(db *store.Store) *sourceCheckState {
	cfg := defaultSourceCheckConfig()
	if db != nil {
		if raw, ok, err := db.Setting(sourceCheckPrefsKey); err == nil && ok && strings.TrimSpace(raw) != "" {
			var saved sourceCheckConfig
			if json.Unmarshal([]byte(raw), &saved) == nil {
				cfg = saved.normalized()
			}
		}
	}
	return &sourceCheckState{
		running:           myui.NewSignal(false),
		done:              myui.NewSignal(0),
		total:             myui.NewSignal(0),
		current:           myui.NewSignal(""),
		promptOpen:        myui.NewSignal(false),
		keywordInput:      myui.NewSignal(cfg.Keyword),
		promptCount:       myui.NewSignal(0),
		promptSkipped:     myui.NewSignal(0),
		configOpen:        myui.NewSignal(false),
		cfgTimeout:        myui.NewSignal("180"),
		cfgSearch:         myui.NewSignal(true),
		cfgDiscovery:      myui.NewSignal(true),
		cfgInfo:           myui.NewSignal(true),
		cfgCategory:       myui.NewSignal(true),
		cfgContent:        myui.NewSignal(true),
		cfgErr:            myui.NewSignal(""),
		disableFailedOpen: myui.NewSignal(false),
		prefs:             cfg,
	}
}

func (st *sourceCheckState) persist(db *store.Store) {
	if db == nil {
		return
	}
	data, err := json.Marshal(st.prefs)
	if err != nil {
		return
	}
	raw := string(data)
	go func() { _ = db.SetSetting(sourceCheckPrefsKey, raw) }()
}

func (a *App) openSourceCheckPrompt(sources []*model.BookSource) {
	st := a.sourceCheck
	if st.running.Peek() {
		a.Toast(locales.SourceCheckAlreadyRunning(), true)
		return
	}
	urls := make([]string, 0, len(sources))
	unsupported := 0
	for _, src := range sources {
		if src == nil {
			continue
		}
		if src.Unsupported() != "" {
			unsupported++
			continue
		}
		urls = append(urls, src.URL)
	}
	if len(urls) == 0 {
		a.Toast(locales.SourceCheckNoTargets(), false)
		return
	}
	st.promptURLs = urls
	st.promptCount.Set(len(urls))
	st.promptSkipped.Set(unsupported)
	st.keywordInput.Set(st.prefs.Keyword)
	st.promptOpen.Set(true)
}

func (a *App) openSourceCheckConfig(returnToPrompt bool) {
	st := a.sourceCheck
	p := st.prefs.normalized()
	st.cfgTimeout.Set(strconv.FormatInt(p.TimeoutMS/1000, 10))
	st.cfgSearch.Set(p.Search)
	st.cfgDiscovery.Set(p.Discovery)
	st.cfgInfo.Set(p.Info)
	st.cfgCategory.Set(p.Category)
	st.cfgContent.Set(p.Content)
	st.cfgErr.Set("")
	st.configReturnPrompt = returnToPrompt
	st.configOpen.Set(true)
}

func (a *App) closeSourceCheckConfig() {
	st := a.sourceCheck
	st.configOpen.Set(false)
	if st.configReturnPrompt {
		st.configReturnPrompt = false
		st.promptOpen.Set(true)
	}
}

func (a *App) saveSourceCheckConfig() {
	st := a.sourceCheck
	text := strings.TrimSpace(st.cfgTimeout.Peek())
	if text == "" {
		msg := locales.SourceCheckTimeoutEmpty()
		st.cfgErr.Set(msg)
		a.Toast(msg, true)
		return
	}
	sec, err := strconv.ParseInt(text, 10, 64)
	if err != nil || sec <= 0 {
		msg := locales.SourceCheckTimeoutInvalid()
		st.cfgErr.Set(msg)
		a.Toast(msg, true)
		return
	}
	p := sourceCheckConfig{
		Keyword:   st.prefs.Keyword,
		TimeoutMS: sec * 1000,
		Search:    st.cfgSearch.Peek(),
		Discovery: st.cfgDiscovery.Peek(),
		Info:      st.cfgInfo.Peek(),
		Category:  st.cfgCategory.Peek(),
		Content:   st.cfgContent.Peek(),
	}.normalized()
	st.prefs = p
	st.persist(a.cfg.Store)
	a.closeSourceCheckConfig()
}

func (a *App) startSourceCheckFromPrompt() {
	st := a.sourceCheck
	keyword := strings.TrimSpace(st.keywordInput.Peek())
	if keyword == "" {
		keyword = st.prefs.Keyword
	}
	cfg := st.prefs
	cfg.Keyword = keyword
	st.prefs = cfg
	st.persist(a.cfg.Store)
	urls := append([]string(nil), st.promptURLs...)
	skipped := st.promptSkipped.Peek()
	st.promptOpen.Set(false)
	if skipped > 0 {
		a.Toast(locales.SourceCheckSkippedUnsupported(skipped), false)
	}
	a.startSourceCheck(urls, cfg)
}

func (a *App) startSourceCheck(urls []string, cfg sourceCheckConfig) {
	st := a.sourceCheck
	if st.running.Peek() || len(urls) == 0 || a.cfg.Store == nil || a.cfg.Engine == nil {
		return
	}
	db := a.cfg.Store
	eng := a.cfg.Engine
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	st.run++
	run := st.run

	st.running.Set(true)
	st.done.Set(0)
	st.total.Set(len(urls))
	st.current.Set("")
	workers := min(max(a.prefs.Peek().ThreadCount, 1), len(urls))

	go func() {
		jobs := make(chan string)
		var wg sync.WaitGroup
		var mu sync.Mutex
		doneCount, invalidCount := 0, 0

		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for u := range jobs {
					if ctx.Err() != nil {
						return
					}
					src, err := db.Source(u)
					if err != nil || src == nil || src.Unsupported() != "" {
						mu.Lock()
						doneCount++
						d := doneCount
						mu.Unlock()
						a.post(func() {
							if st.run == run {
								st.done.Set(d)
							}
						})
						continue
					}
					out := checkSourceOnce(ctx, eng, src, cfg)
					if out.cancelled || ctx.Err() != nil {
						return
					}
					_ = db.UpdateSourceCheckResult(out.url, out.group, out.comment, out.respondMS)
					mu.Lock()
					doneCount++
					if out.invalid {
						invalidCount++
					}
					d, name := doneCount, src.Name
					mu.Unlock()
					a.post(func() {
						if st.run == run {
							st.done.Set(d)
							st.current.Set(name)
						}
					})
				}
			}()
		}

	feed:
		for _, u := range urls {
			select {
			case jobs <- u:
			case <-ctx.Done():
				break feed
			}
		}
		close(jobs)
		wg.Wait()

		list, _ := db.Sources()
		cancelled := ctx.Err() != nil
		mu.Lock()
		d, ic := doneCount, invalidCount
		mu.Unlock()
		total := len(urls)
		a.post(func() {
			if st.run != run {
				return
			}
			st.running.Set(false)
			st.cancel = nil
			if list != nil {
				a.sources.Set(list)
			}
			if cancelled {
				msg := locales.SourceCheckCancelledSummary(d, total)
				a.sourcesStatus.Set(msg)
				a.Toast(msg, false)
			} else {
				msg := locales.SourceCheckDoneSummary(total, ic)
				a.sourcesStatus.Set(msg)
				a.Toast(msg, ic > 0)
				if ic > 0 {
					a.sourceManage.quick.Set("failed")
					a.Toast(locales.SourceCheckFilterFailedToast(), false)
				}
			}
		})
	}()
}

func (a *App) cancelSourceCheck() {
	st := a.sourceCheck
	if st.cancel != nil {
		st.cancel()
	}
}

func (a *App) failedVisibleSources() []*model.BookSource {
	out := []*model.BookSource{}
	for _, src := range a.filteredSources() {
		if src != nil && src.HasInvalidGroup() {
			out = append(out, src)
		}
	}
	return out
}

func (a *App) sourceCheckBar() {
	st := a.sourceCheck
	myui.Show(st.running, func() {
		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(8), s.Padding(4, 16)).Children(func() {
			myui.Text(func() string {
				return locales.SourceCheckProgress(st.done.Get(), st.total.Get(), st.current.Get())
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			kit.Button(locales.SourceCheckCancel(), kit.Outline, kit.XS, a.cancelSourceCheck)
		})
	})
	myui.Show(func() bool {
		return a.sourceManage.quick.Get() == "failed" && !st.running.Get()
	}, func() {
		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(8), s.Padding(2, 16, 6, 16)).Children(func() {
			kit.Button(locales.SourceCheckDisableFailed(), kit.Outline, kit.XS, func() {
				if len(a.failedVisibleSources()) > 0 {
					st.disableFailedOpen.Set(true)
				}
			}).Disabled(func() bool { return len(a.failedVisibleSources()) == 0 })
			kit.Button(locales.SourceBatchDelete(), kit.Outline, kit.XS, func() {
				a.selectFailedVisibleSources()
				if a.selectedVisibleCount() > 0 {
					a.sourceManage.deleteOpen.Set(true)
				}
			})
		})
	})
}

func (a *App) selectFailedVisibleSources() {
	m := a.sourceManage
	m.selection.Clear()
	for _, src := range a.failedVisibleSources() {
		m.selection.Add(src.URL)
	}
	m.selectMode.Set(m.selection.PeekLen() > 0)
}

func (a *App) sourceCheckDialogs() {
	st := a.sourceCheck

	keyboardDialog(st.promptOpen, func(panel myui.Element) {
		panel.Label(locales.SourceCheckKeywordTitle()).Style(s.Width(440), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text(locales.SourceCheckKeywordTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string { return locales.SourceCheckTargetCount(st.promptCount.Get()) }).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		myui.Show(func() bool { return st.promptSkipped.Get() > 0 }, func() {
			myui.Text(func() string { return locales.SourceCheckSkippedUnsupported(st.promptSkipped.Get()) }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.TextInput(st.keywordInput).Label(locales.SourceCheckKeywordLabel()).Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { st.promptOpen.Set(false) })
			kit.PlainButton(locales.SourceCheckSettings()).OnClick(func() {
				st.promptOpen.Set(false)
				a.openSourceCheckConfig(true)
			})
			kit.PlainPrimaryButton(locales.SourceCheckStart()).OnClick(a.startSourceCheckFromPrompt)
		})
	})

	keyboardDialog(st.configOpen, func(panel myui.Element) {
		panel.Label(locales.SourceCheckSettings()).Style(s.Width(440), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Watch(st.cfgSearch.Get, func(now, _ bool) {
			if !now && !st.cfgDiscovery.Peek() {
				st.cfgDiscovery.Set(true)
			}
		})
		myui.Watch(st.cfgDiscovery.Get, func(now, _ bool) {
			if !now && !st.cfgSearch.Peek() {
				st.cfgSearch.Set(true)
			}
		})
		myui.Watch(st.cfgInfo.Get, func(now, _ bool) {
			if !now {
				st.cfgCategory.Set(false)
				st.cfgContent.Set(false)
			}
		})
		myui.Watch(st.cfgCategory.Get, func(now, _ bool) {
			if !now {
				st.cfgContent.Set(false)
			}
		})
		myui.Watch(st.cfgCategory.Get, func(now, _ bool) {
			if now && !st.cfgInfo.Peek() {
				st.cfgCategory.Set(false)
			}
		})
		myui.Watch(st.cfgContent.Get, func(now, _ bool) {
			if now && (!st.cfgCategory.Peek() || !st.cfgInfo.Peek()) {
				st.cfgContent.Set(false)
			}
		})

		myui.Text(locales.SourceCheckSettings()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(st.cfgTimeout).Label(locales.SourceCheckTimeoutLabel()).Style(s.Width(s.Fill))
		kit.Switch(st.cfgSearch, locales.SourceCheckSearchLabel())
		kit.Switch(st.cfgDiscovery, locales.SourceCheckDiscoveryLabel())
		kit.Switch(st.cfgInfo, locales.SourceCheckInfoLabel())
		myui.Column().Style(s.Align(s.Stretch)).Children(func() {
			kit.Switch(st.cfgCategory, locales.SourceCheckCategoryLabel()).Disabled(func() bool { return !st.cfgInfo.Get() })
			kit.Switch(st.cfgContent, locales.SourceCheckContentLabel()).Disabled(func() bool { return !st.cfgCategory.Get() })
		})
		myui.Show(func() bool { return st.cfgErr.Get() != "" }, func() {
			myui.Text(st.cfgErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(a.closeSourceCheckConfig)
			kit.PlainPrimaryButton(locales.SourceCheckOK()).OnClick(a.saveSourceCheckConfig)
		})
	})

	kit.AlertDialog(st.disableFailedOpen, locales.SourceCheckDisableConfirmTitle(), func() string {
		return locales.SourceCheckDisableConfirmDesc(len(a.failedVisibleSources()))
	}, locales.SourceCheckOK(), false, func() {
		a.selectFailedVisibleSources()
		if a.selectedVisibleCount() > 0 {
			a.batchSetEnabled(false)
		}
	})
}
