package store

import (
	"testing"

	"legado-mygo/core/model"
)

func TestSameTitleDisabledPersistsCascadesAndMoves(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := &model.Book{URL: "https://a.test/b", Origin: "https://a.test", Name: "书", Author: "作者"}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	chs := []*model.Chapter{
		{BookURL: b.URL, URL: "/c1", Title: "第一章", Index: 0},
		{BookURL: b.URL, URL: "/c2", Title: "第二章", Index: 1},
	}
	if err := s.ReplaceChapters(b.URL, chs); err != nil {
		t.Fatal(err)
	}

	if disabled, err := s.SameTitleDisabled(b.URL, "/c1"); err != nil || disabled {
		t.Fatalf("initial = %v, %v", disabled, err)
	}
	if err := s.SetSameTitleDisabled(b.URL, "/c1", true); err != nil {
		t.Fatal(err)
	}
	// Setting it again stays a single row.
	if err := s.SetSameTitleDisabled(b.URL, "/c1", true); err != nil {
		t.Fatal(err)
	}
	if disabled, err := s.SameTitleDisabled(b.URL, "/c1"); err != nil || !disabled {
		t.Fatalf("after disable = %v, %v", disabled, err)
	}
	if err := s.SetSameTitleDisabled(b.URL, "/c1", false); err != nil {
		t.Fatal(err)
	}
	if disabled, err := s.SameTitleDisabled(b.URL, "/c1"); err != nil || disabled {
		t.Fatalf("after enable = %v, %v", disabled, err)
	}

	// Replacing chapters drops rows for chapters that are gone.
	if err := s.SetSameTitleDisabled(b.URL, "/c1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSameTitleDisabled(b.URL, "/c2", true); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceChapters(b.URL, chs[:1]); err != nil {
		t.Fatal(err)
	}
	if disabled, err := s.SameTitleDisabled(b.URL, "/c1"); err != nil || !disabled {
		t.Fatalf("kept chapter = %v, %v", disabled, err)
	}
	if disabled, err := s.SameTitleDisabled(b.URL, "/c2"); err != nil || disabled {
		t.Fatalf("dropped chapter = %v, %v", disabled, err)
	}

	// Deleting the book cascades to the rows.
	if err := s.DeleteBook(b.URL); err != nil {
		t.Fatal(err)
	}
	if disabled, err := s.SameTitleDisabled(b.URL, "/c1"); err != nil || disabled {
		t.Fatalf("after delete = %v, %v", disabled, err)
	}

	// Moving a local book's address keeps its chapter setting.
	local := &model.Book{URL: "/old/book.txt", Origin: model.LocalOrigin, Name: "本地", Author: "作者"}
	if err := s.SaveBook(local); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSameTitleDisabled(local.URL, "/c1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveLocalBook(local.URL, "/new/book.txt", "本地", "book.txt"); err != nil {
		t.Fatal(err)
	}
	if disabled, err := s.SameTitleDisabled("/new/book.txt", "/c1"); err != nil || !disabled {
		t.Fatalf("moved book = %v, %v", disabled, err)
	}
}
