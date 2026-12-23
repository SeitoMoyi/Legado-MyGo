package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
)

func TestTocCancelDuringRateLimitWait(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/c1">第一章</a></li></ul>`)
	}))
	defer srv.Close()

	eng, _ := newTestEngine(t)
	src := &model.BookSource{
		URL: srv.URL, Name: "限流取消源", Enabled: true, ConcurrentRate: "2000",
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	first := &model.Book{URL: srv.URL + "/b1", TocURL: srv.URL + "/toc/1", Origin: src.URL}
	if _, err := eng.Toc(context.Background(), src, first, false); err != nil {
		t.Fatalf("first TOC: %v", err)
	}

	ctx, cancel := host.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	second := &model.Book{URL: srv.URL + "/b2", TocURL: srv.URL + "/toc/2", Origin: src.URL}
	done := make(chan error, 1)
	go func() {
		_, err := eng.Toc(ctx, src, second, false)
		done <- err
	}()

	// The 200 ms budget expires during the 2 s rate-limit wait; the request clock
	// must stay paused so cancel (not the budget) decides when the wait ends.
	time.Sleep(320 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("TOC left the rate-limit wait before cancel (err=%v)", err)
	default:
	}

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("canceled TOC returned err=%v ctx.Err=%v", err, ctx.Err())
		}
		if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
			t.Fatalf("cancel during rate-limit wait took %v", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("TOC did not return promptly after cancel during rate-limit wait")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("server got %d requests, want only the first book", got)
	}
}
