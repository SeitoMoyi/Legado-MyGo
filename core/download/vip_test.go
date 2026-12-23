package download

import (
	"testing"
	"time"
)

// Android downloads and preloads chapters marked VIP like any other: many
// sources never mark them paid, and fetching the text does not buy anything.
func TestVIPChaptersAreDownloadedAndPrefetched(t *testing.T) {
	site := newDownloadSite(t, nil, 4)
	for _, ch := range site.chs {
		ch.IsVip = true
	}
	if err := site.db.ReplaceChapters(site.book.URL, site.chs); err != nil {
		t.Fatal(err)
	}
	m := New(site.db, site.engine, Options{Threads: 2})
	defer m.Close()
	m.Prefetch(t.Context(), site.book, site.chs, 0, 1)
	waitFor(t, 5*time.Second, "prefetch of a VIP chapter", func() bool {
		_, ok, _ := site.db.Content(site.chs[1])
		return ok
	})
	m.StartRange(site.book.URL, 0, -1)
	waitStatus(t, m, site.book.URL, StatusDone)
	for i, ch := range site.chs {
		if ch.IsVolume {
			continue
		}
		if _, ok, _ := site.db.Content(ch); !ok {
			t.Errorf("chapter %d was not downloaded", i)
		}
	}
}
