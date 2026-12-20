package store

import (
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func openGroupTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestEnsureDefaultBookGroupsIdempotentAndKeepsEdits(t *testing.T) {
	s := openGroupTestStore(t)
	if err := s.EnsureDefaultBookGroups(); err != nil {
		t.Fatal(err)
	}
	groups, err := s.BookGroups()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != len(model.DefaultBookGroups()) {
		t.Fatalf("groups = %d, want %d", len(groups), len(model.DefaultBookGroups()))
	}
	// Ordering is sort ASC, id ASC.
	for i := 1; i < len(groups); i++ {
		prev, cur := groups[i-1], groups[i]
		if prev.Order > cur.Order || (prev.Order == cur.Order && prev.GroupID > cur.GroupID) {
			t.Fatalf("groups not ordered: %+v then %+v", prev, cur)
		}
	}

	// Editing a system group survives a second Ensure call.
	all := groups[0]
	all.GroupName = "全部书籍"
	all.Show = true
	all.BookSort = model.BookshelfSortName
	if err := s.SaveBookGroup(all); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultBookGroups(); err != nil {
		t.Fatal(err)
	}
	again, _ := s.BookGroups()
	if len(again) != len(groups) {
		t.Fatalf("Ensure added duplicates: %d", len(again))
	}
	got := findGroup(t, again, model.BookGroupAll)
	if got.GroupName != "全部书籍" || got.BookSort != model.BookshelfSortName {
		t.Fatalf("Ensure overwrote system group edit: %+v", got)
	}
}

func findGroup(t *testing.T, groups []*model.BookGroup, id int64) *model.BookGroup {
	t.Helper()
	for _, g := range groups {
		if g.GroupID == id {
			return g
		}
	}
	t.Fatalf("group %d not found", id)
	return nil
}

func TestAddAndDeleteCustomBookGroupBits(t *testing.T) {
	s := openGroupTestStore(t)
	if err := s.EnsureDefaultBookGroups(); err != nil {
		t.Fatal(err)
	}
	book := &model.Book{URL: "http://a/1", Name: "书一", Author: "甲", Type: model.BookText, Group: 1}
	if err := s.SaveBook(book); err != nil {
		t.Fatal(err)
	}

	g1, err := s.AddCustomBookGroup(" 追更 ", model.BookshelfSortUpdateTime, false)
	if err != nil {
		t.Fatal(err)
	}
	if g1.GroupID != 1 || g1.GroupName != "追更" || g1.BookSort != model.BookshelfSortUpdateTime || g1.EnableRefresh || !g1.Show {
		t.Fatalf("g1 = %+v", g1)
	}
	if g1.Order <= 0 {
		t.Fatalf("custom group order = %d, want above existing", g1.Order)
	}
	gotBook, _ := s.Book(book.URL)
	if gotBook.Group&g1.GroupID != 0 {
		t.Errorf("stale bit on book not cleared when group created: %d", gotBook.Group)
	}

	g2, err := s.AddCustomBookGroup("精选", -1, true)
	if err != nil {
		t.Fatal(err)
	}
	if g2.GroupID != 2 || g2.Order != g1.Order+1 {
		t.Fatalf("g2 = %+v", g2)
	}
	if err := s.UpdateBookGroupBits(book.URL, g1.GroupID|g2.GroupID|4); err != nil {
		t.Fatal(err)
	}
	gotBook, _ = s.Book(book.URL)
	if gotBook.Group != 7 {
		t.Fatalf("book group mask = %d, want 7", gotBook.Group)
	}

	// Delete g1 clears its bit from books and frees the bit for reuse.
	if err := s.DeleteBookGroup(g1.GroupID); err != nil {
		t.Fatal(err)
	}
	gotBook, _ = s.Book(book.URL)
	if gotBook.Group != 6 {
		t.Fatalf("book mask after delete = %d, want 6", gotBook.Group)
	}
	groups, _ := s.BookGroups()
	if len(groups) != len(model.DefaultBookGroups())+1 {
		t.Fatalf("groups after delete = %d", len(groups))
	}
	g3, err := s.AddCustomBookGroup("新分组", -1, true)
	if err != nil {
		t.Fatal(err)
	}
	if g3.GroupID != 1 {
		t.Fatalf("reused bit = %d, want 1", g3.GroupID)
	}

	// System groups cannot be deleted or empty names accepted.
	if err := s.DeleteBookGroup(model.BookGroupAll); err == nil {
		t.Error("expected error deleting system group")
	}
	if _, err := s.AddCustomBookGroup("   ", -1, true); err == nil {
		t.Error("expected error for empty group name")
	}
	if err := s.SaveBookGroup(nil); err == nil {
		t.Error("expected error for nil group")
	}
}

func TestAddCustomBookGroupLimit63(t *testing.T) {
	s := openGroupTestStore(t)
	if err := s.EnsureDefaultBookGroups(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 63; i++ {
		if _, err := s.AddCustomBookGroup("g", -1, true); err != nil {
			t.Fatalf("add %d: %v", i+1, err)
		}
	}
	if _, err := s.AddCustomBookGroup("overflow", -1, true); err == nil || !strings.Contains(err.Error(), "63") {
		t.Fatalf("64th group error = %v", err)
	}
}

func TestBookGroupsSaveReorderUpdateBitsAndBookOrder(t *testing.T) {
	s := openGroupTestStore(t)
	if err := s.EnsureDefaultBookGroups(); err != nil {
		t.Fatal(err)
	}
	g := &model.BookGroup{
		GroupID: 5, GroupName: "五号", Cover: "http://c", Order: 10,
		EnableRefresh: true, Show: false, BookSort: model.BookshelfSortManual,
		Extra: `{"future":true}`,
	}
	if err := s.SaveBookGroup(g); err != nil {
		t.Fatal(err)
	}
	g.GroupName = "改五号"
	g.Order = 2
	if err := s.SaveBookGroup(g); err != nil {
		t.Fatal(err)
	}
	groups, _ := s.BookGroups()
	got := findGroup(t, groups, 5)
	if got.GroupName != "改五号" || got.Order != 2 || got.Cover != "http://c" || got.Show || got.BookSort != model.BookshelfSortManual || got.Extra != `{"future":true}` {
		t.Fatalf("saved group = %+v", got)
	}

	ids := make([]int64, len(groups))
	for i, x := range groups {
		ids[i] = x.GroupID
	}
	// Reverse first and last.
	ids[0], ids[len(ids)-1] = ids[len(ids)-1], ids[0]
	if err := s.ReorderBookGroups(ids); err != nil {
		t.Fatal(err)
	}
	reordered, _ := s.BookGroups()
	if reordered[0].GroupID != ids[0] {
		t.Fatalf("first group = %d, want %d", reordered[0].GroupID, ids[0])
	}
	if reordered[0].Order != 1 || reordered[len(reordered)-1].Order != len(ids) {
		t.Fatalf("reordered orders = %d..%d", reordered[0].Order, reordered[len(reordered)-1].Order)
	}

	// SaveBook assigns decreasing order to new books and preserves edits.
	bookA := &model.Book{URL: "http://a", Name: "甲", Author: "作者", Type: model.BookText}
	if err := s.SaveBook(bookA); err != nil {
		t.Fatal(err)
	}
	if bookA.Order != -1 {
		t.Fatalf("first book order = %d, want -1", bookA.Order)
	}
	bookB := &model.Book{URL: "http://b", Name: "乙", Author: "作者", Type: model.BookText}
	if err := s.SaveBook(bookB); err != nil {
		t.Fatal(err)
	}
	if bookB.Order != -2 {
		t.Fatalf("second book order = %d, want -2", bookB.Order)
	}
	bookA.Name = "甲改"
	if err := s.SaveBook(bookA); err != nil {
		t.Fatal(err)
	}
	storedA, _ := s.Book(bookA.URL)
	if storedA.Order != -1 {
		t.Fatalf("existing book order changed to %d, want -1", storedA.Order)
	}
	minOrder, err := s.MinBookOrder()
	if err != nil || minOrder != -2 {
		t.Fatalf("MinBookOrder = %d, %v; want -2", minOrder, err)
	}

	if err := s.ReorderBooks([]string{"http://b", "http://a"}); err != nil {
		t.Fatal(err)
	}
	storedA, _ = s.Book("http://a")
	storedB, _ := s.Book("http://b")
	if storedB.Order != 1 || storedA.Order != 2 {
		t.Fatalf("reordered book orders = a:%d b:%d, want a:2 b:1", storedA.Order, storedB.Order)
	}
	if err := s.UpdateBookGroupBits("http://a", 9); err != nil {
		t.Fatal(err)
	}
	storedA, _ = s.Book("http://a")
	if storedA.Group != 9 {
		t.Fatalf("book group bits = %d, want 9", storedA.Group)
	}
}
