package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func TestDictSearchFillsKeyAndRunsShowRule(t *testing.T) {
	var gotQuery, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("wd")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content"><h1>测试词条</h1><p>释义：测试的说明</p></div></body></html>`)
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)
	rule := &model.DictRule{
		Name:     "测试词典",
		URLRule:  srv.URL + `/dict?wd={{key}}`,
		ShowRule: "#content@text",
		Enabled:  true,
	}
	got, err := eng.DictSearch(context.Background(), rule, "测试 词")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/dict" || gotQuery != "测试 词" {
		t.Fatalf("request path=%q query=%q", gotPath, gotQuery)
	}
	if !strings.Contains(got, "测试词条") || !strings.Contains(got, "测试的说明") {
		t.Fatalf("show rule result = %q", got)
	}
	// An empty showRule returns the body as it is.
	rule.ShowRule = ""
	body, err := eng.DictSearch(context.Background(), rule, "x")
	if err != nil || !strings.Contains(body, "<div id=\"content\">") {
		t.Fatalf("raw body = %q, %v", body, err)
	}
	// HTTP errors are reported rather than shown as dictionary text.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusBadGateway)
	}))
	defer srv2.Close()
	rule.URLRule = srv2.URL + "/{{key}}"
	if _, err := eng.DictSearch(context.Background(), rule, "x"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("HTTP error = %v", err)
	}
}

func TestDefaultDictRulesParse(t *testing.T) {
	rules := model.DefaultDictRules()
	if len(rules) != 3 {
		t.Fatalf("default rules = %d", len(rules))
	}
	if rules[0].Name != "百度汉语" || rules[1].Name != "海词英文" || rules[2].Name != "海词中文" {
		t.Fatalf("default order = %v", []string{rules[0].Name, rules[1].Name, rules[2].Name})
	}
	if !strings.Contains(rules[2].ShowRule, "org.jsoup.Jsoup") {
		t.Fatalf("default show rule = %q", rules[2].ShowRule)
	}
}
