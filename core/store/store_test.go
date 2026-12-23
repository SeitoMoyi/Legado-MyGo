package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"legado-mygo/core/model"
)

func TestOpenFileAndMigrations(t *testing.T) {
	p := filepath.Join(t.TempDir(), "legado.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Version()
	if err != nil || v != len(migrations) {
		t.Fatalf("version = %d, %v", v, err)
	}
	// Verify all planned tables exist (including reserved ones).
	for _, table := range []string{
		"book_sources", "books", "chapters", "chapter_contents", "search_books",
		"search_keywords", "cookies", "cache", "settings", "txt_toc_rules",
		"book_groups", "bookmarks", "replace_rules", "read_records", "dict_rules", "backup_passthrough", "cache_versions",
		"chapter_same_title_disabled",
	} {
		var name string
		if err := s.db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name); err != nil {
			t.Errorf("missing table %s: %v", table, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Re-open existing DB succeeds cleanly.
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
}

func TestSourcePersistenceFilteringAndBadCertPreservation(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	txt, _ := model.ParseSource(`{"bookSourceUrl":"https://txt.test","bookSourceName":"文本源","searchUrl":"/s","customOrder":2,"extraKey":"keep"}`)
	disabled, _ := model.ParseSource(`{"bookSourceUrl":"https://off.test","bookSourceName":"停用源","searchUrl":"/s","enabled":false,"customOrder":1}`)
	audio, _ := model.ParseSource(`{"bookSourceUrl":"https://audio.test","bookSourceName":"音频源","bookSourceType":1,"searchUrl":"/s"}`)
	img, _ := model.ParseSource(`{"bookSourceUrl":"https://img.test","bookSourceName":"漫画源","bookSourceType":2,"searchUrl":"/s"}`)
	fileSrc, _ := model.ParseSource(`{"bookSourceUrl":"https://file.test","bookSourceName":"下载源","bookSourceType":3,"searchUrl":"/s"}`)

	if err := s.SaveSources(txt, disabled, audio, img, fileSrc); err != nil {
		t.Fatal(err)
	}
	all, err := s.Sources()
	if err != nil || len(all) != 5 {
		t.Fatalf("Sources = %d, %v", len(all), err)
	}
	searchable, err := s.SearchableSources()
	if err != nil || len(searchable) != 2 || searchable[1].URL != "https://txt.test" || searchable[0].URL != "https://file.test" {
		t.Fatalf("SearchableSources = %+v, %v", searchable, err)
	}
	// Unknown extra field survives SQLite round-trip.
	if v, ok := searchable[1].Extra.Get("extraKey"); !ok || v != "keep" {
		t.Errorf("Extra lost in SQLite: %v, %v", v, ok)
	}
	// AllowBadCert survives re-importing the same source.
	if err := s.SetAllowBadCert("https://txt.test", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSources(txt); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Source("https://txt.test")
	if !got.AllowBadCert {
		t.Error("AllowBadCert was wiped by re-import")
	}
	// Toggle enabled.
	if err := s.SetSourceEnabled("https://txt.test", false); err != nil {
		t.Fatal(err)
	}
	searchable, _ = s.SearchableSources()
	if len(searchable) != 1 || searchable[0].URL != "https://file.test" {
		t.Errorf("disabled source still searchable: %+v", searchable)
	}
	// DeleteSource removes source variables from cache.
	_ = s.CachePut("v_https://txt.test_k", "val", 0)
	_ = s.CachePut("sourceVariable_https://txt.test", "sv", 0)
	if err := s.DeleteSource("https://txt.test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.CacheGet("v_https://txt.test_k"); ok {
		t.Error("source variable survived DeleteSource")
	}
}

func TestUpsertSourceMergesBadCertFlagBothWays(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	src := &model.BookSource{URL: "https://cert.test", Name: "证书源", AllowBadCert: true}
	if err := s.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Source(src.URL); got == nil || !got.AllowBadCert {
		t.Fatalf("new source AllowBadCert = %+v", got)
	}
	src.AllowBadCert = false
	if err := s.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Source(src.URL); got == nil || !got.AllowBadCert {
		t.Fatal("SaveSources with false cleared local AllowBadCert")
	}

	if err := s.SetAllowBadCert(src.URL, false); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyBackup(func(btx *BackupTx) error {
		return btx.UpsertSource(&model.BookSource{URL: src.URL, Name: "证书源", AllowBadCert: true})
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Source(src.URL); got == nil || !got.AllowBadCert {
		t.Fatal("UpsertSource with true did not raise AllowBadCert")
	}
	if err := s.ApplyBackup(func(btx *BackupTx) error {
		return btx.UpsertSource(&model.BookSource{URL: src.URL, Name: "证书源", AllowBadCert: false})
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Source(src.URL); got == nil || !got.AllowBadCert {
		t.Fatal("UpsertSource with false cleared AllowBadCert")
	}
}

func TestBooksChaptersContentsAndValues(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b1 := &model.Book{URL: "https://a.test/b1", Name: "书一", Author: "作者A", Origin: "https://a.test"}
	if err := s.SaveBook(b1); err != nil {
		t.Fatal(err)
	}
	// Duplicate name+author with different URL is rejected.
	dup := &model.Book{URL: "https://b.test/b1", Name: "书一", Author: "作者A", Origin: "https://b.test"}
	if err := s.SaveBook(dup); !errors.Is(err, ErrDuplicateBook) {
		t.Fatalf("expected ErrDuplicateBook, got %v", err)
	}
	if err := s.SaveProgress(b1.URL, 2, 128, "第三章"); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.BookByName("书一", "作者A")
	if err != nil || loaded == nil || loaded.DurChapterIndex != 2 || loaded.DurChapterPos != 128 {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}

	c1 := &model.Chapter{BookURL: b1.URL, URL: "/c1", Title: "第一章", Index: 0}
	c2 := &model.Chapter{BookURL: b1.URL, URL: "/c2", Title: "第二章", Index: 1}
	if err := s.ReplaceChapters(b1.URL, []*model.Chapter{c1, c2}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(c1, "正文一"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(c2, "正文二"); err != nil {
		t.Fatal(err)
	}
	// ReplaceChapters keeps content for /c1 and prunes deleted /c2.
	c3 := &model.Chapter{BookURL: b1.URL, URL: "/c3", Title: "第三章", Index: 1}
	if err := s.ReplaceChapters(b1.URL, []*model.Chapter{c1, c3}); err != nil {
		t.Fatal(err)
	}
	if txt, ok, err := s.Content(c1); err != nil || !ok || txt != "正文一" {
		t.Fatalf("c1 content = %q, %v, %v", txt, ok, err)
	}
	if _, ok, _ := s.Content(c2); ok {
		t.Error("deleted chapter c2 content was not pruned")
	}

	// DeleteBook cascades chapters and contents.
	if err := s.DeleteBook(b1.URL); err != nil {
		t.Fatal(err)
	}
	chs, _ := s.Chapters(b1.URL)
	if len(chs) != 0 {
		t.Errorf("chapters not cascaded: %d", len(chs))
	}

	// Cache TTL, cookies, settings, keywords.
	_ = s.CachePut("forever", "ok", 0)
	_ = s.CachePut("expired", "old", -1)
	if v, ok := s.CacheGet("forever"); !ok || v != "ok" {
		t.Errorf("forever = %q, %v", v, ok)
	}
	if _, ok := s.CacheGet("expired"); ok {
		t.Error("expired cache entry returned")
	}
	_ = s.CleanCache()

	_ = s.SetCookie("example.com", "a=1")
	if got := s.Cookie("example.com"); got != "a=1" {
		t.Errorf("Cookie = %q", got)
	}
	_ = s.SetSetting("theme", "dark")
	if v, ok, err := s.Setting("theme"); err != nil || !ok || v != "dark" {
		t.Errorf("Setting = %q, %v, %v", v, ok, err)
	}
	_ = s.AddKeyword("玄幻")
	time.Sleep(2 * time.Millisecond)
	_ = s.AddKeyword("轻小说")
	kws, _ := s.Keywords()
	if len(kws) != 2 || kws[0] != "轻小说" {
		t.Errorf("Keywords = %v", kws)
	}
	if err := s.ClearKeywords(); err != nil {
		t.Fatal(err)
	}
	if kws, _ := s.Keywords(); len(kws) != 0 {
		t.Errorf("Keywords after ClearKeywords = %v", kws)
	}
}
