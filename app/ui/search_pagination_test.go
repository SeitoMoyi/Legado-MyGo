package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

func TestSearchAllPagesFetchesUntilEmptyPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		items := map[string][]string{
			"1": {"一", "二"},
			"2": {"三", "四"},
			"3": {"五"},
		}[page]
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html><body>")
		for _, name := range items {
			fmt.Fprintf(w, `<div class="item"><a href="/book/%s">%s</a></div>`, name, name)
		}
		fmt.Fprint(w, "</body></html>")
	}))
	defer srv.Close()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	src := &model.BookSource{
		URL:       srv.URL,
		Name:      "分页测试源",
		SearchURL: "/search?q={{key}}&page={{page}}",
		Search: &model.ListRule{
			BookList: "div.item",
			Name:     "a@text",
			BookURL:  "a@href",
		},
	}

	got, err := searchAllPages(context.Background(), eng, src, "测试")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("got %d results, want 5", len(got))
	}
	for i, want := range []string{"一", "二", "三", "四", "五"} {
		if got[i].Name != want {
			t.Errorf("result[%d] = %q, want %q", i, got[i].Name, want)
		}
	}
}
