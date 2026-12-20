package webfetch

import "testing"

func TestSameCookieDomain(t *testing.T) {
	if !sameCookieDomain("", "https://any.example.com/a") {
		t.Error("empty sourceKey should allow direct calls")
	}
	if !sameCookieDomain("https://www.site-a.test", "https://api.site-a.test/ch") {
		t.Error("same registered domain subdomain should be allowed")
	}
	for _, foreign := range []string{"https://member.site-b.test/secret", "https://site-b.test", ""} {
		if sameCookieDomain("https://www.site-a.test", foreign) {
			t.Errorf("foreign URL %q must not share cookies with site-a.test", foreign)
		}
	}
}

func TestCookieSeedDomain(t *testing.T) {
	for _, c := range []struct {
		url  string
		want string
	}{
		{"https://captcha.example.test/verify", ".example.test"},
		{"http://127.0.0.1:8080/verify", "127.0.0.1"},
		{"http://[::1]:8080/verify", "::1"},
		{"http://localhost:8080/verify", "localhost"},
	} {
		got, err := cookieSeedDomain(c.url)
		if err != nil || got != c.want {
			t.Errorf("cookieSeedDomain(%q) = %q, %v; want %q", c.url, got, err, c.want)
		}
	}
	if _, err := cookieSeedDomain("https:///missing-host"); err == nil {
		t.Error("cookieSeedDomain accepted a URL without a host")
	}
}
