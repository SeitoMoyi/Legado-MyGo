package jre

import (
	"testing"
	"time"
)

func TestDateFormatAndParse(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	tm := time.Date(2026, 12, 19, 15, 4, 5, 123*1e6, loc)
	got, err := FormatDate("yyyy-MM-dd 'T' HH:mm:ss.SSS", tm)
	if err != nil || got != "2026-12-19 T 15:04:05.123" {
		t.Fatalf("FormatDate = %q, %v", got, err)
	}
	parsed, err := ParseDate("yyyy-MM-dd HH:mm:ss", "2026-12-19 15:04:05 trailing", loc)
	if err != nil || !parsed.Equal(time.Date(2026, 12, 19, 15, 4, 5, 0, loc)) {
		t.Fatalf("ParseDate = %v, %v", parsed, err)
	}
	compact, err := ParseDate("yyyyMMdd", "20261219", time.UTC)
	if err != nil || compact.Year() != 2026 || compact.Month() != 12 || compact.Day() != 19 {
		t.Fatalf("compact ParseDate = %v, %v", compact, err)
	}
}

func TestParseURLSemantics(t *testing.T) {
	base, err := ParseURL(nil, "https://example.com:8443/a/b/c?x=1#top")
	if err != nil {
		t.Fatal(err)
	}
	if base.Protocol != "https" || base.Host != "example.com" || base.Port != 8443 || base.Path != "/a/b/c" || base.Query != "x=1" || base.Ref != "top" {
		t.Fatalf("base = %+v", base)
	}
	rel, err := ParseURL(base, "../d/./e?k=2")
	if err != nil || rel.String() != "https://example.com:8443/a/d/e?k=2" {
		t.Fatalf("rel = %v, %v", rel, err)
	}
	if _, err := ParseURL(nil, "not-a-url"); err == nil {
		t.Error("expected error for missing protocol")
	}
}

func TestLenientAndStrictJSON(t *testing.T) {
	v, err := ParseJSON(`{a: 'single', b: 123, trailing: [1, 2,],}`)
	if err != nil {
		t.Fatal(err)
	}
	o := v.(*Object)
	if a, _ := o.Get("a"); a != "single" {
		t.Errorf("a = %v", a)
	}
	if _, err := ParseStrictJSON(`{a: 'single'}`); err == nil {
		t.Error("strict JSON should reject unquoted keys")
	}
	if got := JSON(o); got != `{"a":"single","b":123,"trailing":[1,2]}` {
		t.Errorf("JSON = %s", got)
	}
}

func TestRegexAndHTMLUnescape(t *testing.T) {
	re, err := CompileRegex(`(\p{Han}+)-(\d+)`)
	if err != nil {
		t.Fatal(err)
	}
	m, err := re.Find("abc 测试-42 def")
	if err != nil || m == nil || m.Group(1) != "测试" || m.Group(2) != "42" {
		t.Fatalf("match = %+v, %v", m, err)
	}
	if got := UnescapeHTML("a&amp;b&lt;c&gt;&quot;d&quot;&#39;e&#39;"); got != `a&b<c>"d"'e'` {
		t.Errorf("UnescapeHTML = %q", got)
	}
}
