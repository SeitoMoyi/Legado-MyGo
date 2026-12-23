package backup

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"legado-mygo/internal/testserver"
)

func TestFileWebDAVListDirRejectsOutsideAndTraversal(t *testing.T) {
	srv := testserver.StartWebDAV("u", "p")
	defer srv.Close()

	// Custom handler wraps FakeWebDAV only for PROPFIND so we can inject hostile hrefs.
	mux := http.NewServeMux()
	mux.HandleFunc("/dav/books/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">
			  <D:response><D:href>http://evil.example/dav/books/outside.txt</D:href><D:propstat><D:prop><D:getcontentlength>1</D:getcontentlength></D:prop></D:propstat></D:response>
			  <D:response><D:href>/dav/books/../escape.txt</D:href><D:propstat><D:prop><D:getcontentlength>1</D:getcontentlength></D:prop></D:propstat></D:response>
			  <D:response><D:href>/dav/books/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat></D:response>
			  <D:response><D:href>/dav/books/good.txt</D:href><D:propstat><D:prop><D:getcontentlength>5</D:getcontentlength><D:getlastmodified>` + time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat) + `</D:getlastmodified></D:prop></D:propstat></D:response>
			  <D:response><D:href>/dav/books/sub%20dir/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat></D:response>
			</D:multistatus>`))
			return
		}
		srv.ServeHTTP(w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { srv.ServeHTTP(w, r) })
	hs := httptest.NewServer(mux)
	defer hs.Close()

	c2, err := NewFileWebDAVClient(WebDAVConfig{URL: hs.URL, Account: "u", Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := c2.ListDir(context.Background(), hs.URL+"/dav/books/")
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("ListDir kept %d entries, want 2: %+v", len(entries), entries)
	}
	foundFile := false
	for _, e := range entries {
		if e.Name == "good.txt" {
			foundFile = true
			if e.Size != 5 {
				t.Fatalf("size = %d", e.Size)
			}
		}
		if e.Name == "sub dir" && !strings.HasSuffix(e.URL, "sub%20dir/") {
			t.Fatalf("escaped dir URL wrong: %q", e.URL)
		}
	}
	if !foundFile {
		t.Fatal("good.txt missing")
	}
}

func TestFileWebDAVAESLikeHrefParsingAndXMLNamespaces(t *testing.T) {
	for _, ns := range []string{"D:", "d:", "DAV:", ""} {
		srv := testserver.StartWebDAV("u", "p")
		srv.SetXMLNamespace(ns)
		srv.SetFile("/legado/books/一 书.txt", []byte("hello"), time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC))
		c, err := NewFileWebDAVClient(WebDAVConfig{URL: srv.URL, SubDir: "legado", Account: "u", Password: "p"})
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		entries, err := c.ListDir(context.Background(), c.BaseDirURL()+"books/")
		srv.Close()
		if err != nil || len(entries) != 1 || entries[0].Name != "一 书.txt" || entries[0].Size != 5 {
			t.Fatalf("ns %q: entries=%+v err=%v", ns, entries, err)
		}
	}
}

func TestUploadFileCreatesParentsAndRejectsDirAndOversize(t *testing.T) {
	srv := testserver.StartWebDAV("u", "p")
	defer srv.Close()
	c, err := NewFileWebDAVClient(WebDAVConfig{URL: srv.URL, Account: "u", Password: "p", SubDir: "legado"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	dirLocal := t.TempDir()
	if err := c.UploadFile(ctx, srv.URL+"/legado/books/a.txt", dirLocal, 0, nil); !errors.Is(err, ErrUploadNotFile) {
		t.Fatalf("upload dir err = %v", err)
	}
	bigFile := filepath.Join(dirLocal, "big.txt")
	if err := os.WriteFile(bigFile, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.UploadFile(ctx, srv.URL+"/legado/books/big.txt", bigFile, 5, nil); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("oversize upload err = %v", err)
	}

	deepLocal := filepath.Join(dirLocal, "深 书 #1%.txt")
	if err := os.WriteFile(deepLocal, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Parent /legado/books/ does not exist: first PUT gets 409, EnsureDir creates it, retry succeeds.
	if err := c.UploadFile(ctx, srv.URL+"/legado/books/"+url.PathEscape("深 书 #1%.txt"), deepLocal, 0, nil); err != nil {
		t.Fatalf("UploadFile with missing parent: %v", err)
	}
	got, ok := srv.File("/legado/books/深 书 #1%.txt")
	if !ok || !bytes.Equal(got, []byte("payload")) {
		t.Fatalf("uploaded file mismatch: %q %v", got, ok)
	}

	// StatFile on missing returns (nil, nil), on existing returns metadata.
	missing, err := c.StatFile(ctx, srv.URL+"/legado/books/nope.txt")
	if err != nil || missing != nil {
		t.Fatalf("StatFile missing = %+v, %v", missing, err)
	}
	st, err := c.StatFile(ctx, srv.URL+"/legado/books/深%20书%20%231%25.txt")
	if err != nil || st == nil || st.Size != 7 {
		t.Fatalf("StatFile existing = %+v, %v", st, err)
	}
}
