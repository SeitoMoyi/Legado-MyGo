package store

import (
	"database/sql"
	"sort"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

type bookmarkRow struct{ extra string }

func bookmarkColumns(b *model.Bookmark, r *bookmarkRow) []column {
	return []column{
		{"time", &b.Time}, {"book_name", &b.BookName}, {"book_author", &b.BookAuthor},
		{"chapter_index", &b.ChapterIndex}, {"chapter_pos", &b.ChapterPos},
		{"chapter_name", &b.ChapterName}, {"book_text", &b.BookText},
		{"content", &b.Content}, {"extra", &r.extra},
	}
}

func scanBookmark(rows *sql.Rows) (*model.Bookmark, error) {
	b, r := &model.Bookmark{}, &bookmarkRow{}
	if err := rows.Scan(pointers(bookmarkColumns(b, r))...); err != nil {
		return nil, err
	}
	if r.extra != "" {
		v, err := jre.ParseJSON(r.extra)
		if err != nil {
			return nil, err
		}
		b.Extra, _ = v.(*jre.Object)
	}
	return b, nil
}

func bookmarkArgs(b *model.Bookmark) []column {
	r := &bookmarkRow{}
	if b.Extra != nil {
		r.extra = jre.JSON(b.Extra)
	}
	return bookmarkColumns(b, r)
}

func (s *Store) bookmarks(where string, args ...any) ([]*model.Bookmark, error) {
	cols := names(bookmarkColumns(&model.Bookmark{}, &bookmarkRow{}), "")
	list, err := query(s.db, "SELECT "+cols+" FROM bookmarks "+where, scanBookmark, args...)
	if err != nil {
		return nil, err
	}
	// Android orders bookmarks with localized collation for names and authors.
	c := collate.New(language.SimplifiedChinese)
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if d := c.CompareString(a.BookName, b.BookName); d != 0 {
			return d < 0
		}
		if d := c.CompareString(a.BookAuthor, b.BookAuthor); d != 0 {
			return d < 0
		}
		if a.ChapterIndex != b.ChapterIndex {
			return a.ChapterIndex < b.ChapterIndex
		}
		if a.ChapterPos != b.ChapterPos {
			return a.ChapterPos < b.ChapterPos
		}
		return a.Time < b.Time
	})
	return list, nil
}

// Bookmarks lists every bookmark across books.
func (s *Store) Bookmarks() ([]*model.Bookmark, error) {
	return s.bookmarks("")
}

// BookmarksFor lists a book's bookmarks in chapter order.
func (s *Store) BookmarksFor(name, author string) ([]*model.Bookmark, error) {
	return s.bookmarks("WHERE book_name = ? AND book_author = ?", name, author)
}

// SearchBookmarks searches one book's bookmarks by chapter name, quoted text
// or note.
func (s *Store) SearchBookmarks(name, author, key string) ([]*model.Bookmark, error) {
	if key == "" {
		return s.BookmarksFor(name, author)
	}
	like := "%" + key + "%"
	return s.bookmarks(`WHERE book_name = ? AND book_author = ?
		AND (chapter_name LIKE ? OR book_text LIKE ? OR content LIKE ?)`,
		name, author, like, like, like)
}

// SearchAllBookmarks searches every bookmark by book, chapter or text.
func (s *Store) SearchAllBookmarks(key string) ([]*model.Bookmark, error) {
	if key == "" {
		return s.Bookmarks()
	}
	like := "%" + key + "%"
	return s.bookmarks(`WHERE book_name LIKE ? OR book_author LIKE ?
		OR chapter_name LIKE ? OR book_text LIKE ? OR content LIKE ?`,
		like, like, like, like, like)
}

// SaveBookmark adds a bookmark or replaces the one with the same time.
func (s *Store) SaveBookmark(b *model.Bookmark) error {
	cols := bookmarkArgs(b)
	_, err := s.db.Exec(upsert("bookmarks", "time", cols), values(cols)...)
	return err
}

// DeleteBookmark removes the bookmark with that time.
func (s *Store) DeleteBookmark(t int64) error {
	_, err := s.db.Exec("DELETE FROM bookmarks WHERE time = ?", t)
	return err
}

// RenameBookmarks moves a book's bookmarks to a new name and author, for a
// book that was renamed or switched to another source.
func RenameBookmarks(tx *sql.Tx, oldName, oldAuthor, newName, newAuthor string) error {
	if oldName == newName && oldAuthor == newAuthor {
		return nil
	}
	_, err := tx.Exec(`UPDATE bookmarks SET book_name = ?, book_author = ?
		WHERE book_name = ? AND book_author = ?`, newName, newAuthor, oldName, oldAuthor)
	return err
}
