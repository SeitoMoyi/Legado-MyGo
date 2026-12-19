package jre

import (
	"fmt"
	"strconv"
	"strings"
)

// URL is java.net.URL as Android implements it. It differs from net/url where
// rules depend on it: nothing is escaped or rejected, and dot segments are
// always removed. Ported from AOSP libcore (see NOTICE.md).
type URL struct {
	Protocol string
	Host     string
	Port     int // -1 when not given
	UserInfo string
	Path     string
	Query    string
	Ref      string

	authority                             string
	hasAuthority, hasQuery, hasRef, hasUI bool
}

func validProtocol(s string) bool {
	if s == "" || !letter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !letter(c) && (c < '0' || c > '9') && c != '.' && c != '+' && c != '-' {
			return false
		}
	}
	return true
}

func letter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

var knownProtocols = map[string]bool{"http": true, "https": true, "file": true, "ftp": true, "jar": true}

// ParseURL is new URL(base, spec); base may be nil.
func ParseURL(base *URL, spec string) (*URL, error) {
	original := spec
	spec = Trim(spec)
	if len(spec) >= 4 && strings.EqualFold(spec[:4], "url:") {
		spec = spec[4:]
	}
	u := &URL{Port: -1}
	proto := ""
	if !strings.HasPrefix(spec, "#") {
		if i := strings.IndexAny(spec, ":/"); i >= 0 && spec[i] == ':' {
			if p := strings.ToLower(spec[:i]); validProtocol(p) {
				proto = p
				spec = spec[i+1:]
			}
		}
	}
	relative := false
	if base != nil && (proto == "" || proto == base.Protocol) {
		if proto == "" || strings.HasPrefix(base.Path, "/") {
			*u = *base
			u.Ref, u.hasRef = "", false
			u.Query, u.hasQuery = "", false
			relative = true
			proto = base.Protocol
		}
	}
	if proto == "" {
		return nil, fmt.Errorf("no protocol: %s", original)
	}
	if !knownProtocols[proto] {
		return nil, fmt.Errorf("unknown protocol: %s", proto)
	}
	u.Protocol = proto
	if i := strings.IndexByte(spec, '#'); i >= 0 {
		u.Ref, u.hasRef = spec[i+1:], true
		spec = spec[:i]
	}
	if relative && spec == "" {
		u.Query, u.hasQuery = base.Query, base.hasQuery
		if !u.hasRef {
			u.Ref, u.hasRef = base.Ref, base.hasRef
		}
	}
	return u, u.parse(spec)
}

func (u *URL) parse(spec string) error {
	querySet := false
	if q := strings.IndexByte(spec, '?'); q >= 0 {
		u.Query, u.hasQuery = spec[q+1:], true
		spec = spec[:q]
		querySet = true
	}
	if strings.HasPrefix(spec, "//") {
		rest := spec[2:]
		i := strings.IndexAny(rest, `/\`)
		if i < 0 {
			i = len(rest)
		}
		if err := u.setAuthority(rest[:i]); err != nil {
			return err
		}
		spec = rest[i:]
		u.Path = ""
		if !querySet {
			u.Query, u.hasQuery = "", false
		}
	}
	if spec != "" {
		switch {
		case spec[0] == '/' || spec[0] == '\\':
			u.Path = spec
		case u.Path != "":
			i := strings.LastIndexByte(u.Path, '/')
			sep := ""
			if i == -1 && u.hasAuthority {
				sep = "/"
			}
			u.Path = u.Path[:i+1] + sep + spec
		case u.hasAuthority:
			u.Path = "/" + spec
		default:
			u.Path = spec
		}
	}
	u.Path = removeDots(u.Path)
	return nil
}

func (u *URL) setAuthority(a string) error {
	u.authority, u.hasAuthority = a, true
	u.Host, u.Port, u.UserInfo, u.hasUI = a, -1, "", false
	if i := strings.IndexByte(a, '@'); i >= 0 {
		if i != strings.LastIndexByte(a, '@') {
			u.Host = ""
			return nil
		}
		u.UserInfo, u.hasUI, u.Host = a[:i], true, a[i+1:]
	}
	port := ""
	if strings.HasPrefix(u.Host, "[") {
		i := strings.IndexByte(u.Host, ']')
		if i <= 2 {
			return fmt.Errorf("Invalid authority field: %s", a)
		}
		rest := u.Host[i+1:]
		u.Host = u.Host[:i+1]
		if rest != "" && rest[0] != ':' {
			return fmt.Errorf("Invalid authority field: %s", a)
		}
		port = strings.TrimPrefix(rest, ":")
	} else if h, p, ok := strings.Cut(u.Host, ":"); ok {
		u.Host, port = h, p
	}
	if port == "" {
		return nil
	}
	n, err := strconv.ParseInt(port, 10, 32)
	if err != nil || port[0] < '0' || port[0] > '9' {
		return fmt.Errorf("invalid port: %s", port)
	}
	u.Port = int(n)
	return nil
}

func removeDots(p string) string {
	for {
		i := strings.Index(p, "/./")
		if i < 0 {
			break
		}
		p = p[:i] + p[i+2:]
	}
	i := 0
	for {
		j := strings.Index(p[min(i, len(p)):], "/../")
		if j < 0 {
			break
		}
		i += j
		if i == 0 {
			p = p[3:]
			continue
		}
		limit := strings.LastIndexByte(p[:i], '/')
		if limit >= 0 && !strings.HasPrefix(p[limit:], "/../") {
			p = p[:limit] + p[i+3:]
			i = 0
		} else {
			i += 3
		}
	}
	for strings.HasSuffix(p, "/..") {
		i := strings.Index(p, "/..")
		limit := strings.LastIndexByte(p[:i], '/')
		if limit < 0 {
			break
		}
		p = p[:limit+1]
	}
	if strings.HasPrefix(p, "./") && len(p) > 2 {
		p = p[2:]
	}
	if strings.HasSuffix(p, "/.") {
		p = p[:len(p)-1]
	}
	return strings.TrimSuffix(p, "?")
}

// File is the path with the query.
func (u *URL) File() string {
	if u.hasQuery && u.Query != "" {
		return u.Path + "?" + u.Query
	}
	return u.Path
}

// Authority is the host with the user and the port, as written.
func (u *URL) Authority() string { return u.authority }

// DefaultPort is the port the protocol uses when none is given.
func (u *URL) DefaultPort() int {
	switch u.Protocol {
	case "http":
		return 80
	case "https":
		return 443
	case "ftp":
		return 21
	}
	return -1
}

func (u *URL) String() string {
	var b strings.Builder
	b.WriteString(u.Protocol + ":")
	if u.hasAuthority {
		b.WriteString("//" + u.authority)
	}
	b.WriteString(u.File())
	if u.hasRef {
		b.WriteString("#" + u.Ref)
	}
	return b.String()
}
