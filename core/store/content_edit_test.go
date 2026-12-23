package store

import (
	"path/filepath"
	"testing"

	"legado-mygo/core/model"
)

func TestEditedContentSurvivesRestartRefreshAndBlocksStaleWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edit.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b := &model.Book{URL: "https://src.example/b", Origin: "https://src.example", Name: "书甲"}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	ch0 := &model.Chapter{BookURL: b.URL, URL: "https://src.example/c/1", Index: 0, Title: "第一章"}
	ch1 := &model.Chapter{BookURL: b.URL, URL: "https://src.example/c/2", Index: 1, Title: "第二章"}
	if err := s.ReplaceChapters(b.URL, []*model.Chapter{ch0, ch1}); err != nil {
		t.Fatal(err)
	}
	tok, ok, err := s.CacheToken(b.URL)
	if err != nil || !ok {
		t.Fatalf("cache token: ok=%v err=%v", ok, err)
	}
	if err := s.SaveEditedContent(ch0, "用户改过的正文"); err != nil {
		t.Fatal(err)
	}
	tokAfter, _, _ := s.CacheToken(b.URL)
	if tokAfter.Revision <= tok.Revision {
		t.Fatalf("edit did not advance cache revision: before=%d after=%d", tok.Revision, tokAfter.Revision)
	}
	wrote, err := s.SaveCachedContent(tok, ch0, "后台预取写回的旧正文")
	if err != nil {
		t.Fatal(err)
	}
	if wrote {
		t.Fatal("stale prefetch overwrote edited content")
	}
	if got, ok, _ := s.Content(ch0); !ok || got != "用户改过的正文" {
		t.Fatalf("content after stale write = %q ok=%v", got, ok)
	}
	if err := s.SaveEditedContent(ch1, "将被目录移除的章"); err != nil {
		t.Fatal(err)
	}

	// Refreshing TOC keeps content of surviving chapters and drops removed ones.
	ch0Refreshed := ch0.Clone()
	ch0Refreshed.Title = "第一章 改题"
	if err := s.ReplaceChapters(b.URL, []*model.Chapter{ch0Refreshed}); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := s.Content(ch0); !ok || got != "用户改过的正文" {
		t.Fatalf("content after TOC refresh = %q ok=%v", got, ok)
	}
	if _, ok, _ := s.Content(ch1); ok {
		t.Fatal("removed chapter kept its content row")
	}

	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, ok, _ := s.Content(ch0); !ok || got != "用户改过的正文" {
		t.Fatalf("content after reopen = %q ok=%v", got, ok)
	}

	removed, err := s.DeleteContent(ch0)
	if err != nil || !removed {
		t.Fatalf("DeleteContent first: removed=%v err=%v", removed, err)
	}
	if _, ok, _ := s.Content(ch0); ok {
		t.Fatal("DeleteContent left row behind")
	}
	removed, err = s.DeleteContent(ch0)
	if err != nil || removed {
		t.Fatalf("DeleteContent second: removed=%v err=%v", removed, err)
	}
}

func TestEditedContentRequiresBookRow(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ch := &model.Chapter{BookURL: "https://src.example/missing", URL: "https://src.example/c/1"}
	if err := s.SaveEditedContent(ch, "孤立章节正文"); err == nil {
		t.Fatal("expected FK error for unshelved book without books row")
	}
}
