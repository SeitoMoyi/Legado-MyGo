package source

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/internal/testserver"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func hugeHeaderPNG(t *testing.T, w, h uint32) []byte {
	raw := append([]byte(nil), testPNG(t, 4, 4)...)
	binary.BigEndian.PutUint32(raw[16:20], w)
	binary.BigEndian.PutUint32(raw[20:24], h)
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func newImageStoreEngine(t *testing.T) *Engine {
	t.Helper()
	eng := newCoverTestEngine(t)
	eng.CacheDir = t.TempDir()
	eng.Net.Dial = testserver.LocalOnlyDialer
	return eng
}

func TestImageStoreSourceHeadersCookiesOptionsAndRateLimit(t *testing.T) {
	pngBytes := testPNG(t, 12, 8)
	var mu sync.Mutex
	var startTimes []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		startTimes = append(startTimes, time.Now())
		mu.Unlock()
		if r.Header.Get("X-Token") != "secret" || r.Header.Get("X-Extra") != "opt" || r.URL.Query().Get("q") != "1" {
			http.Error(w, "bad headers", http.StatusForbidden)
			return
		}
		if c, err := r.Cookie("sid"); err != nil || c.Value != "42" {
			http.Error(w, "bad cookie", http.StatusForbidden)
			return
		}
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	eng := newImageStoreEngine(t)
	eng.Net.Cookies.Set(srv.URL, "sid=42")
	src := &model.BookSource{
		URL: srv.URL, Name: "图源", Enabled: true, EnabledCookies: true,
		ConcurrentRate: "120", Header: `{"X-Token":"secret"}`,
	}
	book := &model.Book{URL: srv.URL + "/book/1", Origin: src.URL}
	store := NewImageStore(eng, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	raw := srv.URL + `/img1.png?q=1,{"headers":{"X-Extra":"opt"},"webView":true}`
	got, err := store.Get(ctx, src, book, raw)
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("Get with options = len %d, err %v", len(got), err)
	}
	raw2 := srv.URL + `/img2.png?q=1,{"headers":{"X-Extra":"opt"}}`
	if _, err := store.Get(ctx, src, book, raw2); err != nil {
		t.Fatalf("second Get: %v", err)
	}
	mu.Lock()
	n := len(startTimes)
	gap := time.Duration(0)
	if n >= 2 {
		gap = startTimes[1].Sub(startTimes[0])
	}
	mu.Unlock()
	if gap < 100*time.Millisecond {
		t.Fatalf("rate limit not applied: gap between requests = %v, want >= ~120ms", gap)
	}
	if src.ConcurrentRate != "120" {
		t.Fatal("source rate limit was modified")
	}
	// Second Get for an already-cached URL serves from disk without network.
	if _, err := store.Get(ctx, src, book, raw); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(startTimes) != 2 {
		mu.Unlock()
		t.Fatal("disk-cached image hit the network")
	}
	mu.Unlock()
}

func TestImageStoreSilentNeverOpensVerificationOrWebView(t *testing.T) {
	pngBytes := testPNG(t, 20, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/403") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	eng := newImageStoreEngine(t)
	browser := &silentCoverBrowser{}
	eng.Host.Browser = browser
	plainSrc := &model.BookSource{URL: srv.URL, Name: "普通源", Enabled: true}
	book := &model.Book{URL: srv.URL + "/b", Origin: plainSrc.URL}
	store := NewImageStore(eng, nil)

	// webView option and a 403 response must not open browser pages.
	if _, err := store.Get(context.Background(), plainSrc, book, srv.URL+`/ok.png,{"webView":true}`); err != nil {
		t.Fatalf("image fetch failed: %v", err)
	}
	if _, err := store.Get(context.Background(), plainSrc, book, srv.URL+"/403.png"); err == nil {
		t.Fatal("expected error on 403")
	}
	if browser.calls.Load() != 0 {
		t.Fatalf("image fetch opened browser %d times", browser.calls.Load())
	}

	// If source header JS itself tries startBrowserAwait, it runs in silent mode.
	scriptSrc := &model.BookSource{
		URL: srv.URL, Name: "弹窗源", Enabled: true,
		Header: `@js:java.startBrowserAwait('` + srv.URL + `/verify','验证',true); '{}'`,
	}
	_, _ = store.Get(context.Background(), scriptSrc, book, srv.URL+"/js.png")
	if browser.calls.Load() > 0 && !browser.silent.Load() {
		t.Fatal("browser opened in non-silent context")
	}
}

func TestImageStoreOfflineDiskCacheAndClear(t *testing.T) {
	pngBytes := testPNG(t, 24, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(pngBytes)
	}))
	eng := newImageStoreEngine(t)
	src := &model.BookSource{URL: srv.URL, Name: "离线源", Enabled: true}
	bookA := &model.Book{URL: srv.URL + "/bookA", Origin: src.URL}
	bookB := &model.Book{URL: srv.URL + "/bookB", Origin: src.URL}
	store := NewImageStore(eng, nil)

	if _, err := store.Get(context.Background(), src, bookA, srv.URL+"/a.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(context.Background(), src, bookB, srv.URL+"/b.png"); err != nil {
		t.Fatal(err)
	}
	srv.Close()

	// Fresh store (no in-memory state) reads both images offline from disk.
	fresh := NewImageStore(eng, nil)
	for _, item := range []struct {
		book *model.Book
		url  string
	}{{bookA, srv.URL + "/a.png"}, {bookB, srv.URL + "/b.png"}} {
		got, err := fresh.Get(context.Background(), nil, item.book, item.url)
		if err != nil || !bytes.Equal(got, pngBytes) {
			t.Fatalf("offline read failed: len=%d err=%v", len(got), err)
		}
	}
	// Also works when source cookie jar / URL is offline and source exists.
	if _, err := fresh.Get(context.Background(), src, bookA, srv.URL+"/a.png"); err != nil {
		t.Fatalf("offline read with source failed: %v", err)
	}

	if err := fresh.ClearBook(bookA.URL); err != nil {
		t.Fatal(err)
	}
	if fresh.Exists(bookA.URL, srv.URL+"/a.png") {
		t.Fatal("ClearBook did not remove book A image")
	}
	if !fresh.Exists(bookB.URL, srv.URL+"/b.png") {
		t.Fatal("ClearBook removed book B image")
	}
	if err := fresh.ClearAll(); err != nil {
		t.Fatal(err)
	}
	if fresh.Exists(bookB.URL, srv.URL+"/b.png") {
		t.Fatal("ClearAll did not remove book B image")
	}
}

func TestImageStoreDecodeBoundsComicAndParallel(t *testing.T) {
	pngBytes := testPNG(t, 16, 12)
	var active, maxActive atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			m := maxActive.Load()
			if cur <= m || maxActive.CompareAndSwap(m, cur) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		defer active.Add(-1)
		switch r.URL.Path {
		case "/big.png":
			_, _ = w.Write(hugeHeaderPNG(t, 90000, 90000))
		case "/html":
			_, _ = w.Write([]byte("<html>not an image</html>"))
		default:
			_, _ = w.Write(pngBytes)
		}
	}))
	defer srv.Close()

	eng := newImageStoreEngine(t)
	src := &model.BookSource{URL: srv.URL, Name: "图源", Enabled: true}
	book := &model.Book{URL: srv.URL + "/b", Origin: src.URL}

	var decCalls atomic.Int32
	store := NewImageStore(eng, func(ctx context.Context, s *model.BookSource, b *model.Book, isCover bool, u string, data []byte) ([]byte, error) {
		decCalls.Add(1)
		if isCover || u == "" || len(data) == 0 {
			return nil, errors.New("bad decode args")
		}
		return append([]byte(nil), data...), nil
	})

	// Parallel callers for the same URL only fetch once.
	const callers = 12
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.Get(context.Background(), src, book, srv.URL+"/shared.png")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if decCalls.Load() != 1 {
		t.Fatalf("decode hook called %d times for one shared image", decCalls.Load())
	}

	// Parallel distinct images never exceed semaphore of 4.
	maxActive.Store(0)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = store.Get(context.Background(), src, book, srv.URL+"/p"+string(rune('a'+i))+".png")
		}(i)
	}
	wg.Wait()
	if maxActive.Load() > bookImageParallel {
		t.Fatalf("parallel downloads reached %d, cap %d", maxActive.Load(), bookImageParallel)
	}

	// Oversized pixel count and HTML content rejected and not cached on disk.
	if _, err := store.Get(context.Background(), src, book, srv.URL+"/big.png"); err == nil {
		t.Fatal("huge pixel image was accepted")
	}
	if store.Exists(book.URL, srv.URL+"/big.png") {
		t.Fatal("huge pixel image cached on disk")
	}
	if _, err := store.Get(context.Background(), src, book, srv.URL+"/html"); err == nil {
		t.Fatal("HTML response accepted as image")
	}

	// Comic sources and comic books are refused without network.
	comicSrc := &model.BookSource{URL: srv.URL, Name: "漫画源", Type: model.SourceImage, Enabled: true}
	before := decCalls.Load()
	if _, err := store.Get(context.Background(), comicSrc, book, srv.URL+"/comic.png"); err == nil {
		t.Fatal("comic source image fetch was not refused")
	}
	if _, err := store.Get(context.Background(), src, &model.Book{URL: srv.URL + "/comicbook", Type: model.BookImage}, srv.URL+"/comic2.png"); err == nil {
		t.Fatal("comic book image fetch was not refused")
	}
	if decCalls.Load() != before {
		t.Fatal("comic fetch reached decode hook")
	}
}

// A closed reader must not take the picture away from the offline download.
func TestImageStoreSharedLoadOutlivesItsFirstCaller(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-gate
		_, _ = w.Write(testPNG(t, 8, 8))
	}))
	defer srv.Close()
	store := NewImageStore(newImageStoreEngine(t), nil)
	src := &model.BookSource{URL: srv.URL, Name: "图源", Enabled: true}
	book := &model.Book{URL: srv.URL + "/b", Origin: src.URL}
	ctx, cancel := context.WithCancel(context.Background())
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { _, err := store.Get(ctx, src, book, srv.URL+"/a.png"); first <- err }()
	<-started
	go func() { _, err := store.Get(context.Background(), src, book, srv.URL+"/a.png"); second <- err }()
	for {
		store.mu.Lock()
		refs := 0
		for _, c := range store.inflight {
			refs = c.refs
		}
		store.mu.Unlock()
		if refs == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first caller: %v", err)
	}
	close(gate)
	if err := <-second; err != nil {
		t.Fatalf("second caller: %v", err)
	}
}
