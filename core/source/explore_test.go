package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"legado-mygo/core/model"
)

func exploreTestSource(base string) *model.BookSource {
	return &model.BookSource{
		URL:            base,
		Name:           "发现测试源",
		Enabled:        true,
		EnabledExplore: true,
		ExploreURL:     "/list?page={{page}}",
		Explore: &model.ListRule{
			BookList: "div.item",
			Name:     "a@text",
			BookURL:  "a@href",
		},
	}
}

func TestExploreReadsPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		fmt.Fprintf(w, `<html><body><div class="item"><a href="/book/%s-a">第%s页甲</a></div><div class="item"><a href="/book/%s-b">第%s页乙</a></div></body></html>`, page, page, page, page)
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)
	src := exploreTestSource(srv.URL)

	first, err := eng.Explore(context.Background(), src, "/list?page={{page}}", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].Name != "第1页甲" || first[1].URL != srv.URL+"/book/1-b" {
		t.Fatalf("page 1 = %+v", first)
	}
	second, err := eng.Explore(context.Background(), src, "/list?page={{page}}", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 2 || second[0].Name != "第2页甲" {
		t.Fatalf("page 2 = %+v", second)
	}
}

func TestExploreReturnsStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no", http.StatusBadGateway)
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)
	src := exploreTestSource(srv.URL)

	_, err := eng.Explore(context.Background(), src, "/list", 1)
	var status *StatusError
	if !errors.As(err, &status) || status.Code != http.StatusBadGateway {
		t.Fatalf("error = %v, want StatusError 502", err)
	}
}

func TestExploreCancellation(t *testing.T) {
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)
	src := exploreTestSource(srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := eng.Explore(ctx, src, "/slow", 1)
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Explore error = %v, want context canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Explore did not stop after cancellation")
	}
}

func TestExploreKindsLinesAndHeadings(t *testing.T) {
	eng, _ := newTestEngine(t)
	src := &model.BookSource{URL: "https://x.test", Name: "行规则", Enabled: true,
		ExploreURL: "新书::/new?x=1&&热门::/hot\r\n\r\n卷首"}

	got, err := eng.ExploreKinds(context.Background(), src, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("kinds = %+v", got)
	}
	if got[0].Title != "新书" || got[0].URL != "/new?x=1" || got[1].Title != "热门" || got[2].Title != "卷首" || got[2].URL != "" {
		t.Fatalf("kinds = %+v", got)
	}
}

func TestExploreKindsJSONStyle(t *testing.T) {
	eng, _ := newTestEngine(t)
	src := &model.BookSource{URL: "https://x.test", Name: "JSON规则", Enabled: true, ExploreURL: `[
		{"title":"书架","url":null,"style":{"layout_flexGrow":1,"layout_flexBasisPercent":1}},
		{"title":"玄幻","url":"/x","style":{"layout_flexBasisPercent":0.25,"layout_wrapBefore":true}}
	]`}

	got, err := eng.ExploreKinds(context.Background(), src, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "书架" || got[0].URL != "" {
		t.Fatalf("kinds = %+v", got)
	}
	if got[0].Style == nil || got[0].Style.LayoutFlexGrow != 1 || got[0].Style.LayoutFlexBasisPercent != 1 {
		t.Fatalf("first style = %+v", got[0].Style)
	}
	if got[1].Style == nil || got[1].Style.LayoutFlexBasisPercent != 0.25 || !got[1].Style.LayoutWrapBefore {
		t.Fatalf("second style = %+v", got[1].Style)
	}
}

func TestExploreKindsScriptsAndSessionCache(t *testing.T) {
	eng, _ := newTestEngine(t)
	js := &model.BookSource{URL: "https://js.test", Name: "JS规则", Enabled: true,
		ExploreURL: `@js:JSON.stringify([{title:"甲",url:"/a"},{title:"乙",url:"/b"}])`}
	got, err := eng.ExploreKinds(context.Background(), js, false)
	if err != nil || len(got) != 2 || got[1].URL != "/b" {
		t.Fatalf("@js kinds = %+v, %v", got, err)
	}

	html := &model.BookSource{URL: "https://html.test", Name: "标签JS", Enabled: true,
		ExploreURL: `<js>['丙::/c','丁::/d'].join('\n')</js>`}
	got, err = eng.ExploreKinds(context.Background(), html, false)
	if err != nil || len(got) != 2 || got[0].Title != "丙" || got[1].URL != "/d" {
		t.Fatalf("<js> kinds = %+v, %v", got, err)
	}

	cached := &model.BookSource{URL: "https://cache.test", Name: "缓存", Enabled: true,
		ExploreURL: `@js:var n=Number(source.get('n')||'0')+1; source.put('n',String(n)); JSON.stringify([{title:String(n),url:'/x'}])`}
	first, err := eng.ExploreKinds(context.Background(), cached, false)
	if err != nil || len(first) != 1 || first[0].Title != "1" {
		t.Fatalf("first cached = %+v, %v", first, err)
	}
	again, err := eng.ExploreKinds(context.Background(), cached, false)
	if err != nil || again[0].Title != "1" {
		t.Fatalf("cache returned %+v, %v", again, err)
	}
	refreshed, err := eng.ExploreKinds(context.Background(), cached, true)
	if err != nil || refreshed[0].Title != "2" {
		t.Fatalf("refresh returned %+v, %v", refreshed, err)
	}
}

func TestExploreKindsErrorsAndCancellation(t *testing.T) {
	eng, _ := newTestEngine(t)
	for _, rule := range []string{`[{"title":"坏"`, `@js:throw new Error("boom")`, `@js:`} {
		src := &model.BookSource{URL: "https://bad.test/" + strings.TrimSpace(rule), Name: "坏规则", Enabled: true, ExploreURL: rule}
		if got, err := eng.ExploreKinds(context.Background(), src, false); err == nil {
			t.Fatalf("rule %q returned %+v without an error", rule, got)
		}
	}

	src := &model.BookSource{URL: "https://loop.test", Name: "死循环", Enabled: true, ExploreURL: `@js:while (true) {}`}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := eng.ExploreKinds(ctx, src, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled kinds error = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("cancelled kinds took %v", time.Since(start))
	}
}

func TestExploreKindsSurviveBadStyles(t *testing.T) {
	list, err := parseExploreKinds(context.Background(), `[
		{"title":"A","url":"/a","style":"wide"},
		{"title":"B","url":"/b","style":{"layout_flexBasisPercent":"x","layout_wrapBefore":"true"}},
		{"title":"C","url":"/c","style":{"layout_flexBasisPercent":"0.5","layout_wrapBefore":1}}]`)
	if err != nil || len(list) != 3 {
		t.Fatalf("got %v, %v", list, err)
	}
	if list[0].Style != nil || list[1].Style.LayoutFlexBasisPercent != -1 || !list[1].Style.LayoutWrapBefore {
		t.Errorf("bad styles: %+v %+v", list[0].Style, list[1].Style)
	}
	if list[2].Style.LayoutFlexBasisPercent != 0.5 || list[2].Style.LayoutWrapBefore {
		t.Errorf("third style: %+v", list[2].Style)
	}
}
