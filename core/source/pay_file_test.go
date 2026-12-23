package source

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"legado-mygo/core/model"
)

func TestPayActionRules(t *testing.T) {
	var sawPost atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/buy") {
			b := make([]byte, 256)
			n, _ := r.Body.Read(b)
			if r.Method == http.MethodPost && strings.Contains(string(b[:n]), "chapter-1") {
				sawPost.Store(true)
				_, _ = w.Write([]byte(`{"ok":true}`))
				return
			}
			http.Error(w, "bad", 400)
			return
		}
		_, _ = w.Write([]byte("<html></html>"))
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)

	baseSrc := func(js string) *model.BookSource {
		return &model.BookSource{URL: srv.URL, Name: "源", Type: model.SourceText, Enabled: true, Content: &model.ContentRule{PayAction: js}}
	}
	b := &model.Book{URL: srv.URL + "/b/1", Origin: srv.URL, Name: "付费书"}
	ch := &model.Chapter{BookURL: b.URL, URL: srv.URL + "/b/1/chapter-1", Title: "第一章 付费", IsVip: true}

	t.Run("URL result", func(t *testing.T) {
		res, err := eng.PayAction(t.Context(), baseSrc(`"https://pay.test/order?id=" + chapter.index`), b, ch)
		if err != nil || res != "https://pay.test/order?id=0" {
			t.Fatalf("res=%q err=%v", res, err)
		}
	})
	t.Run("true and bindings", func(t *testing.T) {
		res, err := eng.PayAction(t.Context(), baseSrc(`baseUrl + "|" + title + "|" + book.name === chapter.url + "|第一章 付费|付费书"`), b, ch)
		if err != nil || res != "true" {
			t.Fatalf("res=%q err=%v", res, err)
		}
	})
	t.Run("java ajax purchase", func(t *testing.T) {
		res, err := eng.PayAction(t.Context(), baseSrc(`java.post(baseUrl.replace('/chapter-1', '/buy'), 'id=chapter-1', {}).body()`), b, ch)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res, "ok") || !sawPost.Load() {
			t.Fatalf("expected server to receive purchase post, res=%q", res)
		}
	})
	t.Run("false result", func(t *testing.T) {
		res, err := eng.PayAction(t.Context(), baseSrc(`false`), b, ch)
		if err != nil || res != "false" {
			t.Fatalf("res=%q err=%v", res, err)
		}
	})
	t.Run("empty rule", func(t *testing.T) {
		if _, err := eng.PayAction(t.Context(), baseSrc("  "), b, ch); err == nil {
			t.Fatal("expected error for blank payAction")
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := eng.PayAction(ctx, baseSrc(`while(true){}`), b, ch); err == nil {
			t.Fatal("expected cancelled context error")
		}
	})
}

func TestInfoFileSourceDownloadURLsAndTextSourceToc(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/s":
			_, _ = w.Write([]byte(`<div class="book"><a class="n" href="/b/1">文件书</a></div>`))
		case "/b/1":
			_, _ = w.Write([]byte(`<html><div class="t">文件书</div><a class="f" href="/dl/one.txt">一</a><a class="f" href="https://cdn.test/two.epub">二</a><div class="toc">/toc/1</div></html>`))
		case "/b/empty":
			_, _ = w.Write([]byte(`<html><div class="t">空链接书</div></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)

	fileSrc := &model.BookSource{
		URL: srv.URL, Name: "文件源", Type: model.SourceFile, Enabled: true, SearchURL: srv.URL + "/s",
		Search: &model.ListRule{BookList: ".book", Name: ".n@text", BookURL: ".n@href"},
		Info:   &model.InfoRule{Name: ".t@text", TocURL: ".toc@text", DownloadURLs: "a.f@href"},
	}
	res, err := eng.Search(t.Context(), fileSrc, "文件", 1)
	if err != nil || len(res) != 1 {
		t.Fatalf("Search on file source = %+v, %v", res, err)
	}
	sb := res[0]
	b := sb.Book()
	if b.Type&model.BookWebFile == 0 {
		t.Fatalf("search book Type = %d, want BookWebFile bit", b.Type)
	}
	if err := eng.Info(t.Context(), fileSrc, b, false); err != nil {
		t.Fatal(err)
	}
	if len(b.DownloadURLs) != 2 || b.DownloadURLs[0] != srv.URL+"/dl/one.txt" || b.DownloadURLs[1] != "https://cdn.test/two.epub" {
		t.Fatalf("DownloadURLs = %v", b.DownloadURLs)
	}

	emptyBook := &model.Book{URL: srv.URL + "/b/empty", Origin: fileSrc.URL, Type: model.BookWebFile}
	if err := eng.Info(t.Context(), fileSrc, emptyBook, false); err == nil || !strings.Contains(err.Error(), "下载链接为空") {
		t.Fatalf("expected 下载链接为空 error, got %v", err)
	}

	textSrc := &model.BookSource{
		URL: srv.URL, Name: "文本源", Type: model.SourceText, Enabled: true,
		Info: &model.InfoRule{Name: ".t@text", TocURL: ".toc@text", DownloadURLs: "a.f@href"},
	}
	tb := &model.Book{URL: srv.URL + "/b/1", Origin: textSrc.URL}
	if err := eng.Info(t.Context(), textSrc, tb, false); err != nil {
		t.Fatal(err)
	}
	if tb.TocURL != srv.URL+"/toc/1" || tb.DownloadURLs != nil || tb.Type&model.BookWebFile != 0 {
		t.Fatalf("text source TocURL=%q DownloadURLs=%v Type=%d", tb.TocURL, tb.DownloadURLs, tb.Type)
	}
}

func TestResolveWebFileNameAndDownloadFile(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16384) // 256 KiB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/direct.epub":
			_, _ = w.Write(payload)
		case "/files/index.php":
			switch r.Method {
			case http.MethodHead:
				w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''%E5%B0%8F%E8%AF%B4.txt")
				w.WriteHeader(200)
			case http.MethodPost:
				body := make([]byte, 64)
				n, _ := r.Body.Read(body)
				if string(body[:n]) != "token=abc" || r.Header.Get("X-Dl") != "yes" || !strings.Contains(r.Header.Get("Cookie"), "k=v") {
					http.Error(w, "bad headers", 403)
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
				_, _ = w.Write(payload)
			}
		case "/files/redir.php":
			w.Header().Set("Location", "/files/actual/redirected.zip")
			w.WriteHeader(302)
		case "/files/actual/redirected.zip":
			_, _ = w.Write(payload)
		case "/files/slow":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", "1000000")
			fl, _ := w.(http.Flusher)
			buf := make([]byte, 8192)
			for i := 0; i < 125; i++ {
				if _, err := w.Write(buf); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(15 * time.Millisecond)
			}
		case "/files/404":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	eng, _ := newTestEngine(t)
	src := &model.BookSource{URL: srv.URL, Name: "文件源", Type: model.SourceFile, Enabled: true, EnabledCookies: true}
	b := &model.Book{URL: srv.URL + "/b/1", Origin: src.URL, Name: "测试小说", Author: "作者甲"}

	if name, err := eng.ResolveWebFileName(t.Context(), src, b, srv.URL+"/files/direct.epub?x=1"); err != nil || name != "direct.epub" {
		t.Fatalf("path filename = %q, %v", name, err)
	}
	if name, err := eng.ResolveWebFileName(t.Context(), src, b, srv.URL+"/files/index.php"); err != nil || name != "小说.txt" {
		t.Fatalf("disposition filename = %q, %v", name, err)
	}
	if name, err := eng.ResolveWebFileName(t.Context(), src, b, srv.URL+"/files/redir.php"); err != nil || name != "redirected.zip" {
		t.Fatalf("location filename = %q, %v", name, err)
	}
	if name, err := eng.ResolveWebFileName(t.Context(), src, b, srv.URL+"/files/index.php,{\"type\":\"epub\"}"); err != nil || name != "小说.txt" {
		t.Fatalf("post option fallback = %q, %v", name, err)
	}
	if name, err := eng.ResolveWebFileName(t.Context(), src, b, "data:application/octet-stream;base64,QUJD"); err != nil || name != "测试小说 作者：作者甲.txt" {
		t.Fatalf("data fallback = %q, %v", name, err)
	}

	dir := t.TempDir()
	t.Run("POST with headers progress and no part left", func(t *testing.T) {
		eng.Net.Cookies.Set(src.URL, "k=v")
		raw := srv.URL + `/files/index.php,{"method":"POST","body":"token=abc","headers":{"X-Dl":"yes"}}`
		dst := filepath.Join(dir, "sub", "book.txt")
		var calls atomic.Int32
		var lastDone, lastTotal atomic.Int64
		res, err := eng.DownloadFile(t.Context(), src, b, raw, dst, 1<<20, func(done, total int64) {
			calls.Add(1)
			lastDone.Store(done)
			lastTotal.Store(total)
		})
		if err != nil || res.Size != int64(len(payload)) {
			t.Fatalf("DownloadFile = %+v, %v", res, err)
		}
		got, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("saved file mismatch: len=%d err=%v", len(got), err)
		}
		if calls.Load() < 2 || lastDone.Load() != int64(len(payload)) || lastTotal.Load() != int64(len(payload)) {
			t.Fatalf("progress calls=%d last=%d/%d", calls.Load(), lastDone.Load(), lastTotal.Load())
		}
		assertNoPart(t, filepath.Dir(dst))
	})

	t.Run("size limit leaves no file", func(t *testing.T) {
		dst := filepath.Join(dir, "too-big.txt")
		_, err := eng.DownloadFile(t.Context(), src, b, srv.URL+"/files/direct.epub", dst, 1024, nil)

		if err == nil || !strings.Contains(err.Error(), "超过") {
			t.Fatalf("expected size limit error, got %v", err)
		}
		assertNoDstOrPart(t, dst)
	})

	t.Run("cancel mid download leaves no file", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		dst := filepath.Join(dir, "cancelled.txt")
		_, err := eng.DownloadFile(ctx, src, b, srv.URL+"/files/slow", dst, 1<<20, func(done, total int64) {
			if done >= 16384 {
				cancel()
			}
		})
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		assertNoDstOrPart(t, dst)
	})

	t.Run("HTTP error leaves no file", func(t *testing.T) {
		dst := filepath.Join(dir, "missing.txt")
		_, err := eng.DownloadFile(t.Context(), src, b, srv.URL+"/files/404", dst, 1<<20, nil)
		if err == nil || !strings.Contains(err.Error(), "404") {
			t.Fatalf("expected 404 error, got %v", err)
		}
		assertNoDstOrPart(t, dst)
	})

	t.Run("data URI base64", func(t *testing.T) {
		dst := filepath.Join(dir, "data.txt")
		raw := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("你好世界"))
		if _, err := eng.DownloadFile(t.Context(), src, b, raw, dst, 1024, nil); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(dst)
		if string(got) != "你好世界" {
			t.Fatalf("data uri content = %q", got)
		}
	})

	t.Run("Content-Disposition traversal sanitized", func(t *testing.T) {
		cdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Disposition", `attachment; filename="../../evil.txt"`)
			_, _ = w.Write([]byte("x"))
		}))
		defer cdSrv.Close()
		name, err := eng.ResolveWebFileName(t.Context(), src, b, cdSrv.URL+"/dl")
		if err != nil || name != "evil.txt" || strings.Contains(name, "/") {
			t.Fatalf("sanitized name = %q, %v", name, err)
		}
	})
}

func assertNoPart(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") || strings.HasPrefix(e.Name(), ".download-") {
			t.Fatalf("leftover partial file %s", e.Name())
		}
	}
}

func assertNoDstOrPart(t *testing.T, dst string) {
	t.Helper()
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("destination exists after failed download: %v", err)
	}
	assertNoPart(t, filepath.Dir(dst))
}

func TestSanitizeFileNameKeepsLongNamesValid(t *testing.T) {
	for _, in := range []string{
		strings.Repeat("长", 100) + ".epub",
		"a." + strings.Repeat("x", 300),
		strings.Repeat("长", 100),
	} {
		got := SanitizeFileName(in)
		if got == "" || len(got) > maxFileNameBytes || !utf8.ValidString(got) {
			t.Errorf("SanitizeFileName(%q) = %q (%d bytes)", in, got, len(got))
		}
	}
	if got := SanitizeFileName(strings.Repeat("长", 100) + ".epub"); !strings.HasSuffix(got, "长.epub") {
		t.Errorf("the extension was lost: %q", got)
	}
}
