package store

import (
	"database/sql"

	"legado-mygo/core/model"
)

// SaveEditedContent stores an edited chapter body (or freshly restored text) and
// advances the cache version so older in-flight cache writes cannot overwrite it.
func (s *Store) SaveEditedContent(c *model.Chapter, text string) error {
	return s.tx(func(tx *sql.Tx) error {
		if err := saveChapterContent(tx, c.BookURL, c.URL, text); err != nil {
			return err
		}
		return bumpCacheVersion(tx, c.BookURL)
	})
}

// DeleteContent removes one stored chapter body, revealing a local book's file
// text again. It reports whether a row was removed.
func (s *Store) DeleteContent(c *model.Chapter) (bool, error) {
	removed := false
	err := s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("DELETE FROM chapter_contents WHERE book_url = ? AND url = ?", c.BookURL, c.URL)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			removed = true
		}
		if !removed {
			return nil
		}
		return bumpCacheVersion(tx, c.BookURL)
	})
	return removed, err
}
