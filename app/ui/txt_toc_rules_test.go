package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/local"
	"legado-mygo/core/model"
)

func txtRuleByName(t *testing.T, db interface {
	TxtTocRules() ([]*model.TxtTocRule, error)
}, name string) *model.TxtTocRule {
	t.Helper()
	list, err := db.TxtTocRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Name == name {
			return r
		}
	}
	return nil
}

func txtRuleByNameIn(list []*model.TxtTocRule, name string) *model.TxtTocRule {
	for _, r := range list {
		if r.Name == name {
			return r
		}
	}
	return nil
}

func hasTxtRule(list []*model.TxtTocRule, name string) bool {
	for _, r := range list {
		if r.Name == name {
			return true
		}
	}
	return false
}

func TestDefaultTxtTocRulesSeedAndManageCRUDImportExport(t *testing.T) {
	dir := t.TempDir()
	importFile := filepath.Join(dir, "txtTocRule.json")
	app, db := newTestApp(t, filepath.Join(dir, "txt.db"), func(string, []string) ([]string, error) {
		return []string{importFile}, nil
	})
	if n, err := db.TxtTocRuleCount(); err != nil || n != 26 {
		t.Fatalf("seeded count = %d, err=%v", n, err)
	}
	tt := myui.NewTester(app.View, 1000, 900)
	t.Cleanup(tt.Close)

	click(t, tt, "导航:设置")
	waitUntil(t, tt, 2*time.Second, "settings txt row", func() bool {
		return tt.HasText("本地 TXT 章节标题识别 · 26 条规则")
	})
	click(t, tt, "打开TXT目录规则管理")
	waitUntil(t, tt, 3*time.Second, "txt manage", func() bool {
		return tt.HasText("TXT 目录规则") && tt.HasText("目录(去空白)") && tt.HasText("12 启用 / 26 总计")
	})

	// New rule validation: empty name, then invalid regex, then valid save.
	click(t, tt, "新建TXT目录规则")
	waitUntil(t, tt, 2*time.Second, "new txt rule dialog", func() bool { return tt.HasText("新建TXT目录规则") })
	click(t, tt, "保存TXT目录规则")
	waitUntil(t, tt, 2*time.Second, "empty name error", func() bool { return tt.HasText("规则名称不能为空") })
	setReplaceField(t, tt, "规则名称", "测试方括号")
	setReplaceField(t, tt, "正则表达式", "(")
	click(t, tt, "保存TXT目录规则")
	waitUntil(t, tt, 2*time.Second, "bad regex error", func() bool { return tt.HasText("正则表达式无效") })
	setReplaceField(t, tt, "正则表达式", `^【.+】$`)
	setReplaceField(t, tt, "示例文本", "【第一章】")
	click(t, tt, "保存TXT目录规则")
	var customID int64
	waitUntil(t, tt, 3*time.Second, "txt rule saved", func() bool {
		r := txtRuleByName(t, db, "测试方括号")
		if r == nil {
			return false
		}
		customID = r.ID
		return r.Rule == `^【.+】$` && r.Example == "【第一章】" && r.Enable && !app.txtTocRules.formOpen.Peek() && tt.HasText("测试方括号")
	})
	// Enable switch off/on.
	shownEnabled := func(want bool) bool {
		for _, r := range app.txtTocRules.rules.Peek() {
			if r.Name == "测试方括号" {
				return r.Enable == want
			}
		}
		return false
	}
	click(t, tt, "启用TXT目录:测试方括号")
	waitUntil(t, tt, 3*time.Second, "txt rule disabled", func() bool {
		r := txtRuleByName(t, db, "测试方括号")
		return r != nil && !r.Enable && shownEnabled(false)
	})
	click(t, tt, "启用TXT目录:测试方括号")
	waitUntil(t, tt, 3*time.Second, "txt rule enabled", func() bool {
		r := txtRuleByName(t, db, "测试方括号")
		return r != nil && r.Enable && shownEnabled(true)
	})
	// Ordering: new rule starts at top (-1); move down and back up.
	clickMenu(t, tt, "TXT目录操作:测试方括号", "下移")
	waitUntil(t, tt, 3*time.Second, "txt rule moved down", func() bool {
		list, _ := db.TxtTocRules()
		uiList := app.txtTocRules.rules.Peek()
		return len(list) > 1 && list[1].ID == customID && list[0].ID == -1 &&
			len(uiList) > 1 && uiList[1].ID == customID && uiList[0].ID == -1
	})
	clickMenu(t, tt, "TXT目录操作:测试方括号", "上移")
	waitUntil(t, tt, 3*time.Second, "txt rule moved up", func() bool {
		list, _ := db.TxtTocRules()
		uiList := app.txtTocRules.rules.Peek()
		return len(list) > 0 && list[0].ID == customID && len(uiList) > 0 && uiList[0].ID == customID
	})
	// Edit.
	clickMenu(t, tt, "TXT目录操作:测试方括号", "编辑")
	waitUntil(t, tt, 2*time.Second, "edit txt rule dialog", func() bool { return tt.HasText("编辑TXT目录规则") })
	setReplaceField(t, tt, "示例文本", "【第二章】")
	click(t, tt, "保存TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "txt rule edited", func() bool {
		r := txtRuleByName(t, db, "测试方括号")
		return r != nil && r.Example == "【第二章】" && !app.txtTocRules.formOpen.Peek()
	})

	// Export and copy.
	saved := make(chan []byte, 1)
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		if name != "txtTocRule.json" {
			t.Errorf("exported as %q", name)
		}
		saved <- data
		return "/tmp/" + name, nil
	}
	clickMenu(t, tt, "TXT目录规则更多选项", "导出全部")
	select {
	case savedData := <-saved:
		var exported []model.TxtTocRule
		if err := json.Unmarshal(savedData, &exported); err != nil {
			t.Fatalf("export JSON: %v (%s)", err, savedData)
		}
		if len(exported) != 27 {
			t.Fatalf("exported %d rules, want 27", len(exported))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("export did not write a file")
	}
	var copied string
	app.cfg.Clipboard = func(text string) { copied = text }
	clickMenu(t, tt, "TXT目录规则更多选项", "复制全部")
	waitUntil(t, tt, 2*time.Second, "txt rules copied", func() bool { return strings.Contains(copied, "测试方括号") })

	// Import from pasted JSON with extra field.
	clickMenu(t, tt, "TXT目录规则更多选项", "导入")
	waitUntil(t, tt, 2*time.Second, "import dialog", func() bool { return app.txtTocRules.importOpen.Peek() })
	importText := `{"id":8801,"name":"导入TXT","rule":"^◆.+◆$","example":"◆第一章◆","serialNumber":5,"enable":true,"future":"keep"}`
	setReplaceField(t, tt, "TXT目录规则 JSON 或网址", importText)
	click(t, tt, "解析预览")
	waitUntil(t, tt, 3*time.Second, "import preview", func() bool {
		return strings.Contains(app.txtTocRules.importSummary.Peek(), "新增 1") && tt.HasText("导入TXT")
	})
	click(t, tt, "确认导入选中的TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "pasted imported", func() bool {
		r := txtRuleByName(t, db, "导入TXT")
		return r != nil && r.ID == 8801 && r.SerialNumber == 5 && !app.txtTocRules.importOpen.Peek()
	})
	if r := txtRuleByName(t, db, "导入TXT"); r == nil {
		t.Fatal("imported rule missing")
	} else if v, ok := r.Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("imported extra = %v, %v", v, ok)
	}

	// Import from file.
	if err := os.WriteFile(importFile, []byte(`[{"id":8802,"name":"文件TXT","rule":"^☆.+☆$","enable":false,"serialNumber":6}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	clickMenu(t, tt, "TXT目录规则更多选项", "从文件导入")
	waitUntil(t, tt, 3*time.Second, "file import preview", func() bool {
		return app.txtTocRules.importOpen.Peek() && !app.txtTocRules.importBusy.Peek() &&
			strings.Contains(app.txtTocRules.importSummary.Peek(), "新增 1") && tt.HasText("文件TXT")
	})
	click(t, tt, "确认导入选中的TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "file rule imported", func() bool {
		r := txtRuleByName(t, db, "文件TXT")
		return r != nil && r.ID == 8802 && !r.Enable && !app.txtTocRules.importOpen.Peek()
	})

	// Import from URL.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id":8803,"name":"网址TXT","rule":"^◇.+◇$","enable":true,"serialNumber":7}]`)
	}))
	defer srv.Close()
	clickMenu(t, tt, "TXT目录规则更多选项", "导入")
	waitUntil(t, tt, 2*time.Second, "import dialog again", func() bool {
		return app.txtTocRules.importOpen.Peek() && app.txtTocRules.importText.Peek() == ""
	})
	setReplaceField(t, tt, "TXT目录规则 JSON 或网址", srv.URL+"/txtTocRule.json")
	click(t, tt, "解析预览")
	waitUntil(t, tt, 3*time.Second, "URL import preview", func() bool {
		return !app.txtTocRules.importBusy.Peek() && strings.Contains(app.txtTocRules.importSummary.Peek(), "新增 1") && tt.HasText("网址TXT")
	})
	click(t, tt, "确认导入选中的TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "URL rule imported", func() bool {
		return txtRuleByName(t, db, "网址TXT") != nil && !app.txtTocRules.importOpen.Peek()
	})

	// Bad JSON reports a Chinese error.
	clickMenu(t, tt, "TXT目录规则更多选项", "导入")
	waitUntil(t, tt, 2*time.Second, "bad json dialog", func() bool {
		return app.txtTocRules.importOpen.Peek() && app.txtTocRules.importText.Peek() == ""
	})
	setReplaceField(t, tt, "TXT目录规则 JSON 或网址", "not json")
	click(t, tt, "解析预览")
	waitUntil(t, tt, 2*time.Second, "bad JSON error", func() bool {
		return strings.Contains(app.txtTocRules.importErr.Peek(), "解析TXT目录规则失败")
	})
	click(t, tt, "取消")

	// Delete custom rule, delete one default, restore defaults keeps custom rules.
	clickMenu(t, tt, "TXT目录操作:测试方括号", "删除")
	waitUntil(t, tt, 2*time.Second, "delete confirm", func() bool { return tt.HasText("删除TXT目录规则") })
	click(t, tt, "确认删除TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "custom deleted", func() bool {
		return txtRuleByName(t, db, "测试方括号") == nil && !hasTxtRule(app.txtTocRules.rules.Peek(), "测试方括号")
	})
	clickMenu(t, tt, "TXT目录操作:目录", "删除")
	waitUntil(t, tt, 2*time.Second, "delete default confirm", func() bool { return tt.HasText("删除TXT目录规则") })
	click(t, tt, "确认删除TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "default deleted", func() bool {
		return txtRuleByName(t, db, "目录") == nil && !app.txtTocRules.deleteOpen.Peek() &&
			!hasTxtRule(app.txtTocRules.rules.Peek(), "目录")
	})
	clickMenu(t, tt, "TXT目录规则更多选项", "恢复默认")
	waitUntil(t, tt, 3*time.Second, "defaults restored", func() bool {
		restored := txtRuleByName(t, db, "目录")
		return restored != nil && restored.ID == -2 && txtRuleByName(t, db, "导入TXT") != nil &&
			txtRuleByName(t, db, "文件TXT") != nil && txtRuleByName(t, db, "网址TXT") != nil &&
			txtRuleByNameIn(app.txtTocRules.rules.Peek(), "目录") != nil
	})

	// Phone layout remains usable.
	tt.Resize(360, 740)
	settle(tt)
	if !tt.HasText("TXT 目录规则") {
		t.Fatalf("phone manage view lost heading: %q", tt.Texts())
	}
	if err := tt.Click("返回设置"); err != nil {
		t.Fatalf("phone back: %v", err)
	}
	settle(tt)
	if app.txtTocRules.manageOpen.Peek() || !tt.HasText("内容处理") {
		t.Fatal("did not return to settings on phone layout")
	}
	assertCleanTester(t, tt)
}

func TestLocalTXTTocRuleSelectorSplitLongAndProgress(t *testing.T) {
	dir := t.TempDir()
	txtFile := filepath.Join(dir, "方括弧长卷.txt")
	line := "这一行是用于验证长章节分割与目录规则切换的普通正文内容。\n"
	var sb strings.Builder
	sb.WriteString("这是开场前言，没有任何章节标题标记。\n")
	sb.WriteString("【甲】\n甲章正文。\n")
	sb.WriteString("【乙】\n")
	for range 2300 {
		sb.WriteString(line)
	}
	sb.WriteString("【丙】\n丙章正文。\n")
	if err := os.WriteFile(txtFile, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "reader.db"), func(string, []string) ([]string, error) {
		return []string{txtFile}, nil
	})
	tt := myui.NewTester(app.View, 1040, 740)
	t.Cleanup(tt.Close)

	// Import the TXT with no matching default rule: TocURL stays empty and
	// chapters fall back to size chunks.
	if err := tt.Click("导入本地"); err != nil {
		t.Fatal(err)
	}
	// Rule detection takes over a second with the race detector on.
	waitUntil(t, tt, 20*time.Second, "local txt imported", func() bool { return tt.HasText("方括弧长卷") })
	books, _ := db.Books()
	if len(books) != 1 {
		t.Fatalf("books = %+v", books)
	}
	bookURL := books[0].URL
	if books[0].TocURL != "" {
		t.Fatalf("import auto-detected %q, expected empty", books[0].TocURL)
	}
	initialChs, _ := db.Chapters(bookURL)
	if len(initialChs) < 2 {
		t.Fatalf("fallback chapters = %d", len(initialChs))
	}

	// Add a custom rule and a never-matching rule through the management UI.
	click(t, tt, "导航:设置")
	click(t, tt, "打开TXT目录规则管理")
	waitUntil(t, tt, 3*time.Second, "manage open", func() bool { return tt.HasText("TXT 目录规则") })
	addTxtRule := func(name, pattern string) {
		click(t, tt, "新建TXT目录规则")
		waitUntil(t, tt, 2*time.Second, "editor", func() bool { return tt.HasText("新建TXT目录规则") })
		setReplaceField(t, tt, "规则名称", name)
		setReplaceField(t, tt, "正则表达式", pattern)
		click(t, tt, "保存TXT目录规则")
		waitUntil(t, tt, 3*time.Second, "rule saved", func() bool {
			return txtRuleByName(t, db, name) != nil && !app.txtTocRules.formOpen.Peek()
		})
	}
	addTxtRule("方括弧规则", `^【.+】$`)
	addTxtRule("永不匹配", `^永远不会出现的标题$`)
	click(t, tt, "返回设置")

	// Open the shelf book at the last fallback chunk to exercise clamping.
	if err := db.SaveProgress(bookURL, len(initialChs)-1, 0, initialChs[len(initialChs)-1].Title); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	click(t, tt, "导航:书架")
	waitUntil(t, tt, 2*time.Second, "shelf visible", func() bool { return tt.HasText("打开书籍:方括弧长卷") })
	click(t, tt, "打开书籍:方括弧长卷")
	waitUntil(t, tt, 4*time.Second, "reader opened", func() bool {
		return app.reader.open && !app.reader.loading.Peek() && app.reader.chapterIdx.Peek() == len(initialChs)-1
	})
	openTxtMenu := func() {
		t.Helper()
		if _, ok := tt.Find("选择目录规则"); !ok {
			if err := tt.Click("TXT目录选项"); err != nil {
				t.Fatalf("open TXT TOC options: %v", err)
			}
		}
		waitUntil(t, tt, 2*time.Second, "TXT TOC options", func() bool {
			return tt.HasText("选择目录规则") && tt.HasText("切换长章分割")
		})
	}
	// Open the reader TOC from the menu.
	tt.ClickAt(myui.Point{X: 520, Y: 370})
	settle(tt)
	click(t, tt, "目录")
	waitUntil(t, tt, 3*time.Second, "txt toc controls", func() bool {
		return app.reader.showTOC.Peek() && tt.HasText("当前：默认分章规则（按字数）")
	})
	openTxtMenu()

	// Choose the custom rule.
	click(t, tt, "选择目录规则")
	waitUntil(t, tt, 2*time.Second, "picker open", func() bool {
		return tt.HasText("默认分章规则（按字数）") && tt.HasText("方括弧规则") && tt.HasText("永不匹配")
	})
	click(t, tt, "选择目录规则:方括弧规则")
	waitUntil(t, tt, 5*time.Second, "custom rule applied", func() bool {
		b, err := db.Book(bookURL)
		if err != nil || b == nil || b.TocURL != `^【.+】$` || b.TotalChapterNum == 0 {
			return false
		}
		chs, _ := db.Chapters(bookURL)
		if len(chs) == 0 || chs[0].Title != "前言" {
			return false
		}
		foundSplit := false
		for _, ch := range chs {
			if ch.Title == "【乙】(1)" {
				foundSplit = true
			}
		}
		return foundSplit && app.reader.book.Peek().TocURL == `^【.+】$` && len(app.reader.chapters.Peek()) == len(chs) && tt.HasText("当前：方括弧规则")
	})
	// Turn long-chapter splitting off: 【乙】 becomes one chapter and progress clamps.
	openTxtMenu()
	click(t, tt, "切换长章分割")
	waitUntil(t, tt, 5*time.Second, "split long off applied", func() bool {
		b, err := db.Book(bookURL)
		if err != nil || b == nil || b.SplitLongChapter() || b.TotalChapterNum != 4 {
			return false
		}
		chs, _ := db.Chapters(bookURL)
		if len(chs) != 4 || chs[0].Title != "前言" || chs[1].Title != "【甲】" || chs[2].Title != "【乙】" || chs[3].Title != "【丙】" {
			return false
		}
		rs := app.reader
		return rs.chapterIdx.Peek() == 3 && b.DurChapterIndex == 3 && b.DurChapterPos == 0 &&
			b.DurChapterTitle == "【丙】" && rs.book.Peek().SplitLongChapter() == false &&
			tt.HasText("共 4 章") && tt.HasText("章节:【乙】")
	})

	// Choosing a rule with no matches reports an error without crashing and
	// keeps the TOC open so the user can fix the rule.
	openTxtMenu()
	click(t, tt, "选择目录规则")
	waitUntil(t, tt, 2*time.Second, "picker open again", func() bool { return tt.HasText("永不匹配") })
	click(t, tt, "选择目录规则:永不匹配")
	waitUntil(t, tt, 5*time.Second, "zero chapter state", func() bool {
		b, _ := db.Book(bookURL)
		chs, _ := db.Chapters(bookURL)
		return b != nil && b.TocURL == `^永远不会出现的标题$` && b.TotalChapterNum == 0 && len(chs) == 0 &&
			app.reader.errMsg.Peek() != "" && app.reader.showTOC.Peek()
	})
	// Recover by choosing the default size-chunk rule.
	openTxtMenu()
	click(t, tt, "选择目录规则")
	waitUntil(t, tt, 2*time.Second, "picker for default", func() bool { return tt.HasText("默认分章规则（按字数）") })
	click(t, tt, "选择目录规则:默认分章规则（按字数）")
	waitUntil(t, tt, 5*time.Second, "default rule restored", func() bool {
		b, _ := db.Book(bookURL)
		chs, _ := db.Chapters(bookURL)
		return b != nil && b.TocURL == "" && len(chs) >= 2 && b.TotalChapterNum == len(chs) &&
			app.reader.book.Peek().TocURL == "" && app.reader.errMsg.Peek() == "" &&
			len(app.reader.chapters.Peek()) == len(chs) && strings.HasPrefix(chs[0].Title, "第1章")
	})
	// Close TOC: the reader shows the first default chunk content.
	click(t, tt, "关闭目录")
	waitUntil(t, tt, 4*time.Second, "reader content restored", func() bool {
		return !app.reader.showTOC.Peek() && !tt.HasText("关闭目录") && !app.reader.loading.Peek() &&
			strings.Contains(app.reader.chapterBody.Peek(), "开场前言")
	})
	settle(tt)

	// Quick link from the picker opens the management screen.
	if !app.reader.showMenu.Peek() {
		tt.ClickAt(myui.Point{X: 520, Y: 370})
		settle(tt)
	}
	click(t, tt, "目录")
	waitUntil(t, tt, 2*time.Second, "toc reopened", func() bool { return app.reader.showTOC.Peek() })
	openTxtMenu()
	click(t, tt, "选择目录规则")
	waitUntil(t, tt, 2*time.Second, "picker for manage", func() bool { return tt.HasText("管理TXT目录规则") })
	click(t, tt, "管理TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "manage from toc", func() bool {
		return app.txtTocRules.manageOpen.Peek() && !app.reader.open && tt.HasText("TXT 目录规则") && tt.HasText("方括弧规则")
	})
	assertCleanTester(t, tt)
}

func TestLocalTXTDetailTocRuleSelector(t *testing.T) {
	dir := t.TempDir()
	txtFile := filepath.Join(dir, "详情测试.txt")
	sample := "简介\n【一】\n内容一\n【二】\n内容二\n"
	if err := os.WriteFile(txtFile, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "detail.db"), nil)
	if err := db.SaveTxtTocRule(&model.TxtTocRule{ID: 9901, Name: "详情方括弧", Rule: `^【.+】$`, Enable: true}); err != nil {
		t.Fatal(err)
	}
	app.reloadTxtTocRules()
	book, chs, err := local.ImportToStore(db, txtFile)
	if err != nil {
		t.Fatal(err)
	}
	// ImportToStore should auto-detect the custom rule.
	if book.TocURL != `^【.+】$` || len(chs) != 3 {
		t.Fatalf("imported book = %+v, chapters=%d", book, len(chs))
	}
	// Force the default size split first so the detail TOC switch has work to do.
	book.TocURL = ""
	if _, err := local.ReparseTXTChapters(db, book); err != nil {
		t.Fatal(err)
	}
	app.openDetail(book, true)
	tt := myui.NewTester(app.View, 1000, 800)
	t.Cleanup(tt.Close)
	waitUntil(t, tt, 3*time.Second, "detail loaded", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() && tt.HasText("详情测试")
	})
	click(t, tt, "查看完整目录 (1 章)")
	waitUntil(t, tt, 2*time.Second, "detail toc", func() bool {
		return app.detailShowTOC.Peek() && tt.HasText("当前：默认分章规则（按字数）")
	})
	if err := tt.Click("TXT目录选项"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 2*time.Second, "detail TXT options", func() bool {
		return tt.HasText("选择目录规则") && tt.HasText("切换长章分割")
	})
	click(t, tt, "选择目录规则")
	waitUntil(t, tt, 2*time.Second, "detail picker", func() bool { return tt.HasText("选择目录规则:详情方括弧") })
	click(t, tt, "选择目录规则:详情方括弧")
	waitUntil(t, tt, 5*time.Second, "detail rule applied", func() bool {
		b, _ := db.Book(book.URL)
		chs, _ := db.Chapters(book.URL)
		return b != nil && b.TocURL == `^【.+】$` && len(chs) == 3 && len(app.detailChapters.Peek()) == 3 &&
			tt.HasText("共 3 章") && tt.HasText("当前：详情方括弧")
	})
	// Toggle split long from the detail TOC too.
	if err := tt.Click("TXT目录选项"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 2*time.Second, "detail TXT options again", func() bool { return tt.HasText("切换长章分割") })
	click(t, tt, "切换长章分割")
	waitUntil(t, tt, 5*time.Second, "detail split flag saved", func() bool {
		b, _ := db.Book(book.URL)
		return b != nil && !b.SplitLongChapter() && !app.detailBook.Peek().SplitLongChapter()
	})
	assertCleanTester(t, tt)
}
