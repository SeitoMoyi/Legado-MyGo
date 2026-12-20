package download

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
)

type downloadSite struct {
	t      *testing.T
	srv    *httptest.Server
	db     *store.Store
	engine *source.Engine
	src    *model.BookSource
	book   *model.Book
	chs    []*model.Chapter
}

func newDownloadSite(t *testing.T, handler http.Handler, chapters int) *downloadSite {
	t.Helper()
	if handler == nil {
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `<div id="content">%s</div>`, filepath.Base(r.URL.Path))
		})
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	db, err := store.Open(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	src := &model.BookSource{
		URL: srv.URL, Name: "缓存测试源", Enabled: true, EnabledCookies: true,
		Content: &model.ContentRule{Content: "#content@html"},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	ds := &downloadSite{t: t, srv: srv, db: db, engine: eng, src: src}
	ds.book = ds.addBook(srv.URL+"/book", "缓存测试书", chapters)
	return ds
}

func (d *downloadSite) addBook(bookURL, name string, n int) *model.Book {
	d.t.Helper()
	b := &model.Book{URL: bookURL, Origin: d.src.URL, OriginName: d.src.Name, Name: name, Author: "作者", Type: model.BookText, CanUpdate: true, TotalChapterNum: n}
	if err := d.db.SaveBook(b); err != nil {
		d.t.Fatal(err)
	}
	chs := make([]*model.Chapter, 0, n+1)
	chs = append(chs, &model.Chapter{BookURL: bookURL, URL: bookURL + "/volume", Title: "第一卷", Index: 0, IsVolume: true})
	for i := 1; i <= n; i++ {
		chs = append(chs, &model.Chapter{BookURL: bookURL, URL: fmt.Sprintf("%s/ch/%d", bookURL, i), Title: fmt.Sprintf("第%d章", i), Index: i})
	}
	if err := d.db.ReplaceChapters(bookURL, chs); err != nil {
		d.t.Fatal(err)
	}
	d.chs = chs
	return b
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func waitStatus(t *testing.T, m *Manager, url string, status Status) BookState {
	t.Helper()
	var state BookState
	waitFor(t, 5*time.Second, fmt.Sprintf("status %s", status), func() bool {
		got, ok := m.State(url)
		if !ok || got.Status != status {
			return false
		}
		state = got
		return true
	})
	return state
}

func cachedCount(t *testing.T, db *store.Store) int {
	t.Helper()
	stats, err := db.AllCacheStats()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, st := range stats {
		n += st.Cached
	}
	return n
}

func TestQueueBoundsConcurrencySkipsCachedAndVolumes(t *testing.T) {
	var current, peak atomic.Int32
	var mu sync.Mutex
	hits := map[string]int{}
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := current.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		defer current.Add(-1)
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		time.Sleep(45 * time.Millisecond)
		fmt.Fprintf(w, `<div id="content">raw-%s</div>`, filepath.Base(r.URL.Path))
	}), 6)

	// Chapter 2 is already cached and must not be fetched again.
	token, _, _ := site.db.CacheToken(site.book.URL)
	if saved, err := site.db.SaveCachedContent(token, site.chs[2], "already-cached"); err != nil || !saved {
		t.Fatalf("seed cache = %v, %v", saved, err)
	}
	m := New(site.db, site.engine, Options{Threads: 3, PerSource: 3, RetryDelay: 5 * time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	state := waitStatus(t, m, site.book.URL, StatusDone)
	if state.Completed != 5 || state.Failed != 0 {
		t.Fatalf("state = %+v", state)
	}
	if peak.Load() > 3 {
		t.Fatalf("concurrency peaked at %d, want at most 3", peak.Load())
	}
	if peak.Load() < 2 {
		t.Fatalf("concurrency never exceeded 1 (peak %d)", peak.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if hits["/book/ch/2"] != 0 || hits["/book/volume"] != 0 {
		t.Fatalf("cached chapter or volume fetched: %v", hits)
	}
	for i := 1; i <= 6; i++ {
		if i == 2 {
			continue
		}
		if hits[fmt.Sprintf("/book/ch/%d", i)] != 1 {
			t.Fatalf("chapter %d hits = %d, all=%v", i, hits[fmt.Sprintf("/book/ch/%d", i)], hits)
		}
		got, ok, err := site.db.Content(site.chs[i])
		want := fmt.Sprintf("　　raw-%d", i)
		if err != nil || !ok || got != want {
			t.Fatalf("chapter %d cache = %q, %v, %v; want %q", i, got, ok, err, want)
		}
	}
}

func TestPerSourceConcurrencyBound(t *testing.T) {
	var current, peak atomic.Int32
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := current.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		defer current.Add(-1)
		time.Sleep(35 * time.Millisecond)
		fmt.Fprint(w, `<div id="content">ok</div>`)
	}), 6)
	m := New(site.db, site.engine, Options{Threads: 8, PerSource: 2, RetryDelay: time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	waitStatus(t, m, site.book.URL, StatusDone)
	if peak.Load() > 2 || peak.Load() < 2 {
		t.Fatalf("per-source peak = %d, want 2", peak.Load())
	}
}

func TestMissingTOCIsFetchedThenDownloaded(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/book", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<h1 id="name">空目录书</h1><div id="author">作者</div><a id="toc" href="/toc">目录</a>`)
	})
	mux.HandleFunc("/toc", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<ul id="chapters">`)
		for i := 1; i <= 4; i++ {
			fmt.Fprintf(w, `<li><a href="/ch/%d">第%d章</a></li>`, i, i)
		}
		fmt.Fprint(w, `</ul>`)
	})
	mux.HandleFunc("/ch/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<div id="content">正文 %s</div>`, filepath.Base(r.URL.Path))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	db, err := store.Open(filepath.Join(t.TempDir(), "prepare.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	src := &model.BookSource{
		URL: srv.URL, Name: "目录源", Enabled: true,
		Info:    &model.InfoRule{Name: "#name@text", Author: "#author@text", TocURL: "#toc@href"},
		Toc:     &model.TocRule{ChapterList: "#chapters li a", ChapterName: "text", ChapterURL: "href"},
		Content: &model.ContentRule{Content: "#content@html"},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{URL: srv.URL + "/book", Origin: srv.URL, Name: "空目录书", Author: "作者", Type: model.BookText}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	m := New(db, eng, Options{Threads: 2, RetryDelay: 5 * time.Millisecond})
	defer m.Close()
	m.StartRange(b.URL, 0, -1)
	waitStatus(t, m, b.URL, StatusDone)
	chs, err := db.Chapters(b.URL)
	if err != nil || len(chs) != 4 {
		t.Fatalf("prepared chapters = %d, %v", len(chs), err)
	}
	if cached := cachedCount(t, db); cached != 4 {
		t.Fatalf("cached %d chapters after TOC preparation", cached)
	}
}

func TestRetriesThenRetryFailed(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	failing := atomic.Bool{}
	failing.Store(true)
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		n := hits[r.URL.Path]
		mu.Unlock()
		if r.URL.Path == "/book/ch/2" && n <= 2 || r.URL.Path == "/book/ch/3" && failing.Load() {
			fmt.Fprint(w, `<div id="content"></div>`)
			return
		}
		fmt.Fprintf(w, `<div id="content">ok-%s</div>`, filepath.Base(r.URL.Path))
	}), 3)
	m := New(site.db, site.engine, Options{Threads: 3, PerSource: 3, RetryDelay: 5 * time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	state := waitStatus(t, m, site.book.URL, StatusFailed)
	if state.Failed != 1 || state.Completed != 2 || !strings.Contains(state.Error, "缓存失败") {
		t.Fatalf("failed state = %+v", state)
	}
	mu.Lock()
	if hits["/book/ch/2"] != 3 || hits["/book/ch/3"] != 3 {
		t.Fatalf("hits after retries = %v, want 3 each", hits)
	}
	mu.Unlock()
	failing.Store(false)
	m.RetryFailed(site.book.URL)
	state = waitStatus(t, m, site.book.URL, StatusDone)
	if state.Failed != 0 {
		t.Fatalf("state after retry = %+v", state)
	}
	mu.Lock()
	if hits["/book/ch/3"] != 4 {
		t.Fatalf("retry failed did not fetch chapter 3 once: %v", hits)
	}
	mu.Unlock()
}

func TestPauseResumeAndCancel(t *testing.T) {
	started := make(chan struct{}, 1)
	cancelStarted := make(chan struct{}, 1)
	var first atomic.Bool
	first.Store(true)
	release := make(chan struct{})
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/book/ch/1" && first.CompareAndSwap(true, false) {
			started <- struct{}{}
			select {
			case <-r.Context().Done():
				return
			case <-release:
			}
		}
		if r.URL.Path == "/cancel/ch/1" {
			cancelStarted <- struct{}{}
			<-r.Context().Done()
			return
		}
		time.Sleep(10 * time.Millisecond)
		fmt.Fprintf(w, `<div id="content">ok-%s</div>`, filepath.Base(r.URL.Path))
	}), 3)
	other := site.addBook(site.srv.URL+"/cancel", "取消测试书", 2)
	m := New(site.db, site.engine, Options{Threads: 1, PerSource: 1, RetryDelay: 5 * time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not start")
	}
	m.Pause(site.book.URL)
	waitStatus(t, m, site.book.URL, StatusPaused)
	waitFor(t, 3*time.Second, "active request to stop", func() bool {
		state, _ := m.State(site.book.URL)
		return state.Active == 0
	})
	if cached := cachedCount(t, site.db); cached != 0 {
		t.Fatalf("pause cached %d chapters", cached)
	}
	close(release)
	m.Resume(site.book.URL)
	waitStatus(t, m, site.book.URL, StatusDone)
	if cached := cachedCount(t, site.db); cached != 3 {
		t.Fatalf("resume cached %d chapters, want 3", cached)
	}

	// Cancel keeps already cached chapters and lets no new request finish.
	m.StartRange(other.URL, 0, -1)
	select {
	case <-cancelStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel request did not start")
	}
	m.Cancel(other.URL)
	waitStatus(t, m, other.URL, StatusCancelled)
	waitFor(t, 3*time.Second, "canceled request to stop", func() bool {
		state, _ := m.State(other.URL)
		return state.Active == 0
	})
	chs, _ := site.db.Chapters(other.URL)
	for _, ch := range chs {
		if ch.IsVolume {
			continue
		}
		if _, ok, err := site.db.Content(ch); err != nil || ok {
			t.Fatalf("canceled download cached %s: %v, %v", ch.URL, ok, err)
		}
	}
	if cached := cachedCount(t, site.db); cached != 3 {
		t.Fatalf("cancel changed the prior cached count: %d", cached)
	}
}

func TestDeleteSwitchAndTOCRefreshDropOldWrites(t *testing.T) {
	for _, mode := range []string{"delete", "switch", "removed"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				started <- struct{}{}
				<-release
				fmt.Fprint(w, `<div id="content">late body</div>`)
			}), 1)
			m := New(site.db, site.engine, Options{Threads: 1, PerSource: 1, RetryDelay: time.Millisecond})
			defer m.Close()
			m.StartRange(site.book.URL, 0, -1)
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("request did not start")
			}
			switch mode {
			case "delete":
				if err := site.db.DeleteBook(site.book.URL); err != nil {
					t.Fatal(err)
				}
			case "removed":
				chs := []*model.Chapter{{BookURL: site.book.URL, URL: site.book.URL + "/ch/new", Title: "新章"}}
				if err := site.db.ReplaceChapters(site.book.URL, chs); err != nil {
					t.Fatal(err)
				}
			case "switch":
				src2 := &model.BookSource{URL: site.srv.URL + "/second", Name: "换源", Enabled: true, Content: &model.ContentRule{Content: "#content@html"}}
				if err := site.db.SaveSources(src2); err != nil {
					t.Fatal(err)
				}
				nb := &model.Book{URL: site.book.URL, Origin: src2.URL, Name: "换源后的书", Author: "作者", Type: model.BookText}
				nch := []*model.Chapter{{BookURL: nb.URL, URL: site.book.URL + "/ch/1", Title: "新章节", Index: 0}}
				if err := site.db.SwitchBook(site.book.URL, nb, nch); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			waitFor(t, 3*time.Second, "task to stop", func() bool {
				st, ok := m.State(site.book.URL)
				return ok && st.Active == 0 && st.Pending == 0 && st.Status != StatusRunning
			})
			if mode == "delete" {
				if _, ok, err := site.db.Content(site.chs[1]); err != nil || ok {
					t.Fatalf("deleted book received write: %v, %v", ok, err)
				}
			} else if cached := cachedCount(t, site.db); cached != 0 {
				t.Fatalf("%s left %d stale cached chapters", mode, cached)
			}
		})
	}
}

// Opening a book or updating the shelf reloads the chapter list. That must not
// end a running download, and chapters no longer listed are left out.
func TestDownloadGoesOnWhenTOCIsRefreshed(t *testing.T) {
	started := make(chan struct{}, 8)
	release := make(chan struct{})
	var hits atomic.Int32
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		started <- struct{}{}
		<-release
		fmt.Fprint(w, `<div id="content">body</div>`)
	}), 4)
	m := New(site.db, site.engine, Options{Threads: 1, PerSource: 1, RetryDelay: time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not start")
	}
	chs, _ := site.db.Chapters(site.book.URL)
	if err := site.db.ReplaceChapters(site.book.URL, chs[:len(chs)-1]); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitStatus(t, m, site.book.URL, StatusDone)
	if cached := cachedCount(t, site.db); cached != 3 || hits.Load() != 3 {
		t.Fatalf("cached %d chapters with %d requests, want 3 and 3", cached, hits.Load())
	}
}

type askingBrowser struct {
	host.Browser
	asked atomic.Int32
}

func (b *askingBrowser) OpenAwait(ctx context.Context, _, _, _ string, _ bool) (string, error) {
	if host.IsSilent(ctx) {
		return "", host.ErrPromptSilent
	}
	b.asked.Add(1)
	return "passed", nil
}

// A download cannot show a verification page and says so; the reader can.
func TestOnlyTheReaderMayAskForVerification(t *testing.T) {
	site := newDownloadSite(t, nil, 3)
	browser := &askingBrowser{}
	site.engine.Host.Browser = browser
	site.src.Content = &model.ContentRule{Content: `<js>java.startBrowserAwait("` + site.srv.URL + `/check", "验证", false).body()</js>`}
	if err := site.db.SaveSources(site.src); err != nil {
		t.Fatal(err)
	}
	m := New(site.db, site.engine, Options{Threads: 1, RetryDelay: time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	if st := waitStatus(t, m, site.book.URL, StatusFailed); !strings.Contains(st.Error, "验证") || browser.asked.Load() != 0 {
		t.Fatalf("state = %+v, asked %d", st, browser.asked.Load())
	}
	ctx, cancel := host.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := m.ReaderContent(ctx, site.src, site.book, site.chs[1], "")
	if err != nil || !strings.Contains(res.Text, "passed") || browser.asked.Load() != 1 {
		t.Fatalf("reader = %+v, %v, asked %d", res, err, browser.asked.Load())
	}
}

// The reader joining a background fetch that fails tries once more by itself.
func TestReaderRetriesAfterJoinedBackgroundFailure(t *testing.T) {
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var hits atomic.Int32
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			started <- struct{}{}
			<-release
			http.Error(w, "", http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `<div id="content">good</div>`)
	}), 1)
	m := New(site.db, site.engine, Options{Threads: 1, RetryDelay: time.Hour})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("download did not start")
	}
	go func() {
		waitFor(t, 3*time.Second, "reader to join", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			for _, c := range m.inflight {
				return c.refs == 2
			}
			return false
		})
		close(release)
	}()
	ctx, cancel := host.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := m.ReaderContent(ctx, site.src, site.book, site.chs[1], "")
	if err != nil || !strings.Contains(res.Text, "good") {
		t.Fatalf("reader = %+v, %v", res, err)
	}
}

func TestPrefetchDownloadAndReaderShareFetch(t *testing.T) {
	var hitsMu sync.Mutex
	hits := map[string]int{}
	started := make(chan struct{}, 8)
	release := make(chan struct{})
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsMu.Lock()
		hits[r.URL.Path]++
		hitsMu.Unlock()
		started <- struct{}{}
		<-release
		fmt.Fprintf(w, `<div id="content">shared-%s</div>`, filepath.Base(r.URL.Path))
	}), 2)
	m := New(site.db, site.engine, Options{Threads: 4, PerSource: 4, RetryDelay: time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	for range 2 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("download requests did not start")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	readDone := make(chan error, 1)
	go func() {
		_, err := m.ReaderContent(ctx, site.src, site.book, site.chs[1], site.chs[2].URL)
		readDone <- err
	}()
	m.Prefetch(ctx, site.book, site.chs, 1, 1)
	waitRefs := func(chapterURL string, want int) {
		waitFor(t, 3*time.Second, "shared waiter "+chapterURL, func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			for _, call := range m.inflight {
				if call.key.chapter == chapterURL && call.refs >= want {
					return true
				}
			}
			return false
		})
	}
	waitRefs(site.chs[1].URL, 2)
	waitRefs(site.chs[2].URL, 2)
	close(release)
	if err := <-readDone; err != nil {
		t.Fatalf("reader fetch: %v", err)
	}
	waitStatus(t, m, site.book.URL, StatusDone)
	hitsMu.Lock()
	defer hitsMu.Unlock()
	if hits["/book/ch/1"] != 1 || hits["/book/ch/2"] != 1 {
		t.Fatalf("duplicate requests: %v", hits)
	}
}

func TestStopsAfterRepeatedLoginFailureAndDisabledSource(t *testing.T) {
	var hits atomic.Int32
	site := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `<div id="content">requires login</div>`)
	}), 4)
	site.src.LoginCheckJS = "true"
	if err := site.db.SaveSources(site.src); err != nil {
		t.Fatal(err)
	}
	m := New(site.db, site.engine, Options{Threads: 1, PerSource: 1, RetryDelay: 5 * time.Millisecond})
	defer m.Close()
	m.StartRange(site.book.URL, 0, -1)
	state := waitStatus(t, m, site.book.URL, StatusFailed)
	if hits.Load() != 3 || !strings.Contains(state.Error, "登录") {
		t.Fatalf("hits=%d state=%+v", hits.Load(), state)
	}

	site2 := newDownloadSite(t, nil, 2)
	if err := site2.db.SetSourceEnabled(site2.src.URL, false); err != nil {
		t.Fatal(err)
	}
	m2 := New(site2.db, site2.engine, Options{Threads: 1, RetryDelay: time.Millisecond})
	defer m2.Close()
	m2.StartRange(site2.book.URL, 0, -1)
	state = waitStatus(t, m2, site2.book.URL, StatusFailed)
	if !strings.Contains(state.Error, "停用") || cachedCount(t, site2.db) != 0 {
		t.Fatalf("disabled source state=%+v cached=%d", state, cachedCount(t, site2.db))
	}

	// A login wall answered with HTTP 403 is also source-wide, not retried
	// once per chapter.
	var denied atomic.Int32
	site3 := newDownloadSite(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		denied.Add(1)
		http.Error(w, "forbidden", http.StatusForbidden)
	}), 4)
	m3 := New(site3.db, site3.engine, Options{Threads: 1, RetryDelay: 5 * time.Millisecond})
	defer m3.Close()
	m3.StartRange(site3.book.URL, 0, -1)
	state = waitStatus(t, m3, site3.book.URL, StatusFailed)
	if denied.Load() != 3 || !strings.Contains(state.Error, "403") || cachedCount(t, site3.db) != 0 {
		t.Fatalf("403 hits=%d state=%+v cached=%d", denied.Load(), state, cachedCount(t, site3.db))
	}
}
