package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/locales"
)

func makePNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 6, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 6; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func coverSrcFor(u, name, coverRule string) *model.BookSource {
	s := siteSource(u, name, false)
	s.Search.CoverURL = coverRule
	return s
}

func openChangeCoverFromDetail(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	clickMenu(t, tt, locales.DetailMoreOptions(), locales.ChangeCoverTitle())
	waitUntil(t, tt, 3*time.Second, "change cover dialog", func() bool {
		return app.changeCover.open.Peek()
	})
}

func TestChangeCoverSearchPickAndReset(t *testing.T) {
	png1 := makePNG(t, color.RGBA{R: 200, A: 255})
	png2 := makePNG(t, color.RGBA{B: 200, A: 255})
	pngRule := makePNG(t, color.RGBA{G: 200, A: 255})

	imgSrv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png1)
	}))
	defer imgSrv1.Close()
	imgSrv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png2)
	}))
	defer imgSrv2.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/coversearch", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><img class="cov" src="/rule-c.png"/></body></html>`)
	})
	mux.Handle("/rule-c.png", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngRule)
	}))
	ruleSrv := httptest.NewServer(mux)
	defer ruleSrv.Close()

	app, db, tt := startWith(t)

	ruleRaw := `{"enable":true,"searchUrl":` + mustJSON(t, ruleSrv.URL+"/coversearch?q={{key}}") + `,"coverRule":".cov@src"}`
	if err := db.SetPassthrough(coverRuleFileName, []byte(ruleRaw)); err != nil {
		t.Fatal(err)
	}

	s1 := searchCoverServer(t, "源甲", imgSrv1.URL+"/c1.png")
	s2 := searchCoverServer(t, "源乙", imgSrv2.URL+"/c2.png")
	if err := db.SaveSources(s1, s2); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{
		URL: s1.URL + "/b", Origin: s1.URL, OriginName: s1.Name,
		Name: "书甲", Author: "作者", Group: 1, CoverURL: imgSrv1.URL + "/orig.png",
	}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	app.reloadShelf()
	app.openDetail(b, true)
	waitUntil(t, tt, 5*time.Second, "detail loaded", func() bool { return !app.detailBusy.Peek() })

	openChangeCoverFromDetail(t, app, tt)
	waitUntil(t, tt, 10*time.Second, "cover candidates from sources and rule", func() bool {
		if app.changeCover.busy.Peek() {
			return false
		}
		var haveS2, haveRule bool
		for _, c := range app.changeCover.items.Peek() {
			if c.origin == s2.URL && c.coverURL == imgSrv2.URL+"/c2.png" {
				haveS2 = true
			}
			if c.custom == ruleSrv.URL+"/rule-c.png" {
				haveRule = true
			}
		}
		return haveS2 && haveRule
	})
	if !tt.HasText("封面规则") {
		t.Fatalf("rule candidate label missing: %q", tt.Texts())
	}
	tt.Resize(360, 720)
	tt.Frame()

	// Pick 源乙's cover: memory, screen and DB update, dialog closes.
	click(t, tt, locales.ChangeCoverChoose(s2.Name))
	wantCustom := imgSrv2.URL + "/c2.png"
	waitUntil(t, tt, 5*time.Second, "custom cover saved", func() bool {
		got, err := db.Book(b.URL)
		return !app.changeCover.open.Peek() && err == nil && got != nil && got.CustomCoverURL == wantCustom
	})
	if cur := app.detailBook.Peek(); cur == nil || cur.CustomCoverURL != wantCustom {
		t.Fatalf("detailBook custom cover not updated: %+v", app.detailBook.Peek())
	}
	foundInShelf := false
	for _, x := range app.books.Peek() {
		if x.URL == b.URL && x.CustomCoverURL == wantCustom {
			foundInShelf = true
		}
	}
	if !foundInShelf {
		t.Fatal("shelf books entry did not get the new custom cover")
	}
	// Progress is untouched by the targeted update.
	if got, _ := db.Book(b.URL); got.DurChapterIndex != b.DurChapterIndex {
		t.Fatalf("reading progress changed: %d", got.DurChapterIndex)
	}

	// The drawn cover stays, whatever picture the source has.
	openChangeCoverFromDetail(t, app, tt)
	click(t, tt, locales.ChangeCoverDefaultTile())
	waitUntil(t, tt, 5*time.Second, "drawn cover chosen", func() bool {
		got, err := db.Book(b.URL)
		return err == nil && got != nil && got.CustomCoverURL == plainCover
	})
	if ref := coverRefForBook(app.detailBook.Peek()); ref.loadable() {
		t.Fatalf("drawn cover still loads %+v", ref)
	}

	// Back to the source's own cover.
	openChangeCoverFromDetail(t, app, tt)
	click(t, tt, locales.ChangeCoverUseDefault())
	waitUntil(t, tt, 5*time.Second, "default cover restored", func() bool {
		got, err := db.Book(b.URL)
		return err == nil && got != nil && got.CustomCoverURL == "" && app.detailBook.Peek().CustomCoverURL == ""
	})
	assertCleanTester(t, tt)
}

func searchCoverServer(t *testing.T, name, imgURL string) *model.BookSource {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/search"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<div class="item"><a href="/b">书甲</a><i>作者</i><img class="cv" src="%s"/></div>`, imgURL)
		case r.URL.Path == "/b":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<li><a href="/c/0">第一章</a></li>`)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<div id="content">正文</div>`)
		}
	}))
	t.Cleanup(srv.Close)
	s := coverSrcFor(srv.URL, name, "img.cv@src")
	return s
}

func TestChangeCoverStopRefreshAndLocalPick(t *testing.T) {
	slow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/search" {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
				return
			case <-slow:
			}
			fmt.Fprint(w, `<div class="item"><a href="/b">书甲</a><i>作者</i><img class="cv" src="/slow.png"/></div>`)
			return
		}
		fmt.Fprint(w, `<li><a href="/c/0">第一章</a></li>`)
	}))
	defer srv.Close()
	defer close(slow)

	src := coverSrcFor(srv.URL, "慢源", "img.cv@src")
	app, db, tt := startWith(t, src)
	dataDir := t.TempDir()
	app.cfg.UserDataDir = dataDir

	b := &model.Book{URL: srv.URL + "/b", Origin: srv.URL, OriginName: "慢源", Name: "书甲", Author: "作者", Group: 1}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	app.openDetail(b, true)
	waitUntil(t, tt, 5*time.Second, "detail loaded", func() bool { return !app.detailBusy.Peek() })

	openChangeCoverFromDetail(t, app, tt)
	// Can be stopped while searching and restarted with 刷新.
	waitUntil(t, tt, 2*time.Second, "stop button while busy", func() bool { return tt.HasText(locales.ChangeCoverStop()) })
	click(t, tt, locales.ChangeCoverStop())
	waitUntil(t, tt, 2*time.Second, "stopped state shows refresh", func() bool {
		return !app.changeCover.busy.Peek() && tt.HasText(locales.ChangeCoverRefresh())
	})
	click(t, tt, locales.ChangeCoverRefresh())
	waitUntil(t, tt, 5*time.Second, "refresh finishes", func() bool { return !app.changeCover.busy.Peek() })

	// Local image pick copies a checked PNG into the data directory.
	dir := filepath.Join(dataDir, "covers")
	p1 := makePNG(t, color.RGBA{R: 10, G: 20, A: 255})
	p2 := makePNG(t, color.RGBA{R: 250, G: 5, A: 255})
	f1 := filepath.Join(t.TempDir(), "one.png")
	f2 := filepath.Join(t.TempDir(), "two.png")
	badF := filepath.Join(t.TempDir(), "bad.png")
	for name, data := range map[string][]byte{f1: p1, f2: p2, badF: []byte("not a picture")} {
		if err := os.WriteFile(name, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	picked := f1
	app.cfg.PickFiles = func(string, []string) ([]string, error) { return []string{picked}, nil }

	// Reopen dialog after refresh cycles.
	if !app.changeCover.open.Peek() {
		openChangeCoverFromDetail(t, app, tt)
	}
	click(t, tt, locales.ChangeCoverPickImage())
	var saved1 string
	waitUntil(t, tt, 5*time.Second, "first local cover imported", func() bool {
		cur := app.detailBook.Peek()
		if cur == nil || cur.CustomCoverURL == "" || app.changeCover.picking.Peek() {
			return false
		}
		got, err := db.Book(b.URL)
		if err != nil || got.CustomCoverURL == "" {
			return false
		}
		saved1 = got.CustomCoverURL
		return true
	})
	if filepath.Dir(saved1) != dir {
		t.Fatalf("imported cover dir = %q, want %q", filepath.Dir(saved1), dir)
	}
	if data, err := os.ReadFile(saved1); err != nil || !bytes.Equal(data, p1) {
		t.Fatalf("imported file content mismatch: %v", err)
	}

	picked = f2
	openChangeCoverFromDetail(t, app, tt)
	click(t, tt, locales.ChangeCoverPickImage())
	waitUntil(t, tt, 5*time.Second, "second local cover replaces first and removes old file", func() bool {
		got, err := db.Book(b.URL)
		_, statErr := os.Stat(saved1)
		return err == nil && got.CustomCoverURL != "" && got.CustomCoverURL != saved1 &&
			!app.changeCover.picking.Peek() && !app.changeCover.applying.Peek() && os.IsNotExist(statErr)
	})
	saved2 := app.detailBook.Peek().CustomCoverURL
	if saved2 == "" || saved2 == saved1 {
		t.Fatalf("detailBook custom cover not updated to second image: %q", saved2)
	}

	// A file that is not an image is refused and leaves the cover alone.
	picked = badF
	openChangeCoverFromDetail(t, app, tt)
	click(t, tt, locales.ChangeCoverPickImage())
	waitUntil(t, tt, 5*time.Second, "bad image pick finished", func() bool { return !app.changeCover.picking.Peek() })
	time.Sleep(50 * time.Millisecond)
	if got, _ := db.Book(b.URL); got.CustomCoverURL != saved2 {
		t.Fatalf("bad image changed custom cover: %q want %q", got.CustomCoverURL, saved2)
	}
	app.closeChangeCover()
}

func TestCoverRuleSettingsPageSaveAndReset(t *testing.T) {
	app, db, tt := startWith(t)
	_ = app
	seed := `{"enable":false,"searchUrl":"","coverRule":"","future":{"keep":7}}`
	if err := db.SetPassthrough(coverRuleFileName, []byte(seed)); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "底部:设置")
	click(t, tt, locales.CoverRuleOpenA11y())
	waitUntil(t, tt, 3*time.Second, "cover rule settings page", func() bool {
		return app.settingsPage.Peek() == settingsCoverRule && tt.HasText(locales.CoverRuleSave())
	})
	waitUntil(t, tt, 3*time.Second, "stored rule loaded", func() bool {
		return app.coverRuleEdit.summary.Peek() != "" && app.coverRuleEdit.err.Peek() == ""
	})

	// Blank save is refused.
	click(t, tt, locales.CoverRuleSave())
	waitUntil(t, tt, 2*time.Second, "blank fields error", func() bool {
		return tt.HasText(locales.CoverRuleEmptyFields())
	})
	if _, ok, _ := db.Passthrough(coverRuleFileName); !ok {
		t.Fatal("blank save must not write or delete passthrough")
	}

	replaceLabeled(t, tt, locales.CoverRuleSearchURL(), "https://cr.example/find?q={{key}}")
	replaceLabeled(t, tt, locales.CoverRuleRuleLabel(), ".cov@src")
	click(t, tt, locales.CoverRuleEnabled())
	click(t, tt, locales.CoverRuleSave())
	waitUntil(t, tt, 5*time.Second, "rule saved to DB", func() bool {
		raw, ok, err := db.Passthrough(coverRuleFileName)
		if err != nil || !ok {
			return false
		}
		r, perr := model.ParseCoverRule(string(raw))
		return perr == nil && !app.coverRuleEdit.busy.Peek() && r.Enable && r.SearchURL == "https://cr.example/find?q={{key}}" && r.CoverRule == ".cov@src"
	})
	raw, _, _ := db.Passthrough(coverRuleFileName)
	if !strings.Contains(string(raw), `"future"`) {
		t.Fatalf("unknown coverRule.json fields were lost: %s", raw)
	}

	// Backups carry the edited rule, restore brings it back.
	zipBytes, err := backup.Build(db, backup.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(zipBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(parsed.Passthrough["coverRule.json"], []byte("https://cr.example/find")) {
		t.Fatalf("backup coverRule.json = %s", parsed.Passthrough["coverRule.json"])
	}

	// Reset deletes the custom rule row.
	click(t, tt, locales.CoverRuleResetA11y())
	waitUntil(t, tt, 5*time.Second, "custom rule removed", func() bool {
		_, ok, err := db.Passthrough(coverRuleFileName)
		return err == nil && !ok && !app.coverRuleEdit.busy.Peek()
	})
	if app.coverRuleEdit.enable.Peek() || app.coverRuleEdit.searchURL.Peek() != "" {
		t.Fatal("form fields were not reset to defaults")
	}
}

func TestCoverDecodeJsInCoverLoader(t *testing.T) {
	pngBytes := makePNG(t, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	xorByte := byte(0x5a)
	xored := make([]byte, len(pngBytes))
	for i, b := range pngBytes {
		xored[i] = b ^ xorByte
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(xored)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "dec.db"), nil)
	app.cfg.UserDataDir = t.TempDir()
	app.cfg.Engine.CacheDir = t.TempDir()
	app.cfg.Store = db
	src := &model.BookSource{
		URL: srv.URL, Name: "加密源", Enabled: true,
		CoverDecodeJS: `result.map(function(b) { return b ^ 0x5a })`,
	}
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	eng := app.cfg.Engine
	var mu sync.Mutex
	var debugLines []string
	restore := eng.SetDebug(func(m source.Message) {
		mu.Lock()
		debugLines = append(debugLines, m.Text)
		mu.Unlock()
	})
	defer restore()

	book := &model.Book{URL: srv.URL + "/b", Origin: src.URL, CoverURL: srv.URL + "/enc.png", Name: "书甲"}
	ref := coverRefForBook(book)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	bm, err := app.covers.load(ctx, ref, 32)
	if err != nil || bm == nil {
		t.Fatalf("decoded cover load failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("server hits = %d, want 1", hits.Load())
	}
	// Second load (different maxSide misses memory) uses the decoded disk cache.
	if _, err := app.covers.load(ctx, ref, 48); err != nil {
		t.Fatalf("second load: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("decoded disk cache missed: hits = %d", hits.Load())
	}

	// Changing the script changes the cache key, so old decoded bytes are not reused.
	src.CoverDecodeJS = `result.map(function(b) { return b ^ 0x5b })`
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	if _, err := app.covers.load(ctx, ref, 64); err == nil {
		// Wrongly decoded PNG fails validation.
		t.Fatal("bytes decoded with wrong script should not pass as PNG")
	}

	// A failing script writes the debug log and leaves default cover state (error recorded).
	src.CoverDecodeJS = `throw new Error("decode boom")`
	if err := db.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	ref2 := ref
	ref2.address = srv.URL + "/enc2.png"
	if _, err := app.covers.load(ctx, ref2, 32); err == nil {
		t.Fatal("failing decode script must fail cover load")
	}
	mu.Lock()
	defer mu.Unlock()
	foundLog := false
	for _, line := range debugLines {
		if strings.Contains(line, "解密错误") {
			foundLog = true
		}
	}
	if !foundLog {
		t.Fatalf("debug log missing cover decode failure: %v", debugLines)
	}
}

func TestImportLocalCoverLimits(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "x.png")
	p := makePNG(t, color.RGBA{R: 9, A: 255})
	if err := os.WriteFile(src, p, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := importLocalCover(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !isManagedCoverPath(dir, out) {
		t.Fatalf("imported path %q not in managed dir %q", out, dir)
	}
	if isManagedCoverPath(dir, filepath.Join(dir, "..", "escape.png")) {
		t.Fatal("path outside managed dir accepted")
	}
	if isManagedCoverPath(dir, "/other/covers/a.png") {
		t.Fatal("foreign dir accepted")
	}
}

// A picture chosen after the user has gone to another book changes no cover.
func TestPickedCoverStaysWithItsBook(t *testing.T) {
	app, db, tt := startWith(t)
	app.cfg.UserDataDir = t.TempDir()
	b1 := &model.Book{URL: "http://127.0.0.1:1/a", Origin: "x", Name: "书甲", Author: "作者", Group: 1}
	b2 := &model.Book{URL: "http://127.0.0.1:1/b", Origin: "x", Name: "书乙", Author: "作者", Group: 1}
	for _, b := range []*model.Book{b1, b2} {
		if err := db.SaveBook(b); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(t.TempDir(), "one.png")
	if err := os.WriteFile(file, makePNG(t, color.RGBA{R: 10, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	chosen := make(chan struct{})
	app.cfg.PickFiles = func(string, []string) ([]string, error) { <-chosen; return []string{file}, nil }

	app.openDetail(b1, true)
	settle(tt)
	openChangeCoverFromDetail(t, app, tt)
	click(t, tt, locales.ChangeCoverPickImage())
	app.openDetail(b2, true)
	settle(tt)
	close(chosen)
	waitUntil(t, tt, 5*time.Second, "pick finished", func() bool { return !app.changeCover.picking.Peek() })
	waitUntil(t, tt, 5*time.Second, "unused copy removed", func() bool {
		left, _ := filepath.Glob(filepath.Join(app.managedCoverDir(), "*"))
		return len(left) == 0
	})
	for _, b := range []*model.Book{b1, b2} {
		if got, _ := db.Book(b.URL); got.CustomCoverURL != "" {
			t.Fatalf("%s got the cover %q", b.Name, got.CustomCoverURL)
		}
	}
}
