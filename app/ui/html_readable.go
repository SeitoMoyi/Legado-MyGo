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

func collapseHTMLText(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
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
		// Trim spaces at the edges of a paragraph.
		for len(cur) > 0 && strings.TrimSpace(cur[0].text) == "" {
			cur = cur[1:]
		}
		for len(cur) > 0 && strings.TrimSpace(cur[len(cur)-1].text) == "" {
			cur = cur[:len(cur)-1]
		}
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
	var linkText strings.Builder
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
			text := collapseHTMLText(string(z.Text()))
			if text == "" {
				continue
			}
			if linkURL != "" {
				if linkText.Len() > 0 && !strings.HasSuffix(linkText.String(), " ") {
					linkText.WriteByte(' ')
				}
				linkText.WriteString(text)
			} else {
				if len(cur) > 0 && !strings.HasSuffix(cur[len(cur)-1].text, " ") {
					text = " " + text
				}
				appendRun(text, "")
			}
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
				if tt == html.StartTagToken && hasAttr {
					linkURL = ""
					linkText.Reset()
					for {
						k, v, more := z.TagAttr()
						if strings.EqualFold(string(k), "href") {
							linkURL = strings.TrimSpace(string(v))
						}
						if !more {
							break
						}
					}
					if linkURL == "" {
						linkText.Reset()
					}
				} else if tt != html.StartTagToken && linkURL != "" {
					text := strings.TrimSpace(linkText.String())
					if text != "" {
						if len(cur) > 0 && !strings.HasSuffix(cur[len(cur)-1].text, " ") {
							cur[len(cur)-1].text += " "
						}
						appendRun(text, linkURL)
					}
					linkURL = ""
					linkText.Reset()
				}
				continue
			}
			if htmlBlockTags[tag] {
				flush()
			}
		}
	}
	flush()
	if len(out) == 0 {
		if text := strings.TrimSpace(collapseHTMLText(src)); text != "" {
			out = append(out, htmlBlock{runs: []htmlRun{{text: text}}})
		}
	}
	return out
}
