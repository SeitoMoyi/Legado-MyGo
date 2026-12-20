package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

const maxReplaceImportBytes = 16 << 20

func (a *App) openReplaceImport(text string) {
	a.replace.closeDialogs()
	a.replace.importRun++
	a.replace.importText.Set(text)
	a.replace.importErr.Set("")
	a.replace.importSummary.Set("")
	a.replace.importItems.Set(nil)
	a.replace.importBusy.Set(false)
	a.replace.importSkipped = 0
	a.replace.importOpen.Set(true)
	if strings.TrimSpace(text) != "" {
		a.parseReplaceImport()
	}
}

func (a *App) pickReplaceImportFile() {
	go func() {
		paths, err := a.cfg.PickFiles("选择替换规则 JSON 文件", []string{"json", "txt"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast("无法打开文件选择器："+err.Error(), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		data, err := os.ReadFile(paths[0])
		if err != nil {
			msg := "读取替换规则文件失败：" + err.Error()
			a.post(func() {
				a.replace.status.Set(msg)
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() { a.openReplaceImport(string(data)) })
	}()
}

func (a *App) parseReplaceImport() {
	raw := strings.TrimSpace(a.replace.importText.Peek())
	if raw == "" {
		a.replace.importErr.Set("请粘贴 JSON、输入网址或选择文件")
		return
	}
	if a.replace.importCancel != nil {
		a.replace.importCancel()
	}
	a.replace.importRun++
	run := a.replace.importRun
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.replace.importCancel = cancel
	a.replace.importBusy.Set(true)
	a.replace.importErr.Set("")
	a.replace.importSummary.Set("")
	a.replace.importItems.Set(nil)

	go func() {
		defer cancel()
		body := raw
		var err error
		if isReplaceImportURL(raw) {
			body, err = fetchReplaceImport(ctx, raw)
		}
		var (
			rules   []*model.ReplaceRule
			skipped int
		)
		if err == nil {
			rules, skipped, err = model.ParseReplaceRules(body)
		}
		var existing []*model.ReplaceRule
		if err == nil && a.cfg.Store != nil {
			existing, err = a.cfg.Store.ReplaceRules()
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		type candidate struct {
			rule     *model.ReplaceRule
			state    string
			selected bool
		}
		candidates := make([]candidate, 0, len(rules))
		byID := make(map[int64]*model.ReplaceRule, len(existing))
		for _, rule := range existing {
			byID[rule.ID] = rule
		}
		newCount, updateCount, sameCount := 0, 0, 0
		for _, rule := range rules {
			old := byID[rule.ID]
			state, selected := "新增", true
			switch {
			case old == nil:
				newCount++
			case rule.Same(old):
				state, selected = "已有", false
				sameCount++
			default:
				state = "更新"
				updateCount++
			}
			candidates = append(candidates, candidate{rule, state, selected})
		}
		a.post(func() {
			if run != a.replace.importRun {
				return
			}
			a.replace.importBusy.Set(false)
			a.replace.importCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				msg := "解析替换规则失败：" + formatError(err)
				a.replace.importErr.Set(msg)
				return
			}
			a.replace.importSkipped = skipped
			items := make([]*replaceImportItem, 0, len(candidates))
			for _, c := range candidates {
				items = append(items, &replaceImportItem{
					rule: c.rule, state: c.state, selected: myui.NewSignal(c.selected),
				})
			}
			a.replace.importItems.Set(items)
			a.replace.importSummary.Set(fmt.Sprintf("新增 %d · 更新 %d · 已有 %d · 跳过无效 %d", newCount, updateCount, sameCount, skipped))
			if len(items) == 0 {
				msg := "没有可导入的有效替换规则"
				if skipped > 0 {
					msg += fmt.Sprintf("（已跳过 %d 条无效内容）", skipped)
				}
				a.replace.importErr.Set(msg)
			}
		})
	}()
}

func isReplaceImportURL(s string) bool {
	if strings.ContainsAny(s, "\r\n\t ") {
		return false
	}
	u, err := url.ParseRequestURI(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func fetchReplaceImport(ctx context.Context, address string) (string, error) {
	address = strings.TrimSuffix(address, "#requestWithoutUA")
	if !isReplaceImportURL(address) {
		return "", fmt.Errorf("网址格式无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.8")
	req.Header.Set("User-Agent", "Legado")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("服务器返回 HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxReplaceImportBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxReplaceImportBytes {
		return "", fmt.Errorf("导入内容超过 16 MB")
	}
	return string(b), nil
}

func (a *App) selectedReplaceImportRules() []*model.ReplaceRule {
	var out []*model.ReplaceRule
	for _, item := range a.replace.importItems.Peek() {
		if item.selected.Peek() {
			out = append(out, item.rule)
		}
	}
	return out
}

func (a *App) confirmReplaceImport() {
	if a.replace.importBusy.Peek() {
		return
	}
	rules := a.selectedReplaceImportRules()
	if len(rules) == 0 {
		a.Toast("请先勾选要导入的替换规则", true)
		return
	}
	a.replace.importBusy.Set(true)
	skipped := a.replace.importSkipped
	a.mutateReplaceRules(func(st *store.Store) error {
		return st.SaveReplaceRules(rules...)
	}, func(err error) {
		a.replace.importBusy.Set(false)
		if err != nil {
			a.replace.importErr.Set("导入替换规则失败：" + err.Error())
			return
		}
		a.replace.importOpen.Set(false)
		a.replace.importItems.Set(nil)
		a.replace.importCancel = nil
		msg := fmt.Sprintf("已导入 %d 条替换规则", len(rules))
		if skipped > 0 {
			msg += fmt.Sprintf("（跳过 %d 条无效内容）", skipped)
		}
		a.replace.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) replaceImportDialog() {
	keyboardDialog(a.replace.importOpen, func(panel myui.Element) {
		panel.Label("导入替换规则").Style(
			s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10),
		)
		myui.Text("导入替换规则").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextArea(a.replace.importText).
			Placeholder("粘贴 JSON 对象/数组，或输入 http(s) 网址").
			Lines(4, 8).
			Label("替换规则 JSON 或网址").
			Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			myui.PrimaryButton("解析预览").Disabled(a.replace.importBusy).OnClick(func() {
				a.parseReplaceImport()
			})
			myui.Button("从文件导入").OnClick(func() { a.pickReplaceImportFile() })
			myui.Spacer()
			myui.Button("取消").OnClick(func() {
				a.replace.closeDialogs()
			})
			myui.PrimaryButton("确认导入").Label("确认导入选中的替换规则").Disabled(func() bool {
				return a.replace.importBusy.Get() || len(a.selectedReplaceImportRules()) == 0
			}).OnClick(func() {
				a.confirmReplaceImport()
			})
		})
		myui.Show(a.replace.importBusy, func() {
			myui.Text("正在读取和解析替换规则...").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return a.replace.importErr.Get() != "" }, func() {
			myui.Text(a.replace.importErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return a.replace.importSummary.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(a.replace.importSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return fmt.Sprintf("已选择 %d 条", len(a.selectedReplaceImportRules()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(a.replace.importItems, func(item *replaceImportItem) string {
				return fmt.Sprintf("%d:%s", item.rule.ID, item.state)
			}, func(item *replaceImportItem, _ myui.ListRow) {
				rule := item.rule
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					label := fmt.Sprintf("[%s] %s", item.state, replaceRuleLabel(rule))
					myui.Checkbox(item.selected, label).Label("导入规则:" + replaceRuleLabel(rule))
					meta := rule.Pattern
					if rule.Group != "" {
						meta = rule.Group + " · " + meta
					}
					myui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
