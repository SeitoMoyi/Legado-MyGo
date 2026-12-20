package ui

import (
	"strings"
	"testing"
)

func TestReadableHTMLBlocksLinksAndPlainText(t *testing.T) {
	src := `<html><body><h1>标题</h1><p>释义 &amp; 说明 <a href="https://example.test/x">详情</a></p><script>bad()</script><style>.x{}</style><ul><li>第一项</li><li>第二项</li></ul></body></html>`
	blocks := readableHTML(src)
	var joined strings.Builder
	var link string
	for _, b := range blocks {
		for _, r := range b.runs {
			joined.WriteString(r.text)
			joined.WriteByte('\n')
			if r.url != "" {
				link = r.url
			}
		}
	}
	text := joined.String()
	for _, want := range []string{"标题", "释义 & 说明", "详情", "第一项", "第二项"} {
		if !strings.Contains(text, want) {
			t.Errorf("readable text missing %q: %q", want, text)
		}
	}
	if strings.Contains(text, "bad()") || strings.Contains(text, ".x{}") || strings.Contains(text, "<p>") {
		t.Errorf("markup or script leaked into readable text: %q", text)
	}
	if link != "https://example.test/x" {
		t.Errorf("link = %q", link)
	}
	if len(blocks) < 4 {
		t.Errorf("expected separate blocks for heading, paragraph and list items, got %+v", blocks)
	}
	plain := readableHTML("第一行\n\n第二行 &amp; 更多")
	if len(plain) != 2 || plain[0].runs[0].text != "第一行" || plain[1].runs[0].text != "第二行 &amp; 更多" {
		t.Errorf("plain text blocks = %+v", plain)
	}
}

func TestReadableHTMLKeepsInlineTextTogether(t *testing.T) {
	blocks := readableHTML("<p><b>你</b>好，<a href='https://a.test'>世<i>界</i></a>\n <i>big</i>\n word </p>")
	got := ""
	for _, r := range blocks[0].runs {
		got += r.text + "|"
	}
	if len(blocks) != 1 || got != "你好，|世界| big word|" {
		t.Fatalf("blocks = %+v", blocks)
	}
}
