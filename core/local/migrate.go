package local

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// legacyFile matches the name of a file that early versions copied straight
// into the books directory: a path hash, "-" and the original name.
var legacyFile = regexp.MustCompile(`^([0-9a-f]{12})-(.+)$`)

// MigrateLegacyBooks moves books from books/<hash>-<name> to today's
// books/<hash>/<name>, so importing the same file again still finds them, and
// takes the hash out of names that were made from the file name. A name that
// came from the book itself or from the user stays. A book whose clean name or
// address is already taken by another one is left as it was.
func MigrateLegacyBooks(db *store.Store, userDataDir string) error {
	if strings.TrimSpace(userDataDir) == "" {
		return nil
	}
	root, err := filepath.Abs(userDataDir)
	if err != nil {
		return err
	}
	booksDir := filepath.Join(root, "books")
	books, err := db.Books()
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range books {
		if b.Origin != model.LocalOrigin || filepath.Dir(b.URL) != booksDir {
			continue
		}
		m := legacyFile.FindStringSubmatch(filepath.Base(b.URL))
		if m == nil {
			continue
		}
		if err := migrateLegacyBook(db, b, filepath.Join(booksDir, m[1], m[2])); err != nil && !errors.Is(err, store.ErrDuplicateBook) {
			errs = append(errs, fmt.Errorf("%s：%w", b.Name, err))
		}
	}
	return errors.Join(errs...)
}

func migrateLegacyBook(db *store.Store, b *model.Book, to string) error {
	name := b.Name
	if name == cleanBookName(b.URL) {
		name = cleanBookName(to)
	}
	if other, err := db.Book(to); err != nil {
		return err
	} else if other != nil {
		return store.ErrDuplicateBook // its file must not be overwritten
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	// A missing file was moved by a run that stopped before it saved the new
	// address, or is lost; importing it again then restores it at that address.
	err := os.Rename(b.URL, to)
	moved := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := db.MoveLocalBook(b.URL, to, name, filepath.Base(to)); err != nil {
		if moved {
			err = errors.Join(err, os.Rename(to, b.URL))
		}
		_ = os.Remove(filepath.Dir(to)) // does nothing unless it is empty
		return err
	}
	return nil
}
