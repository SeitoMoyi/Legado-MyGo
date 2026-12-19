//go:build android

package webfetch

import (
	"context"
	"time"

	"github.com/egoist/mygo"

	"legado-mygo/core/net"
)

// pluginJar is Android's only cookie jar, which the login page shares with the
// hidden fetches: those wait until the login ends.
type pluginJar struct{}

func beginLogin(ctx context.Context, _ *mygo.PageOptions) (loginJar, error) {
	if err := plugin.Call(ctx, "loginBegin", map[string]string{}, nil); err != nil {
		pluginJar{}.end() // it may begin yet
		return nil, err
	}
	return pluginJar{}, nil
}

func (pluginJar) list(ctx context.Context, _ string, urls []string) (string, error) {
	var l []string
	if err := plugin.Call(ctx, "loginCookies", map[string][]string{"urls": urls}, &l); err != nil {
		return "", err
	}
	return net.MergeCookies(l...), nil
}

func (pluginJar) end() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = plugin.Call(ctx, "loginEnd", map[string]string{}, nil)
}
