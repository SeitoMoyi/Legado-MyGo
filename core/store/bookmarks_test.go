package store

import (
	"testing"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

func TestBookmarksCRUDSearchOrderAndExtra(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b1 := model.NewBookmark("乙书", "作者甲", 2, 10, "第二章", "第二段的原文")
	b1.Content = "笔记一"
	b1.Extra = jre.NewObject()
	b1.Extra.Set("future", "keep")
	b2 := model.NewBookmark("甲书", "作者乙", 0, 20, "第一章", "另一段原文")
	b3 := model.NewBookmark("乙书", "作者甲", 1, 5, "第一章", "第一段原文")
	b3.Content = "含关键字"
	if err := s.SaveBookmark(b1); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBookmark(b2); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBookmark(b3); err != nil {
		t.Fatal(err)
	}
	all, err := s.Bookmarks()
	if err != nil {
		t.Fatal(err)
	}
	// Simplified Chinese collation puts 甲 (jiǎ) before 乙 (yǐ).
	if len(all) != 3 || all[0].BookName != "甲书" || all[1].BookName != "乙书" || all[2].ChapterIndex != 2 {
		t.Fatalf("order = %+v", all)
	}
	if v, ok := all[2].Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("extra = %v, %v", v, ok)
	}
	book, err := s.BookmarksFor("乙书", "作者甲")
	if err != nil || len(book) != 2 || book[0].ChapterIndex != 1 || book[1].ChapterIndex != 2 {
		t.Fatalf("bookmarks = %+v, %v", book, err)
	}
	found, err := s.SearchBookmarks("乙书", "作者甲", "关键字")
	if err != nil || len(found) != 1 || found[0].Time != b3.Time {
		t.Fatalf("search = %+v, %v", found, err)
	}
	found, err = s.SearchAllBookmarks("甲书")
	if err != nil || len(found) != 1 || found[0].Time != b2.Time {
		t.Fatalf("all search = %+v, %v", found, err)
	}
	b1.Content = "改过的笔记"
	if err := s.SaveBookmark(b1); err != nil {
		t.Fatal(err)
	}
	one, err := s.BookmarksFor("乙书", "作者甲")
	if err != nil || one[1].Content != "改过的笔记" {
		t.Fatalf("updated = %+v, %v", one, err)
	}
	if v, ok := one[1].Extra.Get("future"); !ok || v != "keep" {
		t.Fatalf("extra lost on update: %v, %v", v, ok)
	}
	if err := s.DeleteBookmark(b1.Time); err != nil {
		t.Fatal(err)
	}
	book, _ = s.BookmarksFor("乙书", "作者甲")
	if len(book) != 1 {
		t.Fatalf("after delete = %+v", book)
	}
}

func TestBookmarksFollowBookRenameAndSourceSwitch(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	local := &model.Book{URL: "/old/a.txt", Origin: model.LocalOrigin, Name: "旧名", Author: "作者", Type: model.BookText}
	if err := s.SaveBook(local); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBookmark(model.NewBookmark("旧名", "作者", 0, 12, "第一章", "原文")); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveLocalBook(local.URL, "/new/b.txt", "新名", "b.txt"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.BookmarksFor("新名", "作者")
	if len(list) != 1 || list[0].ChapterPos != 12 {
		t.Fatalf("after rename = %+v", list)
	}

	online := &model.Book{URL: "https://a.test/book", Origin: "https://a.test", Name: "在线书", Author: "作者二", Type: model.BookText}
	if err := s.SaveBook(online); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBookmark(model.NewBookmark("在线书", "作者二", 0, 7, "第一章", "原文")); err != nil {
		t.Fatal(err)
	}
	switched := &model.Book{URL: "https://b.test/book", Origin: "https://b.test", Name: "在线书改名", Author: "作者二", Type: model.BookText}
	if err := s.SwitchBook(online.URL, switched, nil); err != nil {
		t.Fatal(err)
	}
	list, _ = s.BookmarksFor("在线书改名", "作者二")
	if len(list) != 1 {
		t.Fatalf("after switch = %+v", list)
	}
}
