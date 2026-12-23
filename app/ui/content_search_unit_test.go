package ui

import (
	"strings"
	"testing"

	"legado-mygo/app/typeset"
	"legado-mygo/locales"
)

func TestFindLiteralHitsNonOverlapCaseAndUTF16(t *testing.T) {
	if hits := findLiteralHits("aaaa", "aa", 10); len(hits) != 2 ||
		hits[0].posUTF16 != 0 || hits[1].posUTF16 != 2 {
		t.Fatalf("non-overlap aaaa/aa = %+v", hits)
	}
	if hits := findLiteralHits("AAaaAA", "aa", 10); len(hits) != 1 || hits[0].posUTF16 != 2 {
		t.Fatalf("case-sensitive = %+v", hits)
	}
	hits := findLiteralHits("😀甲目标再目标", "目标", 10)
	if len(hits) != 2 || hits[0].posUTF16 != 3 || hits[1].posUTF16 != 6 {
		t.Fatalf("utf16 offsets after emoji = %+v", hits)
	}
	if h := findLiteralHits("😀目标", "目标", 1)[0]; h.byteStart != len("😀") {
		t.Fatalf("byteStart = %d, want %d", h.byteStart, len("😀"))
	}
	if len(findLiteralHits("目标目标目标", "目标", 2)) != 2 {
		t.Fatal("maxCount cap ignored")
	}
	if findLiteralHits("正文", "", 10) != nil || findLiteralHits("正文", "正文", 0) != nil {
		t.Fatal("empty query or non-positive cap must return nil")
	}
}

func TestSnippetAroundBoundsAndRunes(t *testing.T) {
	text := strings.Repeat("前", 30) + "关键词" + strings.Repeat("后", 35)
	mByte := strings.Index(text, "关键词")
	before, after := snippetAround(text, mByte, "关键词", contentSearchSnippetRunes)
	if n := len([]rune(before)); n != contentSearchSnippetRunes {
		t.Fatalf("before runes = %d", n)
	}
	if n := len([]rune(after)); n != contentSearchSnippetRunes {
		t.Fatalf("after runes = %d", n)
	}
	if before != strings.Repeat("前", contentSearchSnippetRunes) ||
		after != strings.Repeat("后", contentSearchSnippetRunes) {
		t.Fatalf("snippet content wrong: %q / %q", before, after)
	}
	if before+"关键词"+after != text[mByte-contentSearchSnippetRunes*len("前"):mByte+len("关键词")+contentSearchSnippetRunes*len("后")] {
		t.Fatal("snippet windows do not line up with match")
	}
}

func TestResolveMatchPosHintAndFallback(t *testing.T) {
	body := "第一段开场白。\n青灯在渡口亮起。\n"
	m := &searchMatchRange{query: "青灯", hintStart: typeset.UTF16Len("第一段开场白。\n"), hintEnd: 0}
	start, end := resolveMatchPos(body, m)
	if typeset.TextRange(body, start, end) != "青灯" {
		t.Fatalf("exact hint did not resolve: %d..%d %q", start, end, typeset.TextRange(body, start, end))
	}

	// Hint is stale (text inserted above); fallback finds the nearest match.
	shifted := "插入的新开头一行。\n" + body
	start, end = resolveMatchPos(shifted, m)
	if typeset.TextRange(shifted, start, end) != "青灯" {
		t.Fatalf("fallback did not find query: %d..%d %q", start, end, typeset.TextRange(shifted, start, end))
	}
	wantStart := typeset.UTF16Len("插入的新开头一行。\n第一段开场白。\n")
	if start != wantStart || end != wantStart+2 {
		t.Fatalf("fallback offset = %d..%d, want %d..%d", start, end, wantStart, wantStart+2)
	}

	gone := resolveMatchPosPtr("正文里没有这个词", &searchMatchRange{query: "青灯", hintStart: 99})
	if gone[0] != 8 || gone[1] != 8 {
		t.Fatalf("missing query should clamp zero-length at hint end, got %v", gone)
	}
}

func resolveMatchPosPtr(body string, m *searchMatchRange) [2]int {
	s, e := resolveMatchPos(body, m)
	return [2]int{s, e}
}

func TestContentSearchEnglishPlurals(t *testing.T) {
	en := locales.In("en")
	if en.ContentSearchResultCount(1) != "1 result" || en.ContentSearchResultCount(3) != "3 results" {
		t.Fatalf("result count: %q / %q", en.ContentSearchResultCount(1), en.ContentSearchResultCount(3))
	}
	if en.ContentSearchSkippedCount(1) != "1 chapter is not cached and was not searched" ||
		en.ContentSearchSkippedCount(2) != "2 chapters are not cached and were not searched" {
		t.Fatalf("skipped count: %q / %q", en.ContentSearchSkippedCount(1), en.ContentSearchSkippedCount(2))
	}
	if en.ContentSearchProgress(1, 1) != "Searched 1 of 1 chapter" {
		t.Fatalf("progress singular: %q", en.ContentSearchProgress(1, 1))
	}
}

func TestFindChapterHitsSkipsPictures(t *testing.T) {
	body := "春山如笑\n<img src=\"https://a.example/春.png\">\n😀春水"
	hits, snippets := findChapterHits(body, "春", 10)
	if len(hits) != 2 || hits[0].posUTF16 != 0 {
		t.Fatalf("hits %+v", hits)
	}
	at := hits[1].posUTF16
	if got := typeset.TextRange(body, at, at+2); got != "春水" {
		t.Fatalf("second hit is at %q", got)
	}
	if strings.Contains(snippets[0][1]+snippets[1][0], "img") {
		t.Fatalf("a picture tag is in the snippets: %q", snippets)
	}
}
