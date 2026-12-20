package source

import (
	"context"
	"fmt"
	"strings"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// DebugResult holds what a full debug run produced at each stage.
type DebugResult struct {
	Search   []*model.SearchBook
	Book     *model.Book
	Chapters []*model.Chapter
	Content  string
}

// DebugSource runs a source as Android's source debugger does:
//   - "http://..." or "https://..." starts at the book page;
//   - "title::url" starts at an explore address;
//   - "++url" starts at the chapter list;
//   - "--url" starts at the chapter text;
//   - anything else searches for key, then reads the first book's info, chapter
//     list and first chapter.
//
// Progress and faults go to Engine.Debug as well as the returned error.
func (e *Engine) DebugSource(ctx context.Context, src *model.BookSource, key string) (*DebugResult, error) {
	if err := e.usable(src); err != nil {
		e.message(src.URL, err.Error(), StateError)
		return nil, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		err := fmt.Errorf("调试关键词不能为空")
		e.message(src.URL, err.Error(), StateError)
		return nil, err
	}
	res := &DebugResult{}
	switch {
	case strings.HasPrefix(key, "++"):
		url := strings.TrimSpace(strings.TrimPrefix(key, "++"))
		if url == "" {
			err := fmt.Errorf("目录页网址不能为空")
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
		e.message(src.URL, "⇒开始访问目录页:"+url, StateInfo)
		res.Book = &model.Book{URL: url, TocURL: url, Origin: src.URL, OriginName: src.Name, Type: src.BookType(), CanUpdate: true}
		if err := e.debugTOC(ctx, src, res); err != nil {
			return res, err
		}
		return res, nil
	case strings.HasPrefix(key, "--"):
		url := strings.TrimSpace(strings.TrimPrefix(key, "--"))
		if url == "" {
			err := fmt.Errorf("正文页网址不能为空")
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
		e.message(src.URL, "⇒开始访问正文页:"+url, StateInfo)
		res.Book = &model.Book{URL: url, TocURL: url, Origin: src.URL, OriginName: src.Name, Type: src.BookType(), CanUpdate: true}
		chapter := &model.Chapter{Title: "调试", URL: url}
		return e.debugContent(ctx, src, res, chapter, "")
	case text.IsAbsURL(key):
		e.message(src.URL, "︾开始解析详情页", StateInfo)
		res.Book = &model.Book{URL: key, Origin: src.URL, OriginName: src.Name, Type: src.BookType(), CanUpdate: true}
	case strings.Contains(key, "::"):
		e.message(src.URL, "︾开始解析发现页", StateInfo)
		_, url, _ := strings.Cut(key, "::")
		list, err := e.Explore(ctx, src, url, 1)
		if err != nil {
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
		res.Search = list
		if len(list) == 0 {
			err := fmt.Errorf("发现列表为空")
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
		res.Book = list[0].Book()
	default:
		e.message(src.URL, "︾开始解析搜索页", StateInfo)
		list, err := e.Search(ctx, src, key, 1)
		if err != nil {
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
		res.Search = list
		if len(list) == 0 {
			err := fmt.Errorf("搜索列表为空")
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
		res.Book = list[0].Book()
	}

	if res.Book.TocURL != "" {
		e.message(src.URL, "≡已获取目录链接,跳过详情页", StateInfo)
	} else {
		e.message(src.URL, "︾开始解析详情页", StateInfo)
		if err := e.Info(ctx, src, res.Book, false); err != nil {
			e.message(src.URL, err.Error(), StateError)
			return res, err
		}
	}

	if err := e.debugTOC(ctx, src, res); err != nil {
		return res, err
	}
	return res, nil
}

func (e *Engine) debugTOC(ctx context.Context, src *model.BookSource, res *DebugResult) error {
	e.message(src.URL, "︾开始解析目录页", StateInfo)
	chapters, err := e.Toc(ctx, src, res.Book, false)
	if err != nil {
		e.message(src.URL, err.Error(), StateError)
		return err
	}
	res.Chapters = chapters
	if len(chapters) == 0 {
		err := ErrNoChapters
		e.message(src.URL, err.Error(), StateError)
		return err
	}

	first := chapters[0]
	var next string
	for i, c := range chapters {
		if !c.IsVolume {
			first = c
			if i+1 < len(chapters) {
				next = chapters[i+1].URL
			}
			break
		}
	}
	if next == "" {
		next = first.URL
	}
	_, err = e.debugContent(ctx, src, res, first, next)
	return err
}

func (e *Engine) debugContent(ctx context.Context, src *model.BookSource, res *DebugResult, chapter *model.Chapter, next string) (*DebugResult, error) {
	e.message(src.URL, "︾开始解析正文页", StateInfo)
	content, err := e.Content(ctx, src, res.Book, chapter, next)
	if err != nil {
		e.message(src.URL, err.Error(), StateError)
		return res, err
	}
	res.Content = content
	e.message(src.URL, "≡调试完成", StateDone)
	return res, nil
}
