package source

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// ErrNoContent means the text of a chapter came out empty.
var ErrNoContent = errors.New("内容为空")

// Content reads the text of a chapter. next is the address of the chapter
// after it, where a text of several pages ends; "" looks it up in the stored
// chapter list. Nothing is stored.
func (e *Engine) Content(ctx context.Context, src *model.BookSource, b *model.Book, c *model.Chapter, next string) (string, error) {
	if err := e.usable(src); err != nil {
		return "", err
	}
	t := e.task(ctx, src)
	rule := src.ContentRule()
	if rule.Content == "" {
		t.log("⇒正文规则为空,使用章节链接:%s", c.URL)
		return c.URL, nil
	}
	if c.IsVolume && strings.HasPrefix(c.URL, c.Title) {
		t.log("⇒一级目录正文不解析规则")
		return c.Tag, nil
	}
	url := chapterURL(c)
	body, at, status := b.TocHTML, url, 0
	if c.URL != b.URL || body == "" {
		addr, err := t.address(url, withBase(b.TocURL), withData(b), withChapter(c))
		if err != nil {
			return "", err
		}
		r, err := addr.open(rule.WebJS, rule.SourceRegex)
		if err != nil {
			return "", err
		}
		body, at = r.body, r.url
		if r.res != nil {
			status = r.res.Status
		}
	}
	if next == "" {
		if n, err := e.Store.Chapter(b.URL, c.Index+1); err == nil && n != nil {
			next = n.URL
		} else if n, err := e.Store.Chapter(b.URL, 0); err == nil && n != nil {
			next = n.URL
		}
	}
	r := &contentReader{b, c, rule, next}
	s, err := r.read(t, url, at, body)
	if errors.Is(err, ErrNoContent) && status != 0 && (status < 200 || status > 299) {
		return "", &StatusError{Code: status}
	}
	return s, err
}

type contentReader struct {
	book *model.Book
	ch   *model.Chapter
	rule *model.ContentRule
	next string
}

func (r *contentReader) analyzer(t *task, base, at, body string) (*analyzer, error) {
	a := t.analyzer(r.book)
	if err := a.setContent(body); err != nil {
		return nil, err
	}
	a.base, a.chapter, a.next = base, r.ch, nilIfEmpty(r.next)
	a.setRedirect(at)
	return a, nil
}

func (r *contentReader) read(t *task, base, at, body string) (string, error) {
	t.log("≡获取成功:%s", base)
	t.page(body, StateContentPage)
	a, err := r.analyzer(t, base, at, body)
	if err != nil {
		return "", err
	}
	if !jre.IsBlank(r.rule.Title) {
		s, err := a.getString(r.rule.Title)
		if err != nil {
			if t.stopped(err) {
				return "", err
			}
			t.log("获取标题出错, %v", err)
		} else if !jre.IsBlank(s) {
			r.ch.Title = s
		}
	}
	s, next, err := r.page(t, base, at, body, true, true)
	if err != nil {
		return "", err
	}
	parts := []string{s}
	if len(next) == 1 {
		seen := []string{at}
		for url := next[0]; url != "" && !slices.Contains(seen, url); {
			if r.next != "" && text.AbsURL(at, url) == text.AbsURL(at, r.next) {
				break
			}
			seen = append(seen, url)
			res, err := t.open(url, r.book)
			if err != nil {
				return "", err
			}
			s, next, err := r.page(t, url, res.url, res.body, true, false)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
			if url = ""; len(next) > 0 {
				url = next[0]
			}
			t.log("第%d页完成", len(parts))
		}
		t.log("◇本章总页数:%d", len(seen))
	} else if len(next) > 1 {
		t.log("◇并发解析正文,总页数:%d", len(next))
		more, err := sideBySide(t, next, func(t *task, url string) (string, error) {
			res, err := t.open(url, r.book)
			if err != nil {
				return "", err
			}
			s, _, err := r.page(t, url, res.url, res.body, false, false)
			return s, err
		})
		if err != nil {
			return "", err
		}
		parts = append(parts, more...)
	}
	out := strings.Join(parts, "\n")
	if rule := r.rule.ReplaceRegex; rule != "" {
		out = eachLine(out, jre.TrimSpace)
		if out, err = a.run(a.cached(rule), out, false, true); err != nil {
			return "", fmt.Errorf("全文替换规则出错：%w", err)
		}
		out = eachLine(out, func(s string) string { return "　　" + s })
	}
	t.log("┌获取章节名称")
	t.log("└%s", r.ch.Title)
	t.log("┌获取正文内容")
	t.log("└\n%s", out)
	if !r.ch.IsVolume && jre.IsBlank(out) {
		return "", ErrNoContent
	}
	return out, nil
}

func eachLine(s string, f func(string) string) string {
	l := strings.Split(s, "\n")
	for i := range l {
		l[i] = f(l[i])
	}
	return strings.Join(l, "\n")
}

func (r *contentReader) page(t *task, base, at, body string, next, show bool) (string, []string, error) {
	a, err := r.analyzer(t, base, at, body)
	if err != nil {
		return "", nil, err
	}
	s, err := a.run(a.cached(r.rule.Content), a.content, false, false)
	if err != nil {
		return "", nil, fmt.Errorf("正文规则出错：%w", err)
	}
	s = text.FormatKeepImages(s, a.redirect)
	if strings.Contains(s, "&") {
		s = jre.UnescapeHTML(s)
	}
	if !next || r.rule.NextContentURL == "" {
		return s, nil, nil
	}
	t.say(show, "┌获取正文下一页链接")
	l, err := a.getStrings(r.rule.NextContentURL, true)
	if err != nil {
		return "", nil, fmt.Errorf("正文下一页规则出错：%w", err)
	}
	t.say(show, "└%s", strings.Join(l, "，"))
	return s, l, nil
}
