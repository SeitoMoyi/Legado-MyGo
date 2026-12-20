package store

import (
	"database/sql"
	"errors"

	"legado-mygo/core/model"
)

// CacheToken identifies the book that offline text was fetched for. Deleting or
// switching the book or clearing its cache makes a token obsolete; refreshing
// its chapter list does not.
type CacheToken struct {
	BookURL  string
	Origin   string
	Revision int64
}

// CacheBookStats is the cached and non-volume chapter count of one book.
type CacheBookStats struct {
	Total  int
	Cached int
}

var errStaleCacheWrite = errors.New("stale cache write")

func bumpCacheVersion(tx *sql.Tx, bookURL string) error {
	_, err := tx.Exec(`INSERT INTO cache_versions (book_url, version) VALUES (?, 1)
		ON CONFLICT(book_url) DO UPDATE SET version = version + 1`, bookURL)
	return err
}

// CacheToken returns the current guarded-write token of a book.
func (s *Store) CacheToken(bookURL string) (CacheToken, bool, error) {
	t := CacheToken{BookURL: bookURL}
	err := s.db.QueryRow(`SELECT b.origin, COALESCE(v.version, 0)
		FROM books b LEFT JOIN cache_versions v ON v.book_url = b.url
		WHERE b.url = ?`, bookURL).Scan(&t.Origin, &t.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return CacheToken{}, false, nil
	}
	return t, err == nil, err
}

// HasChapter tells whether the chapter is still in its book's chapter list.
func (s *Store) HasChapter(c *model.Chapter) (bool, error) {
	var ok bool
	err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM chapters WHERE book_url = ? AND url = ?)", c.BookURL, c.URL).Scan(&ok)
	return ok, err
}

// SaveCachedContent writes chapter text only if the book still has the same
// source, revision, and chapter. It returns false when the write was obsolete.
func (s *Store) SaveCachedContent(token CacheToken, c *model.Chapter, text string) (bool, error) {
	if c == nil || c.BookURL != token.BookURL || c.URL == "" {
		return false, nil
	}
	err := s.tx(func(tx *sql.Tx) error {
		var origin string
		var revision int64
		err := tx.QueryRow(`SELECT b.origin, COALESCE(v.version, 0)
			FROM books b LEFT JOIN cache_versions v ON v.book_url = b.url
			WHERE b.url = ?`, token.BookURL).Scan(&origin, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			return errStaleCacheWrite
		}
		if err != nil {
			return err
		}
		if origin != token.Origin || revision != token.Revision {
			return errStaleCacheWrite
		}
		var one int
		err = tx.QueryRow("SELECT 1 FROM chapters WHERE book_url = ? AND url = ?", c.BookURL, c.URL).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return errStaleCacheWrite
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO chapter_contents (book_url, url, content, time) VALUES (?, ?, ?, ?)
			ON CONFLICT(book_url, url) DO UPDATE SET content = excluded.content, time = excluded.time`,
			c.BookURL, c.URL, text, now())
		return err
	})
	if errors.Is(err, errStaleCacheWrite) {
		return false, nil
	}
	return err == nil, err
}

// SavePreparedTOC persists a book and chapter list discovered for an empty
// shelf book. It returns false if the book changed while the TOC was loading.
func (s *Store) SavePreparedTOC(token CacheToken, b *model.Book, chapters []*model.Chapter) (bool, error) {
	if b == nil || b.URL != token.BookURL || len(chapters) == 0 {
		return false, nil
	}
	err := s.tx(func(tx *sql.Tx) error {
		var origin string
		var revision int64
		err := tx.QueryRow(`SELECT b.origin, COALESCE(v.version, 0)
			FROM books b LEFT JOIN cache_versions v ON v.book_url = b.url
			WHERE b.url = ?`, token.BookURL).Scan(&origin, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			return errStaleCacheWrite
		}
		if err != nil {
			return err
		}
		if origin != token.Origin || revision != token.Revision {
			return errStaleCacheWrite
		}
		if err := saveBook(tx, b); err != nil {
			return err
		}
		return replaceChapters(tx, b.URL, chapters)
	})
	if errors.Is(err, errStaleCacheWrite) {
		return false, nil
	}
	return err == nil, err
}

// ClearContents drops all saved text of a book and invalidates writes that
// started before the clear.
func (s *Store) ClearContents(bookURL string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM chapter_contents WHERE book_url = ?", bookURL); err != nil {
			return err
		}
		return bumpCacheVersion(tx, bookURL)
	})
}

// ClearAllContents drops every cached chapter without touching books, reading
// progress, sources, logins, or cookies.
func (s *Store) ClearAllContents() error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM chapter_contents"); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO cache_versions (book_url, version)
			SELECT url, 1 FROM books WHERE true
			ON CONFLICT(book_url) DO UPDATE SET version = cache_versions.version + 1`)
		return err
	})
}

// AllCacheStats counts cached chapters for every shelf book in one query.
func (s *Store) AllCacheStats() (map[string]CacheBookStats, error) {
	out := map[string]CacheBookStats{}
	rows, err := s.db.Query(`SELECT b.url,
		CASE WHEN COUNT(c.url) = 0 THEN b.total_chapter_num ELSE COUNT(c.url) END AS total,
		COUNT(cc.url) AS cached
		FROM books b
		LEFT JOIN chapters c ON c.book_url = b.url AND c.is_volume = 0
		LEFT JOIN chapter_contents cc ON cc.book_url = c.book_url AND cc.url = c.url
		GROUP BY b.url`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var url string
		var st CacheBookStats
		if err := rows.Scan(&url, &st.Total, &st.Cached); err != nil {
			return nil, err
		}
		out[url] = st
	}
	return out, rows.Err()
}

// CachedChapterURLs lists the cached chapter addresses of one book in one
// query, for marking the table of contents.
func (s *Store) CachedChapterURLs(bookURL string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT cc.url FROM chapter_contents cc
		JOIN chapters c ON c.book_url = cc.book_url AND c.url = cc.url
		WHERE cc.book_url = ? AND c.is_volume = 0`, bookURL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, err
		}
		out[url] = true
	}
	return out, rows.Err()
}

// CacheSize returns the bytes of cached chapter text.
func (s *Store) CacheSize() (int64, error) {
	var n int64
	err := s.db.QueryRow("SELECT COALESCE(SUM(OCTET_LENGTH(content)), 0) FROM chapter_contents").Scan(&n)
	return n, err
}

// Compact asks SQLite to shrink the database after a large cache clear. It
// may block database users briefly and must run away from the UI goroutine.
func (s *Store) Compact() error {
	_, err := s.db.Exec("VACUUM")
	return err
}
