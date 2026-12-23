package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

func newCheckLogicServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var infoHits int32
	longText := strings.Repeat("夜色深沉，灯火未眠。", 20)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		path := r.URL.Path
		switch {
		case path == "/slow/search":
			time.Sleep(350 * time.Millisecond)
			fmt.Fprint(w, `<div class="item"><a class="title" href="/good/book">江南夜雨录</a></div>`)
		case path == "/http500/search":
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.HasSuffix(path, "/search"):
			q := r.URL.Query().Get("q")
			if strings.Contains(q, "江南") {
				fmt.Fprint(w, `<div class="item"><a class="title" href="`+strings.TrimSuffix(path, "/search")+`/book">江南夜雨录</a></div>`)
			} else {
				fmt.Fprint(w, `<html><body></body></html>`)
			}
		case strings.HasSuffix(path, "/book"):
			atomic.AddInt32(&infoHits, 1)
			prefix := strings.TrimSuffix(path, "/book")
			toc := prefix + "/toc"
			if strings.HasPrefix(path, "/nochap") {
				toc = "/nochap/toc"
			}
			fmt.Fprintf(w, `<h1 id="name">江南夜雨录</h1><a id="toc" href="%s">目录</a>`, toc)
		case path == "/good/toc":
			fmt.Fprint(w, `<ul id="chapters"><li><a href="/good/ch/1">第一章</a></li><li><a href="/good/ch/2">第二章</a></li></ul>`)
		case path == "/nochap/toc":
			fmt.Fprint(w, `<ul id="chapters"></ul>`)
		case strings.HasSuffix(path, "/toc"):
			prefix := strings.TrimSuffix(path, "/toc")
			fmt.Fprintf(w, `<ul id="chapters"><li><a href="%s/ch/1">第一章</a></li><li><a href="%s/ch/2">第二章</a></li></ul>`, prefix, prefix)
		case path == "/nocontent/ch/1" || path == "/nocontent/ch/2":
			fmt.Fprint(w, `<div id="content"></div>`)
		case strings.Contains(path, "/ch/"):
			fmt.Fprintf(w, `<div id="content">%s</div>`, longText)
		case path == "/explore":
			fmt.Fprint(w, `<div class="item"><a class="title" href="/good/book">江南夜雨录</a></div>`)
		case path == "/emptyexplore":
			fmt.Fprint(w, `<html><body></body></html>`)
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &infoHits
}

func checkLogicEnv(t *testing.T) (*store.Store, *source.Engine) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	return db, eng
}

func baseCheckSource(base, prefix string) *model.BookSource {
	return &model.BookSource{
		Name:           "测试源",
		URL:            base + "/src-" + prefix,
		Enabled:        true,
		EnabledExplore: true,
		EnabledCookies: true,
		Group:          "我的分组",
		Comment:        "用户备注第一段\n\n第二段",
		SearchURL:      base + "/" + prefix + "/search?q={{key}}",
		Search: &model.ListRule{
			BookList: ".item",
			Name:     ".title@text",
			BookURL:  ".title@href",
		},
		Info: &model.InfoRule{
			Name:   "#name@text",
			TocURL: "#toc@href",
		},
		Toc: &model.TocRule{
			ChapterList: "#chapters li a",
			ChapterName: "text",
			ChapterURL:  "href",
		},
		Content: &model.ContentRule{Content: "#content@html"},
	}
}

func TestCheckSourceOnceGroupsCommentsAndSilentContext(t *testing.T) {
	srv, infoHits := newCheckLogicServer(t)
	db, eng := checkLogicEnv(t)
	cfg := defaultSourceCheckConfig()
	cfg.Keyword = "江南"
	cfg.TimeoutMS = 5000

	// 1. Healthy source: invalid groups and old error comments cleared; user data kept.
	src := baseCheckSource(srv.URL, "good")
	src.Group = "我的分组,搜索失效,校验超时"
	src.Comment = "// Error: 上次的错误\n\n用户备注第一段\n\n第二段"
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	out := checkSourceOnce(context.Background(), eng, src, cfg)
	if out.invalid {
		t.Fatalf("healthy source reported invalid: %+v", out)
	}
	if strings.Contains(out.group, "失效") || strings.Contains(out.group, "校验超时") || !strings.Contains(out.group, "我的分组") {
		t.Fatalf("unexpected groups: %q", out.group)
	}
	if out.comment != "用户备注第一段\n\n第二段" {
		t.Fatalf("user comment not preserved cleanly: %q", out.comment)
	}
	if out.respondMS < 0 || out.respondMS >= cfg.TimeoutMS {
		t.Fatalf("unexpected respond time: %d", out.respondMS)
	}

	// 2. Blank search URL adds 搜索链接规则为空, which is NOT an invalid group.
	s2 := baseCheckSource(srv.URL, "good")
	s2.SearchURL = ""
	o2 := checkSourceOnce(context.Background(), eng, s2, cfg)
	if o2.invalid || !strings.Contains(o2.group, "搜索链接规则为空") {
		t.Fatalf("blank search URL outcome: %+v", o2)
	}

	// 3. Empty search results -> 搜索失效 (invalid group) and error comment.
	cfgShort := cfg
	cfgShort.TimeoutMS = 300
	o3 := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "good"), func() sourceCheckConfig { c := cfgShort; c.Keyword = "完全无关词"; return c }())
	if !o3.invalid || !strings.Contains(o3.group, "搜索失效") || strings.Contains(o3.group, "网站失效") {
		t.Fatalf("empty search results outcome: %+v", o3)
	}
	if !strings.Contains(o3.comment, "// Error: ") || !strings.Contains(o3.comment, "用户备注第一段") {
		t.Fatalf("error comment missing user text: %q", o3.comment)
	}
	if o3.respondMS < cfgShort.TimeoutMS {
		t.Fatalf("error respond time should include timeout: %d", o3.respondMS)
	}

	// 4. Empty TOC -> 搜索目录失效; disabled category skips TOC entirely.
	before := atomic.LoadInt32(infoHits)
	o4 := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "nochap"), cfg)
	if !o4.invalid || !strings.Contains(o4.group, "搜索目录失效") || strings.Contains(o4.group, "网站失效") {
		t.Fatalf("nochap outcome: %+v", o4)
	}
	cfgCatOff := cfg
	cfgCatOff.Category = false
	cfgCatOff.Content = false
	o4b := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "nochap"), cfgCatOff)
	if o4b.invalid || strings.Contains(o4b.group, "目录失效") {
		t.Fatalf("disabled category should skip TOC: %+v", o4b)
	}

	// 5. Empty content -> 搜索正文失效.
	o5 := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "nocontent"), cfg)
	if !o5.invalid || !strings.Contains(o5.group, "搜索正文失效") || strings.Contains(o5.group, "网站失效") {
		t.Fatalf("nocontent outcome: %+v", o5)
	}

	// 6. Info disabled -> neither book info nor TOC nor content is requested.
	cfgInfoOff := cfg
	cfgInfoOff.Info = false
	before = atomic.LoadInt32(infoHits)
	o6 := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "good"), cfgInfoOff)
	if o6.invalid || atomic.LoadInt32(infoHits) != before {
		t.Fatalf("info disabled should not fetch book info: %+v hits %d->%d", o6, before, atomic.LoadInt32(infoHits))
	}

	// 7. Discovery empty -> 发现失效; blank explore kinds URL -> 发现规则为空.
	o7src := baseCheckSource(srv.URL, "good")
	o7src.ExploreURL = "发现::" + srv.URL + "/emptyexplore"
	o7src.Explore = o7src.Search
	cfgDisc := cfg
	cfgDisc.Search = false
	cfgDisc.Discovery = true
	o7 := checkSourceOnce(context.Background(), eng, o7src, cfgDisc)
	if !o7.invalid || !strings.Contains(o7.group, "发现失效") {
		t.Fatalf("discovery empty outcome: %+v", o7)
	}

	// 8. HTTP failure -> 网站失效.
	o8 := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "http500"), cfg)
	if !o8.invalid || !strings.Contains(o8.group, "网站失效") {
		t.Fatalf("http500 outcome: %+v", o8)
	}

	// 9. Timeout -> 校验超时 (not 网站失效).
	cfgTO := cfg
	cfgTO.TimeoutMS = 60
	o9 := checkSourceOnce(context.Background(), eng, baseCheckSource(srv.URL, "slow"), cfgTO)
	if !o9.invalid || !strings.Contains(o9.group, "校验超时") || strings.Contains(o9.group, "网站失效") {
		t.Fatalf("slow source outcome: %+v", o9)
	}

	// 10. JS error in rule -> js失效.
	jsSrc := baseCheckSource(srv.URL, "good")
	jsSrc.Search.BookList = "@js:throw('boom')"
	o10 := checkSourceOnce(context.Background(), eng, jsSrc, cfg)
	if !o10.invalid || !strings.Contains(o10.group, "js失效") || strings.Contains(o10.group, "网站失效") {
		t.Fatalf("js error outcome: %+v", o10)
	}

	// 11. Parent context cancelled -> cancelled outcome, nothing to store.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	o11 := checkSourceOnce(cctx, eng, baseCheckSource(srv.URL, "good"), cfg)
	if !o11.cancelled {
		t.Fatalf("cancelled context must mark outcome cancelled: %+v", o11)
	}
}

func TestSourceCheckConfigNormalizationAndPersistence(t *testing.T) {
	db, _ := checkLogicEnv(t)
	c := sourceCheckConfig{Keyword: " ", TimeoutMS: -5, Search: false, Discovery: false, Info: false, Category: true, Content: true}.normalized()
	if c.Keyword != "我的" || c.TimeoutMS != 180000 || !c.Search || c.Category || c.Content {
		t.Fatalf("unexpected normalized config: %+v", c)
	}
	if err := db.SetSetting(sourceCheckPrefsKey, `{"keyword":"测试词","timeoutMs":45000,"search":true,"discovery":false,"info":true,"category":false,"content":true}`); err != nil {
		t.Fatal(err)
	}
	st := newSourceCheckState(db)
	if st.prefs.Keyword != "测试词" || st.prefs.TimeoutMS != 45000 || st.prefs.Content {
		t.Fatalf("persisted prefs not loaded/normalized: %+v", st.prefs)
	}
	_ = model.SourceText
}
