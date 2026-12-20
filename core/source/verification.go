package source

import (
	"context"
	"fmt"
	"strings"

	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

// VerificationPage describes the browser page that a source needs.
type VerificationPage struct {
	SourceURL    string
	SourceName   string
	UserAgent    string
	Cookies      string
	AllowBadCert bool
}

// VerificationPage returns the user agent and cookies that a verification
// page for src should use.
func (e *Engine) VerificationPage(ctx context.Context, src *model.BookSource) *VerificationPage {
	if src == nil {
		return nil
	}
	headers := sourceOf(e.task(ctx, src)).headers(true)
	ua, _ := headers.Find("User-Agent")
	return &VerificationPage{
		SourceURL:    src.URL,
		SourceName:   src.Name,
		UserAgent:    ua,
		Cookies:      e.Net.Cookies.Get(src.URL),
		AllowBadCert: src.AllowBadCert,
	}
}

// VerificationImage fetches a CAPTCHA image with the source's headers and
// cookies, confined to the source's registered cookie domain.
func (e *Engine) VerificationImage(ctx context.Context, src *model.BookSource, imageURL string) ([]byte, error) {
	if src == nil {
		return nil, fmt.Errorf("找不到验证码所属书源")
	}
	if !text.IsAbsURL(imageURL) {
		return nil, fmt.Errorf("验证码图片地址不是网页地址：%s", imageURL)
	}
	t := e.task(ctx, src)
	headers := sourceOf(t).headers(true)
	res, err := t.fetch(&net.Request{
		URL:          imageURL,
		Header:       headers,
		UseCookies:   true,
		CookieDomain: src.URL,
		AllowBadCert: src.AllowBadCert,
	})
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return nil, fmt.Errorf("加载验证码图片失败：状态码 %d", res.Status)
	}
	return res.Body, nil
}

// StoreVerificationCookies keeps every non-empty cookie that a verification
// page left for the source's registered domain.
func (e *Engine) StoreVerificationCookies(src *model.BookSource, cookies string) error {
	if src == nil {
		return fmt.Errorf("找不到验证页面所属书源")
	}
	cookies = strings.TrimSpace(cookies)
	if net.ParseCookies(cookies).Len() == 0 {
		return nil
	}
	e.Net.Cookies.Assign(src.URL, cookies)
	return nil
}
