package net

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestMaxBytesCapsUnpackedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gzip" {
			w.Header().Set("Content-Encoding", "gzip")
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write(bytes.Repeat([]byte("a"), 512))
			_ = zw.Close()
			_, _ = w.Write(buf.Bytes())
			return
		}
		_, _ = w.Write(bytes.Repeat([]byte("b"), 128))
	}))
	defer srv.Close()

	c := New(nil)
	for _, path := range []string{"/plain", "/gzip"} {
		_, err := c.Do(context.Background(), &Request{URL: srv.URL + path, MaxBytes: 64})
		if err == nil || !strings.Contains(err.Error(), "响应超过") {
			t.Fatalf("%s: err = %v, want response size error", path, err)
		}
	}
	res, err := c.Do(context.Background(), &Request{URL: srv.URL + "/plain", MaxBytes: 128})
	if err != nil || len(res.Body) != 128 {
		t.Fatalf("exact limit: len=%d err=%v", len(res.Body), err)
	}
}
