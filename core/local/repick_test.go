package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// pick writes a file the way Android's picker does: a new folder every time.
func pick(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func countFiles(t *testing.T, root string) (n int) {
	t.Helper()
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

const (
	twoChapters   = "第1章 起\n内容一\n第2章 承\n内容二\n"
	threeChapters = twoChapters + "第3章 转\n内容三\n"
)

func openRepickStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, filepath.Join(t.TempDir(), "data")
}

func setReading(t *testing.T, db *store.Store, b *model.Book) {
	t.Helper()
	b.Group = 4
	b.DurChapterIndex, b.DurChapterPos, b.DurChapterTitle = 1, 2, "第2章 承"
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
}

func checkKept(t *testing.T, db *store.Store, chapters int) *model.Book {
	t.Helper()
	books, err := db.Books()
	if err != nil || len(books) != 1 {
		t.Fatalf("books = %d, err = %v, want 1", len(books), err)
	}
	b := books[0]
	if b.Group != 4 || b.DurChapterIndex != 1 || b.DurChapterPos != 2 {
		t.Fatalf("lost reading state: group=%d index=%d pos=%d", b.Group, b.DurChapterIndex, b.DurChapterPos)
	}
	chs, err := db.Chapters(b.URL)
	if err != nil || len(chs) != chapters || b.TotalChapterNum != chapters {
		t.Fatalf("chapters = %d, total = %d, err = %v, want %d", len(chs), b.TotalChapterNum, err, chapters)
	}
	if text, err := Content(b, chs[len(chs)-1]); err != nil || text == "" {
		t.Fatalf("last chapter unreadable: %q, %v", text, err)
	}
	return b
}

func TestRepickedFileUpdatesTheBook(t *testing.T) {
	db, data := openRepickStore(t)
	b, _, err := ImportToStorePersistent(db, pick(t, "小院.txt", twoChapters), data)
	if err != nil {
		t.Fatal(err)
	}
	setReading(t, db, b)
	if _, _, err := ImportToStorePersistent(db, pick(t, "小院.txt", threeChapters), data); err != nil {
		t.Fatalf("picking the file again: %v", err)
	}
	if got := checkKept(t, db, 3); got.URL != b.URL {
		t.Fatalf("book moved from %q to %q", b.URL, got.URL)
	}
	if n := countFiles(t, data); n != 1 {
		t.Fatalf("stored files = %d, want 1", n)
	}
}

func TestRepickedEPUBUpdatesTheBook(t *testing.T) {
	db, data := openRepickStore(t)
	src := filepath.Join(t.TempDir(), "a.epub")
	writeTestEPUB(t, src, true)
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	b, chs, err := ImportToStorePersistent(db, pick(t, "a.epub", string(raw)), data)
	if err != nil {
		t.Fatal(err)
	}
	setReading(t, db, b)
	if _, _, err := ImportToStorePersistent(db, pick(t, "a.epub", string(raw)), data); err != nil {
		t.Fatalf("picking the file again: %v", err)
	}
	checkKept(t, db, len(chs))
}

// A backup restored on a new install lists books whose files are not there.
func TestPickedFileJoinsRestoredBook(t *testing.T) {
	db, data := openRepickStore(t)
	b, _, err := ParseTXT(pick(t, "小院.txt", twoChapters))
	if err != nil {
		t.Fatal(err)
	}
	b.URL = "/old/install/books/abc/小院.txt"
	setReading(t, db, b)
	if _, _, err := ImportToStorePersistent(db, pick(t, "小院.txt", threeChapters), data); err != nil {
		t.Fatal(err)
	}
	if got := checkKept(t, db, 3); got.URL == b.URL {
		t.Fatal("book still points at the missing file")
	}
}

func TestRefusedImportKeepsBooksAndLeavesNoFile(t *testing.T) {
	db, data := openRepickStore(t)
	online := newTXTBook("https://a.test/book/1")
	online.Origin, online.Type = "https://a.test", model.BookText
	if err := db.SaveBook(online); err != nil {
		t.Fatal(err)
	}
	// newTXTBook names the book after its address.
	if _, _, err := ImportToStorePersistent(db, pick(t, online.Name+".txt", twoChapters), data); !errors.Is(err, store.ErrDuplicateBook) {
		t.Fatalf("online book of the same title: err = %v, want ErrDuplicateBook", err)
	}
	if n := countFiles(t, data); n != 0 {
		t.Fatalf("refused import left %d files", n)
	}

	b, _, err := ImportToStorePersistent(db, pick(t, "小院.txt", twoChapters), data)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ImportToStorePersistent(db, pick(t, "小院.txt", ""), data); err == nil {
		t.Fatal("empty file was imported")
	}
	if raw, err := os.ReadFile(b.URL); err != nil || string(raw) != twoChapters {
		t.Fatalf("good copy was replaced by the empty file: %v", err)
	}
}
