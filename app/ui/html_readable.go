package ui

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// htmlRun is a piece of readable dictionary text, a link when URL is set.
type htmlRun struct {
	text string
	url  string
}

// htmlBlock is one paragraph of readable dictionary text.
type htmlBlock struct {
	runs []htmlRun
}

var htmlBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "br": true,
	"dd": true, "div": true, "dl": true, "dt": true, "figcaption": true, "figure": true,
	"footer": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"header": true, "hr": true, "li": true, "main": true, "nav": true, "ol": true, "p": true,
	"pre": true, "section": true, "table": true, "tbody": true, "td": true, "tfoot": true,
	"th": true, "thead": true, "tr": true, "ul": true,
}

// collapseRuns squeezes the white space of a paragraph as a browser does: runs
// of it become one space, also across tags, and none is left at the edges.
// Text in different tags is joined without adding any, as in <b>你</b>好.
func collapseRuns(runs []htmlRun) []htmlRun {
	var out []htmlRun
	space := false
	for _, run := range runs {
		var b strings.Builder
		for _, r := range run.text {
			if unicode.IsSpace(r) {
				space = true
				continue
			}
			if space && (b.Len() > 0 || len(out) > 0) {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		}
		if b.Len() > 0 {
			out = append(out, htmlRun{text: b.String(), url: run.url})
		}
	}
	return out
}

// readableHTML turns dictionary HTML (or plain text) into paragraphs of text
// and links. Tags such as script and style are dropped.
func readableHTML(src string) []htmlBlock {
	if !strings.Contains(src, "<") {
		var out []htmlBlock
		for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				out = append(out, htmlBlock{runs: []htmlRun{{text: line}}})
			}
		}
		return out
	}
	var out []htmlBlock
	var cur []htmlRun
	flush := func() {
		cur = collapseRuns(cur)
		if len(cur) > 0 {
			out = append(out, htmlBlock{runs: cur})
		}
		cur = nil
	}
	appendRun := func(text, url string) {
		if text == "" {
			return
		}
		if n := len(cur); n > 0 && cur[n-1].url == url {
			cur[n-1].text += text
			return
		}
		cur = append(cur, htmlRun{text: text, url: url})
	}
	z := html.NewTokenizer(strings.NewReader(src))
	skip := 0
	linkURL := ""
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.TextToken:
			if skip > 0 {
				continue
			}
			appendRun(string(z.Text()), linkURL)
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			if tag == "script" || tag == "style" || tag == "noscript" {
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
				continue
			}
			if skip > 0 {
				continue
			}
			if tag == "a" {
				linkURL = ""
				for tt == html.StartTagToken && hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					if string(k) == "href" {
						linkURL = strings.TrimSpace(string(v))
					}
				}
				continue
			}
			if htmlBlockTags[tag] {
				flush()
			}
		}
	}
	flush()
	return out
}
