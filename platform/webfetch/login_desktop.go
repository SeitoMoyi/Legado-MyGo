//go:build !android

package webfetch

import (
	"context"
	"strings"

	"github.com/egoist/mygo"

	"legado-mygo/core/net"
)

// sessionJar is a session of the login page alone, which goes with it.
type sessionJar struct{ s *mygo.Session }

func beginPage(_ context.Context, p *mygo.PageOptions, rawURL, cookie string) (loginJar, error) {
	p.Session = mygo.NewEphemeralSession()
	if strings.TrimSpace(cookie) != "" {
		domain, err := cookieSeedDomain(rawURL)
		if err != nil {
			return nil, err
		}
		parsed := net.ParseCookies(cookie)
		for _, k := range parsed.Keys() {
			v, _ := parsed.Get(k)
			if err := p.Session.Cookies.Set(mygo.Cookie{Name: k, Value: v, Domain: domain, Path: "/", Secure: strings.HasPrefix(strings.ToLower(rawURL), "https:")}); err != nil {
				return nil, err
			}
		}
	}
	return sessionJar{p.Session}, nil
}

func (j sessionJar) list(_ context.Context, domain string, urls []string) (string, error) {
	out, err := j.get(mygo.CookieFilter{Domain: domain})
	if err != nil {
		return "", err
	}
	for _, u := range urls {
		s, err := j.get(mygo.CookieFilter{URL: u})
		if err != nil {
			return "", err
		}
		out = net.MergeCookies(out, s)
	}
	return out, nil
}

func (j sessionJar) get(f mygo.CookieFilter) (string, error) {
	cs, err := j.s.Cookies.List(f)
	if err != nil {
		return "", err
	}
	l := make([]string, len(cs))
	for i, c := range cs {
		l[i] = c.Name + "=" + c.Value
	}
	return strings.Join(l, "; "), nil
}

func (sessionJar) end() {}
