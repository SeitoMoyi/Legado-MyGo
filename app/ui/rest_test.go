package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// countSourceWrites counts the updates of book_sources that reach the
// database file, through a trigger set up over a second connection.
func countSourceWrites(t *testing.T, dbPath string) func() int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE test_writes (n INTEGER);
		CREATE TRIGGER test_count AFTER UPDATE ON book_sources BEGIN INSERT INTO test_writes VALUES (1); END`); err != nil {
		t.Fatal(err)
	}
	return func() (n int) {
		t.Helper()
		if err := db.QueryRow("SELECT count(*) FROM test_writes").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
}

// Showing the sources page writes nothing and then stops drawing; only the
// user's own switching is saved, once each time.
func TestSourcesPageComesToRest(t *testing.T) {
	for _, width := range []float32{360, 411.43, 600, 1000} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "r.db")
			app, db := newTestApp(t, dbPath, nil)
			var list []map[string]any
			for i := range 5 {
				list = append(list, map[string]any{
					"bookSourceName": fmt.Sprintf("书源%d", i), "bookSourceUrl": fmt.Sprintf("http://127.0.0.1:1808%d", i),
					"bookSourceType": i / 4, // the last one is unsupported audio
					"enabled":        i != 3,
				})
			}
			raw, _ := json.Marshal(list)
			if _, _, err := app.ImportSourcesJSON(string(raw)); err != nil {
				t.Fatal(err)
			}
			writes := countSourceWrites(t, dbPath)

			tt := myui.NewTester(app.View, width, 914)
			t.Cleanup(tt.Close)
			tab := "底部:书源"
			if width >= 720 {
				tab = "导航:书源"
			}
			if err := tt.Click(tab); err != nil {
				t.Fatal(err)
			}
			rest := func(what string, wantWrites int) {
				t.Helper()
				busy := 0
				for i := range 120 {
					tt.Frame()
					if i >= 60 && tt.FrameRequested() {
						busy++
					}
				}
				if busy > 0 {
					t.Errorf("%s: %d of 60 frames at rest asked for another", what, busy)
				}
				if n := writes(); n != wantWrites {
					t.Fatalf("%s: %d writes, want %d", what, n, wantWrites)
				}
			}
			enabled := func() bool {
				src, err := db.Source("http://127.0.0.1:18080")
				if err != nil || src == nil {
					t.Fatal(src, err)
				}
				return src.Enabled
			}
			rest("page shown", 0)
			for i, want := range []bool{false, true, false} {
				if err := tt.Click("启用书源"); err != nil { // the first row's
					t.Fatal(err)
				}
				rest(fmt.Sprintf("switch %d", i+1), i+1)
				if enabled() != want {
					t.Fatalf("switch %d: enabled = %v, want %v", i+1, !want, want)
				}
			}
			assertCleanTester(t, tt)
		})
	}
}

// A book just imported is in view wherever the shelf was scrolled to.
func TestImportedBookIsRevealed(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for i := range 16 {
		p := filepath.Join(dir, fmt.Sprintf("旧书%02d.txt", i))
		if err := os.WriteFile(p, []byte("第一章 起\n雨落江南。\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	added := filepath.Join(dir, "新书.txt")
	if err := os.WriteFile(added, []byte("第一章 起\n灯火明灭。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "s.db"), nil)
	tt := myui.NewTester(app.View, 411, 800)
	t.Cleanup(tt.Close)
	app.ImportLocalFiles(paths)
	waitUntil(t, tt, 5*time.Second, "old books", func() bool { return len(app.books.Peek()) == 16 })
	// Read ones sort first, so the new book joins them in the middle.
	for _, b := range app.books.Peek()[:8] {
		if err := db.SaveProgress(b.URL, 0, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	app.reloadShelf()

	for _, dy := range []float32{-9000, 900, 9000} {
		tt.SendScroll(myui.Point{X: 200, Y: 400}, myui.ScrollEvent{DY: dy, Precise: true})
		tt.Frame()
		app.ImportLocalFiles([]string{added}) // again: it is refreshed
		waitUntil(t, tt, 5*time.Second, "import", func() bool { return !app.shelfBusy.Peek() && len(app.books.Peek()) == 17 })
		for range 5 {
			tt.Frame()
		}
		r, ok := tt.Find("打开书籍:新书")
		if !ok {
			t.Fatalf("scrolled %v: new book is not shown", dy)
		}
		head, _ := tt.Find("导入本地")
		if r.Y < head.Y+head.H || r.Y+r.H > 740 {
			t.Errorf("scrolled %v: new book at %v, under the bars", dy, r)
		}
	}
	assertCleanTester(t, tt)
}
