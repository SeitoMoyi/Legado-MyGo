package store

import (
	"database/sql"
	"errors"
)

// SameTitleDisabled reports whether duplicate-title removal is turned off for a chapter.
func (s *Store) SameTitleDisabled(bookURL, chapterURL string) (bool, error) {
	var one int
	err := s.db.QueryRow("SELECT 1 FROM chapter_same_title_disabled WHERE book_url = ? AND chapter_url = ?",
		bookURL, chapterURL).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// SetSameTitleDisabled turns duplicate-title removal off or on for a chapter.
func (s *Store) SetSameTitleDisabled(bookURL, chapterURL string, disabled bool) error {
	if !disabled {
		_, err := s.db.Exec("DELETE FROM chapter_same_title_disabled WHERE book_url = ? AND chapter_url = ?",
			bookURL, chapterURL)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO chapter_same_title_disabled (book_url, chapter_url) VALUES (?, ?)
		ON CONFLICT(book_url, chapter_url) DO NOTHING`, bookURL, chapterURL)
	return err
}
