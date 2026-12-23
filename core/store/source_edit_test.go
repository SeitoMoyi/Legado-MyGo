package store

import (
	"errors"
	"testing"

	"legado-mygo/core/model"
)

func TestSaveEditedSourceRenameKeepsDataAndOrder(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	a := &model.BookSource{URL: "https://a.example", Name: "源A", Enabled: true, EnabledExplore: true, EnabledCookies: true, AllowBadCert: true, RespondTime: 180000}
	b := &model.BookSource{URL: "https://b.example", Name: "源B", Enabled: true, EnabledExplore: true, EnabledCookies: true, RespondTime: 180000}
	c := &model.BookSource{URL: "https://c.example", Name: "源C", Enabled: true, EnabledExplore: true, EnabledCookies: true, RespondTime: 180000}
	if err := s.SaveSources(a, b, c); err != nil {
		t.Fatal(err)
	}
	// Manual order: B, A, C.
	if err := s.ReorderSources([]string{b.URL, a.URL, c.URL}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.db.Exec("INSERT INTO books (url, name, author, origin, origin_name) VALUES ('https://a.example/book/1', '书一', '作者', ?, '源A')", a.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO chapters (book_url, url, title, idx) VALUES ('https://a.example/book/1', 'https://a.example/c/1', '第1章', 0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO search_books (url, origin, origin_name, name) VALUES ('https://a.example/book/1', ?, '源A', '书一')", a.URL); err != nil {
		t.Fatal(err)
	}
	if err := s.CachePut("v_"+a.URL+"_token", "tok-123", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.CachePut("sourceVariable_"+a.URL, `{"k":"v"}`, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.CachePut("loginSaved_"+a.URL, "1", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.CachePut("v_"+b.URL+"_token", "b-tok", 0); err != nil {
		t.Fatal(err)
	}

	loaded, err := s.Source(a.URL)
	if err != nil {
		t.Fatal(err)
	}
	edited := loaded.Clone()
	edited.URL = "https://renamed.example"
	edited.Name = "源A改名"
	edited.Group = "分组1"
	edited.CustomOrder = 999 // stale order in form must not clobber manual order
	edited.AllowBadCert = false
	edited.Extra = nil

	if err := s.SaveEditedSource(edited, a.URL); err != nil {
		t.Fatal(err)
	}

	got, err := s.Source(edited.URL)
	if err != nil || got == nil {
		t.Fatalf("new url missing: %v", err)
	}
	if old, _ := s.Source(a.URL); old != nil {
		t.Fatal("old url row still present")
	}
	if got.Name != "源A改名" || got.Group != "分组1" || !got.AllowBadCert {
		t.Fatalf("unexpected saved fields: %+v", got)
	}

	list, err := s.Sources()
	if err != nil {
		t.Fatal(err)
	}
	order := []string{list[0].URL, list[1].URL, list[2].URL}
	wantOrder := []string{b.URL, edited.URL, c.URL}
	for i := range order {
		if order[i] != wantOrder[i] {
			t.Fatalf("manual order changed: %v want %v", order, wantOrder)
		}
	}

	var origin, originName string
	if err := s.db.QueryRow("SELECT origin, origin_name FROM books WHERE url = ?", "https://a.example/book/1").Scan(&origin, &originName); err != nil {
		t.Fatal(err)
	}
	if origin != edited.URL || originName != "源A改名" {
		t.Fatalf("book origin not updated: %s %s", origin, originName)
	}
	var chCount int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM chapters WHERE book_url = 'https://a.example/book/1'").Scan(&chCount)
	if chCount != 1 {
		t.Fatalf("chapters lost: %d", chCount)
	}
	var sbOrigin, sbName string
	if err := s.db.QueryRow("SELECT origin, origin_name FROM search_books WHERE url = ?", "https://a.example/book/1").Scan(&sbOrigin, &sbName); err != nil {
		t.Fatalf("search_books row cascade-deleted or missing: %v", err)
	}
	if sbOrigin != edited.URL || sbName != "源A改名" {
		t.Fatalf("search_books origin wrong: %s %s", sbOrigin, sbName)
	}
	if v, ok := s.CacheGet("v_" + edited.URL + "_token"); !ok || v != "tok-123" {
		t.Fatalf("source var not migrated: %q %v", v, ok)
	}
	if _, ok := s.CacheGet("v_" + a.URL + "_token"); ok {
		t.Fatal("old source var key still present")
	}
	if v, ok := s.CacheGet("sourceVariable_" + edited.URL); !ok || v != `{"k":"v"}` {
		t.Fatalf("sourceVariable not migrated: %q %v", v, ok)
	}
	if _, ok := s.CacheGet("loginSaved_" + edited.URL); !ok {
		t.Fatal("loginSaved_ cache mark not migrated")
	}
	if v, _ := s.CacheGet("v_" + b.URL + "_token"); v != "b-tok" {
		t.Fatal("other source cache touched")
	}

	// Duplicate URL rejected on rename and on new source.
	if err := s.SaveEditedSource(&model.BookSource{URL: b.URL, Name: "撞地址"}, edited.URL); !errors.Is(err, ErrSourceURLExists) {
		t.Fatalf("expected ErrSourceURLExists on rename, got %v", err)
	}
	if err := s.SaveEditedSource(&model.BookSource{URL: b.URL, Name: "撞地址"}, ""); !errors.Is(err, ErrSourceURLExists) {
		t.Fatalf("expected ErrSourceURLExists on insert, got %v", err)
	}
	// Unknown type stays as stored.
	savedAudio := &model.BookSource{URL: "https://audio.example", Name: "音频", Type: 2, Enabled: true}
	if err := s.SaveEditedSource(savedAudio, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Source("https://audio.example"); got == nil || got.Type != 2 {
		t.Fatalf("type lost: %+v", got)
	}

	// Check result update touches only grp/comment/respond_time.
	if err := s.UpdateSourceCheckResult(edited.URL, "搜索失效", "// Error: bad", 12345); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Source(edited.URL)
	if after.Group != "搜索失效" || after.Comment != "// Error: bad" || after.RespondTime != 12345 {
		t.Fatalf("check result not stored: %+v", after)
	}
	if after.Name != "源A改名" {
		t.Fatalf("check result clobbered other fields: %+v", after)
	}
}
