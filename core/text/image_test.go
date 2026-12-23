package text

import (
	"strings"
	"testing"
)

func TestFindImageTagsKeepsOptionJSON(t *testing.T) {
	raw := `　　<img src="https://img.example/a.png,{"headers":{"Referer":"https://a.b/","X-Note":"a\"b {c}"}}">`
	tags := FindImageTags(raw)
	if len(tags) != 1 {
		t.Fatalf("got %d tags, want 1", len(tags))
	}
	want := `https://img.example/a.png,{"headers":{"Referer":"https://a.b/","X-Note":"a\"b {c}"}}`
	if tags[0].Src != want {
		t.Fatalf("Src = %q, want %q", tags[0].Src, want)
	}
	src, alt, ok := SingleImageTag(`  <img src='` + `https://x/p.png` + `' alt="图 &amp; 文"/> `)
	if !ok || src != "https://x/p.png" || alt != "图 & 文" {
		t.Fatalf("SingleImageTag = %q %q %v", src, alt, ok)
	}
	src, _, ok = SingleImageTag(raw)
	if !ok || src != want {
		t.Fatalf("SingleImageTag with options = %q, %v, want %q", src, ok, want)
	}
	if _, _, ok := SingleImageTag(`前文 <img src="a.png"> 后文`); ok {
		t.Fatal("inline tag must not pass SingleImageTag")
	}
	if _, _, ok := SingleImageTag(`<img src="a.png"`); ok {
		t.Fatal("unclosed tag must not pass SingleImageTag")
	}
}

func TestImageSrcsAndMapOutsideImages(t *testing.T) {
	s := `前文甲<img src="a.png,{"k":"v"}">中段<img src="b.png">后文`
	if got := MapOutsideImages(s, func(x string) string { return strings.ToUpper(x) }); got != `前文甲`+`<img src="a.png,{"k":"v"}">`+`中段`+`<img src="b.png">`+`后文` {
		t.Fatalf("MapOutsideImages changed tags or missed text: %q", got)
	}
	plain := "纯文本，没有标签"
	if got := MapOutsideImages(plain, func(x string) string { return "!" + x }); got != "!"+plain {
		t.Fatalf("plain fast path = %q", got)
	}
	srcs := ImageSrcs(`<img src="a.png"><img src='a.png'><img src="b.png"><img alt="none">`)
	if len(srcs) != 2 || srcs[0] != "a.png" || srcs[1] != "b.png" {
		t.Fatalf("ImageSrcs = %v", srcs)
	}
}

func TestStripImagesAndMapping(t *testing.T) {
	s := "第一段文字\n　　<img src=\"a.png,{\"x\":\"y\"}\">　　\n第二段文字\n尾<img src=\"b.png\">句"
	stripped, orig := StripImages(s)
	if stripped != "第一段文字\n第二段文字\n尾句" {
		t.Fatalf("StripImages = %q", stripped)
	}
	runes := []rune(stripped)
	if len(orig) != len(runes) {
		t.Fatalf("orig len %d, want %d", len(orig), len(runes))
	}
	origRunes := []rune(s)
	for i, r := range runes {
		if r != origRunes[orig[i]] {
			t.Fatalf("map mismatch at %d: %q vs %q", i, r, origRunes[orig[i]])
		}
	}
	// Partial selection through the middle of a tag leaves no broken tail.
	if got := StripImageTags(`aaa bbb">后文`); got != `aaa bbb">后文` {
		t.Fatalf("unexpected change without <img: %q", got)
	}
	if got := StripImageTags(`前文 <img src="a.png`); got != "前文" {
		t.Fatalf("trailing partial tag = %q", got)
	}
}
