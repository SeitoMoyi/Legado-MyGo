package source

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"legado-mygo/core/model"
)

// DictSearch runs one dictionary rule for word, following Android's
// DictRule.search: urlRule is an address rule with {{key}} filled in and
// showRule is a content rule run over the response; an empty showRule returns
// the response body as it is.
func (e *Engine) DictSearch(ctx context.Context, rule *model.DictRule, word string) (string, error) {
	if rule == nil {
		return "", errors.New("字典规则为空")
	}
	if strings.TrimSpace(rule.URLRule) == "" {
		return "", errors.New("字典网址规则为空")
	}
	if e == nil {
		return "", errors.New("引擎未就绪")
	}
	// A dictionary rule belongs to no book source: no source cookies or
	// login headers go with its request.
	src := &model.BookSource{URL: "", EnabledCookies: false}
	t := e.task(ctx, src)
	addr, err := t.address(rule.URLRule, withKey(word))
	if err != nil {
		return "", err
	}
	r, err := addr.load("", "")
	if err != nil {
		return "", err
	}
	if r.res != nil && !r.res.OK() {
		return "", fmt.Errorf("服务器返回 HTTP %d", r.res.Status)
	}
	body := r.body
	if strings.TrimSpace(rule.ShowRule) == "" {
		return body, nil
	}
	a := t.analyzer(nil)
	if err := a.setContent(body); err != nil {
		return "", err
	}
	a.base = addr.url
	a.setRedirect(r.url)
	s, err := a.getString(rule.ShowRule)
	if err != nil {
		return "", fmt.Errorf("字典显示规则出错：%w", err)
	}
	return s, nil
}
