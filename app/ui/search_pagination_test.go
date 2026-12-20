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

func TestSearchPagesReturnSeparatePages(t *testing.T) {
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

	got, err := eng.Search(context.Background(), src, "测试", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("page 1 got %d results, want 2", len(got))
	}
	for i, want := range []string{"一", "二"} {
		if got[i].Name != want {
			t.Errorf("result[%d] = %q, want %q", i, got[i].Name, want)
		}
	}
	got, err = eng.Search(context.Background(), src, "测试", 2)
	if err != nil || len(got) != 2 || got[0].Name != "三" {
		t.Fatalf("page 2 = %v, %v", got, err)
	}
}
