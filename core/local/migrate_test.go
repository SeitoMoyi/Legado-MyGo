package local

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"legado-mygo/core/store"
)

// importLegacy stores a book the way versions before books/<hash>/<name> did.
func importLegacy(t *testing.T, db *store.Store, picked, dataDir string) string {
	t.Helper()
	raw, err := os.ReadFile(picked)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(picked))
	old := filepath.Join(dataDir, "books", hex.EncodeToString(h[:6])+"-"+filepath.Base(picked))
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ImportToStore(db, old); err != nil {
		t.Fatal(err)
	}
	return old
}

func writeTXT(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("第一章 起\n"+body+"\n第二章 承\n"+body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMigrateLegacyBooks(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	dbPath := filepath.Join(dir, "m.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	picked := writeTXT(t, filepath.Join(dir, "in", "夜雨.txt"), "雨落江南，其一。")
	old := importLegacy(t, db, picked, data)
	if err := db.SaveProgress(old, 1, 2, "第二章 承"); err != nil {
		t.Fatal(err)
	}

	// The user gave this one another name.
	renamedOld := importLegacy(t, db, writeTXT(t, filepath.Join(dir, "in", "改名.txt"), "雨落江南，其二。"), data)
	renamed, _ := db.Book(renamedOld)
	renamed.Name = "0123456789ab-我的书"
	if err := db.SaveBook(renamed); err != nil {
		t.Fatal(err)
	}

	// This one was imported again after the upgrade, so its name is taken.
	twice := writeTXT(t, filepath.Join(dir, "in", "重复.txt"), "雨落江南，其三。")
	twiceOld := importLegacy(t, db, twice, data)
	if _, _, err := ImportToStorePersistent(db, twice, data); err != nil {
		t.Fatal(err)
	}

	// A file elsewhere whose own name looks like a hash is not ours to touch.
	outside := writeTXT(t, filepath.Join(dir, "in", "0123456789ab-原名.txt"), "雨落江南，其四。")
	if _, _, err := ImportToStore(db, outside); err != nil {
		t.Fatal(err)
	}

	// An earlier run moved this file and stopped before saving the address.
	halfOld := importLegacy(t, db, writeTXT(t, filepath.Join(dir, "in", "中断.txt"), "雨落江南，其五。"), data)
	hash, _, _ := strings.Cut(filepath.Base(halfOld), "-")
	halfNew := filepath.Join(data, "books", hash, "中断.txt")
	_ = os.MkdirAll(filepath.Dir(halfNew), 0o755)
	if err := os.Rename(halfOld, halfNew); err != nil {
		t.Fatal(err)
	}

	for run := range 2 { // the second run finds nothing to do
		if err := MigrateLegacyBooks(db, data); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}

	if b, _ := db.Book(old); b != nil {
		t.Fatalf("old address is still on the shelf: %+v", b)
	}
	b, _, err := ImportToStorePersistent(db, picked, data) // finds the same book
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "夜雨" || b.OriginName != "夜雨.txt" || b.DurChapterIndex != 1 || b.DurChapterPos != 2 {
		t.Errorf("migrated book = name %q origin %q at %d/%d", b.Name, b.OriginName, b.DurChapterIndex, b.DurChapterPos)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("old file is still there: %v", err)
	}

	byName := func(name string) string {
		t.Helper()
		b, err := db.BookByName(name, "本地书籍")
		if err != nil || b == nil {
			t.Fatalf("no book named %q: %v", name, err)
		}
		chs, err := db.Chapters(b.URL)
		if err != nil || len(chs) != 2 {
			t.Fatalf("%s: %d chapters, %v", name, len(chs), err)
		}
		if body, err := Content(b, chs[1]); err != nil || !strings.Contains(body, "雨落江南") {
			t.Fatalf("%s: text %q, %v", name, body, err)
		}
		return b.URL
	}
	byName("夜雨")
	if u := byName("0123456789ab-我的书"); u == renamedOld {
		t.Error("renamed book's file was not moved")
	}
	if u := byName("中断"); u != halfNew {
		t.Errorf("interrupted move ended at %s", u)
	}
	byName("重复")
	if u := byName(cleanBookName(twiceOld)); u != twiceOld {
		t.Errorf("duplicate was moved to %s", u)
	}
	if u := byName("0123456789ab-原名"); u != outside {
		t.Errorf("outside file was moved to %s", u)
	}
}
