package source

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

// ErrNoChapters means the chapter list came out empty.
var ErrNoChapters = errors.New("目录列表为空")

// Toc reads the chapter list of a book and updates the book's counts. update
// runs the source's preUpdateJs first, as for a book that is already on the
// shelf.
func (e *Engine) Toc(ctx context.Context, src *model.BookSource, b *model.Book, update bool) ([]*model.Chapter, error) {
	if err := e.usable(src); err != nil {
		return nil, err
	}
	t := e.task(ctx, src)
	b.SetSourceType(src.BookType())
	if js := src.TocRule().PreUpdateJS; update && !jre.IsBlank(js) {
		a := t.analyzer(b)
		a.preUpdate = true
		if _, err := a.evalJS(js, nil); err != nil {
			return nil, fmt.Errorf("执行preUpdateJs规则失败：%w", err)
		}
	}
	body, at := b.TocHTML, b.TocURL
	if b.URL != b.TocURL || body == "" {
		addr, err := t.address(b.TocURL, withBase(b.URL), withData(b))
		if err != nil {
			return nil, err
		}
		r, err := addr.open("", "")
		if err != nil {
			return nil, err
		}
		body, at = r.body, r.url
	}
	return t.toc(b, body, at)
}

func (t *task) toc(b *model.Book, body, at string) ([]*model.Chapter, error) {
	t.log("≡获取成功:%s", b.TocURL)
	t.page(body, StateTocPage)
	rule := t.src.TocRule()
	listRule, reverse := listRule(rule.ChapterList)
	r := &tocReader{b, rule, listRule}
	list, next, err := r.page(t, b.TocURL, at, body, true, true)
	if err != nil {
		return nil, err
	}
	switch len(next) {
	case 0:
	case 1:
		seen := []string{at}
		for url := next[0]; url != "" && !slices.Contains(seen, url); {
			seen = append(seen, url)
			res, err := t.open(url, b)
			if err != nil {
				return nil, err
			}
			more, next, err := r.page(t, url, url, res.body, true, false)
			if err != nil {
				return nil, err
			}
			list = append(list, more...)
			if url = ""; len(next) > 0 {
				url = next[0]
			}
		}
		t.log("◇目录总页数:%d", len(seen))
	default:
		t.log("◇并发解析目录,总页数:%d", len(next))
		pages, err := sideBySide(t, next, func(t *task, url string) ([]*model.Chapter, error) {
			res, err := t.open(url, b)
			if err != nil {
				return nil, err
			}
			l, _, err := r.page(t, url, res.url, res.body, false, false)
			return l, err
		})
		if err != nil {
			return nil, err
		}
		for _, p := range pages {
			list = append(list, p...)
		}
	}
	if len(list) == 0 {
		return nil, ErrNoChapters
	}
	// Of chapters with the same address the last in reading order is kept, or
	// the first when the source lists them backwards.
	if !reverse {
		slices.Reverse(list)
	}
	seen := map[string]bool{}
	list = slices.DeleteFunc(list, func(c *model.Chapter) bool {
		dup := seen[c.URL]
		seen[c.URL] = true
		return dup
	})
	if !b.ReverseToc() {
		slices.Reverse(list)
	}
	t.log("◇目录总数:%d", len(list))
	for i, c := range list {
		c.Index = i
	}
	if err := t.formatTitles(rule.FormatJS, list); err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	b.DurChapterTitle = displayTitle(list[clampIndex(b.DurChapterIndex, len(list))])
	if b.TotalChapterNum < len(list) {
		b.LastCheckCount = len(list) - b.TotalChapterNum
		b.LatestChapterTime = now
	}
	b.LastCheckTime = now
	b.TotalChapterNum = len(list)
	b.LatestChapterTitle = displayTitle(list[len(list)-1])
	return list, nil
}

func clampIndex(i, n int) int {
	if i < 0 || i >= n {
		return n - 1
	}
	return i
}

func displayTitle(c *model.Chapter) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(c.Title)
}

// open loads a further page of a book.
func (t *task) open(url string, b *model.Book) (*response, error) {
	a, err := t.address(url, withData(b))
	if err != nil {
		return nil, err
	}
	return a.load("", "")
}

// sideBySide loads pages at the same time and keeps their order. Only one of
// them is read at any moment, because they share the book.
func sideBySide[T any](t *task, urls []string, f func(t *task, url string) (T, error)) ([]T, error) {
	ctx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	out, errs := make([]T, len(urls)), make([]error, len(urls))
	var turn sync.Mutex
	var wg sync.WaitGroup
	free := make(chan struct{}, max(t.e.Threads, 1))
	for i, u := range urls {
		free <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-free; wg.Done() }()
			p := t.fork(ctx)
			p.turn = &turn
			turn.Lock()
			defer turn.Unlock()
			if out[i], errs[i] = f(p, u); errs[i] != nil {
				cancel()
			}
		}()
	}
	wg.Wait()
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	for _, err := range errs { // not the ones that were only cut short
		if err != nil && !errors.Is(err, context.Canceled) {
			return nil, err
		}
	}
	return out, errors.Join(errs...)
}

type tocReader struct {
	book *model.Book
	rule *model.TocRule
	list string
}

func (r *tocReader) page(t *task, base, at, body string, next, show bool) (list []*model.Chapter, urls []string, err error) {
	a := t.analyzer(r.book)
	if err := a.setContent(body); err != nil {
		return nil, nil, err
	}
	a.base = base
	a.setRedirect(at)
	t.say(show, "┌获取目录列表")
	items, err := a.getElements(r.list)
	if err != nil {
		return nil, nil, fmt.Errorf("目录列表规则出错：%w", err)
	}
	t.say(show, "└列表大小:%d", len(items))
	if next && r.rule.NextTocURL != "" {
		t.say(show, "┌获取目录下一页列表")
		l, err := a.getStrings(r.rule.NextTocURL, true)
		if err != nil {
			return nil, nil, fmt.Errorf("目录下一页规则出错：%w", err)
		}
		for _, u := range l {
			if u != at {
				urls = append(urls, u)
			}
		}
		t.say(show, "└%s", strings.Join(urls, "，\n"))
	}
	if len(items) == 0 {
		return nil, urls, nil
	}
	t.say(show, "┌解析目录列表")
	compile := func(s string) []*part { return a.compile(s, false) }
	name, url, vip, pay, time, volume := compile(r.rule.ChapterName), compile(r.rule.ChapterURL), compile(r.rule.IsVip),
		compile(r.rule.IsPay), compile(r.rule.UpdateTime), compile(r.rule.IsVolume)
	for i, item := range items {
		if err := t.ctx.Err(); err != nil {
			return nil, nil, err
		}
		if err := a.setContent(item); err != nil {
			return nil, nil, err
		}
		c := &model.Chapter{BookURL: r.book.URL, BaseURL: at}
		a.chapter = c
		get := func(title string, p []*part) string {
			if err != nil {
				return ""
			}
			var s string
			if s, err = a.run(p, a.content, false, true); err != nil {
				err = fmt.Errorf("%s规则出错：%w", title, err)
			}
			return s
		}
		if s := get("章节名称", name); err == nil {
			c.Title = s
		}
		if s := get("章节链接", url); err == nil {
			c.URL = s
		}
		if s := get("更新时间", time); err == nil {
			c.Tag = s
		}
		c.IsVolume = text.IsTrue(get("卷名标识", volume))
		if err != nil {
			return nil, nil, err
		}
		if c.URL == "" {
			if c.IsVolume {
				c.URL = fmt.Sprint(c.Title, i)
				t.log("⇒一级目录%d未获取到url,使用标题替代", i)
			} else {
				c.URL = base
				t.log("⇒目录%d未获取到url,使用baseUrl替代", i)
			}
		}
		if c.Title == "" {
			continue
		}
		if text.IsTrue(get("VIP标识", vip)) {
			c.IsVip = true
		}
		if text.IsTrue(get("购买标识", pay)) {
			c.IsPay = true
		}
		if err != nil {
			return nil, nil, err
		}
		list = append(list, c)
	}
	t.say(show, "└目录列表解析完成")
	if len(list) == 0 {
		t.say(show, "◇章节列表为空")
		return list, urls, nil
	}
	c := list[0]
	t.say(show, "≡首章信息")
	t.say(show, "◇章节名称:%s", c.Title)
	t.say(show, "◇章节链接:%s", c.URL)
	t.say(show, "◇章节信息:%s", c.Tag)
	t.say(show, "◇是否VIP:%t", c.IsVip)
	t.say(show, "◇是否购买:%t", c.IsPay)
	return list, urls, nil
}

// formatTitles runs formatJs on every title. The scripts share one scope, so
// that they can count with gInt.
func (t *task) formatTitles(js string, list []*model.Chapter) error {
	if jre.IsBlank(js) {
		return nil
	}
	rt, err := t.js()
	if err != nil {
		return err
	}
	s := rt.NewScope(map[string]any{"gInt": 0})
	for i, c := range list {
		rt.SetVar(s, "index", i+1)
		rt.SetVar(s, "chapter", chapterBean{t, c})
		rt.SetVar(s, "title", c.Title)
		v, err := rt.EvalIn(s, js)
		if err != nil {
			if t.stopped(err) {
				return err
			}
			t.log("格式化标题出错, %v", err)
			if errors.Is(err, script.ErrBudget) {
				return nil // it would take as long for every other title
			}
			continue
		}
		if x := rt.Export(v); x != nil {
			c.Title = toText(x)
		}
	}
	return nil
}
