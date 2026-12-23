package source

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// Info fills in a book from its page. With rename unset, or if the source does
// not allow it, a name and author that are already there stay.
func (e *Engine) Info(ctx context.Context, src *model.BookSource, b *model.Book, rename bool) error {
	if err := e.usable(src); err != nil {
		return err
	}
	return e.task(ctx, src).info(b, rename)
}

func (t *task) info(b *model.Book, rename bool) error {
	b.SetSourceType(t.src.BookType())
	body, at := b.InfoHTML, b.URL
	if body == "" {
		addr, err := t.address(b.URL, withBase(t.src.URL), withData(b))
		if err != nil {
			return err
		}
		r, err := addr.open("", "")
		if err != nil {
			return err
		}
		body, at = r.body, r.url
	}
	t.log("≡获取成功:%s", b.URL)
	t.page(body, StateInfoPage)
	a := t.analyzer(b)
	if err := a.setContent(body); err != nil {
		return err
	}
	a.base = b.URL
	a.setRedirect(at)
	return t.readInfo(a, b, body, b.URL, at, rename)
}

func (t *task) readInfo(a *analyzer, b *model.Book, body, base, redirect string, rename bool) error {
	r := t.src.InfoRule()
	if !jre.IsBlank(r.Init) {
		t.log("≡执行详情页初始化规则")
		v, err := a.getElement(r.Init)
		if err == nil {
			err = a.setContent(v)
		}
		if err != nil {
			return fmt.Errorf("详情页初始化规则出错：%w", err)
		}
	}
	rename = rename && !jre.IsBlank(r.CanRename)
	required := func(title, rule string, clean func(string) string, p *string) error {
		t.log("┌获取%s", title)
		s, err := a.getString(rule)
		if err != nil {
			return fmt.Errorf("%s规则出错：%w", title, err)
		}
		s = clean(s)
		if s != "" && (rename || *p == "") {
			*p = s
		}
		t.log("└%s", s)
		return nil
	}
	if err := required("书名", r.Name, text.BookName, &b.Name); err != nil {
		return err
	}
	if err := required("作者", r.Author, text.BookAuthor, &b.Author); err != nil {
		return err
	}
	field := func(title, rule string, clean func(string) string, p *string) error {
		return t.optional(true, title, func() (string, error) {
			s, err := a.getString(rule)
			if err != nil {
				return "", err
			}
			if clean != nil {
				s = clean(s)
			}
			if s != "" {
				*p = s
			}
			return s, nil
		})
	}
	if err := errors.Join(
		t.optional(true, "分类", func() (string, error) {
			l, err := a.getStrings(r.Kind, false)
			s := strings.Join(l, ",")
			if err == nil && s != "" {
				b.Kind = s
			}
			return s, err
		}),
		field("字数", r.WordCount, model.FormatWordCount, &b.WordCount),
		field("最新章节", r.LastChapter, nil, &b.LatestChapterTitle),
		field("简介", r.Intro, text.FormatHTML, &b.Intro),
		field("封面链接", r.CoverURL, func(s string) string {
			if s == "" {
				return ""
			}
			return text.AbsURL(redirect, s)
		}, &b.CoverURL),
	); err != nil {
		return err
	}
	if b.Type&model.BookWebFile != 0 {
		t.log("┌获取文件下载链接")
		urls, err := a.getStrings(r.DownloadURLs, true)
		if err != nil {
			return fmt.Errorf("下载链接规则出错：%w", err)
		}
		if len(urls) == 0 {
			t.log("└")
			return errors.New("下载链接为空")
		}
		b.DownloadURLs = urls
		t.log("└%s", strings.Join(urls, "，\n"))
		return nil
	}
	b.DownloadURLs = nil
	t.log("┌获取目录链接")
	s, err := a.getURL(r.TocURL)
	if err != nil {
		return fmt.Errorf("目录链接规则出错：%w", err)
	}
	if s == "" {
		s = base
	}
	if b.TocURL = s; s == base {
		b.TocHTML = body
	}
	t.log("└%s", b.TocURL)
	return nil
}
