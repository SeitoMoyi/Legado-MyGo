package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/store"
)

type detailTestServer struct {
	srv *httptest.Server

	mu       sync.Mutex
	bookHits int
	tocHits  int
	block    chan struct{}
	started  chan struct{}
}

func newDetailTestServer(t *testing.T) *detailTestServer {
	t.Helper()
	x := &detailTestServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div class="item">
			<a class="title" href="/book/1">江南夜雨录</a>
			<span class="author">青灯客</span>
			<span class="kind">武侠</span>
			<span class="latest">第四章 远山青黛</span>
			<p class="intro">一段关于江南渡口的旧事。</p>
		</div></body></html>`)
	})
	mux.HandleFunc("/book/1", func(w http.ResponseWriter, r *http.Request) {
		x.mu.Lock()
		x.bookHits++
		block, started := x.block, x.started
		x.mu.Unlock()
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		if block != nil {
			select {
			case <-block:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body>
			<h1 id="name">江南夜雨录</h1>
			<div id="author">青灯客</div>
			<div id="intro">一段关于江南渡口的旧事。</div>
			<a id="toc" href="/book/1/toc">目录</a>
		</body></html>`)
	})
	mux.HandleFunc("/book/1/toc", func(w http.ResponseWriter, r *http.Request) {
		x.mu.Lock()
		x.tocHits++
		x.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><ul id="chapters">
			<li><a href="/book/1/ch/1">第一章 渡口夜雨</a></li>
			<li><a href="/book/1/ch/2">第二章 江面大雾</a></li>
			<li><a href="/book/1/ch/3">第三章 天明雾散</a></li>
			<li><a href="/book/1/ch/4">第四章 远山青黛</a></li>
		</ul></body></html>`)
	})
	mux.HandleFunc("/book/1/ch/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">雨落在青石板上，檐下灯笼轻轻摇曳。渡口见——别带旁人。</div></body></html>`)
	})
	mux.HandleFunc("/book/1/ch/2", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">江面大雾弥漫，远山沉在墨色里，孤舟缓缓离岸。</div></body></html>`)
	})
	mux.HandleFunc("/book/1/ch/3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">天明雾散，两岸青山迎面而来，旅途方才开始。</div></body></html>`)
	})
	mux.HandleFunc("/book/1/ch/4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><div id="content">远山青黛，江风渐暖，故事仍在继续。</div></body></html>`)
	})
	x.srv = httptest.NewServer(mux)
	t.Cleanup(x.srv.Close)
	return x
}

func (x *detailTestServer) counts() (book, toc int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.bookHits, x.tocHits
}

func (x *detailTestServer) pauseBook() (chan struct{}, func()) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	x.mu.Lock()
	x.block = release
	x.started = started
	x.mu.Unlock()
	unpause := func() {
		once.Do(func() {
			close(release)
			x.mu.Lock()
			x.block = nil
			x.started = nil
			x.mu.Unlock()
		})
	}
	return started, unpause
}

func newDetailTestApp(t *testing.T, baseURL string) (*App, *store.Store) {
	t.Helper()
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail-redesign.db"), nil)
	if _, _, err := app.ImportSourcesJSON(makeTestSourceJSON(baseURL)); err != nil {
		t.Fatal(err)
	}
	return app, db
}

func searchForDetail(t *testing.T, tt *myui.Tester, query string) {
	t.Helper()
	if err := tt.Focus("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tt.Type(query)
	tt.Key(0, myui.KeyEnter)
}

func openDetailFromSearch(t *testing.T, app *App, tt *myui.Tester, width float32) {
	t.Helper()
	if width >= 720 {
		click(t, tt, "导航:搜索")
	} else {
		click(t, tt, "底部:搜索")
	}
	searchForDetail(t, tt, "江南")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool {
		return tt.HasText("搜索结果:江南夜雨录")
	})
	click(t, tt, "搜索结果:江南夜雨录")
	waitUntil(t, tt, 5*time.Second, "detail loaded", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() &&
			len(app.detailChapters.Peek()) == 4 && tt.HasText("共 4 章")
	})
}

func TestDetailPullToRefreshTriggersRefresh(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width float32
	}{
		{"mobile", 360},
		{"wide", 1080},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestOverscroll(t, 2)
			srv := newDetailTestServer(t)
			app, _ := newDetailTestApp(t, srv.srv.URL)
			tt := myui.NewTester(app.View, tc.width, 800)
			t.Cleanup(tt.Close)
			openDetailFromSearch(t, app, tt, tc.width)

			started, release := srv.pauseBook()
			t.Cleanup(release)
			beforeBook, _ := srv.counts()
			p := myui.Point{X: 180, Y: 300}
			tt.FingerDown(p)
			tt.FingerMove(myui.Point{X: p.X, Y: p.Y + 12})
			tt.Advance(16 * time.Millisecond)
			fingerDrag(tt, myui.Point{X: p.X, Y: p.Y + 12}, myui.Point{X: p.X, Y: p.Y + 220}, 8)
			tt.FingerUp(myui.Point{X: p.X, Y: p.Y + 220})
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("pull refresh did not request the book source")
			}
			waitUntil(t, tt, 3*time.Second, "detail refresh busy", func() bool {
				return app.detailBusy.Peek() && app.detailRefreshBusy.Peek()
			})
			release()
			waitUntil(t, tt, 5*time.Second, "detail refresh done", func() bool {
				return !app.detailBusy.Peek() && !app.detailRefreshBusy.Peek()
			})
			if afterBook, _ := srv.counts(); afterBook <= beforeBook {
				t.Fatalf("pull refresh made no request: %d -> %d", beforeBook, afterBook)
			}
			waitUntil(t, tt, 3*time.Second, "detail content after refresh", func() bool {
				return len(app.detailChapters.Peek()) == 4 && tt.HasText("共 4 章")
			})
			assertCleanTester(t, tt)
		})
	}
}

func TestDetailMobileHeaderStickyCTAAndOverflow(t *testing.T) {
	srv := newDetailTestServer(t)
	app, db := newDetailTestApp(t, srv.srv.URL)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	openDetailFromSearch(t, app, tt, 360)

	// The minimal header fits a 360 px window with a single-line title.
	back, ok := tt.Find("返回")
	if !ok {
		t.Fatalf("header back button missing: %q", tt.Texts())
	}
	more, ok := tt.Find("详情更多选项")
	if !ok {
		t.Fatalf("header overflow button missing: %q", tt.Texts())
	}
	title, ok := tt.Find("江南夜雨录")
	if !ok {
		t.Fatalf("header title missing: %q", tt.Texts())
	}
	for name, r := range map[string]myui.Rect{"返回": back, "详情更多选项": more, "标题": title} {
		if r.X < 0 || r.X+r.W > 360.5 || r.Y < 0 || r.Y+r.H > 64 {
			t.Fatalf("header %s clips at 360px: %+v", name, r)
		}
	}
	if title.X < back.X+back.W-1 || title.X+title.W > more.X+1 {
		t.Fatalf("header title overlaps controls: back=%+v title=%+v more=%+v", back, title, more)
	}

	// The content-first cards show title, metadata, badges, intro and directory preview.
	for _, want := range []string{
		"作者：青灯客 · 来源：本地测试书源 · 武侠",
		"本地测试书源", "未加入书架", "共 4 章", "最新：第四章 远山青黛",
		"简介", "一段关于江南渡口的旧事。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("detail content missing %q: %q", want, tt.Texts())
		}
	}
	for i := 0; i < 12; i++ {
		tt.Frame()
		if r, ok := tt.Find("查看完整目录 (4 章)"); ok && r.Center().Y > 70 && r.Center().Y < 720 {
			break
		}
		tt.Scroll(myui.Point{X: 180, Y: 400}, 0, 110)
	}
	click(t, tt, "查看完整目录 (4 章)")
	waitUntil(t, tt, 3*time.Second, "full TOC panel", func() bool {
		return app.detailShowTOC.Peek() && tt.HasText("目录面板") && tt.HasText("第一章 渡口夜雨")
	})
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "back to detail", func() bool {
		return !app.detailShowTOC.Peek() && tt.HasText("共 4 章")
	})

	// Sticky bottom CTA bar stays pinned inside the viewport with secondary left and primary growing.
	addBtn, ok := tt.Find("加入书架")
	if !ok {
		t.Fatalf("sticky shelf button missing: %q", tt.Texts())
	}
	readBtn, ok := tt.Find("开始阅读")
	if !ok {
		t.Fatalf("sticky read button missing: %q", tt.Texts())
	}
	for name, r := range map[string]myui.Rect{"加入书架": addBtn, "开始阅读": readBtn} {
		if r.Y < 700 || r.Y+r.H > 800.5 || r.X < 0 || r.X+r.W > 360.5 {
			t.Fatalf("sticky %s not pinned at bottom: %+v", name, r)
		}
	}
	if addBtn.X >= readBtn.X || readBtn.W <= addBtn.W {
		t.Fatalf("sticky CTA layout wrong: shelf=%+v read=%+v", addBtn, readBtn)
	}
	if addBtn.Y > readBtn.Y+readBtn.H || readBtn.Y > addBtn.Y+addBtn.H {
		t.Fatalf("sticky CTA buttons not on one row: shelf=%+v read=%+v", addBtn, readBtn)
	}

	// Unshelved overflow hides shelf-only actions.
	click(t, tt, "详情更多选项")
	for _, want := range []string{"刷新详情", "整书换源"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("unshelved overflow missing %q: %q", want, tt.Texts())
		}
	}
	for _, hidden := range []string{"离线缓存", "设置分组", "移出书架"} {
		if _, ok := tt.Find(hidden); ok {
			t.Fatalf("unshelved overflow should hide %q: %q", hidden, tt.Texts())
		}
	}
	// Dismissing the open overflow menu via an outside click must not trigger
	// the button underneath; a second click then activates it.
	click(t, tt, "加入书架")
	if app.detailInShelf.Peek() {
		t.Fatal("outside click dismissing detail overflow menu should not add book to shelf")
	}
	click(t, tt, "加入书架")
	waitUntil(t, tt, 3*time.Second, "added to shelf", func() bool {
		b, _ := db.Book(app.detailBook.Peek().URL)
		return app.detailInShelf.Peek() && b != nil && tt.HasText("已在书架") && tt.HasText("移出书架")
	})

	// Shelved overflow exposes refresh, source switch, cache, group picker and destructive remove.
	click(t, tt, "详情更多选项")
	for _, want := range []string{"刷新详情", "整书换源", "离线缓存", "设置分组", "移出书架"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("shelved overflow missing %q: %q", want, tt.Texts())
		}
	}
	started, release := srv.pauseBook()
	t.Cleanup(release)
	beforeBook, _ := srv.counts()
	click(t, tt, "刷新详情")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh detail did not request the book source")
	}
	waitUntil(t, tt, 3*time.Second, "refresh busy", func() bool { return app.detailBusy.Peek() })
	release()
	waitUntil(t, tt, 5*time.Second, "refresh done", func() bool { return !app.detailBusy.Peek() })
	if afterBook, _ := srv.counts(); afterBook <= beforeBook {
		t.Fatalf("refresh detail made no request: %d -> %d", beforeBook, afterBook)
	}

	click(t, tt, "详情更多选项")
	click(t, tt, "设置分组")
	waitUntil(t, tt, 3*time.Second, "group picker", func() bool {
		return app.shelf.assignOpen.Peek() && tt.HasText("设置书籍分组")
	})
	click(t, tt, "取消")
	waitUntil(t, tt, 3*time.Second, "group picker closed", func() bool { return !app.shelf.assignOpen.Peek() })

	click(t, tt, "详情更多选项")
	click(t, tt, "整书换源")
	waitUntil(t, tt, 3*time.Second, "source switch dialog", func() bool {
		return app.sourceSwitchOpen.Peek() && tt.HasText("换源 · 江南夜雨录")
	})
	click(t, tt, "关闭")
	waitUntil(t, tt, 3*time.Second, "source switch closed", func() bool { return !app.sourceSwitchOpen.Peek() })

	// Removing from the shelf asks for confirmation first.
	bookURL := app.detailBook.Peek().URL
	click(t, tt, "移出书架")
	waitUntil(t, tt, 3*time.Second, "remove confirmation", func() bool {
		return tt.HasText("确定要将《江南夜雨录》移出书架吗？")
	})
	if b, _ := db.Book(bookURL); b == nil {
		t.Fatal("book removed before confirmation")
	}
	click(t, tt, "取消")
	waitUntil(t, tt, 3*time.Second, "remove cancelled", func() bool {
		b, _ := db.Book(bookURL)
		return b != nil && app.detailInShelf.Peek() && !tt.HasText("确定要将《江南夜雨录》移出书架吗？")
	})
	click(t, tt, "移出书架")
	click(t, tt, "确认移出")
	waitUntil(t, tt, 3*time.Second, "removed from shelf", func() bool {
		b, _ := db.Book(bookURL)
		return b == nil && !app.detailInShelf.Peek() &&
			tt.HasText("加入书架") && tt.HasText("未加入书架")
	})
	click(t, tt, "加入书架")
	waitUntil(t, tt, 3*time.Second, "re-added to shelf", func() bool {
		return app.detailInShelf.Peek() && tt.HasText("移出书架")
	})

	// The primary CTA opens the reader immediately at the current chapter.
	click(t, tt, "开始阅读")
	waitUntil(t, tt, 5*time.Second, "reader from detail", func() bool {
		rs := app.reader
		return app.screen.Peek() == ScreenReader && rs.open && rs.inShelf &&
			!rs.loading.Peek() && rs.chapterIdx.Peek() == 0 &&
			strings.Contains(rs.chapterBody.Peek(), "雨落在青石板上")
	})
	assertCleanTester(t, tt)
}

func TestDetailMobileShowsLoadingSpinner(t *testing.T) {
	srv := newDetailTestServer(t)
	app, _ := newDetailTestApp(t, srv.srv.URL)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	started, release := srv.pauseBook()
	t.Cleanup(release)

	click(t, tt, "底部:搜索")
	searchForDetail(t, tt, "江南")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool {
		return tt.HasText("搜索结果:江南夜雨录")
	})
	click(t, tt, "搜索结果:江南夜雨录")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("detail request was never sent")
	}
	waitUntil(t, tt, 3*time.Second, "detail loading state", func() bool {
		return app.screen.Peek() == ScreenDetail && app.detailBusy.Peek() &&
			len(app.detailChapters.Peek()) == 0 &&
			tt.HasText("正在加载目录与简介...") &&
			tt.HasText("返回") && tt.HasText("详情更多选项") &&
			tt.HasText("加入书架") && tt.HasText("开始阅读")
	})
	if _, ok := tt.Find("正在加载目录与简介"); !ok {
		t.Fatal("detail loading spinner is not rendered")
	}
	release()
	waitUntil(t, tt, 5*time.Second, "detail loaded after release", func() bool {
		if _, ok := tt.Find("正在加载目录与简介"); ok {
			return false
		}
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() &&
			len(app.detailChapters.Peek()) == 4 && tt.HasText("共 4 章")
	})
	assertCleanTester(t, tt)
}

func TestDetailDesktopTwoColumnInlineTOC(t *testing.T) {
	srv := newDetailTestServer(t)
	app, _ := newDetailTestApp(t, srv.srv.URL)
	tt := myui.NewTester(app.View, 1080, 760)
	t.Cleanup(tt.Close)
	openDetailFromSearch(t, app, tt, 1080)

	if !tt.HasText("目录 (4 章)") || !tt.HasText("返回") || !tt.HasText("详情更多选项") {
		t.Fatalf("desktop detail chrome or directory header missing: %q", tt.Texts())
	}
	cover, ok := tt.Find("封面:江南夜雨录")
	if !ok {
		t.Fatalf("desktop hero cover missing: %q", tt.Texts())
	}
	intro, ok := tt.Find("一段关于江南渡口的旧事。")
	if !ok {
		t.Fatalf("desktop intro missing: %q", tt.Texts())
	}
	first, ok := tt.Find("章节:第一章 渡口夜雨")
	if !ok {
		t.Fatalf("desktop inline chapter list missing first chapter: %q", tt.Texts())
	}
	last, ok := tt.Find("章节:第四章 远山青黛")
	if !ok {
		t.Fatalf("desktop inline chapter list missing last chapter: %q", tt.Texts())
	}
	if first.X <= cover.X+cover.W || first.X <= intro.X+intro.W {
		t.Fatalf("chapter list is not beside book info: cover=%+v intro=%+v chapter=%+v", cover, intro, first)
	}
	if last.Y <= first.Y {
		t.Fatalf("inline chapter rows are not stacked: first=%+v last=%+v", first, last)
	}

	// Reverse order and search update the inline chapter list.
	click(t, tt, "倒序")
	waitUntil(t, tt, 3*time.Second, "reversed inline list", func() bool {
		if !tt.HasText("正序") {
			return false
		}
		revLast, okLast := tt.Find("章节:第四章 远山青黛")
		revFirst, okFirst := tt.Find("章节:第一章 渡口夜雨")
		return okLast && okFirst && revLast.Y < revFirst.Y
	})
	click(t, tt, "正序")
	waitUntil(t, tt, 3*time.Second, "forward inline list", func() bool {
		if !tt.HasText("倒序") {
			return false
		}
		fwdFirst, okFirst := tt.Find("章节:第一章 渡口夜雨")
		fwdLast, okLast := tt.Find("章节:第四章 远山青黛")
		return okFirst && okLast && fwdFirst.Y < fwdLast.Y
	})
	fill(t, tt, "搜索章节", "雾")
	waitUntil(t, tt, 3*time.Second, "filtered inline list", func() bool {
		return tt.HasText("章节:第二章 江面大雾") && tt.HasText("章节:第三章 天明雾散") &&
			!tt.HasText("章节:第一章 渡口夜雨") && !tt.HasText("章节:第四章 远山青黛")
	})
	click(t, tt, "清除章节搜索")
	waitUntil(t, tt, 3*time.Second, "cleared chapter search", func() bool {
		return tt.HasText("章节:第一章 渡口夜雨") && tt.HasText("章节:第四章 远山青黛")
	})

	// Tapping a chapter opens the reader at that chapter.
	click(t, tt, "章节:第三章 天明雾散")
	waitUntil(t, tt, 5*time.Second, "reader at tapped chapter", func() bool {
		rs := app.reader
		return app.screen.Peek() == ScreenReader && rs.open &&
			!rs.loading.Peek() && rs.chapterIdx.Peek() == 2 &&
			strings.Contains(rs.chapterTitlePeek(), "第三章 天明雾散") &&
			strings.Contains(rs.chapterBody.Peek(), "天明雾散")
	})
	assertCleanTester(t, tt)
}

func longDetailIntro() string {
	return strings.Repeat("江南夜雨落在青石板上，渡口灯笼在风里轻轻摇晃。", 80)
}

func newLongDetailTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	intro := longDetailIntro()
	var toc strings.Builder
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&toc, `<li><a href="/book/1/ch/%d">第%d章 章节标题很长的测试章节名称</a></li>`, i, i)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><div class="item">
			<a class="title" href="/book/1">江南夜雨录</a>
			<span class="author">青灯客</span>
			<span class="kind">武侠</span>
			<span class="latest">第八十章 远山青黛</span>
			<p class="intro">%s</p>
		</div></body></html>`, intro)
	})
	mux.HandleFunc("/book/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body>
			<h1 id="name">江南夜雨录</h1>
			<div id="author">青灯客</div>
			<div id="intro">%s</div>
			<a id="toc" href="/book/1/toc">目录</a>
		</body></html>`, intro)
	})
	mux.HandleFunc("/book/1/toc", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><body><ul id="chapters">%s</ul></body></html>`, toc.String())
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func openLongDetailFromSearch(t *testing.T, app *App, tt *myui.Tester, width float32) {
	t.Helper()
	if width >= 720 {
		click(t, tt, "导航:搜索")
	} else {
		click(t, tt, "底部:搜索")
	}
	searchForDetail(t, tt, "江南")
	waitUntil(t, tt, 5*time.Second, "search result", func() bool {
		return tt.HasText("搜索结果:江南夜雨录")
	})
	click(t, tt, "搜索结果:江南夜雨录")
	waitUntil(t, tt, 5*time.Second, "long detail loaded", func() bool {
		return app.screen.Peek() == ScreenDetail && !app.detailBusy.Peek() &&
			len(app.detailChapters.Peek()) == 80 && tt.HasText("共 80 章")
	})
}

func TestDetailDesktopLongContentDoesNotCoverHeader(t *testing.T) {
	srv := newLongDetailTestServer(t)
	app, _ := newDetailTestApp(t, srv.URL)
	tt := myui.NewTester(app.View, 1040, 740)
	t.Cleanup(tt.Close)
	openLongDetailFromSearch(t, app, tt, 1040)

	const headerBottom float32 = 56
	back, ok := tt.Find("返回")
	if !ok {
		t.Fatalf("header back button missing: %q", tt.Texts())
	}
	more, ok := tt.Find("详情更多选项")
	if !ok {
		t.Fatalf("header overflow button missing: %q", tt.Texts())
	}
	for name, r := range map[string]myui.Rect{"返回": back, "详情更多选项": more} {
		if r.X < 0 || r.X+r.W > 1040.5 || r.Y < 0 || r.Y >= 64 ||
			r.H <= 0 || r.Y+r.H > headerBottom+0.5 {
			t.Fatalf("header %s is not inside the top band: %+v", name, r)
		}
	}
	introText := longDetailIntro()
	checks := []struct {
		name       string
		want       string
		withinView bool
	}{
		{"hero cover", "封面:江南夜雨录", true},
		{"hero title", "详情标题:江南夜雨录", true},
		{"intro", introText, false},
		{"directory panel", "目录 (80 章)", true},
		{"first chapter", "章节:第1章 章节标题很长的测试章节名称", true},
	}
	for _, check := range checks {
		r, ok := tt.Find(check.want)
		if !ok {
			t.Fatalf("%s missing: %q", check.name, tt.Texts())
		}
		if r.W <= 0 || r.H <= 0 || r.Y < headerBottom {
			t.Fatalf("%s starts at or above the header: %+v", check.name, r)
		}
		if check.withinView && r.Y+r.H > 740.5 {
			t.Fatalf("%s is outside the viewport: %+v", check.name, r)
		}
	}

	lastVisible := false
	for i := 0; i < 20; i++ {
		tt.Scroll(myui.Point{X: 700, Y: 400}, 0, 800)
		tt.Frame()
		if r, ok := tt.Find("章节:第80章 章节标题很长的测试章节名称"); ok &&
			r.Y >= headerBottom && r.Y+r.H <= 740.5 {
			lastVisible = true
			break
		}
	}
	if !lastVisible {
		t.Fatal("chapter list did not scroll to chapter 80 inside the viewport")
	}
	tt.Scroll(myui.Point{X: 180, Y: 400}, 0, 800)
	tt.Frame()
	if r, ok := tt.Find("返回"); !ok || r.Y != back.Y || r.Y+r.H > headerBottom+0.5 {
		t.Fatalf("header moved after scrolling detail columns: back=%+v %+v", back, r)
	}

	click(t, tt, "返回")
	waitUntil(t, tt, 3*time.Second, "back to main", func() bool {
		return app.screen.Peek() == ScreenMain
	})
	assertCleanTester(t, tt)
}

func TestDetailMobileLongContentDoesNotCoverHeader(t *testing.T) {
	srv := newLongDetailTestServer(t)
	app, _ := newDetailTestApp(t, srv.URL)
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	openLongDetailFromSearch(t, app, tt, 360)

	const headerBottom float32 = 56
	back, ok := tt.Find("返回")
	if !ok {
		t.Fatalf("header back button missing: %q", tt.Texts())
	}
	more, ok := tt.Find("详情更多选项")
	if !ok {
		t.Fatalf("header overflow button missing: %q", tt.Texts())
	}
	for name, r := range map[string]myui.Rect{"返回": back, "详情更多选项": more} {
		if r.X < 0 || r.X+r.W > 360.5 || r.Y < 0 || r.Y >= 64 ||
			r.H <= 0 || r.Y+r.H > headerBottom+0.5 {
			t.Fatalf("header %s is not inside the top band: %+v", name, r)
		}
	}
	introText := longDetailIntro()
	for _, check := range []struct {
		name string
		want string
	}{
		{"hero cover", "封面:江南夜雨录"},
		{"hero title", "详情标题:江南夜雨录"},
		{"intro", introText},
		{"directory preview", "查看完整目录 (80 章)"},
	} {
		r, ok := tt.Find(check.want)
		if !ok {
			t.Fatalf("%s missing: %q", check.name, tt.Texts())
		}
		if r.W <= 0 || r.H <= 0 || r.Y < headerBottom {
			t.Fatalf("%s starts at or above the header: %+v", check.name, r)
		}
	}
	for _, label := range []string{"加入书架", "开始阅读"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("sticky %s missing: %q", label, tt.Texts())
		}
		if r.Y < 700 || r.Y+r.H > 800.5 || r.X < 0 || r.X+r.W > 360.5 {
			t.Fatalf("sticky %s not pinned at bottom: %+v", label, r)
		}
	}

	click(t, tt, "返回")
	waitUntil(t, tt, 3*time.Second, "back to main", func() bool {
		return app.screen.Peek() == ScreenMain
	})
	assertCleanTester(t, tt)
}
