package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "unsafe"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

//go:linkname overscrollKind github.com/egoist/mygo/ui.overscrollKind
var overscrollKind uint8

type shelfRefreshFixture struct {
	app     *App
	db      *store.Store
	tt      *myui.Tester
	srv     *httptest.Server
	started chan string
	hits    *atomic.Int32
	release func()
}

func setTestOverscroll(t *testing.T, kind uint8) {
	t.Helper()
	old := overscrollKind
	overscrollKind = kind
	t.Cleanup(func() { overscrollKind = old })
}

func newShelfRefreshFixture(t *testing.T, layout int, gate bool, names ...string) *shelfRefreshFixture {
	t.Helper()
	started := make(chan string, 16)
	releaseCh := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(releaseCh) }) }
	if !gate {
		release()
	}
	hits := new(atomic.Int32)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case started <- r.URL.Path:
		default:
		}
		<-releaseCh
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<ul><li><a href="/ch/1">第一章</a></li><li><a href="/ch/2">第二章</a></li></ul>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		release()
		srv.Close()
	})

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "shelf-ux.db"), nil)
	if layout > model.BookshelfLayoutList {
		app.setShelfLayout(layout)
	}
	src := &model.BookSource{
		URL: srv.URL, Name: "刷新源", Enabled: true,
		Toc: &model.TocRule{ChapterList: "li a", ChapterName: "text", ChapterURL: "href"},
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		url := fmt.Sprintf("%s/book/%d", srv.URL, i)
		saveShelfBook(t, app, db, &model.Book{
			URL: url, TocURL: url, Origin: srv.URL, OriginName: src.Name,
			Name: name, Author: "作者", Type: model.BookText,
			TotalChapterNum: 1, CanUpdate: true,
		})
	}
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	return &shelfRefreshFixture{
		app: app, db: db, tt: tt, srv: srv, started: started,
		hits: hits, release: release,
	}
}

func TestShelfRefreshTopButtonSpinnerAndNoPerBookSpinner(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout int
	}{
		{"list", model.BookshelfLayoutList},
		{"grid", model.BookshelfLayout6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newShelfRefreshFixture(t, tc.layout, true, "刷新书")
			if _, ok := fx.tt.Find("书籍操作:刷新书"); ok {
				t.Fatal("per-book action menu button is still shown")
			}
			if _, ok := fx.tt.Find("正在刷新目录"); ok {
				t.Fatal("top refresh spinner shown before refresh")
			}
			if tc.layout == model.BookshelfLayoutList {
				open, ok := fx.tt.Find("打开书籍:刷新书")
				if !ok {
					t.Fatalf("book row missing: %q", fx.tt.Texts())
				}
				if open.X+open.W < 400 {
					t.Errorf("list row %+v leaves a reserved spinner slot on the right", open)
				}
			}
			click(t, fx.tt, "刷新目录")
			select {
			case <-fx.started:
			case <-time.After(3 * time.Second):
				t.Fatal("refresh did not request the book toc")
			}
			waitUntil(t, fx.tt, 3*time.Second, "top refresh spinner shown", func() bool {
				_, ok := fx.tt.Find("正在刷新目录")
				return ok
			})
			if !fx.app.shelfBusy.Peek() {
				t.Fatal("shelfBusy not set during refresh")
			}
			if _, ok := fx.tt.Find("正在刷新:刷新书"); ok {
				t.Fatal("per-book spinner appeared during refresh")
			}
			btn, ok := fx.tt.Find("刷新目录")
			if !ok {
				t.Fatalf("top refresh button missing during refresh: %q", fx.tt.Texts())
			}
			sp, ok := fx.tt.Find("正在刷新目录")
			if !ok {
				t.Fatalf("top refresh spinner missing: %q", fx.tt.Texts())
			}
			if sp.W <= 0 || sp.H <= 0 || sp.W > 20 || sp.H > 20 {
				t.Errorf("top refresh spinner size = %.1fx%.1f, want 18x18", sp.W, sp.H)
			}
			if sp.Center().X < btn.X-1 || sp.Center().X > btn.X+btn.W+1 ||
				sp.Center().Y < btn.Y-1 || sp.Center().Y > btn.Y+btn.H+1 {
				t.Errorf("top refresh spinner %+v is not inside button %+v", sp, btn)
			}
			fx.release()
			waitUntil(t, fx.tt, 5*time.Second, "refresh done", func() bool {
				return !fx.app.shelfBusy.Peek() &&
					strings.Contains(fx.app.shelfStatus.Peek(), "目录更新完成：成功 1 本")
			})
			fx.tt.Frame()
			if _, ok := fx.tt.Find("正在刷新目录"); ok {
				t.Fatal("top refresh spinner remained after refresh finished")
			}
			if _, ok := fx.tt.Find("刷新目录"); !ok {
				t.Fatalf("normal refresh button not restored: %q", fx.tt.Texts())
			}
			if _, ok := fx.tt.Find("正在刷新:刷新书"); ok {
				t.Fatal("per-book spinner remained after refresh finished")
			}
			if fx.app.shelfRefreshBusy.Peek() {
				t.Fatalf("pull-to-refresh signal not cleared: %v", fx.app.shelfRefreshBusy.Peek())
			}
			b, _ := fx.db.Book(fx.srv.URL + "/book/0")
			if b == nil || b.TotalChapterNum != 2 {
				t.Fatalf("book after refresh = %+v", b)
			}
			assertCleanTester(t, fx.tt)
		})
	}
}

func TestShelfSwipeRightOpensRemoveConfirmation(t *testing.T) {
	fx := newShelfRefreshFixture(t, model.BookshelfLayoutList, false, "滑动书")
	bookURL := fx.srv.URL + "/book/0"
	swipeRight := func() {
		row, ok := fx.tt.Find("打开书籍:滑动书")
		if !ok {
			t.Fatalf("book row missing: %q", fx.tt.Texts())
		}
		from := myui.Point{X: 100, Y: row.Center().Y}
		to := myui.Point{X: 260, Y: row.Center().Y}
		fx.tt.FingerDown(from)
		fingerDrag(fx.tt, from, to, 8)
		fx.tt.Advance(200 * time.Millisecond)
		fx.tt.FingerUp(to)
		fx.tt.Advance(time.Second)
		fx.tt.Frame()
	}
	swipeRight()
	if _, ok := fx.tt.Find("删除"); !ok {
		t.Fatalf("swipe right did not reveal delete action: %q", fx.tt.Texts())
	}
	click(t, fx.tt, "删除")
	waitUntil(t, fx.tt, 3*time.Second, "remove confirmation", func() bool {
		return fx.app.shelf.confirmRemoveOpen.Peek() &&
			fx.tt.HasText("确定要将《滑动书》移出书架吗？")
	})
	if b, _ := fx.db.Book(bookURL); b == nil {
		t.Fatal("book removed before confirmation")
	}
	click(t, fx.tt, "取消")
	waitUntil(t, fx.tt, 3*time.Second, "remove cancelled", func() bool {
		b, _ := fx.db.Book(bookURL)
		return b != nil && !fx.app.shelf.confirmRemoveOpen.Peek()
	})
	swipeRight()
	click(t, fx.tt, "删除")
	waitUntil(t, fx.tt, 3*time.Second, "remove confirmation again", func() bool {
		return fx.app.shelf.confirmRemoveOpen.Peek()
	})
	click(t, fx.tt, "确认移出")
	waitUntil(t, fx.tt, 3*time.Second, "removed from shelf", func() bool {
		b, _ := fx.db.Book(bookURL)
		return b == nil && !fx.tt.HasText("打开书籍:滑动书") &&
			!fx.app.shelf.confirmRemoveOpen.Peek()
	})
	assertCleanTester(t, fx.tt)
}

func TestShelfPullToRefresh(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout int
	}{
		{"list", model.BookshelfLayoutList},
		{"grid", model.BookshelfLayout6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestOverscroll(t, 2) // Android stretch overscroll; Linux has none
			fx := newShelfRefreshFixture(t, tc.layout, true, "下拉书")
			row, ok := fx.tt.Find("打开书籍:下拉书")
			if !ok {
				t.Fatalf("book row missing: %q", fx.tt.Texts())
			}
			p := myui.Point{X: 210, Y: row.Center().Y}
			pull := func() {
				fx.tt.FingerDown(p)
				fx.tt.FingerMove(myui.Point{X: p.X, Y: p.Y + 12})
				fx.tt.Advance(16 * time.Millisecond)
				fingerDrag(fx.tt, myui.Point{X: p.X, Y: p.Y + 12}, myui.Point{X: p.X, Y: p.Y + 220}, 8)
				fx.tt.FingerUp(myui.Point{X: p.X, Y: p.Y + 220})
			}
			pull()
			waitUntil(t, fx.tt, 3*time.Second, "pull refresh started", func() bool {
				return fx.app.shelfBusy.Peek() &&
					strings.Contains(fx.app.shelfStatus.Peek(), "正在更新 1 本书目录")
			})
			select {
			case <-fx.started:
			case <-time.After(3 * time.Second):
				t.Fatal("pull refresh did not request the book toc")
			}
			if !fx.app.shelfRefreshBusy.Peek() {
				t.Fatal("pull-to-refresh signal is not busy during refresh")
			}
			fx.tt.Advance(300 * time.Millisecond)
			pull()
			fx.tt.Frame()
			if hits := fx.hits.Load(); hits != 1 {
				t.Fatalf("pulling again while refreshing fetched %d times, want 1", hits)
			}
			fx.release()
			waitUntil(t, fx.tt, 5*time.Second, "pull refresh done", func() bool {
				return !fx.app.shelfBusy.Peek() && !fx.app.shelfRefreshBusy.Peek() &&
					strings.Contains(fx.app.shelfStatus.Peek(), "目录更新完成：成功 1 本")
			})
			fx.tt.Frame()
			if fx.hits.Load() != 1 {
				t.Fatalf("refresh requests = %d, want 1", fx.hits.Load())
			}
			b, _ := fx.db.Book(fx.srv.URL + "/book/0")
			if b == nil || b.TotalChapterNum != 2 {
				t.Fatalf("book after pull refresh = %+v", b)
			}
			assertCleanTester(t, fx.tt)
		})
	}
}

func TestShelfSwipeRowKeepsVerticalScroll(t *testing.T) {
	names := make([]string, 14)
	for i := range names {
		names[i] = fmt.Sprintf("滚动书%d", i+1)
	}
	fx := newShelfRefreshFixture(t, model.BookshelfLayoutList, false, names...)
	from := myui.Point{X: 210, Y: 620}
	to := myui.Point{X: 210, Y: 260}
	fx.tt.FingerDown(from)
	fingerDrag(fx.tt, from, to, 12)
	fx.tt.FingerUp(to)
	settle(fx.tt)
	if fx.app.shelfScroll.Y() <= 0 {
		t.Fatalf("vertical drag did not scroll shelf: y=%.1f", fx.app.shelfScroll.Y())
	}
	if _, ok := fx.tt.Find("删除"); ok {
		t.Fatal("vertical drag revealed swipe action")
	}
	assertCleanTester(t, fx.tt)
}

func TestShelfLongPressOpensDetailAndPerBookMenuGone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout int
	}{
		{"list", model.BookshelfLayoutList},
		{"grid", model.BookshelfLayout6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newShelfRefreshFixture(t, tc.layout, false, "长按书")
			bookURL := fx.srv.URL + "/book/0"
			if err := fx.db.ReplaceChapters(bookURL, []*model.Chapter{{
				BookURL: bookURL, URL: fx.srv.URL + "/ch/0", Title: "第一章", Index: 0,
			}}); err != nil {
				t.Fatal(err)
			}
			if _, ok := fx.tt.Find("书籍操作:长按书"); ok {
				t.Fatal("per-book action menu button is still shown")
			}
			longPressBook(t, fx.tt, "长按书")
			waitUntil(t, fx.tt, 3*time.Second, "long press opens detail", func() bool {
				b := fx.app.detailBook.Peek()
				return fx.app.screen.Peek() == ScreenDetail && b != nil && b.Name == "长按书"
			})
			if fx.app.reader.open {
				t.Fatal("long press opened the reader")
			}
			click(t, fx.tt, "返回")
			waitUntil(t, fx.tt, 2*time.Second, "back to shelf", func() bool {
				return fx.app.screen.Peek() == ScreenMain
			})
			assertCleanTester(t, fx.tt)
		})
	}
}
