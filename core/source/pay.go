package source

import (
	"context"
	"errors"
	"strings"

	"legado-mygo/core/model"
)

// PayAction runs a source's payAction rule for a chapter, as Android's
// ReadBookActivity.payAction does. Only an explicit user tap may call it.
func (e *Engine) PayAction(ctx context.Context, src *model.BookSource, b *model.Book, c *model.Chapter) (string, error) {
	if err := e.usable(src); err != nil {
		return "", err
	}
	if c == nil {
		return "", errors.New("章节不存在")
	}
	rule := strings.TrimSpace(src.ContentRule().PayAction)
	if rule == "" {
		return "", errors.New("未设置购买规则")
	}
	t := e.task(ctx, src)
	a := t.analyzer(b)
	a.base = c.URL
	a.setRedirect(c.URL)
	a.chapter = c
	v, err := a.evalJS(rule, nil)
	if err != nil {
		return "", err
	}
	return toText(v), nil
}
