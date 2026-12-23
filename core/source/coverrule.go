package source

import (
	"context"
	"fmt"
	"strings"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// SearchCoverRule searches with the cover rule and returns the cover URL it
// finds for book. When the rule is off or incomplete it returns "", nil.
func (e *Engine) SearchCoverRule(ctx context.Context, rule *model.CoverRule, book *model.Book) (string, error) {
	if rule == nil || !rule.Active() || book == nil || e == nil {
		return "", nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cookies := false
	if rule.EnabledCookies != nil {
		cookies = *rule.EnabledCookies
	}
	src := &model.BookSource{
		URL:            rule.SearchURL,
		Name:           rule.SearchURL,
		SearchURL:      rule.SearchURL,
		Header:         rule.Header,
		JSLib:          rule.JSLib,
		ConcurrentRate: rule.ConcurrentRate,
		LoginURL:       rule.LoginURL,
		LoginUI:        rule.LoginUI,
		EnabledCookies: cookies,
	}
	t := e.task(ctx, src)
	addr, err := t.address(rule.SearchURL, withKey(book.Name), withPage(1), withData(book))
	if err != nil {
		return "", err
	}
	r, err := addr.open("", "")
	if err != nil {
		return "", err
	}
	if code, _ := r.status(); (code < 200 || code > 299) && strings.TrimSpace(r.body) == "" {
		return "", &StatusError{Code: code}
	}
	a := t.analyzer(book)
	if err := a.setContent(r.body); err != nil {
		return "", err
	}
	a.base = r.url
	a.setRedirect(r.url)
	u, err := a.getURL(rule.CoverRule)
	if err != nil {
		return "", fmt.Errorf("封面规则出错：%w", err)
	}
	u = strings.TrimSpace(u)
	if u == "" || u == a.base {
		return "", nil
	}
	if text.IsAbsURL(u) || strings.HasPrefix(u, "data:") {
		return u, nil
	}
	return u, nil
}
