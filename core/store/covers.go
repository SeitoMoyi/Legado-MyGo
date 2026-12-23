package store

// SetBookCustomCover changes only the custom cover of one shelf book, leaving
// reading progress and refresh fields alone. It reports whether a row matched.
func (s *Store) SetBookCustomCover(bookURL, custom string) (bool, error) {
	res, err := s.db.Exec("UPDATE books SET custom_cover_url = ? WHERE url = ?", custom, bookURL)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CustomCoverInUse reports whether a shelf book still points at a cover.
func (s *Store) CustomCoverInUse(path string) (bool, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(1) FROM books WHERE custom_cover_url = ?", path).Scan(&n)
	return n > 0, err
}
