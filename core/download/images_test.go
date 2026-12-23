package download

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/source"
)

func downloadTestPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 10))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDownloadSavesChapterImagesOfflineAndClears(t *testing.T) {
	pngBytes := downloadTestPNG(t)
	var picHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/book/ch/1", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<div id="content">第一段<img src="/pic/a.png,{&quot;headers&quot;:{&quot;X-Pic&quot;:&quot;yes&quot;}}" alt="甲">第二段</div>`)
	})
	mux.HandleFunc("/book/ch/2", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<div id="content">坏图也不影响正文<img src="/pic/missing.png">结束</div>`)
	})
	mux.HandleFunc("/pic/a.png", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Pic") != "yes" || r.Header.Get("X-Token") != "tok" {
			http.Error(w, "bad headers", http.StatusForbidden)
			return
		}
		picHits.Add(1)
		_, _ = w.Write(pngBytes)
	})
	mux.HandleFunc("/pic/missing.png", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	site := newDownloadSite(t, mux, 2)
	site.engine.CacheDir = t.TempDir()
	site.src.Header = `{"X-Token":"tok"}`
	if err := site.db.SaveSources(site.src); err != nil {
		t.Fatal(err)
	}
	m := New(site.db, site.engine, Options{Threads: 2})
	defer m.Close()
	rawSrc := site.srv.URL + `/pic/a.png,{"headers":{"X-Pic":"yes"}}`
	m.StartRange(site.book.URL, 0, -1)
	waitStatus(t, m, site.book.URL, StatusDone)

	if !m.ImageStore().Exists(site.book.URL, rawSrc) {
		t.Fatal("downloaded chapter image is not on disk")
	}
	if m.ImageStore().Exists(site.book.URL, site.srv.URL+"/pic/missing.png") {
		t.Fatal("404 image should not be cached on disk")
	}
	if cachedCount(t, site.db) != 2 {
		t.Fatalf("cached chapter count = %d, want 2 (failed picture must not fail chapter)", cachedCount(t, site.db))
	}

	site.srv.Close()
	fresh := source.NewImageStore(site.engine, nil)
	got, err := fresh.Get(context.Background(), nil, site.book, rawSrc)
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("offline image read failed: len=%d err=%v", len(got), err)
	}
	if picHits.Load() != 1 {
		t.Fatalf("picture fetched %d times, want 1 (disk cache)", picHits.Load())
	}

	if err := m.ClearBook(site.book.URL); err != nil {
		t.Fatal(err)
	}
	if m.ImageStore().Exists(site.book.URL, rawSrc) {
		t.Fatal("ClearBook left chapter image on disk")
	}
	m2Dir := m.ImageStore().BookDir(site.book.URL)
	if err := os.MkdirAll(m2Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := m.ImageStore().Path(site.book.URL, rawSrc)
	if err := os.WriteFile(p, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.ClearAll(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("ClearAll left image file: %v", err)
	}
}

func TestDownloadSweepFetchesImagesForAlreadyCachedChapters(t *testing.T) {
	pngBytes := downloadTestPNG(t)
	var picHits, textHits atomic.Int32
	rawSrc := ""
	mux := http.NewServeMux()
	mux.HandleFunc("/book/ch/1", func(w http.ResponseWriter, r *http.Request) {
		textHits.Add(1)
		fmt.Fprint(w, `<div id="content">网络正文<img src="`+rawSrc+`"></div>`)
	})
	mux.HandleFunc("/pic/b.png", func(w http.ResponseWriter, r *http.Request) {
		picHits.Add(1)
		_, _ = w.Write(pngBytes)
	})

	site := newDownloadSite(t, mux, 1)
	rawSrc = site.srv.URL + "/pic/b.png"
	site.engine.CacheDir = t.TempDir()
	if err := site.db.SaveContent(site.chs[1], `已缓存<img src="`+rawSrc+`">`); err != nil {
		t.Fatal(err)
	}

	m := New(site.db, site.engine, Options{Threads: 1})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	waitStatus(t, m, site.book.URL, StatusDone)

	if !m.ImageStore().Exists(site.book.URL, rawSrc) {
		t.Fatal("already-cached chapter's image was not downloaded before StatusDone")
	}
	if picHits.Load() != 1 || textHits.Load() != 0 {
		t.Fatalf("picHits=%d textHits=%d, want 1 and 0", picHits.Load(), textHits.Load())
	}
}

func TestDownloadDecodesPictures(t *testing.T) {
	plain := downloadTestPNG(t)
	scrambled := bytes.Clone(plain)
	for i := range scrambled {
		scrambled[i]--
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/book/ch/1", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<div id="content">正文<img src="/pic/s.png"></div>`)
	})
	mux.HandleFunc("/pic/s.png", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(scrambled) })
	site := newDownloadSite(t, mux, 1)
	site.engine.CacheDir = t.TempDir()
	if site.src.Content == nil {
		site.src.Content = &model.ContentRule{}
	}
	site.src.Content.ImageDecode = `for (var i = 0; i < result.length; i++) { result[i] = result[i] + 1 } result`
	if err := site.db.SaveSources(site.src); err != nil {
		t.Fatal(err)
	}
	m := New(site.db, site.engine, Options{Threads: 1})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	waitStatus(t, m, site.book.URL, StatusDone)
	got, err := os.ReadFile(m.ImageStore().Path(site.book.URL, site.srv.URL+"/pic/s.png"))
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("saved picture: %d bytes, %v", len(got), err)
	}
}
