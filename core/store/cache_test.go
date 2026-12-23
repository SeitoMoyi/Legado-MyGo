package store

import (
	"path/filepath"
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func cacheTestBook(t *testing.T, s *Store, url, name string) *model.Book {
	t.Helper()
	src := &model.BookSource{URL: "https://source.test", Name: "源", Enabled: true}
	if err := s.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{URL: url, Origin: src.URL, Name: name, Author: "作者", TotalChapterNum: 3}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	chs := []*model.Chapter{
		{BookURL: url, URL: url + "/volume", Title: "第一卷", Index: 0, IsVolume: true},
		{BookURL: url, URL: url + "/1", Title: "第一章", Index: 1},
		{BookURL: url, URL: url + "/2", Title: "第二章", Index: 2},
	}
	if err := s.ReplaceChapters(url, chs); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCacheTokenGuardsStaleWritesAndCounts(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := cacheTestBook(t, s, "https://book.test/one", "书一")
	token, ok, err := s.CacheToken(b.URL)
	if err != nil || !ok || token.Origin != b.Origin {
		t.Fatalf("token = %+v, %v, %v", token, ok, err)
	}
	ch1 := &model.Chapter{BookURL: b.URL, URL: b.URL + "/1", Title: "第一章", Index: 1}
	ch2 := &model.Chapter{BookURL: b.URL, URL: b.URL + "/2", Title: "第二章", Index: 2}
	if saved, err := s.SaveCachedContent(token, ch1, strings.Repeat("正文", 100)); err != nil || !saved {
		t.Fatalf("first save = %v, %v", saved, err)
	}
	stats, err := s.AllCacheStats()
	if err != nil {
		t.Fatal(err)
	}
	if got := stats[b.URL]; got.Total != 2 || got.Cached != 1 {
		t.Fatalf("stats = %+v, want total 2 cached 1", got)
	}
	urls, err := s.CachedChapterURLs(b.URL)
	if err != nil || !urls[ch1.URL] || urls[ch2.URL] {
		t.Fatalf("cached urls = %v, %v", urls, err)
	}
	if size, err := s.CacheSize(); err != nil || size == 0 {
		t.Fatalf("cache size = %d, %v", size, err)
	}

	// A refreshed TOC takes late text for its chapters, but not for one it dropped.
	if err := s.ReplaceChapters(b.URL, []*model.Chapter{ch1}); err != nil {
		t.Fatal(err)
	}
	if saved, err := s.SaveCachedContent(token, ch2, "过期的正文"); err != nil || saved {
		t.Fatalf("save for a dropped chapter = %v, %v", saved, err)
	}
	if err := s.ReplaceChapters(b.URL, []*model.Chapter{ch1, ch2}); err != nil {
		t.Fatal(err)
	}
	fresh, _, _ := s.CacheToken(b.URL)
	if saved, err := s.SaveCachedContent(fresh, ch2, "新正文"); err != nil || !saved {
		t.Fatalf("fresh save = %v, %v", saved, err)
	}

	// Clearing invalidates writes that began before it.
	if err := s.ClearContents(b.URL); err != nil {
		t.Fatal(err)
	}
	if saved, err := s.SaveCachedContent(fresh, ch1, "清理前的正文"); err != nil || saved {
		t.Fatalf("save after clear = %v, %v", saved, err)
	}
	if _, ok, err := s.Content(ch1); err != nil || ok {
		t.Fatalf("content survived clear = %v, %v", ok, err)
	}

	// Deleting and recreating the same URL cannot accept the old token either.
	beforeDelete, _, _ := s.CacheToken(b.URL)
	if err := s.DeleteBook(b.URL); err != nil {
		t.Fatal(err)
	}
	cacheTestBook(t, s, b.URL, "同名新书")
	if saved, err := s.SaveCachedContent(beforeDelete, ch1, "旧书正文"); err != nil || saved {
		t.Fatalf("save after delete/recreate = %v, %v", saved, err)
	}
}

func TestClearAllPreservesShelfProgressLoginsAndCookies(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := cacheTestBook(t, s, "https://book.test/all", "全部缓存")
	if err := s.SaveProgress(b.URL, 1, 42, "第一章"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCookie("source.test", "sid=keep"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("login", "keep"); err != nil {
		t.Fatal(err)
	}
	token, _, _ := s.CacheToken(b.URL)
	ch := &model.Chapter{BookURL: b.URL, URL: b.URL + "/1", Index: 1}
	if _, err := s.SaveCachedContent(token, ch, strings.Repeat("干净正文", 10000)); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearAllContents(); err != nil {
		t.Fatal(err)
	}
	if err := s.Compact(); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Book(b.URL); err != nil || got == nil || got.DurChapterPos != 42 {
		t.Fatalf("book/progress changed: %+v, %v", got, err)
	}
	if s.Cookie("source.test") != "sid=keep" {
		t.Fatal("cookie was removed")
	}
	if v, ok, _ := s.Setting("login"); !ok || v != "keep" {
		t.Fatal("setting was removed")
	}
	if saved, err := s.SaveCachedContent(token, ch, "过期"); err != nil || saved {
		t.Fatalf("old write accepted after clear all: %v, %v", saved, err)
	}
}

func TestSavePreparedTOCUsesTheSameRevisionGuard(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	src := &model.BookSource{URL: "https://prepare.test", Name: "源", Enabled: true}
	if err := s.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{URL: "https://prepare.test/book", Origin: src.URL, Name: "空目录书", Author: "作者"}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	token, _, _ := s.CacheToken(b.URL)
	chs := []*model.Chapter{{URL: "https://prepare.test/ch/1", Title: "第一章", Index: 0}}
	if saved, err := s.SavePreparedTOC(token, b, chs); err != nil || !saved {
		t.Fatalf("prepared TOC save = %v, %v", saved, err)
	}
	if got, _ := s.Chapters(b.URL); len(got) != 1 {
		t.Fatalf("prepared chapters = %d", len(got))
	}
	if err := s.ClearContents(b.URL); err != nil {
		t.Fatal(err)
	}
	if saved, err := s.SavePreparedTOC(token, b, chs); err != nil || saved {
		t.Fatalf("stale prepared TOC save = %v, %v", saved, err)
	}
}

func TestCacheGuardRejectsOriginChangeAndInvalidInput(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, ok, err := s.CacheToken("https://missing.test/book"); ok || err != nil {
		t.Fatalf("missing book token = %v, %v", ok, err)
	}
	b := cacheTestBook(t, s, "https://guard.test/book", "守护书")
	token, ok, err := s.CacheToken(b.URL)
	if err != nil || !ok {
		t.Fatalf("token = %+v, %v, %v", token, ok, err)
	}
	ch := &model.Chapter{BookURL: b.URL, URL: b.URL + "/1", Title: "第一章", Index: 1}

	for _, bad := range []*model.Chapter{nil, {BookURL: b.URL + "/other", URL: ch.URL}, {BookURL: b.URL, URL: ""}} {
		if saved, err := s.SaveCachedContent(token, bad, "x"); err != nil || saved {
			t.Fatalf("invalid chapter %+v accepted = %v, %v", bad, saved, err)
		}
	}
	if saved, err := s.SavePreparedTOC(token, nil, []*model.Chapter{ch}); err != nil || saved {
		t.Fatalf("nil book TOC accepted = %v, %v", saved, err)
	}
	other := &model.Book{URL: b.URL + "/other", Name: "别的书"}
	if saved, err := s.SavePreparedTOC(token, other, []*model.Chapter{ch}); err != nil || saved {
		t.Fatalf("mismatched book URL accepted = %v, %v", saved, err)
	}
	if saved, err := s.SavePreparedTOC(token, b, nil); err != nil || saved {
		t.Fatalf("empty TOC accepted = %v, %v", saved, err)
	}

	// Changing the book's source origin invalidates the token even without a clear.
	b2 := &model.Book{URL: b.URL, Origin: "https://other-source.test", Name: b.Name, Author: b.Author}
	if err := s.SaveBook(b2); err != nil {
		t.Fatal(err)
	}
	if saved, err := s.SaveCachedContent(token, ch, "换源后的正文"); err != nil || saved {
		t.Fatalf("save after origin change = %v, %v", saved, err)
	}
	if saved, err := s.SavePreparedTOC(token, b, []*model.Chapter{ch}); err != nil || saved {
		t.Fatalf("TOC after origin change = %v, %v", saved, err)
	}

	// Deleting the book without recreating it also rejects a held token.
	if err := s.DeleteBook(b.URL); err != nil {
		t.Fatal(err)
	}
	if saved, err := s.SaveCachedContent(token, ch, "书已删除"); err != nil || saved {
		t.Fatalf("save after delete = %v, %v", saved, err)
	}
}

func TestChapterContentUpsertOverwritesExistingText(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b := cacheTestBook(t, s, "https://overwrite.test/book", "覆盖书")
	ch := &model.Chapter{BookURL: b.URL, URL: b.URL + "/1", Title: "第一章", Index: 1}
	token, _, _ := s.CacheToken(b.URL)
	if saved, err := s.SaveCachedContent(token, ch, "第一版"); err != nil || !saved {
		t.Fatalf("first cached save = %v, %v", saved, err)
	}
	if saved, err := s.SaveCachedContent(token, ch, "第二版"); err != nil || !saved {
		t.Fatalf("second cached save = %v, %v", saved, err)
	}
	if got, ok, err := s.Content(ch); err != nil || !ok || got != "第二版" {
		t.Fatalf("cached content = %q, %v, %v", got, ok, err)
	}
	if err := s.SaveContent(ch, "第三版"); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.Content(ch); err != nil || !ok || got != "第三版" {
		t.Fatalf("SaveContent overwrite = %q, %v, %v", got, ok, err)
	}
}
