package net

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestLimiterRateModeChangeWindowToSerial(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	now := t0
	l := NewLimiter()
	l.now = func() time.Time { return now }

	oldRec, wait := l.try("src", "20/60000")
	if oldRec == nil || wait != 0 || !oldRec.window {
		t.Fatalf("initial window acquire: rec=%v wait=%v", oldRec, wait)
	}
	if r, w := l.try("src", "20/60000"); r != oldRec || w != 0 {
		t.Fatalf("second window acquire: rec=%v wait=%v, want same record immediate", r, w)
	}

	// Switch to serial spacing while the old window usage is still outstanding.
	now = now.Add(5 * time.Millisecond)
	serialRec, wait := l.try("src", "1000")
	if serialRec == nil || wait != 0 || serialRec.window {
		t.Fatalf("serial acquire after mode switch: rec=%v wait=%v, want fresh serial record", serialRec, wait)
	}
	if serialRec == oldRec {
		t.Fatal("mode switch reused the old record")
	}

	// Releasing old records must only touch the old record.
	oldRec.end()
	oldRec.end()
	if serialRec.count != 1 {
		t.Fatalf("old releases changed new serial count to %d, want 1", serialRec.count)
	}

	// New serial request is in flight, so another serial request must wait 1000 ms,
	// not 60000 ms or a leftover window interval.
	r, w := l.try("src", "1000")
	if r != nil || w != 1000*time.Millisecond {
		t.Fatalf("in-flight serial acquire: rec=%v wait=%v, want nil and 1s", r, w)
	}
	serialRec.end()
	now = t0.Add(1004 * time.Millisecond) // serialRec started at t0+5ms
	if _, w := l.try("src", "1000"); w <= 0 || w > time.Millisecond {
		t.Fatalf("serial spacing after release: wait=%v, want <=1ms", w)
	}
	now = t0.Add(1005 * time.Millisecond)
	if r, w := l.try("src", "1000"); r != serialRec || w != 0 {
		t.Fatalf("serial acquire after spacing elapsed: rec=%v wait=%v", r, w)
	}
}

func TestLimiterRateModeChangeSerialToWindow(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	now := t0
	l := NewLimiter()
	l.now = func() time.Time { return now }

	oldRec, wait := l.try("src", "1000")
	if oldRec == nil || wait != 0 || oldRec.window {
		t.Fatalf("initial serial acquire: rec=%v wait=%v", oldRec, wait)
	}

	// Switch to a window rate while the old serial request is still in flight.
	winRec, wait := l.try("src", "3/60000")
	if winRec == nil || wait != 0 || !winRec.window || winRec == oldRec {
		t.Fatalf("window acquire after mode switch: rec=%v wait=%v, want fresh window record immediately", winRec, wait)
	}
	// 3/60000 admits bursts per existing window semantics (count > n waits).
	for i := 0; i < 3; i++ {
		r, w := l.try("src", "3/60000")
		if r != winRec || w != 0 {
			t.Fatalf("burst %d in new window: rec=%v wait=%v, want immediate (not 60000 ms spacing)", i, r, w)
		}
	}
	if r, w := l.try("src", "3/60000"); r != nil || w <= 0 || w > time.Minute {
		t.Fatalf("exhausted window: rec=%v wait=%v, want window wait", r, w)
	}
	heldCount := winRec.count

	// Outstanding old release must balance the old record only.
	oldRec.end()
	if winRec.count != heldCount || winRec.count < 0 {
		t.Fatalf("old serial release changed new window count from %d to %d", heldCount, winRec.count)
	}

	// Window reset after its own 60000 ms interval still works.
	now = t0.Add(60 * time.Second)
	if r, w := l.try("src", "3/60000"); r != winRec || w != 0 {
		t.Fatalf("window after reset: rec=%v wait=%v, want immediate", r, w)
	}
}

func TestLimiterConcurrentModeSwitch(t *testing.T) {
	l := NewLimiter()
	now := time.Unix(1700000000, 0)
	l.now = func() time.Time { return now }

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			rates := []string{"5/1000", "1000", "20/60000", "1000"}
			for i := 0; i < 200; i++ {
				rec, wait := l.try("shared", rates[(g+i)%len(rates)])
				if rec != nil && wait == 0 {
					rec.end()
				}
			}
		}(g)
	}
	wg.Wait()
	if r := l.recs["shared"]; r != nil && r.count < 0 {
		t.Fatalf("record count went negative: %d", r.count)
	}
}

func TestLimiterMalformedRatesNeverPanic(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	now := t0
	l := NewLimiter()
	l.now = func() time.Time { return now }

	rates := []string{"/5", "5/", "/", "//", "20/", "/60000", "a/100", "20/abc", "100", "1/50", "0", ""}
	for round := 0; round < 5; round++ {
		for _, rate := range rates {
			for i := 0; i < 5; i++ {
				rec, wait := l.try("malformed", rate)
				if wait < 0 {
					t.Fatalf("rate %q: negative wait %v", rate, wait)
				}
				if rec != nil && wait == 0 {
					rec.end()
					rec.end() // over-release must not panic either
				}
			}
			now = now.Add(7 * time.Millisecond)
		}
	}
}
