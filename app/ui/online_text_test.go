package ui

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/typeset"
)

// openOnlineReader reads chapter 1 of the local test site through its source.
func openOnlineReader(t *testing.T, replaceRegex string) (*App, *myui.Tester) {
	t.Helper()
	srv := newLocalNovelServer(t, false)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "o.db"), nil)
	var srcs []map[string]any
	if err := json.Unmarshal([]byte(makeTestSourceJSON(srv.URL)), &srcs); err != nil {
		t.Fatal(err)
	}
	if replaceRegex != "" {
		srcs[0]["ruleContent"].(map[string]any)["replaceRegex"] = replaceRegex
	}
	raw, _ := json.Marshal(srcs[:1])
	if _, _, err := app.ImportSourcesJSON(string(raw)); err != nil {
		t.Fatal(err)
	}
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	if err := tt.Click("底部:搜索"); err != nil {
		t.Fatal(err)
	}
	app.searchQuery.Set("江南")
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "search result", func() bool { return tt.HasText("江南夜雨录") })
	if err := tt.Click("搜索结果:江南夜雨录"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "chapters", func() bool { return tt.HasText("共 4 章") })
	if err := tt.Click("加入书架"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始阅读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, 5*time.Second, "chapter laid out", func() bool {
		lay := app.reader.currentLayout()
		return !app.reader.loading.Peek() && lay != nil && len(lay.Pages) >= 3
	})
	_ = db
	return app, tt
}

func TestOnlineParagraphsIndentOnce(t *testing.T) {
	for name, rule := range map[string]string{"plain": "", "replaceRegex": "##三更准时开船##天明开船"} {
		t.Run(name, func(t *testing.T) {
			app, tt := openOnlineReader(t, rule)
			body := app.reader.chapterBody.Peek()
			if !strings.HasPrefix(body, "　　雨落") {
				t.Fatalf("engine text lost Android's indent: %.30q", body)
			}
			if rule != "" && (!strings.Contains(body, "天明开船") || strings.Contains(body, "三更")) {
				t.Fatalf("replaceRegex did not run: %.80q", body)
			}

			lay := app.reader.currentLayout()
			size := lay.Config.FontSize
			// The same text without the spaces is how a local book looks.
			bare := typeset.Layout(lay.Title, strings.ReplaceAll(body, "　　", ""), lay.Config)
			if len(lay.ScrollLines) != len(bare.ScrollLines) {
				t.Fatalf("%d lines, want %d", len(lay.ScrollLines), len(bare.ScrollLines))
			}
			paras := 0
			for i, l := range lay.ScrollLines {
				if l.IsTitle {
					continue
				}
				got, want := l.Layout.Lines[l.LineIndex], bare.ScrollLines[i].Layout.Lines[bare.ScrollLines[i].LineIndex]
				if got.X != want.X || got.Width != want.Width {
					t.Fatalf("line %d at x=%v w=%v, want x=%v w=%v", i, got.X, got.Width, want.X, want.Width)
				}
				if l.ParaFirst {
					paras++
					if math.Abs(float64(got.X-2*size)) > 1 {
						t.Fatalf("paragraph %d indented %v, want %v", paras, got.X, 2*size)
					}
				}
			}
			if paras != 30 {
				t.Fatalf("%d paragraphs, want 30", paras)
			}

			// Every page start survives saving and opening the chapter again.
			for i := 1; i < len(lay.Pages); i++ {
				app.reader.turnPage(1)
				pos := app.reader.charPos.Peek()
				if pos != lay.Pages[i].StartUTF16 || lay.PageForUTF16(pos) != i {
					t.Fatalf("page %d saved as %d, which is page %d", i, pos, lay.PageForUTF16(pos))
				}
			}
			last, pos := app.reader.pageIdx.Peek(), app.reader.charPos.Peek()
			app.reader.closeReader()
			tt.Frame()
			books, err := app.cfg.Store.Books()
			if err != nil || len(books) != 1 || books[0].DurChapterPos != pos {
				t.Fatalf("saved books = %+v, %v; want position %d", books, err, pos)
			}
			chs, _ := app.cfg.Store.Chapters(books[0].URL)
			app.openReader(books[0], chs, books[0].DurChapterIndex, books[0].DurChapterPos, true)
			waitUntil(t, tt, 3*time.Second, "page restored", func() bool { return app.reader.pageIdx.Peek() == last })
		})
	}
}

// Switching to continuous scroll puts the line being read at the top, and
// scrolling reports the line that is there.
func TestScrollModeCountsHeader(t *testing.T) {
	app, tt := openDesktopReader(t)
	rs := app.reader
	for range 3 {
		rs.turnPage(1)
	}
	pos := rs.charPos.Peek()
	app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ScrollMode = true; return p })
	waitUntil(t, tt, 3*time.Second, "scrolled to the line", func() bool { return rs.scrollState.Y() > 0 })
	lineTop := func(pos int) float32 { // on screen
		r, ok := tt.Find("滚动内容区")
		if !ok {
			t.Fatal("no scroll text")
		}
		return r.Y + rs.currentLayout().YForUTF16(pos)
	}
	if y := lineTop(pos); math.Abs(float64(y)) > 2 {
		t.Errorf("line being read is at y=%v, want the top", y)
	}
	if got := rs.charPos.Peek(); got != pos {
		t.Errorf("switching moved the position from %d to %d", pos, got)
	}

	tt.SendScroll(myui.Point{X: 520, Y: 370}, myui.ScrollEvent{DY: 400, Precise: true})
	tt.Frame()
	got := rs.charPos.Peek()
	if got <= pos {
		t.Fatalf("position stayed at %d after scrolling", got)
	}
	lay := rs.currentLayout()
	for _, l := range lay.ScrollLines {
		if !l.IsTitle && l.StartUTF16 == got {
			if y := lineTop(got); y > 1+lay.Config.ParaGap || y+l.Height < -1 {
				t.Errorf("recorded line is at y=%v, height %v", y, l.Height)
			}
		}
	}
}
