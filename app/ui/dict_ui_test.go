package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func TestDefaultDictRulesSeedOnlyOnce(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "seed.db"), nil)
	rules := app.dictRules.rules.Peek()
	if len(rules) != 3 {
		t.Fatalf("seeded %d rules, want 3: %+v", len(rules), rules)
	}
	// Android sorts by sortNumber: 海词中文 (0), 海词英文 (1), 百度汉语 (2).
	want := []string{"海词中文", "海词英文", "百度汉语"}
	for i, name := range want {
		if rules[i].Name != name {
			t.Errorf("seeded rule %d = %q, want %q", i, rules[i].Name, name)
		}
	}
	if !strings.Contains(rules[2].URLRule, "dict.baidu.com") || !strings.Contains(rules[2].ShowRule, "org.jsoup.Jsoup") {
		t.Errorf("百度汉语 default = %+v", rules[2])
	}
	if err := db.DeleteDictRules("海词中文", "海词英文", "百度汉语"); err != nil {
		t.Fatal(err)
	}
	app.dictRules.rules.Set(nil)
	// Restarting with the same database must not seed defaults again.
	app.seedDictRulesOnce()
	app.reloadDictRules()
	if got := len(app.dictRules.rules.Peek()); got != 0 {
		t.Fatalf("defaults were seeded again: %d", got)
	}
}

func TestDictDialogLookupTabsLinksStaleAndRetry(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	var releaseOnce sync.Once
	releaseSlow := make(chan struct{})
	release := func() { releaseOnce.Do(func() { close(releaseSlow) }) }
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		word := r.URL.Query().Get("wd")
		mu.Lock()
		seen[r.URL.Path] = word
		mu.Unlock()
		switch r.URL.Path {
		case "/slow":
			<-releaseSlow
			fmt.Fprint(w, `<html><body><div id="def">慢结果</div></body></html>`)
		case "/fast":
			fmt.Fprint(w, `<html><body><div id="def">快结果</div><p><a href="https://example.test/more">更多</a></p></body></html>`)
		case "/fail":
			if fail.Load() {
				http.Error(w, "bad", http.StatusBadGateway)
				return
			}
			fmt.Fprintf(w, `<html><body><div id="def">重试成功 %s</div></body></html>`, word)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer release() // release before srv.Close waits for the blocked handler

	app, tt := openDesktopReader(t)
	disableDictRules(t, app.cfg.Store)
	app.cfg.Store.SaveDictRules(
		&model.DictRule{Name: "慢词典", URLRule: srv.URL + "/slow?wd={{key}}", ShowRule: "#def@text", Enabled: true, SortNumber: 1},
		&model.DictRule{Name: "快词典", URLRule: srv.URL + "/fast?wd={{key}}", ShowRule: "", Enabled: true, SortNumber: 2},
		&model.DictRule{Name: "失败词典", URLRule: srv.URL + "/fail?wd={{key}}", ShowRule: "#def@text", Enabled: true, SortNumber: 3},
	)

	p, _ := charPoint(t, app, 0, 4, false)
	longPressAt(tt, p, false)
	selected := app.reader.selectionText()
	click(t, tt, "查字典")
	waitUntil(t, tt, 3*time.Second, "dict tabs", func() bool {
		rules := app.dictRules.dialogRules.Peek()
		return len(rules) == 3 && tt.HasText("慢词典") && tt.HasText("快词典") && tt.HasText("失败词典")
	})
	// First tab starts loading the selected word.
	waitUntil(t, tt, 3*time.Second, "slow lookup started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return seen["/slow"] == selected && app.dictRules.dialogLoading.Peek()
	})
	// Switch to the fast tab before the slow one answers.
	click(t, tt, "字典:快词典")
	waitUntil(t, tt, 3*time.Second, "fast result rendered", func() bool {
		return tt.HasText("快结果") && tt.HasText("更多") && !tt.HasText("<div")
	})
	// Releasing the slow answer must not replace the fast tab's answer.
	release()
	settle(tt)
	waitUntil(t, tt, 2*time.Second, "stale answer dropped", func() bool {
		return tt.HasText("快结果") && !tt.HasText("慢结果")
	})
	// Links in readable HTML open the browser.
	click(t, tt, "更多")
	settle(tt)
	if urls := tt.OpenedURLs(); len(urls) == 0 || urls[len(urls)-1] != "https://example.test/more" {
		t.Fatalf("opened URLs = %v", urls)
	}
	// Error, retry and editable word.
	click(t, tt, "字典:失败词典")
	waitUntil(t, tt, 3*time.Second, "dict error", func() bool {
		return tt.HasText("重试查询") && app.dictRules.dialogErr.Peek() != ""
	})
	fail.Store(false)
	click(t, tt, "重试查询")
	waitUntil(t, tt, 3*time.Second, "retry result", func() bool {
		return tt.HasText("重试成功 " + selected)
	})
	setReplaceField(t, tt, "查询词", "新词")
	click(t, tt, "查询词条")
	waitUntil(t, tt, 3*time.Second, "edited word lookup", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return seen["/fail"] == "新词" && tt.HasText("重试成功 新词")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "dict dialog closed", func() bool { return !app.dictRules.dialogOpen.Peek() })
	// Opening it again starts fresh with the first enabled tab.
	p, _ = charPoint(t, app, 0, 4, false)
	longPressAt(tt, p, false)
	click(t, tt, "查字典")
	waitUntil(t, tt, 3*time.Second, "dict reopened", func() bool {
		return tt.HasText("慢结果") && len(app.dictRules.dialogRules.Peek()) == 3
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 2*time.Second, "dict closed again", func() bool { return !app.dictRules.dialogOpen.Peek() })
	assertCleanTester(t, tt)
}

func TestDictDialogFitsPhone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><p>手机上的词典释义内容</p></body></html>`)
	}))
	defer srv.Close()
	app, tt := openDesktopReader(t)
	tt.Resize(360, 740)
	settle(tt)
	disableDictRules(t, app.cfg.Store)
	app.cfg.Store.SaveDictRules(&model.DictRule{Name: "手机词典", URLRule: srv.URL + "/?wd={{key}}", Enabled: true})
	p, _ := charPoint(t, app, 0, 4, false)
	longPressAt(tt, p, false)
	click(t, tt, "查字典")
	waitUntil(t, tt, 3*time.Second, "phone dict result", func() bool {
		return tt.HasText("手机上的词典释义内容") && tt.HasText("查询词")
	})
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if app.dictRules.dialogOpen.Peek() {
		t.Fatal("close button did not close the dictionary")
	}
	assertCleanTester(t, tt)
}

func TestDictRulesManageCRUDImportExportDefaults(t *testing.T) {
	dir := t.TempDir()
	app, db := newTestApp(t, filepath.Join(dir, "dict.db"), func(string, []string) ([]string, error) {
		return []string{filepath.Join(dir, "rules.json")}, nil
	})
	tt := myui.NewTester(app.View, 1000, 900)
	t.Cleanup(tt.Close)
	if err := tt.Click("导航:设置"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	click(t, tt, "打开字典规则管理")
	waitUntil(t, tt, 3*time.Second, "dict manage", func() bool {
		return tt.HasText("字典规则") && tt.HasText("海词中文") && tt.HasText("百度汉语")
	})

	// Add a rule.
	click(t, tt, "新建规则")
	waitUntil(t, tt, 2*time.Second, "new dict dialog", func() bool { return tt.HasText("新建字典规则") })
	setReplaceField(t, tt, "字典名称", "测试词典")
	setReplaceField(t, tt, "字典网址规则", "https://x.test/?q={{key}}")
	setReplaceField(t, tt, "字典显示规则", "#x@text")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "dict rule saved", func() bool {
		r, _ := db.DictRule("测试词典")
		return r != nil && r.URLRule == "https://x.test/?q={{key}}" && r.ShowRule == "#x@text" && !app.dictRules.formOpen.Peek() && tt.HasText("测试词典")
	})
	// Enable / disable through the switch.
	// The list reloads after each write and would close an open menu, so wait
	// for what is shown too.
	enabledAs := func(want bool) func() bool {
		return func() bool {
			r, _ := db.DictRule("测试词典")
			if r == nil || r.Enabled != want {
				return false
			}
			for _, shown := range app.dictRules.rules.Peek() {
				if shown.Name == "测试词典" {
					return shown.Enabled == want
				}
			}
			return false
		}
	}
	click(t, tt, "启用字典:测试词典")
	waitUntil(t, tt, 3*time.Second, "dict disabled", enabledAs(false))
	click(t, tt, "启用字典:测试词典")
	waitUntil(t, tt, 3*time.Second, "dict enabled", enabledAs(true))
	// Order.
	clickMenu(t, tt, "字典操作:测试词典", "置顶")
	waitUntil(t, tt, 3*time.Second, "dict on top", func() bool {
		list, _ := db.DictRules()
		shown := app.dictRules.rules.Peek()
		return len(list) > 0 && list[0].Name == "测试词典" && len(shown) > 0 && shown[0].Name == "测试词典"
	})
	clickMenu(t, tt, "字典操作:测试词典", "下移")
	waitUntil(t, tt, 3*time.Second, "dict moved down", func() bool {
		list, _ := db.DictRules()
		shown := app.dictRules.rules.Peek()
		return len(list) > 1 && list[1].Name == "测试词典" && len(shown) > 1 && shown[1].Name == "测试词典"
	})
	// Edit.
	clickMenu(t, tt, "字典操作:测试词典", "编辑")
	waitUntil(t, tt, 2*time.Second, "edit dict dialog", func() bool { return tt.HasText("编辑字典规则") })
	setReplaceField(t, tt, "字典显示规则", "#y@all")
	click(t, tt, "保存")
	waitUntil(t, tt, 3*time.Second, "dict edited", func() bool {
		r, _ := db.DictRule("测试词典")
		return r != nil && r.ShowRule == "#y@all" && !app.dictRules.formOpen.Peek()
	})

	// Export and copy.
	saved := make(chan []byte, 1)
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		if name != "exportDictRule.json" {
			t.Errorf("exported as %q", name)
		}
		saved <- data
		return "/tmp/" + name, nil
	}
	clickMenu(t, tt, "字典规则更多选项", "导出全部")
	savedData := <-saved
	var exported []model.DictRule
	if err := json.Unmarshal(savedData, &exported); err != nil {
		t.Fatalf("export JSON: %v (%s)", err, savedData)
	}
	if len(exported) != 4 {
		t.Fatalf("exported %d rules, want 4", len(exported))
	}
	var copied string
	app.cfg.Clipboard = func(text string) { copied = text }
	clickMenu(t, tt, "字典规则更多选项", "复制全部")
	waitUntil(t, tt, 2*time.Second, "dict copied", func() bool { return strings.Contains(copied, "测试词典") })

	// Import by text: one new rule and one update.
	clickMenu(t, tt, "字典规则更多选项", "导入")
	waitUntil(t, tt, 2*time.Second, "import dialog", func() bool { return tt.HasText("导入字典规则") })
	importText := `[{"name":"导入新","urlRule":"https://n.test/{{key}}","showRule":"body@text","enabled":true,"sortNumber":9,"future":"keep"},
		{"name":"测试词典","urlRule":"https://x.test/v2?q={{key}}","showRule":"#z@text","enabled":false,"sortNumber":8}]`
	setReplaceField(t, tt, "字典规则 JSON 或网址", importText)
	click(t, tt, "解析预览")
	waitUntil(t, tt, 3*time.Second, "import preview", func() bool {
		return strings.Contains(app.dictRules.importSummary.Peek(), "新增 1") && strings.Contains(app.dictRules.importSummary.Peek(), "更新 1")
	})
	click(t, tt, "确认导入选中的字典规则")
	waitUntil(t, tt, 3*time.Second, "imported rules", func() bool {
		n, _ := db.DictRule("导入新")
		u, _ := db.DictRule("测试词典")
		return n != nil && n.ShowRule == "body@text" && u != nil && u.URLRule == "https://x.test/v2?q={{key}}" && !u.Enabled && !app.dictRules.importOpen.Peek()
	})
	if v, ok := mustDictRule(t, db, "导入新").Extra.Get("future"); !ok || v != "keep" {
		t.Errorf("imported extra = %v, %v", v, ok)
	}

	// Import by file.
	fileJSON := `[{"name":"文件规则","urlRule":"https://file.test/{{key}}","showRule":"#f@text","enabled":true,"sortNumber":10}]`
	if err := os.WriteFile(filepath.Join(dir, "rules.json"), []byte(fileJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	clickMenu(t, tt, "字典规则更多选项", "从文件导入")
	waitUntil(t, tt, 3*time.Second, "file import preview", func() bool {
		return tt.HasText("导入字典规则") && strings.Contains(app.dictRules.importSummary.Peek(), "新增 1")
	})
	click(t, tt, "确认导入选中的字典规则")
	waitUntil(t, tt, 3*time.Second, "file rule imported", func() bool {
		r, _ := db.DictRule("文件规则")
		return r != nil && !app.dictRules.importOpen.Peek()
	})

	// Import by URL.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name":"网址规则","urlRule":"https://url.test/{{key}}","showRule":"#u@text","enabled":true,"sortNumber":11}]`)
	}))
	defer srv.Close()
	clickMenu(t, tt, "字典规则更多选项", "导入")
	waitUntil(t, tt, 2*time.Second, "import dialog again", func() bool { return tt.HasText("导入字典规则") })
	setReplaceField(t, tt, "字典规则 JSON 或网址", srv.URL+"/dict.json")
	click(t, tt, "解析预览")
	waitUntil(t, tt, 3*time.Second, "URL import preview", func() bool {
		return strings.Contains(app.dictRules.importSummary.Peek(), "新增 1") && tt.HasText("网址规则")
	})
	click(t, tt, "确认导入选中的字典规则")
	waitUntil(t, tt, 3*time.Second, "URL rule imported", func() bool {
		r, _ := db.DictRule("网址规则")
		return r != nil && !app.dictRules.importOpen.Peek()
	})

	// Delete a default rule and restore defaults.
	clickMenu(t, tt, "字典操作:海词英文", "删除")
	waitUntil(t, tt, 2*time.Second, "delete confirm", func() bool { return tt.HasText("删除字典规则") })
	click(t, tt, "确认删除字典规则")
	waitUntil(t, tt, 3*time.Second, "default deleted", func() bool {
		r, _ := db.DictRule("海词英文")
		return r == nil && !app.dictRules.deleteOpen.Peek() && !hasDictRule(app.dictRules.rules.Peek(), "海词英文")
	})
	clickMenu(t, tt, "字典规则更多选项", "恢复默认")
	waitUntil(t, tt, 3*time.Second, "defaults restored", func() bool {
		r, _ := db.DictRule("海词英文")
		return r != nil && hasDictRule(app.dictRules.rules.Peek(), "海词英文")
	})
	// Bad JSON reports an error.
	clickMenu(t, tt, "字典规则更多选项", "导入")
	waitUntil(t, tt, 2*time.Second, "import dialog bad json", func() bool { return tt.HasText("导入字典规则") })
	setReplaceField(t, tt, "字典规则 JSON 或网址", "not json")
	click(t, tt, "解析预览")
	waitUntil(t, tt, 2*time.Second, "bad JSON error", func() bool {
		return strings.Contains(app.dictRules.importErr.Peek(), "解析字典规则失败")
	})
	click(t, tt, "取消")
	click(t, tt, "返回设置")
	waitUntil(t, tt, 2*time.Second, "back in settings", func() bool { return tt.HasText("内容处理") })
	assertCleanTester(t, tt)
}

func mustDictRule(t *testing.T, db interface {
	DictRule(string) (*model.DictRule, error)
}, name string) *model.DictRule {
	t.Helper()
	r, err := db.DictRule(name)
	if err != nil || r == nil {
		t.Fatalf("dict rule %q: %+v, %v", name, r, err)
	}
	return r
}

func disableDictRules(t *testing.T, db interface {
	DictRules() ([]*model.DictRule, error)
	SaveDictRules(...*model.DictRule) error
}) {
	t.Helper()
	list, err := db.DictRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		r.Enabled = false
	}
	if len(list) > 0 {
		if err := db.SaveDictRules(list...); err != nil {
			t.Fatal(err)
		}
	}
}

func hasDictRule(list []*model.DictRule, name string) bool {
	for _, r := range list {
		if r.Name == name {
			return true
		}
	}
	return false
}
