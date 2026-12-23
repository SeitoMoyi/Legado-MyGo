package store

import (
	"path/filepath"
	"testing"

	"legado-mygo/core/model"
)

func TestReopenClearsStaleFileSourceUnsupportedAndUpdatesChapterPay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src := &model.BookSource{URL: "https://files.example", Name: "文件源", Type: model.SourceFile, Enabled: true, SearchURL: "/s?q={{key}}"}
	if err := s.SaveSources(src); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE book_sources SET unsupported = '下载类书源不支持' WHERE url = ?", src.URL); err != nil {
		t.Fatal(err)
	}
	book := &model.Book{URL: "https://files.example/b/1", Origin: src.URL, Name: "书", Type: model.BookText | model.BookWebFile}
	if err := s.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	ch := &model.Chapter{BookURL: book.URL, URL: book.URL + "/c1", Title: "第一章", IsVip: true}
	if err := s.ReplaceChapters(book.URL, []*model.Chapter{ch}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	list, err := s.SearchableSources()
	if err != nil || len(list) != 1 || list[0].URL != src.URL {
		t.Fatalf("SearchableSources after reopen = %+v, %v", list, err)
	}
	ch.IsPay = true
	if err := s.UpdateChapter(ch); err != nil {
		t.Fatal(err)
	}
	got, err := s.Chapters(book.URL)
	if err != nil || len(got) != 1 || !got[0].IsPay || !got[0].IsVip {
		t.Fatalf("UpdateChapter pay flags = %+v, %v", got, err)
	}
}
