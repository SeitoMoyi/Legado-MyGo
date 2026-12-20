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

// ErrUnsupported is wrapped by calls on a source that this program stores but
// does not run, such as audio and image sources.
var ErrUnsupported = errors.New("不支持的书源类型")

func (e *Engine) usable(src *model.BookSource) error {
	if why := src.Unsupported(); why != "" {
		return fmt.Errorf("%w：%s", ErrUnsupported, why)
	}
	return nil
}

// Search looks for books.
func (e *Engine) Search(ctx context.Context, src *model.BookSource, key string, page int) ([]*model.SearchBook, error) {
	if err := e.usable(src); err != nil {
		return nil, err
	}
	return e.task(ctx, src).search(key, page, nil, false)
}

// Explore reads a page of books from one of the source's explore addresses.
func (e *Engine) Explore(ctx context.Context, src *model.BookSource, url string, page int) ([]*model.SearchBook, error) {
	if err := e.usable(src); err != nil {
		return nil, err
	}
	t := e.task(ctx, src)
	l := &listing{t: t, data: &model.Variables{}}
	return l.load(url, withPage(page))
}

type filter func(name, author string) bool

func (t *task) search(key string, page int, keep filter, one bool) ([]*model.SearchBook, error) {
	if jre.IsBlank(t.src.SearchURL) {
		return nil, errors.New("搜索url不能为空")
	}
	l := &listing{t: t, data: &model.Variables{}, search: true, keep: keep, one: one}
	return l.load(t.src.SearchURL, withKey(key), withPage(page))
}

// Find searches for exactly this book.
func (e *Engine) Find(ctx context.Context, src *model.BookSource, name, author string) (*model.SearchBook, error) {
	if err := e.usable(src); err != nil {
		return nil, err
	}
	return e.task(ctx, src).find(name, author)
}

func (t *task) find(name, author string) (*model.SearchBook, error) {
	l, err := t.search(name, 1, func(n, a string) bool { return n == name && a == author }, true)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, fmt.Errorf("未搜索到 %s(%s) 书籍", name, author)
	}
	return l[0], nil
}

// listing reads a list of books.
type listing struct {
	t      *task
	data   *model.Variables
	search bool
	keep   filter
	one    bool // stop at the first book that is kept

	a        *analyzer
	addr     *address
	base     string
	body     string
	moved    bool
	variable string
}

func (l *listing) load(url string, opts ...addressOption) ([]*model.SearchBook, error) {
	t := l.t
	addr, err := t.address(url, append(opts, withBase(t.src.URL), withData(l.data))...)
	if err != nil {
		return nil, err
	}
	r, err := addr.open("", "")
	if err != nil {
		return nil, err
	}
	l.addr, l.base, l.body, l.moved = addr, r.url, r.body, r.redirected() != 0
	out, err := l.read()
	if code, _ := r.status(); len(out) == 0 && t.ctx.Err() == nil && (code < 200 || code > 299) {
		return nil, &StatusError{Code: code}
	}
	return out, err
}

// StatusError says that a page without books came with an error status. Some
// sites send good pages with one, so the books in a page count for more.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("网站返回错误 %d", e.Code) }

func (l *listing) read() ([]*model.SearchBook, error) {
	t := l.t
	t.log("≡获取成功:%s", l.addr.rule)
	t.page(l.body, StateSearchPage)
	a := t.analyzer(l.data)
	if err := a.setContent(l.body); err != nil {
		return nil, err
	}
	a.base = l.base
	a.setRedirect(l.base)
	l.a = a
	if p := t.src.BookURLPattern; p != "" && l.search {
		re, err := jre.CompileRegex(p)
		if err != nil {
			return nil, fmt.Errorf("详情页网址正则有误：%w", err)
		}
		if re.Matches(l.base) {
			t.log("≡链接为详情页")
			return l.single()
		}
	}
	r := t.src.SearchRule()
	if !l.search && !jre.IsBlank(t.src.ExploreRule().BookList) {
		r = t.src.ExploreRule()
	}
	rule, reverse := listRule(r.BookList)
	t.log("┌获取书籍列表")
	items, err := a.getElements(rule)
	if err != nil {
		return nil, fmt.Errorf("书籍列表规则出错：%w", err)
	}
	if len(items) == 0 && t.src.BookURLPattern == "" {
		t.log("└列表为空,按详情页解析")
		return l.single()
	}
	l.variable = l.data.VariableJSON()
	rules := l.compile(r)
	t.log("└列表大小:%d", len(items))
	var out []*model.SearchBook
	seen := map[string]bool{}
	for i, item := range items {
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		b, err := l.item(item, rules, i == 0)
		if err != nil {
			return nil, err
		}
		if b == nil {
			continue
		}
		if b.URL == l.base {
			b.InfoHTML = l.body
		}
		if !seen[b.URL] {
			seen[b.URL] = true
			out = append(out, b)
		}
		if l.one {
			break
		}
	}
	if reverse {
		slices.Reverse(out)
	}
	t.log("◇书籍总数:%d", len(out))
	return out, nil
}

// listRule takes the marks in front of a list rule: "-" turns the list round,
// "+" means nothing here.
func listRule(s string) (rule string, reverse bool) {
	s, reverse = strings.CutPrefix(s, "-")
	return strings.TrimPrefix(s, "+"), reverse
}

// single reads the page as that of one book.
func (l *listing) single() ([]*model.SearchBook, error) {
	t, src := l.t, l.t.src
	b := &model.Book{Origin: src.URL, OriginName: src.Name, OriginOrder: src.CustomOrder, Type: src.BookType(), CanUpdate: true}
	b.SetVariableJSON(l.data.VariableJSON())
	if l.moved {
		b.URL = l.base
	} else {
		b.URL = text.AbsURL(l.addr.url, l.addr.rule)
	}
	l.a.data = b
	if err := t.readInfo(l.a, b, l.body, l.base, l.base, false); err != nil {
		return nil, err
	}
	if l.keep != nil && !l.keep(b.Name, b.Author) || jre.IsBlank(b.Name) {
		return nil, nil
	}
	s := &model.SearchBook{URL: b.URL, Origin: b.Origin, OriginName: b.OriginName, OriginOrder: b.OriginOrder, Type: b.Type,
		Name: b.Name, Author: b.Author, Kind: b.Kind, CoverURL: b.CoverURL, Intro: b.Intro, WordCount: b.WordCount,
		LatestChapterTitle: b.LatestChapterTitle, TocURL: b.TocURL, TocHTML: b.TocHTML, InfoHTML: l.body}
	s.SetVariableJSON(b.VariableJSON())
	t.log("◇书籍总数:1")
	return []*model.SearchBook{s}, nil
}

type itemRules struct{ name, author, kind, words, last, intro, cover, url []*part }

func (l *listing) compile(r *model.ListRule) *itemRules {
	c := func(s string) []*part { return l.a.compile(s, false) }
	return &itemRules{c(r.Name), c(r.Author), c(r.Kind), c(r.WordCount), c(r.LastChapter), c(r.Intro), c(r.CoverURL), c(r.BookURL)}
}

// optional reads a field that may fail without losing the book.
func (t *task) optional(show bool, title string, f func() (string, error)) error {
	t.say(show, "┌获取%s", title)
	s, err := f()
	if err != nil {
		if t.stopped(err) {
			return err
		}
		s = err.Error()
	}
	t.say(show, "└%s", s)
	return nil
}

func (l *listing) item(item any, r *itemRules, show bool) (*model.SearchBook, error) {
	t, a, src := l.t, l.a, l.t.src
	b := &model.SearchBook{Type: src.BookType(), Origin: src.URL, OriginName: src.Name, OriginOrder: src.CustomOrder}
	b.SetVariableJSON(l.variable)
	a.data = b
	if err := a.setContent(item); err != nil {
		return nil, err
	}
	get := func(p []*part) (string, error) { return a.run(p, a.content, false, true) }
	t.say(show, "┌获取书名")
	s, err := get(r.name)
	if err != nil {
		return nil, fmt.Errorf("书名规则出错：%w", err)
	}
	b.Name = text.BookName(s)
	t.say(show, "└%s", b.Name)
	if b.Name == "" {
		return nil, nil
	}
	t.say(show, "┌获取作者")
	if s, err = get(r.author); err != nil {
		return nil, fmt.Errorf("作者规则出错：%w", err)
	}
	b.Author = text.BookAuthor(s)
	t.say(show, "└%s", b.Author)
	if l.keep != nil && !l.keep(b.Name, b.Author) {
		return nil, nil
	}
	if err := errors.Join(
		t.optional(show, "分类", func() (string, error) {
			k, err := a.runList(r.kind, a.content, false)
			if err == nil {
				b.Kind = strings.Join(k, ",")
			}
			return b.Kind, err
		}),
		t.optional(show, "字数", func() (s string, err error) {
			if s, err = get(r.words); err == nil {
				b.WordCount = model.FormatWordCount(s)
			}
			return b.WordCount, err
		}),
		t.optional(show, "最新章节", func() (s string, err error) {
			if s, err = get(r.last); err == nil {
				b.LatestChapterTitle = s
			}
			return s, err
		}),
		t.optional(show, "简介", func() (s string, err error) {
			if s, err = get(r.intro); err == nil {
				b.Intro = text.FormatHTML(s)
			}
			return b.Intro, err
		}),
		t.optional(show, "封面链接", func() (s string, err error) {
			if s, err = get(r.cover); err == nil && s != "" {
				b.CoverURL = text.AbsURL(l.base, s)
			}
			return b.CoverURL, err
		}),
	); err != nil {
		return nil, err
	}
	t.say(show, "┌获取详情页链接")
	if b.URL, err = a.run(r.url, a.content, true, true); err != nil {
		return nil, fmt.Errorf("详情页链接规则出错：%w", err)
	}
	if b.URL == "" {
		b.URL = l.base
	}
	t.say(show, "└%s", b.URL)
	return b, nil
}

// ExploreKind is one entry of the explore page; URL may be "" for a heading.
type ExploreKind struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ExploreKinds lists the explore addresses. A script that makes them runs once
// until Refresh is set.
func (e *Engine) ExploreKinds(ctx context.Context, src *model.BookSource, refresh bool) ([]ExploreKind, error) {
	rule := src.ExploreURL
	if jre.IsBlank(rule) {
		return nil, nil
	}
	key := src.URL + rule
	e.kindsMu.Lock()
	l, ok := e.kinds[key]
	e.kindsMu.Unlock()
	if ok && !refresh {
		return l, nil
	}
	if code, ok := scriptIn(rule); ok {
		v, err := sourceOf(e.task(ctx, src)).evalJS(code, nil)
		if err != nil {
			return nil, fmt.Errorf("发现规则出错：%w", err)
		}
		rule = jre.Trim(toText(orNull(v)))
	}
	l, err := parseKinds(rule)
	if err != nil {
		return nil, err
	}
	e.kindsMu.Lock()
	e.kinds[key] = l
	e.kindsMu.Unlock()
	return l, nil
}

var kindSplit = jre.MustRegex(`(&&|\n)+`)

func parseKinds(s string) (out []ExploreKind, err error) {
	if text.IsJSONArray(s) {
		v, err := jre.ParseJSON(s)
		if err != nil {
			return nil, fmt.Errorf("发现规则不是正确的 JSON：%w", err)
		}
		l, _ := v.([]any)
		for _, x := range l {
			o, ok := x.(*jre.Object)
			if !ok {
				continue
			}
			field := func(k string) string {
				if v, _ := o.Get(k); v != nil {
					return toText(v)
				}
				return ""
			}
			out = append(out, ExploreKind{field("title"), field("url")})
		}
		return out, nil
	}
	for _, k := range kindSplit.Split(s) {
		l := strings.Split(k, "::")
		x := ExploreKind{Title: l[0]}
		if len(l) > 1 {
			x.URL = l[1]
		}
		out = append(out, x)
	}
	return out, nil
}
