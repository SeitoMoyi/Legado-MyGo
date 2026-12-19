package net

import (
	"net/http"
	"strings"
	"sync"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// CookieStore keeps the cookies that outlive the program.
type CookieStore interface {
	Cookie(domain string) string
	SetCookie(domain, cookie string) error
	DeleteCookie(domain string) error
}

// Cookies holds cookies by registered domain as "a=1; b=2". The ones without
// an end date live in memory only.
type Cookies struct {
	mu      sync.Mutex
	store   CookieStore
	lasting map[string]string // what store holds, or should hold
	session map[string]string
	// OnRemove, if set, is told when the cookies of an address are dropped, so
	// that a web view can drop its own.
	OnRemove func(url string)
}

// NewCookies uses store for lasting cookies; nil keeps them in memory.
func NewCookies(store CookieStore) *Cookies {
	return &Cookies{store: store, lasting: map[string]string{}, session: map[string]string{}}
}

// ParseCookies splits "a=1; b=2". Entries without a value are dropped.
func ParseCookies(s string) *model.Strings {
	m := &model.Strings{}
	for _, p := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(p, "=")
		if v = strings.TrimSpace(v); ok && v != "" {
			m.Set(strings.TrimSpace(k), v)
		}
	}
	return m
}

// FormatCookies is the opposite of ParseCookies.
func FormatCookies(m *model.Strings) string {
	l := make([]string, 0, m.Len())
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		l = append(l, k+"="+v)
	}
	return strings.Join(l, "; ")
}

// MergeCookies joins lists; a later value replaces an earlier one.
func MergeCookies(lists ...string) string {
	m := &model.Strings{}
	for _, s := range lists {
		m.PutAll(ParseCookies(s))
	}
	return FormatCookies(m)
}

func (c *Cookies) load(domain string) string {
	v, ok := c.lasting[domain]
	if !ok && c.store != nil {
		v = c.store.Cookie(domain)
		c.lasting[domain] = v
	}
	return v
}

func (c *Cookies) save(domain, cookie string) {
	c.lasting[domain] = cookie
	if c.store != nil {
		_ = c.store.SetCookie(domain, cookie)
	}
}

const maxCookie = 4096

// Get returns all cookies for an address or a domain.
func (c *Cookies) Get(url string) string {
	d := text.SubDomain(url)
	c.mu.Lock()
	defer c.mu.Unlock()
	m := ParseCookies(c.load(d))
	m.PutAll(ParseCookies(c.session[d]))
	s := FormatCookies(m)
	for len(s) > maxCookie { // servers refuse more than this
		m.Delete(m.Keys()[0])
		s = FormatCookies(m)
	}
	return s
}

// GetKey returns the value of one cookie, or "".
func (c *Cookies) GetKey(url, key string) string {
	v, _ := ParseCookies(c.Get(url)).Get(key)
	return v
}

// Set replaces all lasting cookies of an address.
func (c *Cookies) Set(url, cookie string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.save(text.SubDomain(url), cookie)
}

// Replace adds to the lasting cookies of an address.
func (c *Cookies) Replace(url, cookie string) {
	if url == "" || cookie == "" {
		return
	}
	d := text.SubDomain(url)
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.load(d); old != "" {
		cookie = MergeCookies(old, cookie)
	}
	c.save(d, cookie)
}

// Assign makes cookie all there is for an address. Unlike Set it also drops the
// cookies in memory, which would otherwise win over the new ones.
func (c *Cookies) Assign(url, cookie string) {
	d := text.SubDomain(url)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.session, d)
	c.save(d, cookie)
}

// Remove drops every cookie of an address.
func (c *Cookies) Remove(url string) {
	d := text.SubDomain(url)
	c.mu.Lock()
	c.lasting[d] = ""
	delete(c.session, d)
	if c.store != nil {
		_ = c.store.DeleteCookie(d)
	}
	f := c.OnRemove
	c.mu.Unlock()
	if f != nil {
		f(url)
	}
}

// receive stores the cookies of a response.
func (c *Cookies) receive(a *address, h http.Header) {
	d := text.SubDomain(a.String())
	host, _, _ := strings.Cut(a.host, ":")
	var lasting, session []string
	for _, k := range (&http.Response{Header: h}).Cookies() {
		if dom := strings.TrimPrefix(strings.ToLower(k.Domain), "."); dom != "" && dom != host && !strings.HasSuffix(host, "."+dom) {
			continue
		}
		pair := k.Name + "=" + k.Value
		if k.MaxAge != 0 || !k.Expires.IsZero() {
			lasting = append(lasting, pair)
		} else {
			session = append(session, pair)
		}
	}
	if len(session) > 0 {
		c.mu.Lock()
		c.session[d] = MergeCookies(c.session[d], strings.Join(session, "; "))
		c.mu.Unlock()
	}
	c.Replace(a.String(), strings.Join(lasting, "; "))
}
