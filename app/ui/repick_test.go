package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/locales"
)

// Android's picker returns the same file under a new path each time. Importing
// it again must update the book on the shelf, not report a duplicate.
func TestImportPickedFileAgainUpdatesShelfBook(t *testing.T) {
	dir := t.TempDir()
	text := "第1章 起\n内容一\n第2章 承\n内容二\n"
	picks := 0
	app, db := newTestApp(t, filepath.Join(dir, "repick.db"), func(string, []string) ([]string, error) {
		picks++
		if picks == 2 {
			text += "第3章 转\n内容三\n"
		}
		p := filepath.Join(t.TempDir(), "小院.txt")
		return []string{p}, os.WriteFile(p, []byte(text), 0o600)
	})
	app.cfg.UserDataDir = filepath.Join(dir, "data")
	tt := myui.NewTester(app.View, 390, 800)
	t.Cleanup(tt.Close)

	click(t, tt, "导入本地")
	waitUntil(t, tt, 5*time.Second, "first import", func() bool { return tt.HasText(locales.ShelfImportedCount(1)) })
	books, _ := db.Books()
	if len(books) != 1 {
		t.Fatalf("books = %d", len(books))
	}
	if err := db.SaveProgress(books[0].URL, 1, 3, "第2章 承"); err != nil {
		t.Fatal(err)
	}

	click(t, tt, "导入本地")
	waitUntil(t, tt, 5*time.Second, "second import", func() bool {
		list, _ := db.Books()
		return len(list) == 1 && list[0].TotalChapterNum == 3 && !app.shelfBusy.Peek()
	})
	got, _ := db.Books()
	if got[0].DurChapterIndex != 1 || got[0].DurChapterPos != 3 {
		t.Fatalf("progress lost: %d/%d", got[0].DurChapterIndex, got[0].DurChapterPos)
	}
	if tt.HasText(locales.ErrDuplicateBook()) || app.shelfStatus.Peek() != locales.ShelfImportedCount(1) {
		t.Fatalf("status after second import = %q", app.shelfStatus.Peek())
	}
}
