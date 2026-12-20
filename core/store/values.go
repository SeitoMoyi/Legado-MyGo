package store

import (
	"database/sql"
	"errors"
)

// CacheGet reads a value that scripts or the engine saved and that has not run
// out.
func (s *Store) CacheGet(key string) (string, bool) {
	var v []byte
	var deadline int64
	if err := s.db.QueryRow("SELECT value, deadline FROM cache WHERE key = ?", key).Scan(&v, &deadline); err != nil {
		return "", false
	}
	if deadline != 0 && deadline <= now() {
		return "", false
	}
	return string(v), true
}

// CachePut saves a value; seconds is how long it lasts, 0 for ever.
func (s *Store) CachePut(key, value string, seconds int) error {
	var deadline int64
	if seconds != 0 {
		deadline = now() + int64(seconds)*1000
	}
	_, err := s.db.Exec("INSERT INTO cache (key, value, deadline) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value, deadline = excluded.deadline",
		key, []byte(value), deadline)
	return err
}

func (s *Store) CacheDelete(key string) error {
	_, err := s.db.Exec("DELETE FROM cache WHERE key = ?", key)
	return err
}

// CleanCache drops values that have run out.
func (s *Store) CleanCache() error {
	_, err := s.db.Exec("DELETE FROM cache WHERE deadline <> 0 AND deadline <= ?", now())
	return err
}

// Cookie reads the lasting cookies of a domain.
func (s *Store) Cookie(domain string) string {
	var v string
	_ = s.db.QueryRow("SELECT cookie FROM cookies WHERE domain = ?", domain).Scan(&v)
	return v
}

func (s *Store) SetCookie(domain, cookie string) error {
	_, err := s.db.Exec("INSERT INTO cookies (domain, cookie) VALUES (?, ?) ON CONFLICT(domain) DO UPDATE SET cookie = excluded.cookie", domain, cookie)
	return err
}

func (s *Store) DeleteCookie(domain string) error {
	_, err := s.db.Exec("DELETE FROM cookies WHERE domain = ?", domain)
	return err
}

// Setting reads a setting; ok is false when it was never set.
func (s *Store) Setting(key string) (value string, ok bool, err error) {
	err = s.db.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec("INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// AddKeyword counts a search.
func (s *Store) AddKeyword(word string) error {
	_, err := s.db.Exec("INSERT INTO search_keywords (word, uses, last_use) VALUES (?, 1, ?) ON CONFLICT(word) DO UPDATE SET uses = uses + 1, last_use = excluded.last_use", word, now())
	return err
}

// Keywords lists past searches, the last one first.
func (s *Store) Keywords() ([]string, error) {
	return query(s.db, "SELECT word FROM search_keywords ORDER BY last_use DESC, rowid DESC", func(r *sql.Rows) (w string, err error) {
		err = r.Scan(&w)
		return
	})
}

func (s *Store) DeleteKeyword(word string) error {
	_, err := s.db.Exec("DELETE FROM search_keywords WHERE word = ?", word)
	return err
}

func (s *Store) ClearKeywords() error {
	_, err := s.db.Exec("DELETE FROM search_keywords")
	return err
}
