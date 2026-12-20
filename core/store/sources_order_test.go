package store

import (
	"testing"

	"legado-mygo/core/model"
)

func TestMoveSourceToTop(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveSources(
		&model.BookSource{URL: "https://a.test", Name: "甲", CustomOrder: 5},
		&model.BookSource{URL: "https://b.test", Name: "乙", CustomOrder: 10},
		&model.BookSource{URL: "https://c.test", Name: "丙", CustomOrder: 5},
	); err != nil {
		t.Fatal(err)
	}
	if err := db.MoveSourceToTop("https://b.test"); err != nil {
		t.Fatal(err)
	}
	list, err := db.Sources()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Name != "乙" || list[1].Name != "甲" || list[2].Name != "丙" {
		t.Fatalf("order after moving 乙 = %+v", list)
	}
	if err := db.MoveSourceToTop("https://c.test"); err != nil {
		t.Fatal(err)
	}
	list, _ = db.Sources()
	if len(list) != 3 || list[0].Name != "丙" || list[1].Name != "乙" {
		t.Fatalf("order after moving 丙 = %+v", list)
	}
	if err := db.MoveSourceToTop("https://missing.test"); err == nil {
		t.Fatal("moving an unknown source succeeded")
	}
}
