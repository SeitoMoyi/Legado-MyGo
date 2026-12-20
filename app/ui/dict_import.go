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

	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

const maxDictImportBytes = 16 << 20

type dictImportItem struct {
	rule     *model.DictRule
	state    string
	selected *myui.Signal[bool]
}

func (a *App) openDictImport(text string) {
	st := a.dictRules
	if st == nil {
		return
	}
	a.closeDictImport()
	st.importText.Set(text)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	st.importBusy.Set(false)
	st.importSkipped = 0
	st.importOpen.Set(true)
	if strings.TrimSpace(text) != "" {
		a.parseDictImport()
	}
}

func (a *App) closeDictImport() {
	st := a.dictRules
	if st == nil {
		return
	}
	st.importRun++
	if st.importCancel != nil {
		st.importCancel()
		st.importCancel = nil
	}
	st.importOpen.Set(false)
	st.importBusy.Set(false)
	st.importItems.Set(nil)
}

func (a *App) pickDictImportFile() {
	go func() {
		paths, err := a.cfg.PickFiles("选择字典规则 JSON 文件", []string{"json", "txt"})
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
			msg := "读取字典规则文件失败：" + err.Error()
			a.post(func() {
				if a.dictRules != nil {
					a.dictRules.status.Set(msg)
				}
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() { a.openDictImport(string(data)) })
	}()
}

func (a *App) parseDictImport() {
	st := a.dictRules
	if st == nil {
		return
	}
	raw := strings.TrimSpace(st.importText.Peek())
	if raw == "" {
		st.importErr.Set("请粘贴 JSON、输入网址或选择文件")
		return
	}
	st.importRun++
	run := st.importRun
	if st.importCancel != nil {
		st.importCancel()
	}
	ctx, cancel := host.WithTimeout(context.Background(), 20*time.Second)
	st.importCancel = cancel
	st.importBusy.Set(true)
	st.importErr.Set("")
	st.importSummary.Set("")
	st.importItems.Set(nil)
	go func() {
		defer cancel()
		body := raw
		var err error
		if isDictImportURL(raw) {
			body, err = fetchDictImport(ctx, raw)
		}
		var rules []*model.DictRule
		var skipped int
		if err == nil {
			rules, skipped, err = model.ParseDictRules(body)
		}
		var existing []*model.DictRule
		if err == nil && a.cfg.Store != nil {
			existing, err = a.cfg.Store.DictRules()
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		type candidate struct {
			rule     *model.DictRule
			state    string
			selected bool
		}
		byName := make(map[string]*model.DictRule, len(existing))
		for _, r := range existing {
			byName[r.Name] = r
		}
		newCount, updateCount, sameCount := 0, 0, 0
		var candidates []candidate
		for _, r := range rules {
			old := byName[r.Name]
			state, selected := "新增", true
			switch {
			case old == nil:
				newCount++
			case dictRuleSame(r, old):
				state, selected = "已有", false
				sameCount++
			default:
				state = "更新"
				updateCount++
			}
			candidates = append(candidates, candidate{r, state, selected})
		}
		a.post(func() {
			if run != st.importRun {
				return
			}
			st.importBusy.Set(false)
			st.importCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				st.importErr.Set("解析字典规则失败：" + formatError(err))
				return
			}
			st.importSkipped = skipped
			items := make([]*dictImportItem, 0, len(candidates))
			for _, c := range candidates {
				items = append(items, &dictImportItem{
					rule: c.rule, state: c.state, selected: myui.NewSignal(c.selected),
				})
			}
			st.importItems.Set(items)
			st.importSummary.Set(fmt.Sprintf("新增 %d · 更新 %d · 已有 %d · 跳过无效 %d", newCount, updateCount, sameCount, skipped))
			if len(items) == 0 {
				msg := "没有可导入的有效字典规则"
				if skipped > 0 {
					msg += fmt.Sprintf("（已跳过 %d 条无效内容）", skipped)
				}
				st.importErr.Set(msg)
			}
		})
	}()
}

func isDictImportURL(s string) bool {
	if strings.ContainsAny(s, "\r\n\t ") {
		return false
	}
	u, err := url.ParseRequestURI(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func fetchDictImport(ctx context.Context, address string) (string, error) {
	address = strings.TrimSuffix(address, "#requestWithoutUA")
	if !isDictImportURL(address) {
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
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDictImportBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxDictImportBytes {
		return "", fmt.Errorf("导入内容超过 16 MB")
	}
	return string(b), nil
}

func dictRuleSame(a, b *model.DictRule) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Name != b.Name || a.URLRule != b.URLRule || a.ShowRule != b.ShowRule || a.Enabled != b.Enabled || a.SortNumber != b.SortNumber {
		return false
	}
	ae, be := "", ""
	if a.Extra != nil {
		ae = jre.JSON(a.Extra)
	}
	if b.Extra != nil {
		be = jre.JSON(b.Extra)
	}
	return ae == be
}

func (a *App) selectedDictImportRules() []*model.DictRule {
	var out []*model.DictRule
	for _, item := range a.dictRules.importItems.Peek() {
		if item.selected.Peek() {
			out = append(out, item.rule)
		}
	}
	return out
}

func (a *App) confirmDictImport() {
	st := a.dictRules
	if st == nil || st.importBusy.Peek() {
		return
	}
	rules := a.selectedDictImportRules()
	if len(rules) == 0 {
		a.Toast("请先勾选要导入的字典规则", true)
		return
	}
	st.importBusy.Set(true)
	skipped := st.importSkipped
	a.mutateDictRules(func(db *store.Store) error {
		return db.SaveDictRules(rules...)
	}, func(err error) {
		st.importBusy.Set(false)
		if err != nil {
			st.importErr.Set("导入字典规则失败：" + err.Error())
			return
		}
		st.importOpen.Set(false)
		st.importItems.Set(nil)
		st.importCancel = nil
		msg := fmt.Sprintf("已导入 %d 条字典规则", len(rules))
		if skipped > 0 {
			msg += fmt.Sprintf("（跳过 %d 条无效内容）", skipped)
		}
		st.status.Set(msg)
		a.Toast(msg, false)
	})
}

func (a *App) dictImportDialog() {
	st := a.dictRules
	if st == nil {
		return
	}
	keyboardDialog(st.importOpen, func(panel myui.Element) {
		panel.Label("导入字典规则").Style(s.Width(720), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10))
		myui.Text("导入字典规则").Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextArea(st.importText).Placeholder("粘贴 JSON 对象/数组，或输入 http(s) 网址").Lines(4, 8).Label("字典规则 JSON 或网址").Style(s.Width(s.Fill))
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			myui.PrimaryButton("解析预览").Disabled(st.importBusy).OnClick(func() { a.parseDictImport() })
			myui.Button("从文件导入").OnClick(func() { a.pickDictImportFile() })
			myui.Spacer()
			myui.Button("取消").OnClick(func() { a.closeDictImport() })
			myui.PrimaryButton("确认导入").Label("确认导入选中的字典规则").Disabled(func() bool {
				return st.importBusy.Get() || len(a.selectedDictImportRules()) == 0
			}).OnClick(func() { a.confirmDictImport() })
		})
		myui.Show(st.importBusy, func() {
			myui.Text("正在读取和解析字典规则...").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return st.importErr.Get() != "" }, func() {
			myui.Text(st.importErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Show(func() bool { return st.importSummary.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				myui.Text(st.importSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.Text(func() string {
					return fmt.Sprintf("已选择 %d 条", len(a.selectedDictImportRules()))
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			})
		})
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Grow(1)).Children(func() {
			myui.List(st.importItems, func(item *dictImportItem) string {
				return fmt.Sprintf("%s:%s", item.rule.Name, item.state)
			}, func(item *dictImportItem, _ myui.ListRow) {
				r := item.rule
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(9, 10), s.Gap(3),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
				).Children(func() {
					myui.Checkbox(item.selected, fmt.Sprintf("[%s] %s", item.state, r.Name)).Label("导入字典规则:" + r.Name)
					myui.Text(r.URLRule).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}
