package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

func TestVerificationPageImageAndCookieHelpers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "VerifyUA/1.0" || r.Header.Get("X-Source") != "yes" || !strings.Contains(r.Header.Get("Cookie"), "sid=pre") {
			http.Error(w, fmt.Sprintf("headers=%v", r.Header), http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "cap", Value: "yes", Path: "/"})
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	defer srv.Close()

	e, db := newTestEngine(t)
	src := &model.BookSource{
		URL: srv.URL, Name: "验证源", EnabledCookies: true,
		Header: `{"User-Agent":"VerifyUA/1.0","X-Source":"yes"}`,
	}
	e.Net.Cookies.Set(src.URL, "sid=pre")
	page := e.VerificationPage(context.Background(), src)
	if page.SourceURL != src.URL || page.SourceName != src.Name || page.UserAgent != "VerifyUA/1.0" || page.Cookies != "sid=pre" {
		t.Fatalf("VerificationPage = %+v", page)
	}
	body, err := e.VerificationImage(context.Background(), src, srv.URL+"/cap.png")
	if err != nil || string(body) != "png" {
		t.Fatalf("VerificationImage = %q, %v", body, err)
	}
	if got := e.Net.Cookies.Get(src.URL); !strings.Contains(got, "cap=yes") {
		t.Fatalf("image response cookie = %q", got)
	}

	if err := e.StoreVerificationCookies(src, "sid=GOOD; cf_clearance=clear123"); err != nil {
		t.Fatal(err)
	}
	if got := e.Net.Cookies.Get(src.URL); !strings.Contains(got, "sid=GOOD") || !strings.Contains(got, "cf_clearance=clear123") {
		t.Fatalf("stored engine cookies = %q", got)
	}
	if got := db.Cookie(text.SubDomain(src.URL)); !strings.Contains(got, "cf_clearance=clear123") {
		t.Fatalf("stored database cookies = %q", got)
	}
}

type refetchBrowser struct {
	onAwait func()
}

func (b *refetchBrowser) Open(context.Context, string, string, string) error { return nil }

func (b *refetchBrowser) OpenAwait(ctx context.Context, sourceKey, _, _ string, refetch bool) (string, error) {
	if !refetch {
		return "", fmt.Errorf("refetch=false")
	}
	if b.onAwait != nil {
		b.onAwait()
	}
	return "", nil
}

func (b *refetchBrowser) Code(context.Context, string, string) (string, error) { return "1234", nil }
func (b *refetchBrowser) External(context.Context, string, string, string) error {
	return nil
}

func TestBrowserAwaitRefetchUsesStoredVerificationCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), "sid=PAGE") {
			_, _ = w.Write([]byte(`<div id="c">refetched</div>`))
			return
		}
		_, _ = w.Write([]byte(`<div id="c">visitor</div>`))
	}))
	defer srv.Close()
	e, _ := newTestEngine(t)
	e.Host.Browser = &refetchBrowser{onAwait: func() { e.Net.Cookies.Assign(srv.URL, "sid=PAGE") }}
	src := &model.BookSource{
		URL: srv.URL, Name: "验证源", Enabled: true, EnabledCookies: true,
		Info: &model.InfoRule{Name: `<js>java.startBrowserAwait('` + srv.URL + `/verify', '验证', true).body()</js>`},
	}
	book := &model.Book{URL: srv.URL + "/book", InfoHTML: "x"}
	if err := e.Info(context.Background(), src, book, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(book.Name, "refetched") {
		t.Fatalf("refetched info = %q", book.Name)
	}
}
