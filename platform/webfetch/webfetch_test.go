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
