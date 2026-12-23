package model

import "testing"

func TestCoverRuleRoundTripKeepsUnknownFields(t *testing.T) {
	src := `{"enable":true,"searchUrl":"https://c.example/s?q={{key}}","coverRule":".img@src","header":"{\"X\":\"1\"}","concurrentRate":"100","customFuture":{"a":1},"enabledCookieJar":true}`
	r, err := ParseCoverRule(src)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Active() || r.SearchURL != "https://c.example/s?q={{key}}" || r.CoverRule != ".img@src" {
		t.Fatalf("parsed: %+v", r)
	}
	r.Enable = false
	out := r.JSON()
	r2, err := ParseCoverRule(out)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Enable || r2.Header != `{"X":"1"}` || r2.EnabledCookies == nil || !*r2.EnabledCookies {
		t.Fatalf("round trip lost fields: %s", out)
	}
	if r2.Extra == nil {
		t.Fatalf("unknown field dropped: %s", out)
	}
	if v, ok := r2.Extra.Get("customFuture"); !ok || v == nil {
		t.Fatalf("customFuture dropped: %s", out)
	}

	d := DefaultCoverRule()
	if d.Enable || d.Active() || d.SearchURL != "" || d.CoverRule != "" {
		t.Fatalf("default: %+v", d)
	}
	if err := d.Validate(); err == nil {
		t.Fatal("blank searchUrl and coverRule must fail validation")
	}
	if _, err := ParseCoverRule(`[1,2]`); err == nil {
		t.Fatal("non-object JSON must fail")
	}
}
