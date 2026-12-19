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

// DebugSource runs a source end-to-end as Android's source debugger does:
//   - "http://..." or "https://..." starts at the book page;
//   - "title::url" starts at an explore address;
//   - anything else searches for key, then reads the first book's info, chapter
//     list and first chapter.
//
// Progress and faults go to Engine.Debug as well as the returned error.
func (e *Engine) DebugSource(ctx context.Context, src *model.BookSource, key string) (*DebugResult, error) {
	if err := e.usable(src); err != nil {
		e.message(src.URL, err.Error(), StateError)
		return nil, err
	}
	res := &DebugResult{}
	switch {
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

	e.message(src.URL, "︾开始解析详情页", StateInfo)
	if err := e.Info(ctx, src, res.Book, false); err != nil {
		e.message(src.URL, err.Error(), StateError)
		return res, err
	}

	e.message(src.URL, "︾开始解析目录页", StateInfo)
	chapters, err := e.Toc(ctx, src, res.Book, false)
	if err != nil {
		e.message(src.URL, err.Error(), StateError)
		return res, err
	}
	res.Chapters = chapters

	var first *model.Chapter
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
	if first == nil {
		first = chapters[0]
	}

	e.message(src.URL, "︾开始解析正文页", StateInfo)
	content, err := e.Content(ctx, src, res.Book, first, next)
	if err != nil {
		e.message(src.URL, err.Error(), StateError)
		return res, err
	}
	res.Content = content
	e.message(src.URL, "≡调试完成", StateDone)
	return res, nil
}
