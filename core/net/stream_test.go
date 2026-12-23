package net

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDownloadEndsWhenServerStalls(t *testing.T) {
	old := downloadStall
	downloadStall = 300 * time.Millisecond
	defer func() { downloadStall = old }()

	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunks := 2
		if r.URL.Path == "/slow" {
			chunks = 8
		}
		// The slow file takes longer than the limit but never goes quiet.
		for range chunks {
			_, _ = w.Write([]byte("12345"))
			w.(http.Flusher).Flush()
			time.Sleep(60 * time.Millisecond)
		}
		if r.URL.Path == "/stall" {
			select {
			case <-stop:
			case <-r.Context().Done():
			}
		}
	}))
	defer srv.Close()
	defer close(stop)

	c := newOfflineClient()
	var out bytes.Buffer
	if _, err := c.Download(t.Context(), &Request{URL: srv.URL + "/slow"}, &out, nil); err != nil || out.Len() != 40 {
		t.Fatalf("slow download: %d bytes, %v", out.Len(), err)
	}
	_, err := c.Download(t.Context(), &Request{URL: srv.URL + "/stall"}, &bytes.Buffer{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled download error = %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.Download(ctx, &Request{URL: srv.URL + "/stall"}, &bytes.Buffer{}, nil); err == nil {
		t.Fatal("a canceled download returned no error")
	}
}
