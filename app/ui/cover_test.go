package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
)

func solidPNG(t *testing.T, width, height int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testCoverLoader(cacheDir string) (*coverLoader, *App) {
	eng := source.New(nil)
	eng.CacheDir = cacheDir
	app := &App{cfg: Config{Engine: eng}}
	return newCoverLoader(app), app
}

func TestDecodeCoverFormatsAndPixelLimit(t *testing.T) {
	green := color.RGBA{R: 20, G: 220, B: 40, A: 255}
	pngData := solidPNG(t, 80, 100, green)

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 80, 100)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}

	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	first := image.NewPaletted(image.Rect(0, 0, 12, 16), palette)
	for i := range first.Pix {
		first.Pix[i] = 0 // red
	}
	second := image.NewPaletted(first.Rect, palette)
	for i := range second.Pix {
		second.Pix[i] = 1 // blue, must not replace the first frame
	}
	var gifData bytes.Buffer
	if err := gif.EncodeAll(&gifData, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{0, 0}}); err != nil {
		t.Fatal(err)
	}

	const webpBase64 = "UklGRrIBAABXRUJQVlA4TKUBAAAvSsAYAA8w//M///MfeJAkbXvaSG7m8Q3GfYSBJekwQztm/IcZlgwnmWImn2BK7aFmBtnVir6q//8VOkFE/xm4baTIu8c48ArEo6+B3zFKYln3pqClSCKX0begFTAXFOLXHSyF8cCNcZEG4OywuA4KVVfJCiArU7GAgJI8+lJP/OKMT/fBAjevg1cYB7YVkFuWga2lyPi5I0HFy5YTpWIHg0RZpkniRVW9odHAKOwosWuOGdxIyn2OvaCDvhg/we6TwadPBPbqBV58MsLmMJ8yZnOWk8SRz4N+QoyPL+MnamzMvcE1rHNEr91F9GKZPVUcS9w7PhhH36suB9qPeYb/oLk6cuTiJ0wOK3m5h1cKjW6EVZCYMK7dxcKCBdgP9HkKr9gkAO2P8GKZGWVdIAatQa+1IDpt6qyorVwdy01xdW8Jkfk6xjEXmVQQ+HQdFr6OKhIN34dXWq0+0qr6EJSCeeVLH9+gvGTLyqM65PQ44ihzlTXxQKjKbAvshXgir7Lil9w4L2bvMycmjQcqXaMCO6BlY28i+FOLzbfI1vEqxAhotocAAA=="
	webpData, err := base64.StdEncoding.DecodeString(webpBase64)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"png", pngData}, {"jpeg", jpg.Bytes()}, {"gif", gifData.Bytes()}, {"webp", webpData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bm, err := decodeCoverBitmap(tc.data, 24)
			if err != nil {
				t.Fatal(err)
			}
			w, h := bm.Size()
			if w <= 0 || h <= 0 || w > 24 || h > 24 {
				t.Fatalf("size = %d×%d", w, h)
			}
			if tc.name == "gif" {
				tt := myui.NewTester(func() {
					myui.Image(bm).Style(style.Width(12), style.Height(16))
				}, 12, 16)
				defer tt.Close()
				p := tt.Image().RGBAAt(6, 8)
				if p.R < 200 || p.B > 40 {
					t.Fatalf("GIF first frame pixel = %+v, want red", p)
				}
			}
		})
	}

	if _, err := decodeCoverBitmap([]byte("not a picture"), 24); err == nil {
		t.Fatal("broken bytes decoded as a cover")
	}
	huge := hugePNGHeader(100000, 100000)
	if _, err := decodeCoverBitmap(huge, 24); err == nil || !strings.Contains(err.Error(), "尺寸过大") {
		t.Fatalf("huge pixel count error = %v", err)
	}
}

func hugePNGHeader(width, height uint32) []byte {
	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	payload := make([]byte, 13)
	binary.BigEndian.PutUint32(payload[0:4], width)
	binary.BigEndian.PutUint32(payload[4:8], height)
	payload[8] = 8 // bit depth
	payload[9] = 2 // truecolor
	chunk := make([]byte, 0, 25)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(payload)))
	chunk = append(chunk, "IHDR"...)
	chunk = append(chunk, payload...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out.Write(chunk)
	return out.Bytes()
}

func TestCoverMemoryCacheIsBounded(t *testing.T) {
	loader, _ := testCoverLoader("")
	loader.memLimit = 600
	bm, err := decodeCoverBitmap(solidPNG(t, 10, 10, color.RGBA{R: 1, G: 2, B: 3, A: 255}), 10)
	if err != nil {
		t.Fatal(err)
	}
	k1 := coverMemKey{coverKey: coverKey{address: "one"}, maxSide: 10}
	k2 := coverMemKey{coverKey: coverKey{address: "two"}, maxSide: 10}
	loader.memPut(&coverMemItem{key: k1, bm: bm, bytes: 400})
	loader.memPut(&coverMemItem{key: k2, bm: bm, bytes: 400})
	loader.mu.Lock()
	held := loader.memBytes
	loader.mu.Unlock()
	if held > loader.memLimit || held != 400 {
		t.Fatalf("held %d bytes, limit %d", held, loader.memLimit)
	}
	if _, ok := loader.memGet(k1); ok {
		t.Fatal("least recently used bitmap was not evicted")
	}
	if _, ok := loader.memGet(k2); !ok {
		t.Fatal("newest bitmap missing")
	}
}

func TestCoverDiskCacheIsBoundedAndEvictsOldest(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loader, _ := testCoverLoader(cacheDir)
	loader.diskLimit = 100
	ctx := context.Background()
	keys := []coverKey{{address: "one"}, {address: "two"}, {address: "three"}}
	for _, key := range keys {
		loader.writeDisk(ctx, key, []byte("1234"))
	}
	paths := make([]string, len(keys))
	for i, key := range keys {
		paths[i] = loader.diskPath(key)
	}
	now := time.Now()
	if err := os.Chtimes(paths[0], now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(paths[1], now.Add(-2*time.Second), now.Add(-2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(paths[2], now.Add(-time.Second), now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	loader.diskMu.Lock()
	loader.diskLimit = 8
	loader.pruneDiskLocked(loader.coverDir(), true)
	loader.diskMu.Unlock()
	if _, err := os.Stat(paths[1]); !os.IsNotExist(err) {
		t.Fatalf("oldest file still exists: %v", err)
	}
	for _, path := range []string{paths[0], paths[2]} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("newer file %s: %v", path, err)
		}
	}
}

func TestCoverDiskCacheSurvivesRestart(t *testing.T) {
	picture := solidPNG(t, 30, 40, color.RGBA{R: 10, G: 220, B: 20, A: 255})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(picture)
	}))
	defer srv.Close()
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loader1, _ := testCoverLoader(cacheDir)
	ref := coverRef{address: srv.URL + "/cover.png"}
	if _, err := loader1.load(context.Background(), ref, coverListMaxSide); err != nil {
		t.Fatal(err)
	}
	loader2, _ := testCoverLoader(cacheDir)
	if _, err := loader2.load(context.Background(), ref, coverListMaxSide); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("server hits after restart = %d, want 1", hits.Load())
	}
}

func TestCoverLoaderSharesFetchAndBoundsDownloads(t *testing.T) {
	picture := solidPNG(t, 30, 40, color.RGBA{R: 10, G: 220, B: 20, A: 255})
	var hits atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		startOnce.Do(func() { started <- struct{}{} })
		<-release
		_, _ = w.Write(picture)
	}))
	defer srv.Close()
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	defer closeRelease()

	loader, _ := testCoverLoader("")
	ref := coverRef{address: srv.URL + "/same.png"}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := loader.load(context.Background(), ref, coverListMaxSide)
			errs <- err
		}()
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("shared fetch did not start")
	}
	time.Sleep(30 * time.Millisecond)
	if hits.Load() != 1 {
		t.Fatalf("same address fetched %d times, want 1", hits.Load())
	}
	closeRelease()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}

	var active, peak atomic.Int32
	workers := 10
	allStarted := make(chan struct{}, workers)
	releaseAll := make(chan struct{})
	var releaseAllOnce sync.Once
	closeAll := func() { releaseAllOnce.Do(func() { close(releaseAll) }) }
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cur := active.Add(1)
		for {
			old := peak.Load()
			if cur <= old || peak.CompareAndSwap(old, cur) {
				break
			}
		}
		allStarted <- struct{}{}
		<-releaseAll
		active.Add(-1)
		_, _ = w.Write(picture)
	}))
	defer gate.Close()
	defer closeAll()
	done := make(chan error, workers)
	for i := range workers {
		r := coverRef{address: gate.URL + "/cover/" + string(rune('a'+i))}
		go func() {
			_, err := loader.load(context.Background(), r, coverListMaxSide)
			done <- err
		}()
	}
	for range coverFetchWorkers {
		select {
		case <-allStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("download workers did not start")
		}
	}
	time.Sleep(60 * time.Millisecond)
	if peak.Load() > coverFetchWorkers {
		t.Fatalf("peak concurrent downloads = %d, want <= %d", peak.Load(), coverFetchWorkers)
	}
	closeAll()
	for range workers {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestCoverLoaderCancelsQueuedFetch(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer srv.Close()
	loader, _ := testCoverLoader("")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := loader.load(ctx, coverRef{address: srv.URL + "/slow"}, coverListMaxSide)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("download did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled load succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("load did not cancel")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP request was not canceled")
	}
}

func TestCoverFailuresRememberedAndRetried(t *testing.T) {
	picture := solidPNG(t, 30, 40, color.RGBA{R: 10, G: 220, B: 20, A: 255})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(picture)
	}))
	defer srv.Close()

	loader, _ := testCoverLoader("")
	loader.failureTTL = 30 * time.Millisecond
	ref := coverRef{address: srv.URL + "/cover.png"}
	if _, err := loader.load(context.Background(), ref, coverListMaxSide); err == nil {
		t.Fatal("404 did not fail")
	}
	if _, err := loader.load(context.Background(), ref, coverListMaxSide); err == nil {
		t.Fatal("remembered failure did not fail")
	}
	if hits.Load() != 1 {
		t.Fatalf("repaint retried failed cover: hits=%d", hits.Load())
	}
	time.Sleep(45 * time.Millisecond)
	if _, err := loader.load(context.Background(), ref, coverListMaxSide); err != nil {
		t.Fatalf("expired failure did not retry: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after retry = %d, want 2", hits.Load())
	}
}

func TestCoverLoaderRejectsBrokenAndHugePictures(t *testing.T) {
	huge := hugePNGHeader(100000, 100000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/broken":
			_, _ = w.Write([]byte("not a picture"))
		case "/huge":
			_, _ = w.Write(huge)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loader, _ := testCoverLoader(cacheDir)
	for _, path := range []string{"/broken", "/huge"} {
		ref := coverRef{address: srv.URL + path}
		_, err := loader.load(context.Background(), ref, coverListMaxSide)
		if err == nil {
			t.Fatalf("%s decoded as a cover", path)
		}
		if path == "/huge" && !strings.Contains(err.Error(), "尺寸过大") {
			t.Fatalf("huge picture error = %v", err)
		}
		if _, ok := loader.cached(ref, coverListMaxSide); ok {
			t.Fatalf("%s entered the memory cache", path)
		}
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "covers")); !os.IsNotExist(err) {
		t.Fatalf("invalid pictures created a disk cache: %v", err)
	}
}

func TestShownCoverIsNotPolledAfterFailure(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	loader, _ := testCoverLoader("")
	loader.failureTTL = 10 * time.Millisecond
	ref := coverRef{address: srv.URL + "/gone.png"}
	stop := loader.watch(context.Background(), ref, coverListMaxSide, func(*myui.Bitmap) {})
	defer stop()
	time.Sleep(250 * time.Millisecond)
	if n := hits.Load(); n != 1 {
		t.Fatalf("a failed cover on the screen was asked for %d times", n)
	}
	loader.retryKey(ref.key())
	for deadline := time.Now().Add(2 * time.Second); hits.Load() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a refresh did not ask again")
		}
	}
}

func TestCoverRefSkipsPathsOfAnotherDevice(t *testing.T) {
	b := &model.Book{URL: "https://a.test/1", Origin: "https://a.test", CustomCoverURL: "/storage/emulated/0/c.jpg", CoverURL: "/img/1.jpg"}
	if ref := coverRefForBook(b); ref.address != "/img/1.jpg" || ref.local {
		t.Fatalf("online book: %+v", ref)
	}
	b = &model.Book{URL: "/books/a.epub", Origin: model.LocalOrigin, CoverURL: "/data/user/0/io.legado.app/files/covers/1.jpg"}
	if ref := coverRefForBook(b); !ref.local || ref.address != b.URL {
		t.Fatalf("local book: %+v", ref)
	}
}
