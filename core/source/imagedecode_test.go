package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"legado-mygo/core/model"
)

func TestDecodeImageCoverAndContent(t *testing.T) {
	e, _ := newTestEngine(t)
	src := &model.BookSource{
		URL:           "https://s.example",
		CoverDecodeJS: `result.map(function (b) { return b ^ 0x5a })`,
		Content:       &model.ContentRule{ImageDecode: `for (var i = 0; i < result.length; i++) { result[i] = result[i] + 1 } result`},
	}
	raw := []byte{1, 2, 200, 255}
	dec, err := e.DecodeImage(context.Background(), src, nil, true, "https://img/1.jpg", raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{1 ^ 0x5a, 2 ^ 0x5a, 200 ^ 0x5a, 255 ^ 0x5a}
	if string(dec) != string(want) {
		t.Fatalf("cover decoded = %v, want %v", dec, want)
	}
	// Plain JavaScript arrays work as results too.
	src.CoverDecodeJS = `[-1, 0, 127].map(function (b) { return b })`
	dec, err = e.DecodeImage(context.Background(), src, nil, true, "u", raw)
	if err != nil || string(dec) != string([]byte{255, 0, 127}) {
		t.Fatalf("js array decoded = %v, err %v", dec, err)
	}

	// Content images use imageDecode, not coverDecodeJs.
	src.CoverDecodeJS = `throw new Error("wrong script")`
	dec, err = e.DecodeImage(context.Background(), src, nil, false, "u", raw)
	if err != nil || string(dec) != string([]byte{2, 3, 201, 0}) {
		t.Fatalf("content decoded = %v, err %v", dec, err)
	}
	src.Content.ImageDecode = `java.base64DecodeToByteArray("AP8=")`
	dec, err = e.DecodeImage(context.Background(), src, nil, false, "u", raw)
	if err != nil || string(dec) != string([]byte{0, 255}) {
		t.Fatalf("base64 decoded = %v, err %v", dec, err)
	}

	// Blank rule passes bytes through unchanged.
	src.Content.ImageDecode = "  "
	dec, err = e.DecodeImage(context.Background(), src, nil, false, "u", raw)
	if err != nil || string(dec) != string(raw) {
		t.Fatalf("blank rule = %v, %v", dec, err)
	}
	dec, err = e.DecodeImage(context.Background(), nil, nil, true, "u", raw)
	if err != nil || string(dec) != string(raw) {
		t.Fatalf("nil source = %v, %v", dec, err)
	}
}

func TestDecodeImageVarsAndFailures(t *testing.T) {
	e, _ := newTestEngine(t)
	var mu sync.Mutex
	var logged []string
	restore := e.SetDebug(func(m Message) {
		mu.Lock()
		logged = append(logged, m.Text)
		mu.Unlock()
	})
	defer restore()

	src := &model.BookSource{
		URL:           "https://s.example",
		CoverDecodeJS: `result.length == 3 && src == "http://img/c.jpg" && book.getName() == "书甲" && source.getBookSourceUrl() == "https://s.example" ? result : null`,
	}
	b := &model.Book{Name: "书甲"}
	dec, err := e.DecodeImage(context.Background(), src, b, true, "http://img/c.jpg", []byte{9, 8, 7})
	if err != nil || string(dec) != string([]byte{9, 8, 7}) {
		t.Fatalf("vars check failed: %v %v", dec, err)
	}

	// book is null when the caller has none.
	src.CoverDecodeJS = `book === null ? result : null`
	dec, err = e.DecodeImage(context.Background(), src, nil, true, "u", []byte{4})
	if err != nil || string(dec) != string([]byte{4}) {
		t.Fatalf("null book: %v %v", dec, err)
	}

	// A throwing script returns an error and writes the debug log.
	src.CoverDecodeJS = `throw new Error("bad key")`
	if _, err := e.DecodeImage(context.Background(), src, b, true, "http://img/bad.jpg", []byte{1}); err == nil {
		t.Fatal("throwing script must return an error")
	}
	// A non-byte result is an error too.
	src.CoverDecodeJS = `"not bytes"`
	if _, err := e.DecodeImage(context.Background(), src, b, true, "u", []byte{1}); err == nil {
		t.Fatal("string result must return an error")
	}
	// An endless script is cut off by the budget.
	src.CoverDecodeJS = `while (true) {}`
	e.ScriptBudget = 80 * time.Millisecond
	start := time.Now()
	if _, err := e.DecodeImage(context.Background(), src, b, true, "u", []byte{1}); err == nil {
		t.Fatal("endless script must fail")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("budget did not stop the script")
	}
	mu.Lock()
	joined := strings.Join(logged, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "http://img/bad.jpg解密错误") {
		t.Fatalf("debug log missing failure entry: %q", joined)
	}
}

func TestSearchCoverRule(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cover" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><img class="cover" src="/pic/a.png"/></body></html>`)
	}))
	defer srv.Close()
	e, _ := newTestEngine(t)
	book := &model.Book{Name: "书甲", Author: "作者"}
	rule := &model.CoverRule{Enable: true, SearchURL: srv.URL + "/cover?q={{key}}", CoverRule: `.cover@src`}

	u, err := e.SearchCoverRule(context.Background(), rule, book)
	if err != nil || u != srv.URL+"/pic/a.png" {
		t.Fatalf("cover url = %q, err %v", u, err)
	}

	// Disabled or incomplete rules find nothing.
	rule.Enable = false
	u, err = e.SearchCoverRule(context.Background(), rule, book)
	if err != nil || u != "" {
		t.Fatalf("disabled rule = %q, %v", u, err)
	}
	rule.Enable = true
	rule.CoverRule = ".missing@src"
	u, err = e.SearchCoverRule(context.Background(), rule, book)
	if err != nil || u != "" {
		t.Fatalf("no match should be empty, got %q, %v", u, err)
	}
}

// A shelf full of covers decodes by itself: a script must not open windows.
func TestDecodeImageIsSilent(t *testing.T) {
	e, _ := newTestEngine(t)
	browser := &silentCoverBrowser{}
	e.Host.Browser = browser
	src := &model.BookSource{URL: "https://s.example", CoverDecodeJS: `java.startBrowserAwait('https://s.example/verify','验证',true); result`}
	_, _ = e.DecodeImage(context.Background(), src, nil, true, "u", []byte{1})
	if browser.calls.Load() != 1 || !browser.silent.Load() {
		t.Fatalf("browser calls=%d silent=%v", browser.calls.Load(), browser.silent.Load())
	}
}
