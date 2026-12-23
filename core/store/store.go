// Package store keeps sources, books, chapters and caches in one SQLite file.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store is safe for use by several goroutines.
type Store struct{ db *sql.DB }

// Open opens the file, or a private database in memory for ":memory:", and
// brings its tables up to date.
func Open(path string) (*Store, error) {
	q := url.Values{"_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "synchronous(normal)"}, "_txlock": {"immediate"}}
	dsn := ":memory:?" + q.Encode()
	if path != ":memory:" {
		q.Add("_pragma", "journal_mode(wal)")
		dsn = (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}).String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite writes one at a time anyway, and a database in
	// memory belongs to its connection.
	db.SetMaxOpenConns(1)
	s := &Store{db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("打开数据库 %s：%w", path, err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Version is the number of migrations that have run.
func (s *Store) Version() (n int, err error) {
	err = s.db.QueryRow("PRAGMA user_version").Scan(&n)
	return
}

func (s *Store) migrate() error {
	have, err := s.Version()
	if err != nil {
		return err
	}
	if have > len(migrations) {
		return fmt.Errorf("数据库版本 %d 比程序支持的 %d 新，请升级程序", have, len(migrations))
	}
	for i := have; i < len(migrations); i++ {
		err := s.tx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(migrations[i]); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("升级到版本 %d：%w", i+1, err)
		}
	}
	// File sources (type 3) are supported now; clear the stale flag left by
	// earlier versions without changing the schema.
	if _, err := s.db.Exec("UPDATE book_sources SET unsupported = '' WHERE type = 3 AND unsupported = '下载类书源不支持'"); err != nil {
		return err
	}
	return nil
}

func (s *Store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// column pairs a column with a pointer to the Go field that holds it.
type column struct {
	name string
	ptr  any
}

func names(cols []column, prefix string) string {
	l := make([]string, len(cols))
	for i, c := range cols {
		l[i] = prefix + c.name
	}
	return strings.Join(l, ", ")
}

func pointers(cols []column) []any {
	l := make([]any, len(cols))
	for i, c := range cols {
		l[i] = c.ptr
	}
	return l
}

// values reads through the pointers, for use as statement arguments.
func values(cols []column) []any {
	l := make([]any, len(cols))
	for i, c := range cols {
		switch p := c.ptr.(type) {
		case *string:
			l[i] = *p
		case *int:
			l[i] = *p
		case *int64:
			l[i] = *p
		case *bool:
			l[i] = *p
		}
	}
	return l
}

// upsert writes a row; the columns in key decide whether it is already there.
func upsert(table, key string, cols []column) string {
	var set []string
	for _, c := range cols {
		set = append(set, c.name+" = excluded."+c.name)
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT(%s) DO UPDATE SET %s", table, names(cols, ""),
		strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", "), key, strings.Join(set, ", "))
}

func query[T any](db interface {
	Query(string, ...any) (*sql.Rows, error)
}, sqlText string, scan func(*sql.Rows) (T, error), args ...any) (out []T, err error) {
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func first[T any](l []*T, err error) (*T, error) {
	if len(l) == 0 {
		return nil, err
	}
	return l[0], err
}

func now() int64 { return time.Now().UnixMilli() }
