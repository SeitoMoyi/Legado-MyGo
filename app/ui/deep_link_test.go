package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func TestParseExternalURLMatchesAndroidPaths(t *testing.T) {
	cases := []struct {
		raw  string
		kind string
		src  string
	}{
		{"legado://import/bookSource?src=https%3A%2F%2Fa.test%2Fs.json", importKindBookSource, "https://a.test/s.json"},
		{"yuedu://import/replaceRule?src=https://a.test/r.json", importKindReplaceRule, "https://a.test/r.json"},
		{"legado://import/dictRule?src=https://a.test/d.json", importKindDictRule, "https://a.test/d.json"},
		{"legado://import/textTocRule?src=https://a.test/t.json", importKindTextTocRule, "https://a.test/t.json"},
		{"legado://import/addToBookshelf?src=" + url.QueryEscape("https://a.test/book/1"), extLinkKindAddShelf, "https://a.test/book/1"},
		{"legado://booksource/importonline?src=https://a.test/x", importKindBookSource, "https://a.test/x"},
		{"legado://replace/importonline?src=https://a.test/x", importKindReplaceRule, "https://a.test/x"},
		{"legado://BookSource/importonline?src=https://a.test/x", extLinkKindAuto, "https://a.test/x"},
		{"legado://dict/importonline?src=https://a.test/x", extLinkKindAuto, "https://a.test/x"},
		{"yuedu://bookSource?src=https://a.test/bs.json", extLinkKindAuto, "https://a.test/bs.json"},
		{"legado://import/bookSource?src=https://a.test/x#requestWithoutUA", importKindBookSource, "https://a.test/x" + importNoUASuffix},
	}
	for _, tc := range cases {
		act := parseExternalURL(tc.raw)
		if act.Kind != tc.kind || act.Src != tc.src {
			t.Errorf("parseExternalURL(%q) = kind %q src %q, want %q %q", tc.raw, act.Kind, act.Src, tc.kind, tc.src)
		}
	}

	for _, path := range []string{"/rssSource", "/httpTTS", "/theme", "/readConfig"} {
		act := parseExternalURL("legado://import" + path + "?src=https://a.test/u")
		if act.Kind != extLinkKindUnsup || act.UnsupportedName == "" {
			t.Errorf("path %s: expected unsupported with name, got %+v", path, act)
		}
	}
	if act := parseExternalURL("legado://import/bookSource"); act.Kind != extLinkKindError || act.ErrMsg == "" {
		t.Errorf("missing src should produce error, got %+v", act)
	}
	if act := parseExternalURL("https://evil.test/import/bookSource"); act.Kind != extLinkKindError {
		t.Errorf("non legado scheme should produce error, got %+v", act)
	}
}

func TestDetectImportJSONKindPriority(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{`[{"name":"x","rule":"r","pattern":"p","bookSourceUrl":"u"}]`, importKindBookSource},
		{`[{"pattern":"p","showRule":"s","sourceUrl":"rss"}]`, "rssSource"},
		{`[{"pattern":"p","showRule":"s"}]`, importKindReplaceRule},
		{`{"themeName":"t","showRule":"s"}`, "theme"},
		{`{"showRule":"s","name":"n","rule":"r"}`, importKindDictRule},
		{`{"name":"n","rule":"r"}`, importKindTextTocRule},
		{`{"name":"n","url":"u"}`, "httpTTS"},
	}
	for _, tc := range cases {
		got, err := detectImportJSONKind(tc.body)
		if err != nil || got != tc.want {
			t.Errorf("detectImportJSONKind(%s) = %q, %v; want %q", tc.body, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "[]", "{broken", `{"foo":1}`, `123`} {
		if _, err := detectImportJSONKind(bad); err == nil {
			t.Errorf("detectImportJSONKind(%q) expected error", bad)
		}
	}
}

func TestMatchBookURLSourcesOrder(t *testing.T) {
	dir := t.TempDir()
	_, db := newTestApp(t, filepath.Join(dir, "match.db"), nil)
	sources := []*model.BookSource{
		{URL: "https://regex-only.test", Name: "正则源", Enabled: true, BookURLPattern: `https://other\.test/book/\d+`},
		{URL: "https://other.test", Name: "同源地址源", Enabled: true},
		{URL: "https://disabled.test", Name: "停用源", Enabled: false},
	}
	for _, s := range sources {
		if err := db.SaveSources(s); err != nil {
			t.Fatal(err)
		}
	}
	got := matchBookURLSources(db, `https://other.test/book/9,{"origin":"https://regex-only.test"}`)
	if len(got) != 2 || got[0].URL != "https://regex-only.test" || got[1].URL != "https://other.test" {
		t.Fatalf("match order = %+v", sourceURLs(got))
	}
	if base := bookBaseURL("https://example.test:8443/book/1"); base != "https://example.test:8443" {
		t.Fatalf("bookBaseURL = %q", base)
	}
	if base := bookBaseURL("ftp://example.test/book/1"); base != "" {
		t.Fatalf("non-http base = %q", base)
	}
}

func sourceURLs(list []*model.BookSource) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.URL)
	}
	return out
}

func TestExternalLinksConfirmBeforeFetchAndImport(t *testing.T) {
	dir := t.TempDir()
	var bsHits, autoHits, zipHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/bs.json", func(w http.ResponseWriter, _ *http.Request) {
		bsHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"bookSourceName":"链接书源一号","bookSourceUrl":"https://link-one.test","searchUrl":"https://link-one.test/s?q={{key}}"},{"bookSourceName":"链接书源二号","bookSourceUrl":"https://link-two.test","searchUrl":"https://link-two.test/s?q={{key}}"}]`)
	})
	mux.HandleFunc("/rr.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"id":99001,"name":"外链替换规则","pattern":"外链词","replacement":"替换后","isEnabled":true}]`)
	})
	mux.HandleFunc("/dict.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"name":"外部链接词典","urlRule":"https://d.test/{{key}}","showRule":"body@text","enabled":true,"sortNumber":7}]`)
	})
	mux.HandleFunc("/toc.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":88091,"name":"外链TXT目录","rule":"^第.+章$","example":"第一章 测试","serialNumber":5,"enable":true}`)
	})
	mux.HandleFunc("/auto.json", func(w http.ResponseWriter, _ *http.Request) {
		autoHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"bookSourceName":"自动识别书源","bookSourceUrl":"https://auto.test","searchUrl":"https://auto.test/s?q={{key}}"}]`)
	})
	mux.HandleFunc("/zip", func(w http.ResponseWriter, _ *http.Request) {
		zipHits.Add(1)
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write([]byte("PK\x03\x04fakezip"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	app, db := newTestApp(t, filepath.Join(dir, "links.db"), nil)
	tt := myui.NewTester(app.View, 1000, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	linkURL := srv.URL + "/bs.json"
	app.HandleExternalURL("legado://import/bookSource?src=" + url.QueryEscape(linkURL))
	waitUntil(t, tt, 3*time.Second, "link confirm dialog with address", func() bool {
		return app.extLinks.confirmOpen.Peek() && tt.HasText("目标地址："+linkURL)
	})
	if bsHits.Load() != 0 {
		t.Fatalf("link fetched %d times before user confirmation", bsHits.Load())
	}
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 5*time.Second, "book source preview opened after confirm", func() bool {
		return len(app.sourceImport.items.Peek()) > 0 && tt.HasText("链接书源一号")
	})
	if bsHits.Load() != 1 {
		t.Fatalf("bs hits after confirm = %d, want 1", bsHits.Load())
	}
	if list, _ := db.Sources(); len(list) != 0 {
		t.Fatalf("sources saved before preview confirm: %d", len(list))
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 3*time.Second, "2 sources saved after preview confirm", func() bool {
		list, _ := db.Sources()
		return len(list) == 2
	})

	// yuedu:// replaceRule link.
	rrURL := srv.URL + "/rr.json"
	app.HandleExternalURL("yuedu://import/replaceRule?src=" + url.QueryEscape(rrURL))
	waitUntil(t, tt, 2*time.Second, "replace link confirm", func() bool { return app.extLinks.confirmOpen.Peek() })
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 5*time.Second, "replace preview loaded", func() bool {
		return app.replace.importOpen.Peek() && len(app.replace.importItems.Peek()) == 1
	})
	click(t, tt, "确认导入选中的替换规则")
	waitUntil(t, tt, 3*time.Second, "replace rule saved", func() bool {
		r, _ := db.ReplaceRule(99001)
		return r != nil && r.Name == "外链替换规则"
	})

	// Dict link.
	dictURL := srv.URL + "/dict.json"
	app.HandleExternalURL("legado://import/dictRule?src=" + url.QueryEscape(dictURL))
	waitUntil(t, tt, 2*time.Second, "dict link confirm", func() bool { return app.extLinks.confirmOpen.Peek() })
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 5*time.Second, "dict preview loaded", func() bool {
		return app.dictImportState().importOpen.Peek() && len(app.dictImportState().importItems.Peek()) == 1
	})
	click(t, tt, "确认导入选中的字典规则")
	waitUntil(t, tt, 3*time.Second, "dict rule saved", func() bool {
		d, _ := db.DictRule("外部链接词典")
		return d != nil
	})

	// TXT TOC link.
	tocURL := srv.URL + "/toc.json"
	app.HandleExternalURL("legado://import/textTocRule?src=" + url.QueryEscape(tocURL))
	waitUntil(t, tt, 2*time.Second, "toc link confirm", func() bool { return app.extLinks.confirmOpen.Peek() })
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 5*time.Second, "toc preview loaded", func() bool {
		return app.txtTocImportState().importOpen.Peek() && len(app.txtTocImportState().importItems.Peek()) == 1
	})
	click(t, tt, "确认导入选中的TXT目录规则")
	waitUntil(t, tt, 3*time.Second, "txt toc rule saved", func() bool {
		r, _ := db.TxtTocRule(88091)
		return r != nil
	})

	// Unsupported and missing-src links never fetch and never ask for continue.
	for _, u := range []string{
		"legado://import/rssSource?src=" + url.QueryEscape(srv.URL+"/bs.json"),
		"legado://import/theme?src=https://example.test/theme.json",
		"legado://import/httpTTS?src=https://example.test/tts.json",
		"legado://import/readConfig?src=https://example.test/cfg.zip",
		"legado://import/bookSource",
	} {
		app.HandleExternalURL(u)
		waitUntil(t, tt, 2*time.Second, "unsupported/error notice for "+u, func() bool {
			return app.extLinks.noticeOpen.Peek() && app.extLinks.confirmOpen.Peek() == false
		})
		click(t, tt, "知道了")
		waitUntil(t, tt, 2*time.Second, "notice closed", func() bool { return !app.extLinks.noticeOpen.Peek() })
	}
	if bsHits.Load() != 1 {
		t.Fatalf("unsupported link fetched bs.json (hits=%d)", bsHits.Load())
	}

	// Auto-detect link fetches only after confirmation and reuses fetched bytes.
	autoURL := srv.URL + "/auto.json"
	app.HandleExternalURL("legado://import/unknownPath?src=" + url.QueryEscape(autoURL))
	waitUntil(t, tt, 2*time.Second, "auto link confirm", func() bool { return app.extLinks.confirmOpen.Peek() })
	if autoHits.Load() != 0 {
		t.Fatal("auto link fetched before confirm")
	}
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 5*time.Second, "auto link opened source preview", func() bool {
		return len(app.sourceImport.items.Peek()) > 0 && tt.HasText("自动识别书源")
	})
	if autoHits.Load() != 1 {
		t.Fatalf("auto URL fetched %d times, want 1 (reuse preview bytes)", autoHits.Load())
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 3*time.Second, "auto source saved", func() bool {
		s, _ := db.Source("https://auto.test")
		return s != nil
	})

	// Zip/octet-stream Content-Type is treated as readConfig (unsupported) without parsing.
	app.HandleExternalURL("legado://import/anything?src=" + url.QueryEscape(srv.URL+"/zip"))
	waitUntil(t, tt, 2*time.Second, "zip link confirm", func() bool { return app.extLinks.confirmOpen.Peek() })
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 3*time.Second, "zip unsupported notice", func() bool {
		return app.extLinks.noticeOpen.Peek() && strings.Contains(app.extLinks.noticeText.Peek(), locales.ExtLinkTypeZipConfig())
	})
	click(t, tt, "知道了")

	// Shared legado link shares the same confirmation gate.
	app.HandleSharedText("yuedu://import/bookSource?src=" + url.QueryEscape(linkURL))
	waitUntil(t, tt, 2*time.Second, "shared link confirm shown", func() bool { return app.extLinks.confirmOpen.Peek() })
	if bsHits.Load() != 1 {
		t.Fatalf("shared link fetched before confirm (hits=%d)", bsHits.Load())
	}
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "shared link confirm cancelled", func() bool { return !app.extLinks.confirmOpen.Peek() })

	// Shared inline rule JSON opens its typed preview without network.
	app.HandleSharedText(`[{"name":"分享替换","pattern":"aa","replacement":"bb","isEnabled":true}]`)
	waitUntil(t, tt, 3*time.Second, "shared inline JSON opens replace preview", func() bool {
		return app.replace.importOpen.Peek() && tt.HasText("分享替换")
	})
	click(t, tt, "取消")

	assertCleanTester(t, tt)
}

func TestExternalLinkAddToBookshelfAndSharedSearch(t *testing.T) {
	dir := t.TempDir()
	novel := newLocalNovelServer(t, false)
	app, db := newTestApp(t, filepath.Join(dir, "shelf-link.db"), nil)
	if _, _, err := app.ImportSourcesJSON(makeTestSourceJSON(novel.URL)); err != nil {
		t.Fatal(err)
	}

	tt := myui.NewTester(app.View, 1000, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	bookURL := novel.URL + "/book/1"
	app.HandleExternalURL("legado://import/addToBookshelf?src=" + url.QueryEscape(bookURL))
	waitUntil(t, tt, 2*time.Second, "addToBookshelf link confirm", func() bool {
		return app.extLinks.confirmOpen.Peek() && tt.HasText("目标地址："+bookURL)
	})
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 10*time.Second, "book detail opened from link", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBook.Peek() != nil && app.detailBook.Peek().Name == "江南夜雨录"
	})
	if b, _ := db.Book(bookURL); b != nil {
		t.Fatalf("book added to shelf before user clicked add: %+v", b)
	}
	click(t, tt, "加入书架")
	waitUntil(t, tt, 5*time.Second, "book saved to shelf after detail confirm", func() bool {
		b, _ := db.Book(bookURL)
		return b != nil && app.detailInShelf.Peek()
	})

	// Already-on-shelf link reports clearly and opens nothing new.
	app.HandleExternalURL("legado://import/addToBookshelf?src=" + url.QueryEscape(bookURL))
	waitUntil(t, tt, 2*time.Second, "repeat add link confirm", func() bool { return app.extLinks.confirmOpen.Peek() })
	click(t, tt, "确认继续处理外部链接")
	waitUntil(t, tt, 3*time.Second, "already on shelf notice", func() bool {
		return app.extLinks.noticeOpen.Peek() && strings.Contains(app.extLinks.noticeText.Peek(), "已在书架")
	})
	click(t, tt, "知道了")

	// Shared plain text runs a search with the shared code path.
	app.HandleSharedText("江南夜雨录")
	waitUntil(t, tt, 10*time.Second, "shared plain text triggers search", func() bool {
		return app.tab.Peek() == TabSearch && len(app.searchResults.Peek()) > 0 && tt.HasText("江南夜雨录")
	})

	assertCleanTester(t, tt)
}
