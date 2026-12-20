package source

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func newCoverTestEngine(t *testing.T) *Engine {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db)
}

func TestFetchCoverUsesSourceRequestAndPlainFallback(t *testing.T) {
	var sawSource, sawPlain atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cover/ok":
			if r.Header.Get("X-Token") != "secret" || r.Header.Get("X-Extra") != "option" {
				http.Error(w, "headers", http.StatusForbidden)
				return
			}
			cookie, err := r.Cookie("fixed")
			if err != nil || cookie.Value != "1" {
				http.Error(w, "cookie", http.StatusForbidden)
				return
			}
			sawSource.Store(true)
			_, _ = w.Write([]byte("source-cover"))
		case "/book/cover/plain":
			if r.Header.Get("X-Token") != "" {
				http.Error(w, "leaked source header", http.StatusForbidden)
				return
			}
			if _, err := r.Cookie("fixed"); err == nil {
				http.Error(w, "leaked source cookie", http.StatusForbidden)
				return
			}
			sawPlain.Store(true)
			_, _ = w.Write([]byte("plain-cover"))
		case "/missing":
			http.NotFound(w, r)
		case "/huge":
			_, _ = w.Write(bytes.Repeat([]byte{'x'}, 65))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	eng := newCoverTestEngine(t)
	eng.Net.Cookies.Set(srv.URL, "fixed=1")
	src := &model.BookSource{
		URL: srv.URL, Name: "封面测试源", Enabled: true, EnabledCookies: true,
		Header: `{"X-Token":"secret"}`,
	}
	book := &model.Book{URL: srv.URL + "/book/1", Origin: src.URL}
	got, err := eng.FetchCover(context.Background(), src, book, `../cover/ok,{headers:{"X-Extra":"option"},webView:true}`, 0)
	if err != nil || string(got) != "source-cover" || !sawSource.Load() {
		t.Fatalf("source cover = %q, err=%v, hit=%v", got, err, sawSource.Load())
	}

	got, err = eng.FetchCover(context.Background(), nil, &model.Book{URL: srv.URL + "/book/cover/plain"}, `../cover/plain`, 0)
	if err != nil || string(got) != "plain-cover" || !sawPlain.Load() {
		t.Fatalf("plain fallback = %q, err=%v, hit=%v", got, err, sawPlain.Load())
	}

	if _, err := eng.FetchCover(context.Background(), nil, nil, srv.URL+"/missing", 0); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("404 error = %v", err)
	}
	if _, err := eng.FetchCover(context.Background(), nil, nil, srv.URL+"/huge", 64); err == nil || !strings.Contains(err.Error(), "响应超过") {
		t.Fatalf("oversize error = %v", err)
	}

	got, err = eng.FetchCover(context.Background(), nil, nil, "data:image/png;base64,AAEC", 0)
	if err != nil || !bytes.Equal(got, []byte{0, 1, 2}) {
		t.Fatalf("base64 data URL = %v, %v", got, err)
	}
	got, err = eng.FetchCover(context.Background(), nil, nil, "data:text/plain,hello%20cover", 0)
	if err != nil || string(got) != "hello cover" {
		t.Fatalf("plain data URL = %q, %v", got, err)
	}
}

func TestFetchCoverCancelStopsRequest(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer srv.Close()

	eng := newCoverTestEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := eng.FetchCover(ctx, nil, nil, srv.URL+"/slow", 0)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled cover fetch returned nil error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cover fetch did not cancel")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP handler did not observe cancellation")
	}
}

type silentCoverBrowser struct {
	calls  atomic.Int32
	silent atomic.Bool
}

func (b *silentCoverBrowser) Open(ctx context.Context, _, _, _ string) error {
	b.observe(ctx)
	return host.ErrPromptSilent
}

func (b *silentCoverBrowser) OpenAwait(ctx context.Context, _, _, _ string, _ bool) (string, error) {
	b.observe(ctx)
	return "", host.ErrPromptSilent
}

func (b *silentCoverBrowser) Code(ctx context.Context, _, _ string) (string, error) {
	b.observe(ctx)
	return "", host.ErrPromptSilent
}

func (b *silentCoverBrowser) External(ctx context.Context, _, _, _ string) error {
	b.observe(ctx)
	return host.ErrPromptSilent
}

func (b *silentCoverBrowser) observe(ctx context.Context) {
	b.calls.Add(1)
	if host.IsSilent(ctx) {
		b.silent.Store(true)
	}
}

func TestFetchCoverNeverPrompts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("cover"))
	}))
	defer srv.Close()
	eng := newCoverTestEngine(t)
	browser := &silentCoverBrowser{}
	eng.Host.Browser = browser
	src := &model.BookSource{URL: srv.URL, Name: "验证封面源", Enabled: true}
	src.Header = fmt.Sprintf(`@js:java.startBrowserAwait('%s/verify','验证',true); '{}'`, srv.URL)
	_, _ = eng.FetchCover(context.Background(), src, &model.Book{URL: srv.URL + "/book"}, srv.URL+"/cover", 0)
	if browser.calls.Load() != 1 || !browser.silent.Load() {
		t.Fatalf("browser calls=%d silent=%v", browser.calls.Load(), browser.silent.Load())
	}
}

func TestFetchCoverIgnoresRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer srv.Close()
	eng := newCoverTestEngine(t)
	src := &model.BookSource{URL: srv.URL, Name: "限速源", Enabled: true, ConcurrentRate: "1/60000"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := range 5 {
		if _, err := eng.FetchCover(ctx, src, nil, srv.URL+"/c", 0); err != nil {
			t.Fatalf("cover %d waited for the source's rate limit: %v", i, err)
		}
	}
	if src.ConcurrentRate != "1/60000" {
		t.Fatal("the source was changed")
	}
}
