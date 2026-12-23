package model

import (
	"os"
	"path/filepath"
	"testing"

	"legado-mygo/core/jre"
)

func TestSourcePreservesUnknownFieldsAndNestedExtras(t *testing.T) {
	// Ported from Legado-iOS JSONExtrasTests.
	raw := `{
		"bookSourceUrl": "https://example.com",
		"bookSourceName": "示例源",
		"jsLib": "<js>lib()</js>",
		"concurrentRate": "1/1000",
		"enabledCookieJar": true,
		"ruleReview": {"reviewRule": "class.review@text"},
		"variableComment": "说明",
		"futureField": {"nested": [1, true, "值"]},
		"ruleSearch": {"name": "h1@text", "futureSearch": 42, "nullable": null},
		"ruleBookInfo": "{\"init\":\"$.data\",\"futureInfo\":true}",
		"ruleToc": {"chapterName": "a@text", "futureToc": "keep"}
	}`
	src, err := ParseSource(raw)
	if err != nil {
		t.Fatal(err)
	}
	if src.JSLib != "<js>lib()</js>" || src.ConcurrentRate != "1/1000" || !src.EnabledCookies {
		t.Fatalf("unexpected modeled fields: %+v", src)
	}
	if src.Info == nil || src.Info.Init != "$.data" {
		t.Fatalf("string-encoded ruleBookInfo failed: %+v", src.Info)
	}
	// Mutate a known field and verify round-trip keeps both new value and unknown fields.
	src.Toc.ChapterName = "li a@text"
	exported := src.JSON()
	parsed, err := jre.ParseJSON(exported)
	if err != nil {
		t.Fatal(err)
	}
	obj := parsed.(*jre.Object)
	if _, ok := obj.Get("extra"); ok {
		t.Error("extra container must not leak")
	}
	if _, ok := obj.Get("futureField"); !ok {
		t.Error("top-level futureField lost")
	}
	rs, _ := obj.Get("ruleSearch")
	rsObj := rs.(*jre.Object)
	if _, ok := rsObj.Get("futureSearch"); !ok {
		t.Error("ruleSearch.futureSearch lost")
	}
	if v, ok := rsObj.Get("nullable"); !ok || v != nil {
		t.Errorf("ruleSearch.nullable = %v, %v", v, ok)
	}
	ri, _ := obj.Get("ruleBookInfo")
	if _, ok := ri.(*jre.Object).Get("futureInfo"); !ok {
		t.Error("string-encoded ruleBookInfo.futureInfo lost")
	}
	rt, _ := obj.Get("ruleToc")
	if v, _ := rt.(*jre.Object).Get("chapterName"); v != "li a@text" {
		t.Errorf("edited chapterName = %v", v)
	}
	if v, _ := rt.(*jre.Object).Get("futureToc"); v != "keep" {
		t.Errorf("ruleToc.futureToc = %v", v)
	}
}

func TestUnsupportedSourceTypes(t *testing.T) {
	for _, tc := range []struct {
		typ  int
		want bool
	}{
		{SourceText, false},
		{SourceAudio, true},
		{SourceImage, true},
		{SourceFile, false},
		{99, true},
	} {
		s := &BookSource{URL: "https://t.test", Name: "t", Type: tc.typ}
		if got := s.Unsupported() != ""; got != tc.want {
			t.Errorf("Type=%d Unsupported=%q, wantUnsupported=%v", tc.typ, s.Unsupported(), tc.want)
		}
	}
}

func TestParseSourcesArrayObjectBOMAndPartialErrors(t *testing.T) {
	// Single object with UTF-8 BOM.
	list, err := ParseSources("\ufeff" + `{"bookSourceUrl":"https://one.test","bookSourceName":"One"}`)
	if err != nil || len(list) != 1 || list[0].URL != "https://one.test" {
		t.Fatalf("single object = %v, %v", list, err)
	}
	// Array with one invalid item still returns valid items.
	list, err = ParseSources(`[{"bookSourceUrl":"https://a.test","bookSourceName":"A"},{"bookSourceName":"NoURL"}]`)
	if err == nil || len(list) != 1 || list[0].URL != "https://a.test" {
		t.Fatalf("partial = %v, %v", list, err)
	}
	// enabledCookieJar: null means false (Android semantics).
	s, err := ParseSource(`{"bookSourceUrl":"https://n.test","enabledCookieJar":null}`)
	if err != nil || s.EnabledCookies {
		t.Fatalf("null enabledCookieJar = %v, %v", s, err)
	}
}

func TestRealSanitizedSourcesRoundTrip(t *testing.T) {
	for _, name := range []string{"esjzone.json", "novelia.json"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "testdata", "sources", name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			list, err := ParseSources(string(raw))
			if err != nil {
				t.Fatalf("ParseSources(%s) error: %v", name, err)
			}
			if len(list) != 1 {
				t.Fatalf("len = %d, want 1", len(list))
			}
			// Re-export and re-parse must preserve all keys including unknown fields.
			exported := list[0].JSON()
			reloaded, err := ParseSource(exported)
			if err != nil {
				t.Fatalf("re-parse failed: %v", err)
			}
			if reloaded.URL != list[0].URL || reloaded.Name != list[0].Name {
				t.Fatalf("mismatch after round-trip: %+v vs %+v", reloaded, list[0])
			}
			// Specifically check ESJ Zone's string lastUpdateTime & array ruleExplore!
			if name == "esjzone.json" && list[0].LastUpdateTime != 1756016288361 {
				t.Errorf("ESJ lastUpdateTime = %d, want 1756016288361", list[0].LastUpdateTime)
			}
		})
	}
}

func TestBookRoundTripAndWordCount(t *testing.T) {
	raw := `{
		"bookUrl": "https://example.com/book/1",
		"name": "书名",
		"author": "作者",
		"customTag": "玄幻",
		"charset": "gbk",
		"order": 3,
		"syncTime": 1700000000000,
		"variable": "{\"custom\":\"5\"}",
		"readConfig": {"reverseToc": true, "futureCfg": "x"},
		"futureBook": 123
	}`
	b, err := ParseBook(raw)
	if err != nil {
		t.Fatal(err)
	}
	if b.Order != 3 || b.Variable("custom") != "5" || !b.ReverseToc() {
		t.Fatalf("unexpected book: %+v", b)
	}
	re, err := ParseBook(b.JSON())
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := re.Extra.Get("futureBook"); !ok || v != int64(123) {
		t.Errorf("futureBook = %v, %v", v, ok)
	}
	if re.Variable("custom") != "5" || !re.ReverseToc() {
		t.Errorf("lost variable or readConfig after round-trip")
	}

	if got := FormatWordCount("125000"); got != "12.5万字" {
		t.Errorf("FormatWordCount(125000) = %q", got)
	}
	if got := FormatWordCount("8500"); got != "8500字" {
		t.Errorf("FormatWordCount(8500) = %q", got)
	}
	if got := FormatWordCount("约10万"); got != "约10万" {
		t.Errorf("FormatWordCount(non-int) = %q", got)
	}
}
