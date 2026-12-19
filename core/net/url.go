// Package net sends every request the engine makes: one client, one cookie
// store, one place that limits how often a site is asked.
package net

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

const (
	pathEscape  = " \"<>^`{}|/\\?#"
	queryEscape = " \"'<>#"
)

// canonical escapes what may not stand in a part of an address. Escapes that
// are already there are kept, as OkHttp does.
func canonical(s, escape string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\t' || c == '\n' || c == '\f' || c == '\r':
		case c < 0x20 || c >= 0x7f || strings.IndexByte(escape, c) >= 0:
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// address is an http or https address in the form that goes on the wire.
type address struct {
	scheme, user, host string // host includes a port that is not the default
	path, query        string
	hasQuery           bool
	fragment           string
}

// parseAddress reads what people and rules write as OkHttp does: characters
// that are not allowed are escaped instead of refused.
func parseAddress(s string) (*address, error) {
	s = strings.Trim(s, "\t\n\f\r ")
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return nil, fmt.Errorf("网址缺少 http:// 或 https://：%s", brief(s))
	}
	a := &address{scheme: strings.ToLower(s[:i])}
	if a.scheme != "http" && a.scheme != "https" {
		return nil, fmt.Errorf("网址必须以 http:// 或 https:// 开头：%s", brief(s))
	}
	s = strings.TrimLeft(s[i+1:], `/\`)
	end := strings.IndexAny(s, `/\?#`)
	if end < 0 {
		end = len(s)
	}
	auth := s[:end]
	s = s[end:]
	if j := strings.LastIndexByte(auth, '@'); j >= 0 {
		a.user, auth = auth[:j], auth[j+1:]
	}
	if err := a.setHost(auth); err != nil {
		return nil, err
	}
	a.setRest(s, "/")
	return a, nil
}

func brief(s string) string {
	if r := []rune(s); len(r) > 100 {
		return string(r[:100]) + "…"
	}
	return s
}

func (a *address) setHost(h string) error {
	port := ""
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.HasSuffix(h, "]") {
		h, port = h[:i], h[i+1:]
	}
	if h == "" {
		return errors.New("网址缺少主机名")
	}
	if !strings.HasPrefix(h, "[") {
		if u, err := url.PathUnescape(h); err == nil {
			h = u
		}
		ascii, err := idna.Lookup.ToASCII(h)
		if err != nil {
			// Names with "_" are not valid but are in use.
			if ascii, err = idna.Punycode.ToASCII(strings.ToLower(h)); err != nil || strings.ContainsAny(h, " <>\"{}|^`") {
				return fmt.Errorf("主机名无效：%s", h)
			}
		}
		h = ascii
	}
	a.host = h
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("端口无效：%s", port)
		}
		if !(a.scheme == "http" && n == 80 || a.scheme == "https" && n == 443) {
			a.host = net.JoinHostPort(strings.Trim(h, "[]"), strconv.Itoa(n))
		}
	}
	return nil
}

// setRest reads path, query and fragment; a relative path starts from base.
func (a *address) setRest(s, base string) {
	s, frag, _ := strings.Cut(s, "#")
	a.fragment = frag
	path, query, has := strings.Cut(s, "?")
	a.query, a.hasQuery = canonical(query, queryEscape), has
	if path == "" {
		a.path = base
		return
	}
	path = strings.ReplaceAll(path, `\`, "/")
	segs := []string{""}
	if path[0] != '/' {
		segs = strings.Split(base, "/")[1:]
	} else {
		path = path[1:]
	}
	segs = segs[:len(segs)-1]
	parts := strings.Split(path, "/")
	for i, p := range parts {
		last := i == len(parts)-1
		p = canonical(p, pathEscape)
		switch l := strings.ToLower(p); {
		case l == "." || l == "%2e":
			if last {
				segs = append(segs, "")
			}
		case l == ".." || l == "%2e." || l == ".%2e" || l == "%2e%2e":
			if len(segs) > 0 {
				segs = segs[:len(segs)-1]
			}
			if last {
				segs = append(segs, "")
			}
		default:
			segs = append(segs, p)
		}
	}
	a.path = "/" + strings.Join(segs, "/")
}

// resolve follows a Location header.
func (a *address) resolve(ref string) (*address, error) {
	ref = strings.Trim(ref, "\t\n\f\r ")
	if i := strings.IndexAny(ref, ":/\\?#"); i > 0 && ref[i] == ':' {
		return parseAddress(ref)
	}
	if strings.HasPrefix(ref, "//") || strings.HasPrefix(ref, `\\`) {
		return parseAddress(a.scheme + ":" + ref)
	}
	n := &address{scheme: a.scheme, user: a.user, host: a.host}
	n.setRest(ref, a.path)
	if ref == "" || ref[0] == '#' {
		n.query, n.hasQuery = a.query, a.hasQuery
	}
	return n, nil
}

func (a *address) String() string {
	s := a.scheme + "://"
	if a.user != "" {
		s += a.user + "@"
	}
	s += a.host + a.path
	if a.hasQuery {
		s += "?" + a.query
	}
	if a.fragment != "" {
		s += "#" + a.fragment
	}
	return s
}

// url is the same address for net/http, set so that nothing is escaped twice.
// proxied is for a plain request through an HTTP proxy, which wants the whole
// address.
func (a *address) url(proxied bool) *url.URL {
	u := &url.URL{Scheme: a.scheme, Host: a.host, RawQuery: a.query, ForceQuery: a.hasQuery && a.query == ""}
	switch {
	case proxied:
		u.Opaque = "//" + a.host + a.path
	case strings.HasPrefix(a.path, "//"):
		u.RawPath = a.path
		u.Path, _ = url.PathUnescape(a.path)
	default:
		u.Opaque = a.path
	}
	return u
}

// Normalize returns an address as it is sent.
func Normalize(s string) (string, error) {
	a, err := parseAddress(s)
	if err != nil {
		return "", err
	}
	return a.String(), nil
}
