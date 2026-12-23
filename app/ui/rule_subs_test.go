package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func TestRuleSubManageCRUDOrderOpenPreviewAndRSS(t *testing.T) {
	sourcesJSON := `[{"bookSourceName":"订阅书源一号","bookSourceUrl":"https://sub-one.test","searchUrl":"https://sub-one.test/s?q={{key}}","ruleSearch":{"bookList":"div.item"}}]`
	replaceJSON := `[{"id":901,"name":"订阅替换规则","pattern":"foo","replacement":"bar","isRegex":true}]`

	var srcHits, rssHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/sources.json", func(w http.ResponseWriter, r *http.Request) {
		srcHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, sourcesJSON)
	})
	mux.HandleFunc("/replace.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, replaceJSON)
	})
	mux.HandleFunc("/rss.json", func(w http.ResponseWriter, r *http.Request) {
		rssHits.Add(1)
		fmt.Fprint(w, `[]`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "sub.db"), nil)
	tt := myui.NewTester(app.View, 1100, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Seed an RSS subscription directly (kept as data).
	rss := model.NewRuleSub()
	rss.Name, rss.URL, rss.Type, rss.CustomOrder = "RSS源订阅", srv.URL+"/rss.json", model.RuleSubTypeRSS, 1
	if err := db.SaveRuleSub(rss); err != nil {
		t.Fatal(err)
	}
	app.reloadRuleSubs()

	click(t, tt, "导航:设置")
	waitUntil(t, tt, 2*time.Second, "rule sub settings row", func() bool {
		return tt.HasText(localesRuleSubSummary(1))
	})
	click(t, tt, "管理规则订阅")
	waitUntil(t, tt, 2*time.Second, "rule sub manage screen", func() bool {
		return tt.HasText("规则订阅") && tt.HasText("RSS源订阅")
	})

	// RSS open says unsupported and never fetches.
	click(t, tt, "打开订阅 RSS源订阅")
	waitUntil(t, tt, 2*time.Second, "RSS unsupported notice", func() bool {
		return tt.HasText("RSS 订阅源类型当前版本不支持导入，条目数据已保留")
	})
	if rssHits.Load() != 0 {
		t.Fatalf("RSS subscription was fetched %d times", rssHits.Load())
	}
	if len(app.sources.Peek()) != 0 {
		t.Fatal("unexpected sources on shelf app state")
	}

	// Add a book-source subscription via the form.
	click(t, tt, "添加订阅")
	waitUntil(t, tt, 2*time.Second, "new sub dialog", func() bool { return tt.HasText("新建规则订阅") })
	setReplaceField(t, tt, "订阅名称", "书源订阅A")
	setReplaceField(t, tt, "订阅地址", srv.URL+"/sources.json")
	click(t, tt, "保存规则订阅")
	var subA *model.RuleSub
	waitUntil(t, tt, 3*time.Second, "sub A saved", func() bool {
		subA = findSubByName(t, db, "书源订阅A")
		return subA != nil && subA.Type == model.RuleSubTypeBookSource && subA.CustomOrder == 2
	})

	// Duplicate URL is rejected.
	click(t, tt, "添加订阅")
	waitUntil(t, tt, 2*time.Second, "dup dialog", func() bool { return tt.HasText("新建规则订阅") })
	setReplaceField(t, tt, "订阅名称", "重复地址")
	setReplaceField(t, tt, "订阅地址", srv.URL+"/sources.json")
	click(t, tt, "保存规则订阅")
	waitUntil(t, tt, 2*time.Second, "duplicate url error", func() bool {
		return tt.HasText("这个地址已经在订阅中（书源订阅A）")
	})
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "dialog closed", func() bool { return !app.ruleSubs.formOpen.Peek() })

	// Add a replace-rule subscription.
	click(t, tt, "添加订阅")
	waitUntil(t, tt, 2*time.Second, "new replace sub dialog", func() bool { return tt.HasText("新建规则订阅") })
	click(t, tt, "替换规则")
	setReplaceField(t, tt, "订阅名称", "替换订阅B")
	setReplaceField(t, tt, "订阅地址", srv.URL+"/replace.json")
	click(t, tt, "保存规则订阅")
	waitUntil(t, tt, 3*time.Second, "replace sub saved", func() bool {
		r := findSubByName(t, db, "替换订阅B")
		return r != nil && r.Type == model.RuleSubTypeReplaceRule && r.CustomOrder == 3
	})

	// Move B to the top via row menu.
	clickMenu(t, tt, "订阅操作 替换订阅B", "置顶")
	waitUntil(t, tt, 3*time.Second, "B moved to top", func() bool {
		r := findSubByName(t, db, "替换订阅B")
		return r != nil && r.CustomOrder == 1 && app.ruleSubs.rules.Peek()[0].Name == "替换订阅B"
	})

	// Opening a book-source subscription fetches and shows preview without saving yet.
	click(t, tt, "打开订阅 书源订阅A")
	waitUntil(t, tt, 4*time.Second, "source preview items", func() bool {
		return len(app.sourceImport.items.Peek()) > 0 && tt.HasText("订阅书源一号")
	})
	if srcHits.Load() != 1 {
		t.Fatalf("expected 1 fetch before preview, got %d", srcHits.Load())
	}
	if src, _ := db.Sources(); len(src) != 0 {
		t.Fatal("subscription imported sources before confirmation")
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 3*time.Second, "subscription source imported", func() bool {
		src, _ := db.Sources()
		return len(src) == 1 && src[0].Name == "订阅书源一号" && !app.sourceImport.open.Peek()
	})

	// Opening a replace-rule subscription shows its preview and imports only on confirm.
	click(t, tt, "打开订阅 替换订阅B")
	waitUntil(t, tt, 4*time.Second, "replace preview items", func() bool {
		return app.replace.importOpen.Peek() && tt.HasText("订阅替换规则")
	})
	if list, _ := db.ReplaceRules(); len(list) != 0 {
		t.Fatal("replace rules imported before confirmation")
	}
	click(t, tt, "确认导入选中的替换规则")
	waitUntil(t, tt, 3*time.Second, "replace rule imported", func() bool {
		list, _ := db.ReplaceRules()
		return len(list) == 1 && list[0].Name == "订阅替换规则"
	})

	// legado:// subscription URL unwraps and fetches src.
	linkSub := model.NewRuleSub()
	linkSub.Name, linkSub.Type = "链接书源订阅", model.RuleSubTypeBookSource
	linkSub.URL = "legado://import/bookSource?src=" + url.QueryEscape(srv.URL+"/sources.json")
	if err := db.SaveRuleSub(linkSub); err != nil {
		t.Fatal(err)
	}
	app.reloadRuleSubs()
	tt.Frame()
	click(t, tt, "打开订阅 链接书源订阅")
	waitUntil(t, tt, 4*time.Second, "legado link subscription preview", func() bool {
		return len(app.sourceImport.items.Peek()) > 0 && tt.HasText("订阅书源一号")
	})
	app.closeSourceImport()
	tt.Frame()

	// Delete via row menu.
	clickMenu(t, tt, "订阅操作 书源订阅A", "删除")
	waitUntil(t, tt, 2*time.Second, "delete confirm", func() bool { return app.ruleSubs.deleteOpen.Peek() })
	click(t, tt, "确认删除订阅")
	waitUntil(t, tt, 3*time.Second, "sub A deleted", func() bool {
		return findSubByName(t, db, "书源订阅A") == nil
	})

	// RSS row survives reload and reorder.
	if r := findSubByName(t, db, "RSS源订阅"); r == nil || r.Type != model.RuleSubTypeRSS {
		t.Fatal("RSS subscription lost")
	}
	assertCleanTester(t, tt)
}

func findSubByName(t *testing.T, db interface {
	RuleSubs() ([]*model.RuleSub, error)
}, name string) *model.RuleSub {
	t.Helper()
	list, err := db.RuleSubs()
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

func localesRuleSubSummary(n int) string {
	return fmt.Sprintf("共 %d 个订阅", n)
}
