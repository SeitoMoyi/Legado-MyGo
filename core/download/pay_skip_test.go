package download

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestOfflineDownloadSkipsUnpaidVipChaptersAndReportsCount(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		fmt.Fprintf(w, `<div id="content">正文 %s</div>`, filepath.Base(r.URL.Path))
	}), 5)
	for i := 1; i <= 5; i++ {
		ch := site.chs[i]
		switch i {
		case 2, 4:
			ch.IsVip, ch.IsPay = true, false
		case 3:
			ch.IsVip, ch.IsPay = true, true
		}
	}
	if err := site.db.ReplaceChapters(site.book.URL, site.chs); err != nil {
		t.Fatal(err)
	}
	m := New(site.db, site.engine, Options{Threads: 2})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	st := waitStatus(t, m, site.book.URL, StatusDone)
	if st.Skipped != 2 || st.Completed != 3 {
		t.Fatalf("state Skipped=%d Completed=%d, want 2 and 3", st.Skipped, st.Completed)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range []string{"/book/ch/1", "/book/ch/3", "/book/ch/5"} {
		if hits[p] != 1 {
			t.Errorf("expected chapter %s fetched once, got %d", p, hits[p])
		}
	}
	for _, p := range []string{"/book/ch/2", "/book/ch/4"} {
		if hits[p] != 0 {
			t.Errorf("unpaid chapter %s must not be fetched, got %d hits", p, hits[p])
		}
	}
}

func TestPrefetchSkipsUnpaidVip(t *testing.T) {
	site := newDownloadSite(t, nil, 4)
	site.chs[1].IsVip = true
	site.chs[2].IsVip, site.chs[2].IsPay = true, true
	m := New(site.db, site.engine, Options{Threads: 2})
	defer m.Close()
	m.Prefetch(t.Context(), site.book, site.chs, 0, 4)
	waitFor(t, 5*time.Second, "prefetch paid chapters", func() bool {
		_, ok2, _ := site.db.Content(site.chs[2])
		_, ok3, _ := site.db.Content(site.chs[3])
		return ok2 && ok3
	})
	if _, ok, _ := site.db.Content(site.chs[1]); ok {
		t.Fatal("prefetch cached unpaid VIP chapter")
	}
}
