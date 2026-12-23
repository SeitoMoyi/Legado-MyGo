package source

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

func newTestEngine(t *testing.T) (*Engine, *store.Store) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	return eng, db
}

func standardHTMLSource(base string) *model.BookSource {
	return &model.BookSource{
		URL:            base,
		Name:           "标准测试源",
		Enabled:        true,
		EnabledExplore: true,
		EnabledCookies: true,
		BookURLPattern: `.*/book/\d+$`,
		SearchURL:      "/search?q={{key}}&page={{page}}",
		Search: &model.ListRule{
			BookList:    "div.results div.item",
			Name:        "h3.title a@text",
			Author:      "span.author@text",
			Kind:        "span.kind@text",
			WordCount:   "span.words@text",
			LastChapter: "span.last@text",
			Intro:       "p.intro@html",
			CoverURL:    "img.cover@src",
			BookURL:     "h3.title a@href",
		},
		Info: &model.InfoRule{
			Name:        "#name@text",
			Author:      "#author@text",
			Kind:        "div.tags span@text",
			WordCount:   "#words@text",
			LastChapter: "#latest@text",
			Intro:       "#intro@html",
			CoverURL:    "#cover@src",
			TocURL:      "#toc-link@href",
			CanRename:   "1",
		},
		Toc: &model.TocRule{
			ChapterList: "#chapters li",
			ChapterName: "a@text||span@text",
			ChapterURL:  "a@href",
			IsVolume:    "span@text",
			IsVip:       "a@data-vip",
			UpdateTime:  "em.time@text",
			NextTocURL:  "a.next-toc@href",
		},
		Content: &model.ContentRule{
			Title:          "h2.ch-title@text",
			Content:        "#content@html",
			NextContentURL: "a.next-page@href",
			ReplaceRegex:   "##广告文本请删除##",
		},
	}
}

func TestFullFlowSearchInfoMultiPageTocAndContent(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	var logs []string
	eng.Debug = func(m Message) { logs = append(logs, m.Text) }
	src := standardHTMLSource(srv.URL)
	ctx := context.Background()

	// 1. Search.
	results, err := eng.Search(ctx, src, "测试小说", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("search len = %d, want 2", len(results))
	}
	if results[0].Name != "测试小说：第一部" || results[0].Author != "测试君" || results[0].WordCount != "12.5万字" {
		t.Errorf("result[0] = %+v", results[0])
	}
	if results[0].Kind != "玄幻,连载" || results[0].CoverURL != srv.URL+"/img/1.jpg" {
		t.Errorf("result[0] kind/cover = %q / %q", results[0].Kind, results[0].CoverURL)
	}
	if results[1].Author != "另一位" {
		t.Errorf("result[1] author = %q", results[1].Author)
	}

	// 2. Direct redirect to book detail page during search.
	direct, err := eng.Search(ctx, src, "直达详情", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(direct) != 1 || direct[0].Name != "测试小说：第一部" || direct[0].URL != srv.URL+"/book/1" {
		t.Fatalf("redirect search = %+v", direct)
	}

	// 3. Book info.
	book := results[0].Book()
	if err := eng.Info(ctx, src, book, true); err != nil {
		t.Fatal(err)
	}
	if book.TocURL != srv.URL+"/book/1/toc?page=1" || book.CoverURL != srv.URL+"/img/1-hd.jpg" {
		t.Errorf("info toc/cover = %q / %q", book.TocURL, book.CoverURL)
	}
	if !strings.Contains(book.Intro, "简介第一段&重点") {
		t.Errorf("info intro = %q", book.Intro)
	}

	// 4. Sequential multi-page TOC (2 pages, 1 volume + 4 chapters).
	chapters, err := eng.Toc(ctx, src, book, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 5 {
		t.Fatalf("chapters len = %d, want 5", len(chapters))
	}
	if !chapters[0].IsVolume || chapters[0].Title != "第一卷 初章" {
		t.Errorf("chapter[0] = %+v", chapters[0])
	}
	if !chapters[3].IsVip || chapters[3].Title != "第三章 试炼" {
		t.Errorf("chapter[3] = %+v", chapters[3])
	}
	if book.TotalChapterNum != 5 || book.LatestChapterTitle != "第四章 终幕" {
		t.Errorf("book stats = %d / %q", book.TotalChapterNum, book.LatestChapterTitle)
	}

	// 5. Multi-page content: stops at nextChapterUrl, strips ad via replaceRegex, preserves & resolves img.
	text, err := eng.Content(ctx, src, book, chapters[1], chapters[2].URL)
	if err != nil {
		t.Fatal(err)
	}
	if chapters[1].Title != "第一章 起程（修订）" {
		t.Errorf("updated chapter title = %q", chapters[1].Title)
	}
	if !strings.Contains(text, "第一章第一页 正文。") || !strings.Contains(text, "第一章第二页正文。") {
		t.Errorf("multi-page content = %q", text)
	}
	if strings.Contains(text, "广告文本请删除") {
		t.Errorf("replaceRegex did not remove ad: %q", text)
	}
	if !strings.Contains(text, `<img src="`+srv.URL+`/img/ch1.png">`) {
		t.Errorf("image not resolved: %q", text)
	}
	if srv.Count("/book/1/ch/2") != 0 {
		t.Error("multi-page content leaked into next chapter")
	}

	// 6. DebugSource end-to-end.
	dbg, err := eng.DebugSource(ctx, src, "测试小说")
	if err != nil {
		t.Fatal(err)
	}
	if dbg.Book == nil || len(dbg.Chapters) != 5 || !strings.Contains(dbg.Content, "第一章第一页") {
		t.Fatalf("DebugSource = %+v", dbg)
	}
	if len(logs) == 0 {
		t.Error("expected debug log messages")
	}
}

func TestConcurrentTocConcurrentContentReverseDedupeAndFormatJs(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	// Concurrent multi-page TOC + formatJs sharing gInt.
	src := &model.BookSource{
		URL:     srv.URL,
		Name:    "并发源",
		Enabled: true,
		Toc: &model.TocRule{
			ChapterList: "#chapters li a",
			ChapterName: "text",
			ChapterURL:  "href",
			NextTocURL:  ".pages a@href",
			FormatJS:    `gInt += 1; gInt + "." + title`,
		},
		Content: &model.ContentRule{
			Content:        "#content@html",
			NextContentURL: ".next-multi a@href",
		},
	}
	book := &model.Book{URL: srv.URL + "/book/1", TocURL: srv.URL + "/book/1/toc-concurrent"}
	chs, err := eng.Toc(ctx, src, book, false)
	if err != nil {
		t.Fatal(err)
	}
	gotTitles := make([]string, len(chs))
	for i, c := range chs {
		gotTitles[i] = c.Title
	}
	if !slices.Equal(gotTitles, []string{"1.第一章", "2.第二章", "3.第三章"}) {
		t.Fatalf("concurrent toc titles = %v", gotTitles)
	}

	// Concurrent multi-page content preserves order.
	content, err := eng.Content(ctx, src, book, &model.Chapter{
		BookURL: book.URL, BaseURL: srv.URL, URL: "/book/1/ch/2", Title: "第二章",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	i1, i2, i3 := strings.Index(content, "分片一"), strings.Index(content, "分片二"), strings.Index(content, "分片三")
	if i1 < 0 || i2 < i1 || i3 < i2 {
		t.Fatalf("concurrent content order wrong: %q", content)
	}

	// Reverse "-" prefix and Android dedupe semantics (keeps last duplicate in reading order).
	srcRev := &model.BookSource{
		URL:     srv.URL,
		Name:    "倒序去重",
		Enabled: true,
		Toc: &model.TocRule{
			ChapterList: "li a",
			ChapterName: "text",
			ChapterURL:  "href",
		},
	}
	bookDup := &model.Book{
		URL:     srv.URL + "/dup",
		TocURL:  srv.URL + "/dup",
		TocHTML: `<ul><li><a href="/1">最新-第一章</a></li><li><a href="/1">正文-第一章</a></li><li><a href="/2">第二章</a></li></ul>`,
	}
	chsDup, err := eng.Toc(ctx, srcRev, bookDup, false)
	if err != nil || len(chsDup) != 2 || chsDup[0].Title != "正文-第一章" || chsDup[1].Title != "第二章" {
		t.Fatalf("android dedupe = %+v, %v", chsDup, err)
	}
	srcRev.Toc.ChapterList = "-li a"
	chsRev, err := eng.Toc(ctx, srcRev, bookDup, false)
	if err != nil || len(chsRev) != 2 || chsRev[0].Title != "第二章" {
		t.Fatalf("reverse toc = %+v, %v", chsRev, err)
	}
}

func TestUnsupportedSourceGBKAndXML(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	// Unsupported audio/image/file sources return ErrUnsupported.
	for _, typ := range []int{model.SourceAudio, model.SourceImage, model.SourceFile} {
		s := &model.BookSource{URL: srv.URL, Name: "u", Type: typ, SearchURL: "/search?q={{key}}"}
		if _, err := eng.Search(ctx, s, "x", 1); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Type %d Search err = %v, want ErrUnsupported", typ, err)
		}
	}

	// GBK search with charset option.
	gbkSrc := &model.BookSource{
		URL:       srv.URL,
		Name:      "GBK源",
		Enabled:   true,
		SearchURL: `/gbk/search?q={{key}},{"charset":"gbk"}`,
		Search: &model.ListRule{
			BookList: "div.book",
			Name:     "a@text",
			Author:   "span.author@text",
			BookURL:  "a@href",
		},
	}
	gbkRes, err := eng.Search(ctx, gbkSrc, "剑仙", 1)
	if err != nil || len(gbkRes) != 1 || gbkRes[0].Name != "剑仙传" {
		t.Fatalf("GBK search = %+v, %v", gbkRes, err)
	}

	// XML response without <?xml declaration.
	xmlSrc := &model.BookSource{
		URL:     srv.URL,
		Name:    "XML源",
		Enabled: true,
		Info: &model.InfoRule{
			Name:   "//name/text()",
			Author: "//author/text()",
		},
	}
	xb := &model.Book{URL: srv.URL + "/xml/book"}
	if err := eng.Info(ctx, xmlSrc, xb, false); err != nil || xb.Name != "XML书名" || xb.Author != "XML作者" {
		t.Fatalf("XML info = %+v, %v", xb, err)
	}
}

func TestJSLibPreUpdateJsAndLoginCheckJs(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	// Remote jsLib (JSON map) is loaded once and cached in store.
	libSrc := &model.BookSource{
		URL:     srv.URL,
		Name:    "远端库源",
		Enabled: true,
		JSLib:   `{"helper":"` + srv.URL + `/lib/helper.js"}`,
		Info: &model.InfoRule{
			Name: `#name@text@js:wrapTitle(result)`,
		},
	}
	b := &model.Book{URL: srv.URL + "/book/1"}
	if err := eng.Info(ctx, libSrc, b, false); err != nil || b.Name != "【测试小说：第一部】" {
		t.Fatalf("remote jsLib info = %q, %v", b.Name, err)
	}
	b2 := &model.Book{URL: srv.URL + "/book/1"}
	if err := eng.Info(ctx, libSrc, b2, false); err != nil || b2.Name != "【测试小说：第一部】" {
		t.Fatalf("cached jsLib info = %q, %v", b2.Name, err)
	}
	if srv.Count("/lib/helper.js") != 1 {
		t.Errorf("jsLib fetched %d times, want 1 (cached)", srv.Count("/lib/helper.js"))
	}

	// preUpdateJs: refreshTocUrl + reGetBook work inside hook, rejected outside hook.
	hookSrc := standardHTMLSource(srv.URL)
	hookSrc.Toc.PreUpdateJS = `java.refreshTocUrl(); book.putVariable('hooked', 'yes');`
	hb := &model.Book{URL: srv.URL + "/book/1", TocURL: srv.URL + "/stale-toc", Name: "测试小说：第一部", Author: "测试君"}
	chs, err := eng.Toc(ctx, hookSrc, hb, true)
	if err != nil || len(chs) != 5 || hb.Variable("hooked") != "yes" || hb.TocURL != srv.URL+"/book/1/toc?page=1" {
		t.Fatalf("preUpdateJs refreshTocUrl failed: len=%d var=%q toc=%q err=%v", len(chs), hb.Variable("hooked"), hb.TocURL, err)
	}
	// Calling refreshTocUrl outside preUpdateJs fails.
	outsideSrc := &model.BookSource{
		URL: srv.URL, Name: "outside", Enabled: true,
		Info: &model.InfoRule{Name: `<js>java.refreshTocUrl(); 'x'</js>`},
	}
	if err := eng.Info(ctx, outsideSrc, &model.Book{URL: srv.URL + "/book/1", InfoHTML: "x"}, false); err == nil {
		t.Error("refreshTocUrl outside preUpdateJs should fail")
	}

	// preUpdateJs: reGetBook searches anew and replaces expired bookUrl/tocUrl.
	regetSrc := standardHTMLSource(srv.URL)
	regetSrc.Toc.PreUpdateJS = `java.reGetBook();`
	rb := &model.Book{URL: srv.URL + "/expired", TocURL: srv.URL + "/expired-toc", Name: "精确书名", Author: "测试君"}
	rchs, err := eng.Toc(ctx, regetSrc, rb, true)
	if err != nil || len(rchs) != 5 || rb.URL != srv.URL+"/book/1" {
		t.Fatalf("preUpdateJs reGetBook failed: url=%q len=%d err=%v", rb.URL, len(rchs), err)
	}

	// Engine-level concurrentRate & enabledCookieJar switch + data: URI + hex type option.
	rateSrc := &model.BookSource{
		URL:            srv.URL,
		Name:           "限速与Cookie开关源",
		Enabled:        true,
		EnabledCookies: false,
		ConcurrentRate: "70",
		Info: &model.InfoRule{
			Name: `<js>
				java.ajax('` + srv.URL + `/cookies/set');
				var c1 = java.ajax('` + srv.URL + `/cookies/check');
				var dataBody = java.ajax('data:text/plain;base64,aGVsbG8=');
				var hexBody = java.ajax('data:application/octet-stream;base64,q80=,{"type":"bin"}');
				c1 + '|' + dataBody + '|' + hexBody;
			</js>`,
		},
	}
	t0 := time.Now()
	rateBook := &model.Book{URL: srv.URL + "/b", InfoHTML: "x"}
	if err := eng.Info(ctx, rateSrc, rateBook, true); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d < 60*time.Millisecond {
		t.Errorf("Engine concurrentRate did not throttle: %v", d)
	}
	if rateBook.Name != "|hello|abcd" {
		t.Errorf("cookieOff/dataURI/hex = %q, want %q", rateBook.Name, "|hello|abcd")
	}
	rateSrc.EnabledCookies = true
	rateSrc.ConcurrentRate = ""
	rateBook2 := &model.Book{URL: srv.URL + "/b", InfoHTML: "x"}
	if err := eng.Info(ctx, rateSrc, rateBook2, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rateBook2.Name, "sid=sess123") {
		t.Errorf("cookieOn did not send cookies: %q", rateBook2.Name)
	}

	// loginCheckJs replaces response and rejects non-response return values.
	checkSrc := &model.BookSource{
		URL:          srv.URL,
		Name:         "登录检查源",
		Enabled:      true,
		LoginCheckJS: `if (result.body().includes("busy") || result.code() !== 200) { result = java.connect(baseUrl + "/book/1"); } result;`,
		Info:         &model.InfoRule{Name: "#name@text"},
	}
	cb := &model.Book{URL: srv.URL + "/flaky"}
	if err := eng.Info(ctx, checkSrc, cb, false); err != nil || cb.Name != "测试小说：第一部" {
		t.Fatalf("loginCheckJs recovery = %q, %v", cb.Name, err)
	}
	checkSrc.LoginCheckJS = `true`
	if err := eng.Info(ctx, checkSrc, &model.Book{URL: srv.URL + "/book/1"}, false); err == nil {
		t.Error("loginCheckJs returning boolean must fail")
	}
}

func TestScriptBridgeCryptoEncodingFilesCacheCookiesAndSandbox(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, db := newTestEngine(t)
	cacheDir := t.TempDir()
	eng.CacheDir = cacheDir
	ctx := context.Background()

	src := &model.BookSource{
		URL:            srv.URL,
		Name:           "桥接源",
		Enabled:        true,
		EnabledCookies: true,
		Header:         `{"X-Bridge":"yes"}`,
	}
	eval := func(code string) (string, error) {
		b := &model.Book{URL: srv.URL + "/b", InfoHTML: `{"title":"示例","toc":[{"t":1700000000}]}`}
		s := *src
		s.Info = &model.InfoRule{Name: "<js>\n" + code + "\n</js>"}
		if err := eng.Info(ctx, &s, b, true); err != nil {
			return "", err
		}
		return b.Name, nil
	}

	// Symmetric + legacy AES/DES/3DES + Digest + HMAC vectors (ported from ScriptBridgeTests).
	checks := []struct{ name, code, want string }{
		{"AES-CBC", `java.createSymmetricCrypto('AES/CBC/PKCS5Padding','1234567890123456','abcdefghijklmnop').encryptBase64('legado测试')`, "W6GjBq+LEYMtPw8eJqm22g=="},
		{"AES-decrypt-hex", `java.createSymmetricCrypto('AES/ECB/PKCS5Padding','1234567890123456').decryptStr('bafdb15624bf24ccd8bc5c2d9bd6f301')`, "legado测试"},
		{"legacy-3DES", `java.tripleDESDecodeArgsBase64Str('PL1zk6sFjY+08mEYAu3w7g==', java.base64Encode('123456789012345678901234'), 'ECB', 'PKCS5Padding', '')`, "legado测试"},
		{"legacy-AES-args-b64", `java.aesDecodeArgsBase64Str('W6GjBq+LEYMtPw8eJqm22g==', java.base64Encode('1234567890123456'), 'CBC', 'PKCS5Padding', java.base64Encode('abcdefghijklmnop'))`, "legado测试"},
		{"MD5-16", `java.md5Encode('legado测试') + '|' + java.md5Encode16('legado测试')`, "47e4cbb30672c49dbff4a438d7009021|0672c49dbff4a438"},
		{"HMAC", `java.HMacHex('legado测试','HmacSHA256','secret') + '|' + java.HMacBase64('legado测试','HmacMD5','secret')`, "2ca2a9ea243fcc6bb21c4c2e4bc11db81b0fe524893b4d1e35146ffd6f4811ab|wfogT9ZM5yDDnn+p4tAMQg=="},
		{"Hex-GBK-B64", `java.hexDecodeToString(java.hexEncodeToString('中a')) + '|' + java.bytesToStr(java.strToBytes('中','GBK'),'GBK') + '|' + java.base64Decode('1tA=','GBK')`, "中a|中|中"},
		{"encodeURI", `java.encodeURI('a b+中/~*.-_') + '|' + java.encodeURI('中','GBK')`, "a+b%2B%E4%B8%AD%2F%7E*.-_|%D6%D0"},
		{"time-t2s-s2t-num", `java.timeFormatUTC(0,'yyyy-MM-dd HH:mm',8*3600*1000) + '|' + java.t2s('體驗') + '|' + java.s2t('体验') + '|' + java.toNumChapter('正文 第一百二十三章 标题')`, "1970-01-01 08:00|体验|體驗|第123章"},
		{"toURL", `var u = java.toURL('/s/p?a=1&b=%E4%B8%AD+x', 'https://web.test:8443/x/y'); [u.host, u.origin, u.pathname, u.searchParams.a, u.searchParams.b].join('|')`, "web.test|https://web.test:8443|/s/p|1|中 x"},
		{"template-in-js", `'{{$.title}}-' + '{{$.toc[-1].t}}'`, "示例-1700000000"},
		{"androidId-uuid", `String(java.androidId()).length + ':' + String(java.randomUUID()).length`, "16:36"},
		{"head-no-redirect", `var r = java.head('` + srv.URL + `/redirect/to-book', {}); r.statusCode() + '|' + r.header('Location')`, "302|/book/1"},
		{"ajaxAll-order", `java.ajaxAll(['` + srv.URL + `/echo?n=1','` + srv.URL + `/echo?n=2']).map(function(r){ return JSON.parse(r.body()).query + ':' + JSON.parse(r.body()).header['X-Bridge']; }).join('|')`, "n=1:yes|n=2:yes"},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			got, err := eval(tc.code)
			if err != nil {
				t.Fatalf("eval error: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	// Asymmetric RSA + Sign via JS bridge.
	priv, _ := rsa.GenerateKey(rand.Reader, 1024)
	pubDER, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	privDER, _ := x509.MarshalPKCS8PrivateKey(priv)
	pubB64 := base64.StdEncoding.EncodeToString(pubDER)
	privB64 := base64.StdEncoding.EncodeToString(privDER)
	rsaGot, err := eval(`
		var pub = '` + pubB64 + `', priv = '` + privB64 + `';
		var a = java.createAsymmetricCrypto('RSA/ECB/PKCS1Padding').setPublicKey(pub).setPrivateKey(priv);
		var enc = a.encryptBase64('机密信息', true);
		var dec = a.decryptStr(enc, false);
		var sg = java.createSign('SHA256withRSA').setPrivateKey(priv).setPublicKey(pub);
		var sig = sg.sign('hello');
		dec + ':' + sg.verify('hello', sig);
	`)
	if err != nil || rsaGot != "机密信息:true" {
		t.Fatalf("RSA/Sign JS bridge = %q, %v", rsaGot, err)
	}

	// importScript + cacheFile caching + local file access inside CacheDir.
	if err := os.WriteFile(filepath.Join(cacheDir, "local.js"), []byte("var fromLocal = 'LOCAL_OK';"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfGot, err := eval(`
		var a = java.cacheFile('` + srv.URL + `/files/note.txt', 3600);
		var b = java.cacheFile('` + srv.URL + `/files/note.txt', 3600);
		eval(java.importScript('local.js'));
		eval(java.importScript('` + srv.URL + `/lib/helper.js'));
		a + '|' + b + '|' + fromLocal + '|' + wrapTitle('x');
	`)
	if err != nil || cfGot != "缓存文件内容-v1|缓存文件内容-v1|LOCAL_OK|【x】" {
		t.Fatalf("cacheFile/importScript = %q, %v", cfGot, err)
	}
	if srv.Count("/files/note.txt") != 1 {
		t.Errorf("cacheFile fetched %d times, want 1", srv.Count("/files/note.txt"))
	}

	// Security sandbox: path traversal, symlink escape, and deleting root MUST fail.
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("TOP_SECRET"), 0o600)
	_ = os.Symlink(outsideFile, filepath.Join(cacheDir, "escape-link"))
	for _, bad := range []string{
		`java.readTxtFile('../secret.txt')`,
		`java.readTxtFile('a/../../etc/passwd')`,
		`java.readTxtFile('escape-link')`,
		`java.deleteFile('/')`,
	} {
		if _, err := eval(bad); err == nil {
			t.Errorf("sandbox escape did NOT fail: %s", bad)
		}
	}

	// Login secrets stay in host.Secrets, NEVER in SQLite cache table!
	secGot, err := eval(`
		source.putLoginHeader('{"Authorization":"Bearer secret-val"}');
		source.putLoginInfo('{"u":"alice"}');
		source.getLoginHeaderMap().get('Authorization') + '|' + source.getLoginInfoMap().get('u');
	`)
	if err != nil || secGot != "Bearer secret-val|alice" {
		t.Fatalf("secrets = %q, %v", secGot, err)
	}
	if _, ok := db.CacheGet("loginHeader_" + srv.URL); ok {
		t.Error("loginHeader leaked into SQLite cache table")
	}
	if _, ok := db.CacheGet("userInfo_" + srv.URL); ok {
		t.Error("userInfo leaked into SQLite cache table")
	}

	// Cache & memory cache & cookie bridge.
	ccGot, err := eval(`
		cache.put('k1', '42');
		cache.putMemory('m1', {n: 7});
		cookie.setCookie('` + srv.URL + `', 'tk=abc; v=1');
		cookie.replaceCookie('` + srv.URL + `', 'v=2');
		[cache.getInt('k1'), cache.getFromMemory('m1').n, java.getCookie('` + srv.URL + `', 'v'), cookie.getKey('` + srv.URL + `', 'tk')].join('|');
	`)
	if err != nil || ccGot != "42|7|2|abc" {
		t.Fatalf("cache/cookie = %q, %v", ccGot, err)
	}

	// Broken font input and missing zip file now reach the real implementations
	// and fail with their own errors (RAR/7z without a library fail too).
	if _, err := eval(`java.queryTTF('abc')`); err == nil || strings.Contains(err.Error(), "暂不支持") {
		t.Errorf("queryTTF broken font err = %v", err)
	}
	if _, err := eval(`java.unzipFile('/a.zip')`); err == nil || strings.Contains(err.Error(), "暂不支持") {
		t.Errorf("unzip missing file err = %v", err)
	}
}

type fakeWebView struct {
	mu       sync.Mutex
	requests []*host.WebPage
	fn       func(*host.WebPage) (string, string, error)
}

func (f *fakeWebView) Load(_ context.Context, p *host.WebPage) (string, string, error) {
	f.mu.Lock()
	cp := *p
	f.requests = append(f.requests, &cp)
	f.mu.Unlock()
	return f.fn(p)
}
func (*fakeWebView) UserAgent() string { return "FakeWebViewUA/1.0" }

type fakeBrowser struct {
	mu      sync.Mutex
	opened  []string
	codeURL string
	code    string
	body    string
	delay   time.Duration
}

func (f *fakeBrowser) Open(_ context.Context, _, url, _ string) error {
	f.mu.Lock()
	f.opened = append(f.opened, url)
	f.mu.Unlock()
	return nil
}
func (f *fakeBrowser) OpenAwait(ctx context.Context, _, url, _ string, _ bool) (string, error) {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return f.body, nil
}
func (f *fakeBrowser) Code(_ context.Context, _, url string) (string, error) {
	f.codeURL = url
	return f.code, nil
}
func (f *fakeBrowser) External(_ context.Context, _, _, _ string) error { return nil }

func TestHostWebViewAndBrowserInterfaces(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	// Without host WebView/Browser, calls fail with host.ErrUnavailable.
	src := &model.BookSource{
		URL: srv.URL, Name: "Web源", Enabled: true, Header: `{"X-Src":"yes"}`,
		Content: &model.ContentRule{Content: "#c@text", WebJS: "ruleJs()", SourceRegex: `.*\.m3u8`},
	}
	ch := &model.Chapter{BookURL: srv.URL + "/b", BaseURL: srv.URL, URL: srv.URL + `/p1,{"webView":true}`}
	if _, err := eng.Content(ctx, src, &model.Book{URL: srv.URL + "/b"}, ch, ""); !errors.Is(err, host.ErrUnavailable) {
		t.Fatalf("missing WebView err = %v, want host.ErrUnavailable", err)
	}

	// With fake WebView: rule webJs/sourceRegex applies on chapter page, option webJs overrides, POST pre-fetches HTML.
	wv := &fakeWebView{fn: func(p *host.WebPage) (string, string, error) {
		if p.OverrideURLRegex != "" {
			return p.URL, "override-hit", nil
		}
		if p.SourceRegex != "" && p.URL == srv.URL+"/sniff" {
			return p.URL, "https://cdn.test/video.m3u8", nil
		}
		if p.HTML != "" {
			return p.URL, "<div id='c'>from-html:" + p.JS + "</div>", nil
		}
		return p.URL, "<div id='c'>rendered:" + p.JS + "</div>", nil
	}}
	br := &fakeBrowser{body: "<html>ok</html>", code: "8k3d", delay: 20 * time.Millisecond}
	eng.Host.WebView = wv
	eng.Host.Browser = br

	out, err := eng.Content(ctx, src, &model.Book{URL: srv.URL + "/b"}, ch, "")
	if err != nil || !strings.Contains(out, "rendered:ruleJs()") {
		t.Fatalf("webView content = %q, %v", out, err)
	}
	if len(wv.requests) != 1 || wv.requests[0].SourceRegex != `.*\.m3u8` {
		t.Fatalf("webView req = %+v", wv.requests)
	}

	// JS bridge webView helpers + browser verification helpers.
	s2 := *src
	s2.Info = &model.InfoRule{Name: `<js>
		var a = java.webView('<b>x</b>', '` + srv.URL + `/base', 'doc.title');
		var b = java.webViewGetSource(null, '` + srv.URL + `/sniff', null, '.*\\.m3u8');
		var c = java.webViewGetOverrideUrl(null, '` + srv.URL + `/jump', 'go()', 'https://next.*');
		var d = java.getWebViewUA();
		var e = java.startBrowserAwait('` + srv.URL + `/book/1', '验证', false).body();
		var f = java.getVerificationCode('` + srv.URL + `/cap.png');
		java.startBrowser('` + srv.URL + `/open', '打开');
		[a, b, c, d, e, f].join('|');
	</js>`}
	b2 := &model.Book{URL: srv.URL + "/b", InfoHTML: "x"}
	if err := eng.Info(ctx, &s2, b2, true); err != nil {
		t.Fatal(err)
	}
	want := "<div id='c'>from-html:doc.title</div>|https://cdn.test/video.m3u8|override-hit|FakeWebViewUA/1.0|<html>ok</html>|8k3d"
	if b2.Name != want {
		t.Errorf("host bridge = %q\nwant %q", b2.Name, want)
	}
	if len(br.opened) != 1 || br.codeURL != srv.URL+"/cap.png" {
		t.Errorf("browser calls = %v, %q", br.opened, br.codeURL)
	}
}

func TestRealSourceESJZoneOffline(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, db := newTestEngine(t)
	ctx := context.Background()

	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "sources", "esjzone.json"))
	if err != nil {
		t.Fatal(err)
	}
	list, err := model.ParseSources(string(raw))
	if err != nil || len(list) != 1 {
		t.Fatalf("parse esjzone: %v", err)
	}
	src := list[0]
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	// Point source base URL at local mock server without altering any rule!
	src.URL = srv.URL

	// Explore kinds JSON array parses cleanly.
	kinds, err := eng.ExploreKinds(ctx, src, false)
	if err != nil || len(kinds) < 20 {
		t.Fatalf("ESJ ExploreKinds = %d, %v", len(kinds), err)
	}

	// Full Search -> Info -> Toc -> Content flow.
	results, err := eng.Search(ctx, src, "勇者", 1)
	if err != nil || len(results) != 1 {
		t.Fatalf("ESJ search = %+v, %v", results, err)
	}
	if results[0].Name != "勇者异世界日志" || results[0].Author != "白银作者" {
		t.Errorf("ESJ search[0] = %+v", results[0])
	}
	book := results[0].Book()
	if err := eng.Info(ctx, src, book, true); err != nil {
		t.Fatal(err)
	}
	if book.WordCount != "3.2万字" || !strings.Contains(book.Kind, "日輕") || !strings.Contains(book.Intro, "🏷️异世界") {
		t.Errorf("ESJ info = words:%q kind:%q intro:%q", book.WordCount, book.Kind, book.Intro)
	}
	chs, err := eng.Toc(ctx, src, book, false)
	if err != nil || len(chs) != 4 {
		t.Fatalf("ESJ toc = %d, %v", len(chs), err)
	}
	if !chs[0].IsVolume || chs[0].Title != "第一卷 序幕" || chs[1].IsVolume || !chs[2].IsVolume {
		t.Errorf("ESJ volumes/chapters = %+v", chs)
	}
	content, err := eng.Content(ctx, src, book, chs[1], chs[3].URL)
	if err != nil || !strings.Contains(content, "清晨的阳光洒在王都石板路上。") {
		t.Fatalf("ESJ content = %q, %v", content, err)
	}
}

func TestRealSourceNoveliaOffline(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, db := newTestEngine(t)
	ctx := context.Background()

	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "sources", "novelia.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Redirect base URL and annotate endpoint to local mock server; all JS logic stays intact.
	patched := strings.ReplaceAll(string(raw), "https://n.novelia.cc", srv.URL)
	patched = strings.ReplaceAll(patched, "https://auth.novelia.cc", srv.URL)
	patched = strings.ReplaceAll(patched, "https://static.kksk.io/api/annotate", srv.URL+"/api/annotate")
	list, err := model.ParseSources(patched)
	if err != nil || len(list) != 1 {
		t.Fatalf("parse novelia: %v", err)
	}
	src := list[0]
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}

	// Test login & exploreKinds (uses java.ajax + source.getLoginHeader + source.putLoginHeader).
	_ = eng.Host.Secrets.SetSecret("userInfo_"+src.URL, `{"账号":"u","密码":"p"}`)
	if err := sourceOf(eng.task(ctx, src)).login(); err != nil {
		t.Fatalf("Novelia login failed: %v", err)
	}
	kinds, err := eng.ExploreKinds(ctx, src, true)
	if err != nil || len(kinds) == 0 {
		t.Fatalf("Novelia ExploreKinds = %d, %v", len(kinds), err)
	}
	if !slices.ContainsFunc(kinds, func(k ExploreKind) bool { return k.Title == "默认收藏" }) {
		t.Errorf("Novelia favored explore kind missing: %+v", kinds[:min(6, len(kinds))])
	}

	// Search -> Info -> Toc -> Content (Sakura default + Bilingual + Annotate via java.net.URL + read-history PUT via Jsoup.connect!).
	results, err := eng.Search(ctx, src, "异世界", 1)
	if err != nil || len(results) != 1 {
		t.Fatalf("Novelia search = %+v, %v", results, err)
	}
	if results[0].Name != "异世界轻小说" || !strings.HasSuffix(results[0].URL, "/api/novel/syosetu/n1234ab") {
		t.Errorf("Novelia search[0] = %+v", results[0])
	}
	book := results[0].Book()
	if err := eng.Info(ctx, src, book, true); err != nil {
		t.Fatal(err)
	}
	if book.Author != "山田太郎" || !strings.Contains(book.Intro, "这是中文简介。") {
		t.Errorf("Novelia info = author:%q intro:%q", book.Author, book.Intro)
	}
	chs, err := eng.Toc(ctx, src, book, false)
	if err != nil || len(chs) != 3 {
		t.Fatalf("Novelia toc = %d, %v", len(chs), err)
	}
	if !chs[0].IsVolume || chs[0].Title != "第一卷 起始" || chs[1].Title != "第1章 异世界召唤" {
		t.Errorf("Novelia chapters = %+v", chs)
	}

	// Default content (mode 1: Sakura + image tag rewrite + Jsoup PUT read-history).
	content, err := eng.Content(ctx, src, book, chs[1], chs[2].URL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "第一段樱花译文。") || !strings.Contains(content, `<img src="https://i.pximg.net/img/1.jpg`) {
		t.Errorf("Novelia content = %q", content)
	}
	if got := srv.LastPut(); !strings.HasPrefix(got, "PUT /api/user/read-history/syosetu/n1234ab c1") {
		t.Errorf("Novelia jsLib Jsoup PUT = %q", got)
	}

	// Mode 8: bilingual + furigana annotate via java.net.URL.openConnection POST!
	v8 := "8"
	book.PutVariable("custom", &v8)
	bilingual, err := eng.Content(ctx, src, book, chs[1], chs[2].URL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bilingual, "第一段原文。(注)") || srv.AnnotateHits() != 1 {
		t.Errorf("Novelia mode 8 annotate = %q (hits=%d)", bilingual, srv.AnnotateHits())
	}
}
