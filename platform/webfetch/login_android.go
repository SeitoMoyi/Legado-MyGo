//go:build android

package webfetch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"legado-mygo/core/net"
)

// pluginJar is Android's only cookie jar, which the login page shares with the
// hidden fetches: those wait until the login ends.
type pluginJar struct{}

func beginPage(ctx context.Context, _ *mygo.PageOptions, rawURL, cookie string) (loginJar, error) {
	domain, err := cookieSeedDomain(rawURL)
	if err != nil {
		return nil, err
	}
	if err := plugin.Call(ctx, "loginBegin", map[string]string{}, nil); err != nil {
		pluginJar{}.end() // it may begin yet
		return nil, err
	}
	if strings.TrimSpace(cookie) != "" {
		parsed := net.ParseCookies(cookie)
		list := make([]string, 0, parsed.Len())
		for _, k := range parsed.Keys() {
			v, _ := parsed.Get(k)
			list = append(list, k+"="+v)
		}
		if err := plugin.Call(ctx, "loginSetCookies", map[string]any{"url": rawURL, "domain": domain, "cookies": list}, nil); err != nil {
			pluginJar{}.end()
			return nil, fmt.Errorf("设置验证网页 Cookie 失败：%w", err)
		}
	}
	return pluginJar{}, nil
}

func (pluginJar) list(ctx context.Context, domain string, urls []string) (string, error) {
	query := make([]string, 0, len(urls)+2)
	if d := strings.TrimPrefix(strings.TrimSpace(domain), "."); d != "" && !strings.Contains(d, ":") {
		query = append(query, "https://"+d+"/", "https://www."+d+"/")
	}
	query = append(query, urls...)
	var l []string
	if err := plugin.Call(ctx, "loginCookies", map[string][]string{"urls": query}, &l); err != nil {
		return "", err
	}
	return net.MergeCookies(l...), nil
}

func (pluginJar) end() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = plugin.Call(ctx, "loginEnd", map[string]string{}, nil)
}
