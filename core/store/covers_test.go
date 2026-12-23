package store

import (
	"path/filepath"
	"testing"

	"legado-mygo/core/model"
)

func TestSetBookCustomCoverOnlyTouchesCover(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b := &model.Book{
		URL: "https://s.example/b", Origin: "https://s.example", Name: "书甲",
		DurChapterIndex: 7, DurChapterPos: 42, DurChapterTitle: "第八章", CustomCoverURL: "",
	}
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}

	ok, err := db.SetBookCustomCover(b.URL, "/data/covers/a.png")
	if err != nil || !ok {
		t.Fatalf("SetBookCustomCover = %v, %v", ok, err)
	}
	got, err := db.Book(b.URL)
	if err != nil || got == nil {
		t.Fatalf("Book = %v, %v", got, err)
	}
	if got.CustomCoverURL != "/data/covers/a.png" || got.DurChapterIndex != 7 || got.DurChapterPos != 42 || got.DurChapterTitle != "第八章" {
		t.Fatalf("book after SetBookCustomCover = %+v", got)
	}
	// Another book on the same shelf does not see the change as its own.
	b2 := &model.Book{URL: "https://s.example/b2", Origin: "https://s.example", Name: "书乙"}
	if err := db.SaveBook(b2); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.SetBookCustomCover("https://missing", "x"); err != nil || ok {
		t.Fatalf("missing row matched: %v, %v", ok, err)
	}
	if inUse, err := db.CustomCoverInUse("/data/covers/a.png"); err != nil || !inUse {
		t.Fatalf("CustomCoverInUse existing = %v, %v", inUse, err)
	}
	if inUse, err := db.CustomCoverInUse("/data/covers/none.png"); err != nil || inUse {
		t.Fatalf("CustomCoverInUse missing = %v, %v", inUse, err)
	}
}
