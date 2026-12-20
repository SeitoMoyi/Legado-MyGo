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
)

const (
	maxSourceURLs        = 20
	maxSourceImportDepth = 3
	sourceImportTimeout  = 3 * importTimeout
)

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
		st.err.Set("请粘贴书源 JSON、输入网址，或从文件、二维码导入")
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
				err = fmt.Errorf("读取现有书源失败：%w", err)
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
				st.err.Set("导入书源失败：" + formatError(err))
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
		state, selected := "新增", true
		switch {
		case old == nil:
			newCount++
		case sourceContentSame(src, old):
			state, selected = "已有", false
			sameCount++
		default:
			state = "更新"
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
	st.summary.Set(fmt.Sprintf("新增 %d · 更新 %d · 已有 %d · 跳过无效 %d", newCount, updateCount, sameCount, skipped))
	if len(items) == 0 {
		msg := "没有可导入的有效书源"
		if skipped > 0 {
			msg += fmt.Sprintf("（已跳过 %d 条无效内容）", skipped)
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
		return nil, 0, fmt.Errorf("导入链接嵌套层级过深")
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
		return nil, 0, fmt.Errorf("导入内容为空")
	}
	if strings.HasPrefix(text, "{") {
		urls, isWrapper, err := parseSourceURLsWrapper(text)
		if err != nil {
			return nil, 0, err
		}
		if isWrapper {
			if depth >= maxSourceImportDepth {
				return nil, 0, fmt.Errorf("sourceUrls 嵌套层级过深")
			}
			if len(urls) == 0 {
				return nil, 0, fmt.Errorf("sourceUrls 中没有网址")
			}
			if len(urls) > maxSourceURLs {
				return nil, 0, fmt.Errorf("sourceUrls 中的网址超过 %d 个", maxSourceURLs)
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
					return nil, 0, fmt.Errorf("sourceUrls 包含无效网址：%s", u)
				}
				seen[u] = true
				fetched = true
				content, err := fetchImportURL(ctx, u)
				if err != nil {
					return nil, 0, fmt.Errorf("获取 %s 失败：%w", u, err)
				}
				list, skipped, err := parseSourceImportBody(ctx, content, depth+1, seen)
				if err != nil {
					return nil, 0, fmt.Errorf("解析 %s 返回的书源失败：%w", u, err)
				}
				combined = append(combined, list...)
				skippedTotal += skipped
			}
			if !fetched {
				return nil, 0, fmt.Errorf("sourceUrls 中没有可用网址")
			}
			if len(combined) == 0 {
				return nil, skippedTotal, fmt.Errorf("未发现有效书源")
			}
			return combined, skippedTotal, nil
		}
	}
	list, parseErr := model.ParseSources(text)
	if len(list) == 0 {
		if parseErr != nil {
			return nil, 0, parseErr
		}
		return nil, 0, fmt.Errorf("未发现有效书源")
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
		return nil, true, fmt.Errorf("sourceUrls 必须是网址数组")
	}
	urls := make([]string, 0, len(arr))
	for i, item := range arr {
		u, ok := item.(string)
		if !ok {
			return nil, true, fmt.Errorf("sourceUrls 第 %d 项不是网址", i+1)
		}
		urls = append(urls, u)
	}
	return urls, true, nil
}

func (a *App) pickSourceFiles() {
	go func() {
		paths, err := a.cfg.PickFiles("选择书源 JSON 文件", []string{"json", "txt"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast("无法打开文件选择器："+err.Error(), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		if len(paths) == 1 {
			data, err := os.ReadFile(paths[0])
			if err != nil {
				msg := "读取书源文件失败：" + err.Error()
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
					firstErr = fmt.Errorf("读取书源文件失败：%w", rerr)
				}
				continue
			}
			if i == 0 {
				firstText = string(data)
			}
			list, sk, perr := parseSourceImportText(ctx, string(data), 0, seen)
			if perr != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s：%w", filepath.Base(p), perr)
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
				firstErr = fmt.Errorf("读取现有书源失败：%w", err)
				sources = nil
			}
		}
		if len(sources) == 0 {
			if firstErr == nil {
				firstErr = fmt.Errorf("未发现有效书源")
			}
			msg := "导入书源失败：" + formatError(firstErr)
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
			item.selected.Set(item.state != "已有")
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
		a.Toast("请先勾选要导入的书源", true)
		return
	}
	if a.cfg.Store == nil {
		st.err.Set("导入书源失败：数据库未初始化")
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
				err = fmt.Errorf("读取书源失败：%w", err)
			}
		}
		a.post(func() {
			if run != st.run {
				return
			}
			st.busy.Set(false)
			st.cancel = nil
			if err != nil {
				st.err.Set("导入书源失败：" + formatError(err))
				return
			}
			st.open.Set(false)
			st.items.Set(nil)
			st.summary.Set("")
			st.err.Set("")
			st.skipped = 0
			a.sources.Set(reloaded)
			msg := fmt.Sprintf("已导入 %d 个书源", len(toSave))
			if unsupported > 0 {
				msg += fmt.Sprintf("（其中 %d 个为不支持类型，不参与搜索）", unsupported)
			}
			if skipped > 0 {
				msg += fmt.Sprintf("（跳过 %d 条无效内容）", skipped)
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
		panel.Label("导入书源").Style(
			s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10),
		)
		myui.Text("导入书源").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text("粘贴书源 JSON，输入 http(s) 或 legado:// 导入链接，也可从文件、二维码导入。").Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		)
		myui.TextArea(st.text).
			Placeholder("粘贴书源 JSON，或输入 http(s)://、legado:// 链接").
			Lines(4, 8).
			Label("书源 JSON 或网址").
			Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			kit.PlainPrimaryButton("解析预览").Disabled(st.busy).OnClick(func() {
				a.parseSourceImport()
			})
			kit.PlainButton("从文件导入").OnClick(func() { a.pickSourceFiles() })
			kit.PlainButton("从图片识别二维码").Label("从图片识别二维码").OnClick(func() {
				a.pickSourceQRImage(false)
			})
			if a.canScanCamera() {
				kit.PlainButton("扫二维码").Label("用相机扫描二维码").OnClick(func() {
					a.openSourceScanner()
				})
			}
			myui.Spacer()
			kit.PlainButton("取消").OnClick(func() { a.closeSourceImport() })
			kit.PlainPrimaryButton("确认导入").Label("确认导入选中的书源").Disabled(func() bool {
				return st.busy.Get() || len(a.selectedSourceImportItems()) == 0
			}).OnClick(func() { a.confirmSourceImport() })
		})
		myui.Show(st.busy, func() {
			myui.Text("正在读取和解析书源...").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return st.err.Get() != "" }, func() {
			myui.Text(st.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return len(st.items.Get()) > 0 }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(st.summary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return fmt.Sprintf("已选择 %d 个", len(a.selectedSourceImportItems()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				kit.PlainButton("全选").Label("全选书源").OnClick(func() { a.setSourceImportSelection("all") })
				kit.PlainButton("取消全选").Label("取消全选书源").OnClick(func() { a.setSourceImportSelection("none") })
				kit.PlainButton("选择新增和更新").Label("只选择新增和更新的书源").OnClick(func() {
					a.setSourceImportSelection("changed")
				})
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(12)).Children(func() {
				myui.Checkbox(st.keepName, "保留原名称").Label("导入时保留原名称")
				myui.Checkbox(st.keepGroup, "保留原分组").Label("导入时保留原分组")
				myui.Checkbox(st.keepEnabled, "保留原启用状态").Label("导入时保留原启用状态")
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
					label := fmt.Sprintf("[%s] %s", item.state, src.Name)
					myui.Checkbox(item.selected, label).Label("导入书源:" + src.Name)
					meta := src.URL
					if src.Group != "" {
						meta = src.Group + " · " + meta
					}
					if unsup := src.Unsupported(); unsup != "" {
						meta += " · 不支持：" + unsup
					}
					myui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
