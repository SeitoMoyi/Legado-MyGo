//go:build android

package webfetch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"legado-mygo/core/host"
	"legado-mygo/core/net"
)

type androidRequest struct {
	ID           string            `json:"id"`
	URL          string            `json:"url"`
	HTML         string            `json:"html,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	JS           string            `json:"js,omitempty"`
	SourceRegex  string            `json:"sourceRegex,omitempty"`
	Override     string            `json:"override,omitempty"`
	DelayMS      int64             `json:"delay,omitempty"`
	BlockImages  bool              `json:"blockImages,omitempty"`
	AllowSSL     bool              `json:"allowSsl,omitempty"`
	AllowCookies bool              `json:"allowCookies"`
	CookieURL    string            `json:"cookieUrl,omitempty"`
	Cookies      []string          `json:"cookies,omitempty"`
}

type androidResponse struct {
	URL    string `json:"url"`
	Body   string `json:"body"`
	Cookie string `json:"cookie"`
}

var (
	plugin   = mygo.Native("webfetch")
	uaOnce   sync.Once
	cachedUA string
)

func (f *Fetcher) UserAgent() string {
	uaOnce.Do(func() {
		var ua string
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := plugin.Call(ctx, "userAgent", map[string]string{}, &ua); err == nil && ua != "" {
			cachedUA = ua
		}
	})
	if cachedUA != "" {
		return cachedUA
	}
	if f.Client != nil && f.Client.UserAgent != "" {
		return f.Client.UserAgent
	}
	return net.DefaultUserAgent
}

func (f *Fetcher) Load(ctx context.Context, p *host.WebPage) (string, string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}

	// Only pass and accept cookies for targets in the source's own registered domain.
	// WebFetchPlugin clears Android's process-global CookieManager before and after
	// every serialized job, so cross-source fetches start completely cookie-free.
	allowCookies := p.URL != "" && sameCookieDomain(p.SourceKey, p.URL)
	var seedCookies []string
	if allowCookies && f.Client != nil && f.Client.Cookies != nil {
		if existing := f.Client.Cookies.Get(p.URL); existing != "" {
			for _, part := range strings.Split(existing, ";") {
				if kv := strings.TrimSpace(part); kv != "" {
					seedCookies = append(seedCookies, kv)
				}
			}
		}
	}

	_, hdrs, _ := headerMap(p.Header)
	req := androidRequest{
		ID:           nextJobID(),
		URL:          p.URL,
		HTML:         p.HTML,
		Headers:      hdrs,
		JS:           p.JS,
		SourceRegex:  p.SourceRegex,
		Override:     p.OverrideURLRegex,
		DelayMS:      settle.Milliseconds() + p.DelayMS,
		BlockImages:  p.SourceRegex == "",
		AllowSSL:     p.AllowBadCert,
		AllowCookies: allowCookies,
		CookieURL:    p.URL,
		Cookies:      seedCookies,
	}

	stop := context.AfterFunc(ctx, func() {
		_ = plugin.Call(context.Background(), "cancel", map[string]string{"id": req.ID}, nil)
	})
	defer stop()

	var out androidResponse
	err := plugin.Call(ctx, "fetch", req, &out)
	var ne *mygo.NativeError
	if errors.As(err, &ne) && ne.Code == "Gone" && ctx.Err() == nil {
		time.Sleep(200 * time.Millisecond)
		err = plugin.Call(ctx, "fetch", req, &out)
	}
	if err != nil {
		if errors.As(err, &ne) && ne.Code == "Ssl" {
			return "", "", fmt.Errorf("%w：%s", net.ErrCertificate, ne.Message)
		}
		return "", "", err
	}

	finalURL := out.URL
	if finalURL == "" {
		finalURL = p.URL
	}
	if allowCookies && f.Client != nil && f.Client.Cookies != nil && out.Cookie != "" && sameCookieDomain(p.SourceKey, finalURL) {
		f.Client.Cookies.Replace(finalURL, out.Cookie)
	}
	return finalURL, out.Body, nil
}
