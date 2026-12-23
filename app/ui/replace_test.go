package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func setReplaceField(t *testing.T, tt *myui.Tester, label, text string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatalf("focus %q: %v; texts=%q", label, err, tt.Texts())
	}
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Key(0, myui.KeyBackspace)
	tt.Type(text)
	tt.Frame()
}

func addReplaceRuleViaUI(t *testing.T, tt *myui.Tester, name, group, pattern, replacement string) {
	t.Helper()
	click(t, tt, "新建规则")
	waitUntil(t, tt, 2*time.Second, "new rule dialog", func() bool { return tt.HasText("新建替换规则") })
	setReplaceField(t, tt, "规则名称", name)
	setReplaceField(t, tt, "规则分组", group)
	setReplaceField(t, tt, "替换内容", pattern)
	setReplaceField(t, tt, "替换为", replacement)
	click(t, tt, "保存替换规则")
	waitUntil(t, tt, 3*time.Second, "saved rule visible", func() bool { return tt.HasText("规则操作:" + name) })
}

func TestReplaceRuleManagementCRUDSelectionAndEscape(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "replace.db"), nil)
	tt := myui.NewTester(app.View, 1000, 720)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	click(t, tt, "打开替换净化管理")
	waitUntil(t, tt, 2*time.Second, "empty replace screen", func() bool { return tt.HasText("还没有替换规则") })

	// Empty replacement content is rejected with a clear message.
	click(t, tt, "新建规则")
	waitUntil(t, tt, 2*time.Second, "editor", func() bool { return tt.HasText("新建替换规则") })
	click(t, tt, "保存替换规则")
	waitUntil(t, tt, 2*time.Second, "validation error", func() bool { return tt.HasText("替换内容不能为空") })
	setReplaceField(t, tt, "规则名称", "清理规则")
	setReplaceField(t, tt, "规则分组", "正文")
	setReplaceField(t, tt, "替换内容", "foo")
	setReplaceField(t, tt, "替换为", "bar")
	click(t, tt, "保存替换规则")
	waitUntil(t, tt, 3*time.Second, "rule saved", func() bool {
		list, _ := db.ReplaceRules()
		return len(list) == 1 && list[0].Pattern == "foo" && !tt.HasText("新建替换规则") && tt.HasText("清理规则")
	})
	addReplaceRuleViaUI(t, tt, "第二条", "其他", "baz", "qux")

	// Move down, up, top and bottom through the real row buttons.
	clickMenu(t, tt, "规则操作:第二条", "置顶")
	waitUntil(t, tt, 3*time.Second, "moved to top", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return len(list) == 2 && list[0].Name == "第二条" && len(ui) == 2 && ui[0].Name == "第二条"
	})
	clickMenu(t, tt, "规则操作:第二条", "下移")
	waitUntil(t, tt, 3*time.Second, "moved down", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return len(list) == 2 && list[1].Name == "第二条" && len(ui) == 2 && ui[1].Name == "第二条"
	})
	clickMenu(t, tt, "规则操作:第二条", "上移")
	waitUntil(t, tt, 3*time.Second, "moved up", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return len(list) == 2 && list[0].Name == "第二条" && len(ui) == 2 && ui[0].Name == "第二条"
	})
	clickMenu(t, tt, "规则操作:第二条", "置底")
	waitUntil(t, tt, 3*time.Second, "moved to bottom", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return len(list) == 2 && list[1].Name == "第二条" && len(ui) == 2 && ui[1].Name == "第二条"
	})

	// Search and group filters.
	if err := tt.Focus("搜索替换规则"); err != nil {
		t.Fatal(err)
	}
	tt.Type("清理")
	tt.Frame()
	waitUntil(t, tt, 2*time.Second, "search filters list", func() bool {
		return tt.HasText("清理规则") && !tt.HasText("第二条")
	})
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Key(0, myui.KeyBackspace)
	tt.Frame()
	waitUntil(t, tt, 2*time.Second, "search cleared", func() bool { return tt.HasText("第二条") })
	click(t, tt, "筛选:已停用")
	waitUntil(t, tt, 2*time.Second, "disabled filter empty", func() bool { return tt.HasText("没有符合条件的替换规则") })
	click(t, tt, "筛选:全部")
	waitUntil(t, tt, 2*time.Second, "all filter", func() bool { return tt.HasText("清理规则") })

	// Escape closes the management page back to Settings.
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	waitUntil(t, tt, 2*time.Second, "escape to settings", func() bool { return tt.HasText("阅读与外观") && !tt.HasText("新建规则") })
	click(t, tt, "打开替换净化管理")
	waitUntil(t, tt, 2*time.Second, "replace screen again", func() bool { return tt.HasText("新建规则") })

	// Multi-select, batch group, export, disable, filter and enable.
	click(t, tt, "选择当前列表")
	waitUntil(t, tt, 2*time.Second, "two selected", func() bool { return tt.HasText("已选择 2 条") })
	clickMenu(t, tt, "批量操作", "设置分组")
	waitUntil(t, tt, 2*time.Second, "group dialog", func() bool { return tt.HasText("设置替换规则分组") })
	setReplaceField(t, tt, "替换规则分组", "批量")
	click(t, tt, "应用分组")
	waitUntil(t, tt, 3*time.Second, "batch group saved", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return !app.replace.groupOpen.Peek() && len(list) == 2 && list[0].Group == "批量" && list[1].Group == "批量" &&
			len(ui) == 2 && ui[0].Group == "批量" && ui[1].Group == "批量"
	})
	click(t, tt, "分组:批量")
	waitUntil(t, tt, 2*time.Second, "group filter", func() bool {
		return tt.HasText("清理规则") && tt.HasText("第二条")
	})
	click(t, tt, "筛选:未分组")
	waitUntil(t, tt, 2*time.Second, "ungrouped filter empty", func() bool { return tt.HasText("没有符合条件的替换规则") })
	click(t, tt, "筛选:全部")
	waitUntil(t, tt, 2*time.Second, "all rows after group filter", func() bool { return tt.HasText("清理规则") })

	var exported string
	app.cfg.Clipboard = func(text string) { exported = text }
	clickMenu(t, tt, "批量操作", "复制选中")
	waitUntil(t, tt, 2*time.Second, "export clipboard", func() bool { return exported != "" })
	parsed, skipped, err := model.ParseReplaceRules(exported)
	if err != nil || skipped != 0 || len(parsed) != 2 {
		t.Fatalf("exported JSON = %q, %v, skipped=%d", exported, err, skipped)
	}

	clickMenu(t, tt, "批量操作", "停用选中")
	waitUntil(t, tt, 3*time.Second, "batch disabled", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return len(list) == 2 && !list[0].IsEnabled && !list[1].IsEnabled &&
			len(ui) == 2 && !ui[0].IsEnabled && !ui[1].IsEnabled
	})
	click(t, tt, "筛选:已停用")
	waitUntil(t, tt, 2*time.Second, "disabled filter shows both", func() bool {
		return tt.HasText("清理规则") && tt.HasText("第二条")
	})
	click(t, tt, "筛选:全部")
	waitUntil(t, tt, 2*time.Second, "rows before batch enable", func() bool { return tt.HasText("清理规则") })
	clickMenu(t, tt, "批量操作", "启用选中")
	waitUntil(t, tt, 3*time.Second, "batch enabled", func() bool {
		list, _ := db.ReplaceRules()
		ui := app.replace.rules.Peek()
		return len(list) == 2 && list[0].IsEnabled && list[1].IsEnabled &&
			len(ui) == 2 && ui[0].IsEnabled && ui[1].IsEnabled
	})
	click(t, tt, "启用规则:清理规则")
	waitUntil(t, tt, 3*time.Second, "single disabled", func() bool {
		for _, r := range mustReplaceRules(t, db) {
			if r.Name == "清理规则" {
				return !r.IsEnabled
			}
		}
		return false
	})
	click(t, tt, "筛选:已启用")
	waitUntil(t, tt, 2*time.Second, "enabled filter hides disabled", func() bool {
		return tt.HasText("选择替换规则:第二条") && !tt.HasText("选择替换规则:清理规则")
	})
	click(t, tt, "筛选:已停用")
	waitUntil(t, tt, 2*time.Second, "disabled filter hides enabled", func() bool {
		return tt.HasText("选择替换规则:清理规则") && !tt.HasText("选择替换规则:第二条")
	})
	click(t, tt, "筛选:全部")
	waitUntil(t, tt, 2*time.Second, "all rows before edit", func() bool { return tt.HasText("第二条") })

	// Editing keeps the row and changes the stored pattern.
	clickMenu(t, tt, "规则操作:清理规则", "编辑")
	waitUntil(t, tt, 2*time.Second, "edit dialog", func() bool { return tt.HasText("编辑替换规则") })
	setReplaceField(t, tt, "替换内容", "changed")
	click(t, tt, "保存替换规则")
	waitUntil(t, tt, 3*time.Second, "edited rule saved", func() bool {
		if app.replace.formOpen.Peek() {
			return false
		}
		for _, r := range mustReplaceRules(t, db) {
			if r.Name == "清理规则" && r.Pattern == "changed" {
				return true
			}
		}
		return false
	})

	// Delete asks first, then removes the rule.
	clickMenu(t, tt, "规则操作:清理规则", "删除")
	waitUntil(t, tt, 2*time.Second, "delete confirmation", func() bool { return tt.HasText("确认删除替换规则") })
	click(t, tt, "确认删除替换规则")
	waitUntil(t, tt, 3*time.Second, "rule deleted", func() bool {
		list, _ := db.ReplaceRules()
		return !app.replace.deleteOpen.Peek() && len(list) == 1 && list[0].Name == "第二条"
	})

	// Batch delete uses the same confirmation and reports how many rules go.
	addReplaceRuleViaUI(t, tt, "第三条", "批量", "third", "ok")
	click(t, tt, "选择当前列表")
	waitUntil(t, tt, 2*time.Second, "two rows selected for delete", func() bool { return tt.HasText("已选择 2 条") })
	clickMenu(t, tt, "批量操作", "删除选中")
	waitUntil(t, tt, 2*time.Second, "batch delete confirmation", func() bool { return tt.HasText("确定删除选中的 2 条替换规则吗？") })
	click(t, tt, "确认删除替换规则")
	waitUntil(t, tt, 3*time.Second, "all rules deleted", func() bool {
		list, _ := db.ReplaceRules()
		return !app.replace.deleteOpen.Peek() && len(list) == 0
	})

	// The explicit Back button returns to Settings too.
	click(t, tt, "返回设置")
	waitUntil(t, tt, 2*time.Second, "back to settings", func() bool { return tt.HasText("阅读与外观") })
	assertCleanTester(t, tt)
}

func mustReplaceRules(t *testing.T, db interface {
	ReplaceRules() ([]*model.ReplaceRule, error)
}) []*model.ReplaceRule {
	t.Helper()
	list, err := db.ReplaceRules()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestReplaceRuleImportPasteFileURLAndPreview(t *testing.T) {
	initial := []*model.ReplaceRule{
		{ID: 10, Name: "同名更新", Pattern: "old", Replacement: "v1", ScopeContent: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000},
		{ID: 12, Name: "已有规则", Pattern: "same", Replacement: "same", ScopeContent: true, IsEnabled: true, IsRegex: true, TimeoutMillisecond: 3000},
	}
	pasted := `[
		{"id":10,"name":"同名更新","pattern":"old","replacement":"v2","scopeContent":true,"isEnabled":true,"isRegex":true,"timeoutMillisecond":3000},
		{"id":11,"name":"粘贴新增","pattern":"new","replacement":"ok","scopeContent":true,"isEnabled":true,"isRegex":true,"timeoutMillisecond":3000},
		{"id":12,"name":"已有规则","pattern":"same","replacement":"same","scopeContent":true,"isEnabled":true,"isRegex":true,"timeoutMillisecond":3000},
		{"id":14,"name":"坏规则","pattern":"(","replacement":"","scopeContent":true,"isEnabled":true,"isRegex":true,"timeoutMillisecond":3000}
	]`
	filePath := filepath.Join(t.TempDir(), "replace.json")
	if err := os.WriteFile(filePath, []byte(`[{"id":13,"name":"文件新增","pattern":"file","replacement":"ok","scopeContent":true,"isEnabled":true,"isRegex":true,"timeoutMillisecond":3000}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	urlBody := `[{"id":15,"name":"网址新增","pattern":"url","replacement":"ok","scopeContent":true,"isEnabled":true,"isRegex":true,"timeoutMillisecond":3000}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/replace.json" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, urlBody)
	}))
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "import.db"), func(string, []string) ([]string, error) {
		return []string{filePath}, nil
	})
	if err := db.SaveReplaceRules(initial...); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	tt := myui.NewTester(app.View, 1000, 720)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:设置")
	click(t, tt, "打开替换净化管理")

	// Paste preview: nothing is written until confirmation.
	clickMenu(t, tt, "替换规则更多选项", "导入")
	setReplaceField(t, tt, "替换规则 JSON 或网址", pasted)
	click(t, tt, "解析预览")
	waitUntil(t, tt, 3*time.Second, "paste preview", func() bool {
		return tt.HasText("新增 1 · 更新 1 · 已有 1 · 跳过无效 1")
	})
	if got := mustReplaceRules(t, db); len(got) != 2 {
		t.Fatalf("preview wrote rules: %d", len(got))
	}
	if !tt.HasText("[更新]") || !tt.HasText("[新增]") || !tt.HasText("[已有]") {
		t.Fatalf("preview states missing: %q", tt.Texts())
	}
	click(t, tt, "确认导入选中的替换规则")
	waitUntil(t, tt, 3*time.Second, "paste imported", func() bool {
		if app.replace.importOpen.Peek() {
			return false
		}
		list, _ := db.ReplaceRules()
		if len(list) != 3 {
			return false
		}
		updated := findReplaceRule(list, 10)
		added := findReplaceRule(list, 11)
		return updated != nil && updated.Replacement == "v2" && added != nil
	})

	// File import enters the same preview before saving.
	clickMenu(t, tt, "替换规则更多选项", "从文件导入")
	waitUntil(t, tt, 3*time.Second, "file preview", func() bool {
		return tt.HasText("文件新增") && tt.HasText("新增 1 · 更新 0 · 已有 0 · 跳过无效 0")
	})
	click(t, tt, "确认导入选中的替换规则")
	waitUntil(t, tt, 3*time.Second, "file imported", func() bool {
		if app.replace.importOpen.Peek() {
			return false
		}
		list, _ := db.ReplaceRules()
		return findReplaceRule(list, 13) != nil
	})

	// URL import fetches in the background, previews, then saves.
	clickMenu(t, tt, "替换规则更多选项", "导入")
	setReplaceField(t, tt, "替换规则 JSON 或网址", srv.URL+"/replace.json")
	click(t, tt, "解析预览")
	waitUntil(t, tt, 5*time.Second, "url preview", func() bool { return tt.HasText("网址新增") })
	click(t, tt, "确认导入选中的替换规则")
	waitUntil(t, tt, 5*time.Second, "url imported", func() bool {
		if app.replace.importOpen.Peek() {
			return false
		}
		list, _ := db.ReplaceRules()
		return findReplaceRule(list, 15) != nil
	})

	// Export all is valid Android JSON too.
	saved := make(chan string, 1)
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		saved <- string(data)
		return name, nil
	}
	clickMenu(t, tt, "替换规则更多选项", "导出全部")
	exported := <-saved
	list, skipped, err := model.ParseReplaceRules(exported)
	if err != nil || skipped != 0 || len(list) != 5 {
		t.Fatalf("export all = %d rules, skipped %d, err %v", len(list), skipped, err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal([]byte(exported), &decoded); err != nil || len(decoded) != 5 {
		t.Fatalf("export JSON invalid: %v", err)
	}
	assertCleanTester(t, tt)
}

func findReplaceRule(list []*model.ReplaceRule, id int64) *model.ReplaceRule {
	for _, rule := range list {
		if rule.ID == id {
			return rule
		}
	}
	return nil
}

func TestMoveReplaceRuleKeepsTheOthersInOrder(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "move.db"), nil)
	tt := myui.NewTester(app.View, 1000, 720)
	t.Cleanup(tt.Close)
	var rules []*model.ReplaceRule
	for i := int64(1); i <= 4; i++ {
		rules = append(rules, &model.ReplaceRule{ID: i, Pattern: fmt.Sprint(i), Order: int(i), IsEnabled: true, ScopeContent: true})
	}
	if err := db.SaveReplaceRules(rules...); err != nil {
		t.Fatal(err)
	}
	app.reloadReplaceRules()
	for _, step := range []struct {
		id        int64
		how, want string
	}{{4, "top", "4123"}, {4, "bottom", "1234"}, {2, "down", "1324"}, {2, "up", "1234"}} {
		app.moveReplaceRule(step.id, step.how)
		waitUntil(t, tt, 3*time.Second, step.how+" "+step.want, func() bool {
			got := ""
			for _, rule := range app.replace.rules.Peek() {
				got += fmt.Sprint(rule.ID)
			}
			return got == step.want
		})
	}
}
