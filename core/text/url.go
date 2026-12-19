package text

import (
	"net/netip"
	"strings"

	"golang.org/x/net/publicsuffix"

	"legado-mygo/core/jre"
)

var dataURI = jre.MustRegex(`^data:.*?;base64,(.*)`)

func hasPrefixFold(s, p string) bool { return len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) }

// IsAbsURL says whether s starts with http:// or https://.
func IsAbsURL(s string) bool { return hasPrefixFold(s, "http://") || hasPrefixFold(s, "https://") }

// DataURI returns the base64 part of a data: address.
func DataURI(s string) (string, bool) {
	m, err := dataURI.Find(s)
	if err != nil || m == nil {
		return "", false
	}
	return m.Group(1), true
}

// AbsURL resolves ref against base. Text that cannot be resolved is returned
// as it is, and "javascript:" links become "".
func AbsURL(base, ref string) string {
	if base == "" {
		return jre.TrimSpace(ref)
	}
	before, _, _ := strings.Cut(base, ",")
	u, _ := jre.ParseURL(nil, before)
	return ResolveURL(u, ref)
}

// ResolveURL is AbsURL for a base that is already parsed; nil means none.
func ResolveURL(base *jre.URL, ref string) string {
	t := jre.TrimSpace(ref)
	if base == nil || IsAbsURL(t) {
		return t
	}
	if strings.HasPrefix(t, "data:") && dataURI.Matches(t) {
		return t
	}
	if strings.HasPrefix(t, "javascript") {
		return ""
	}
	u, err := jre.ParseURL(base, ref)
	if err != nil {
		return t
	}
	return u.String()
}

// BaseURL is the part of an address before its path, or "".
func BaseURL(s string) string {
	if !IsAbsURL(s) {
		return ""
	}
	if len(s) > 9 {
		if i := strings.IndexByte(s[9:], '/'); i >= 0 {
			return s[:9+i]
		}
	}
	return s
}

// SubDomain is the registered domain of an address, the key that cookies are
// kept under. Text that is not an address is returned as it is.
func SubDomain(s string) string {
	b := BaseURL(s)
	if b == "" {
		return s
	}
	u, err := jre.ParseURL(nil, b)
	if err != nil {
		return b
	}
	h := u.Host
	if isIP(h) {
		return h
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(h)); err == nil {
		return d
	}
	return h
}

func isIP(h string) bool {
	a, err := netip.ParseAddr(strings.Trim(h, "[]"))
	return err == nil && (a.Is6() || h[0] >= '1' && h[0] <= '9')
}
