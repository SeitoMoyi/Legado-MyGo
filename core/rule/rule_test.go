package rule

import (
	"slices"
	"strings"
	"testing"
)

func TestSplitterAndOperators(t *testing.T) {
	// Respects brackets and quotes when splitting on && / || / %%.
	sp := NewSplitter(`a[href*="a&&b"]&&span.x||p`, false)
	parts, err := sp.Split("&&", "||", "%%")
	if err != nil {
		t.Fatal(err)
	}
	if sp.Operator != "&&" || !slices.Equal(parts, []string{`a[href*="a&&b"]`, `span.x||p`}) {
		t.Fatalf("op=%q parts=%q", sp.Operator, parts)
	}

	sp2 := NewSplitter(`$.items[?(@.a == "x||y")].name||$.fallback`, true)
	parts2, err := sp2.Split("&&", "||")
	if err != nil {
		t.Fatal(err)
	}
	if sp2.Operator != "||" || !slices.Equal(parts2, []string{`$.items[?(@.a == "x||y")].name`, `$.fallback`}) {
		t.Fatalf("code split op=%q parts=%q", sp2.Operator, parts2)
	}

	out, err := ReplaceBetween("pre {{a}} mid {{b}} end", "{{", "}}", func(s string) (string, error) {
		return "[" + s + "]", nil
	})
	if err != nil || out != "pre [a] mid [b] end" {
		t.Fatalf("ReplaceBetween = %q, %v", out, err)
	}
}

func TestHTMLShorthandCSSAndCombinators(t *testing.T) {
	doc := `<html><body>
		<div class="box">
			<h1 id="title">主标题</h1>
			<ul class="list">
				<li class="it"><a href="/1">一</a><span>s1</span></li>
				<li class="it"><a href="/2">二</a><span>s2</span></li>
				<li class="it"><a href="/3">三</a><span>s3</span></li>
				<li class="it"><a href="/4">四</a><span>s4</span></li>
			</ul>
			<div id="art"><script>bad()</script><style>.x{}</style><p>段1</p><p>段2</p></div>
			<div id="own">直接文字<span>子文字</span>尾巴</div>
		</div>
	</body></html>`
	h := NewHTML(doc)

	// Jsoup shorthand, negative index, exclude (!), slice ranges [start:end:step].
	if s, ok, err := h.String("id.title@text"); err != nil || !ok || s != "主标题" {
		t.Fatalf("id.title = %q, %v, %v", s, ok, err)
	}
	if l, err := h.Strings("class.it.0:2@tag.a@text"); err != nil || !slices.Equal(l, []string{"一", "三"}) {
		t.Fatalf("0:2 = %v, %v", l, err)
	}
	if l, err := h.Strings("class.it.-1@tag.a@text"); err != nil || !slices.Equal(l, []string{"四"}) {
		t.Fatalf("-1 = %v, %v", l, err)
	}
	if l, err := h.Strings("class.it!0:3@tag.a@text"); err != nil || !slices.Equal(l, []string{"二", "三"}) {
		t.Fatalf("!0:3 = %v, %v", l, err)
	}
	if l, err := h.Strings("class.it[0:3:2]@tag.a@text"); err != nil || !slices.Equal(l, []string{"一", "三"}) {
		t.Fatalf("[0:3:2] = %v, %v", l, err)
	}
	// @CSS: mode.
	if l, err := h.Strings("@CSS:ul.list li a@href"); err != nil || !slices.Equal(l, []string{"/1", "/2", "/3", "/4"}) {
		t.Fatalf("@CSS = %v, %v", l, err)
	}
	// || fallback, && append, %% interleave.
	if l, err := h.Strings("id.missing@text||id.title@text"); err != nil || !slices.Equal(l, []string{"主标题"}) {
		t.Fatalf("|| = %v, %v", l, err)
	}
	if l, err := h.Strings("class.it@tag.a@text%%class.it@tag.span@text"); err != nil ||
		!slices.Equal(l, []string{"一", "s1", "二", "s2", "三", "s3", "四", "s4"}) {
		t.Fatalf("%% = %v, %v", l, err)
	}
	// html removes script/style, ownText ignores child elements.
	if s, _, err := h.String("id.art@html"); err != nil || s == "" || strings.Contains(s, "bad()") || strings.Contains(s, ".x{}") {
		t.Fatalf("html = %q, %v", s, err)
	}
	if s, _, err := h.String("id.own@ownText"); err != nil || s != "直接文字尾巴" {
		t.Fatalf("ownText = %q, %v", s, err)
	}
}

func TestJSONPathFilterSliceRecursiveAndCombinators(t *testing.T) {
	raw := `{
		"code": 200,
		"data": {
			"book": {"title": "三体", "author": "刘慈欣"},
			"items": [
				{"id": 1, "name": "甲", "vip": false, "tag": "科幻"},
				{"id": 2, "name": "乙", "vip": true,  "tag": "悬疑"},
				{"id": 3, "name": "丙", "vip": false, "tag": "科幻"}
			]
		}
	}`
	j, err := NewJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	// Basic, slice, filter, recursive descent "..".
	if s, err := j.String("$.data.book.title"); err != nil || s != "三体" {
		t.Fatalf("title = %q, %v", s, err)
	}
	if l, err := j.Strings("$.data.items[?(@.vip == false)].name"); err != nil || !slices.Equal(l, []string{"甲", "丙"}) {
		t.Fatalf("filter = %v, %v", l, err)
	}
	if l, err := j.Strings("$.data.items[0:2].name"); err != nil || !slices.Equal(l, []string{"甲", "乙"}) {
		t.Fatalf("slice = %v, %v", l, err)
	}
	if l, err := j.Strings("$..name"); err != nil || !slices.Equal(l, []string{"甲", "乙", "丙"}) {
		t.Fatalf("recursive .. = %v, %v", l, err)
	}
	// Inner {$.path} interpolation & || / %% combinators.
	if s, err := j.String("{$.data.book.title}-{$.data.book.author}"); err != nil || s != "三体-刘慈欣" {
		t.Fatalf("inner = %q, %v", s, err)
	}
	if s, err := j.String("$.missing||$.data.book.title"); err != nil || s != "三体" {
		t.Fatalf("|| = %q, %v", s, err)
	}
	if l, err := j.Strings("$.data.items[*].name%%$.data.items[*].tag"); err != nil ||
		!slices.Equal(l, []string{"甲", "科幻", "乙", "悬疑", "丙", "科幻"}) {
		t.Fatalf("%% = %v, %v", l, err)
	}
}

func TestXPathAndRegexRules(t *testing.T) {
	html := `<html><body><div class="c"><p>一<span>内</span></p><p>二</p></div></body></html>`
	x := NewXPath(html)
	if l, err := x.Strings("//div[@class='c']/p/allText()"); err != nil || !slices.Equal(l, []string{"一内", "二"}) {
		t.Fatalf("xpath allText = %v, %v", l, err)
	}
	if l, err := x.Strings("//missing/text()||//div[@class='c']/p[1]/text()"); err != nil || !slices.Equal(l, []string{"一"}) {
		t.Fatalf("xpath || = %v, %v", l, err)
	}
	// Table cell fragment wrapping (Android AnalyzeByXPath compatibility).
	if s, err := NewXPath("<td>单元格</td>").String("//td/text()"); err != nil || s != "单元格" {
		t.Fatalf("td wrap = %q, %v", s, err)
	}

	// RegexGroups & RegexAll with chained narrowing.
	src := `<section><a href="/1">第一章</a><a href="/2">第二章</a></section><aside><a href="/ad">广告</a></aside>`
	all, err := RegexAll(src, []string{`<section>[\s\S]*?</section>`, `<a href="([^"]+)">([^<]+)</a>`})
	if err != nil || len(all) != 2 || all[0][1] != "/1" || all[1][2] != "第二章" {
		t.Fatalf("RegexAll = %v, %v", all, err)
	}
	grp, err := RegexGroups(src, []string{`<a href="([^"]+)">([^<]+)</a>`})
	if err != nil || len(grp) != 3 || grp[1] != "/1" || grp[2] != "第一章" {
		t.Fatalf("RegexGroups = %v, %v", grp, err)
	}
}
