package store

import (
	"database/sql"
	"errors"

	"legado-mygo/core/model"
)

// SearchKeyword is one row of search_keywords for backup/restore.
type SearchKeyword struct {
	Word        string `json:"word"`
	Usage       int    `json:"usage"`
	LastUseTime int64  `json:"lastUseTime"`
}

// ReadRecordRow is one device's row of read_records for backup/restore.
type ReadRecordRow struct {
	DeviceID string `json:"deviceId"`
	BookName string `json:"bookName"`
	ReadTime int64  `json:"readTime"`
	LastRead int64  `json:"lastRead"`
}

// BookGroup is one row of book_groups for backup/restore.
type BookGroup struct {
	GroupID       int64  `json:"groupId"`
	GroupName     string `json:"groupName"`
	Cover         string `json:"cover,omitempty"`
	Order         int    `json:"order"`
	EnableRefresh bool   `json:"enableRefresh"`
	Show          bool   `json:"show"`
	BookSort      int    `json:"bookSort"`
	Extra         string `json:"-"`
}

// Settings returns all persisted key/value settings.
func (s *Store) Settings() (map[string]string, error) {
	rows, err := s.db.Query("SELECT key, value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// DeleteSetting removes a setting key if present.
func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec("DELETE FROM settings WHERE key = ?", key)
	return err
}

// SearchKeywords lists every search history row for backup.
func (s *Store) SearchKeywords() ([]SearchKeyword, error) {
	return query(s.db, "SELECT word, uses, last_use FROM search_keywords ORDER BY last_use DESC, rowid DESC",
		func(r *sql.Rows) (SearchKeyword, error) {
			var kw SearchKeyword
			err := r.Scan(&kw.Word, &kw.Usage, &kw.LastUseTime)
			return kw, err
		})
}

// ReadRecordRows lists every per-device read record for backup.
func (s *Store) ReadRecordRows() ([]ReadRecordRow, error) {
	return query(s.db, "SELECT device_id, book_name, read_time, last_read FROM read_records ORDER BY device_id, book_name",
		func(r *sql.Rows) (ReadRecordRow, error) {
			var row ReadRecordRow
			err := r.Scan(&row.DeviceID, &row.BookName, &row.ReadTime, &row.LastRead)
			return row, err
		})
}

// BookGroups lists every book group for backup.
func (s *Store) BookGroups() ([]BookGroup, error) {
	return query(s.db, "SELECT id, name, cover, sort, enable_refresh, show, book_sort, extra FROM book_groups ORDER BY sort, id",
		func(r *sql.Rows) (BookGroup, error) {
			var g BookGroup
			err := r.Scan(&g.GroupID, &g.GroupName, &g.Cover, &g.Order, &g.EnableRefresh, &g.Show, &g.BookSort, &g.Extra)
			return g, err
		})
}

// Passthrough returns a single raw backup file saved for lossless round-trip.
func (s *Store) Passthrough(name string) ([]byte, bool, error) {
	var data []byte
	err := s.db.QueryRow("SELECT data FROM backup_passthrough WHERE name = ?", name).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// Passthroughs returns all raw backup files stored for lossless round-trip.
func (s *Store) Passthroughs() (map[string][]byte, error) {
	rows, err := s.db.Query("SELECT name, data FROM backup_passthrough ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]byte)
	for rows.Next() {
		var name string
		var data []byte
		if err := rows.Scan(&name, &data); err != nil {
			return nil, err
		}
		out[name] = data
	}
	return out, rows.Err()
}

// SaveProgressWithSync stores reading progress and the remote sync timestamp.
func (s *Store) SaveProgressWithSync(url string, index, pos int, title string, syncTime int64) error {
	_, err := s.db.Exec("UPDATE books SET dur_chapter_index = ?, dur_chapter_pos = ?, dur_chapter_title = ?, dur_chapter_time = ?, sync_time = ? WHERE url = ?",
		index, pos, title, now(), syncTime, url)
	return err
}

// SetBookSyncTime updates only the remote progress sync timestamp of a book.
func (s *Store) SetBookSyncTime(url string, syncTime int64) error {
	_, err := s.db.Exec("UPDATE books SET sync_time = ? WHERE url = ?", syncTime, url)
	return err
}

// BackupTx exposes store operations bound to a single SQLite IMMEDIATE
// transaction so restore commits atomically without violating max-open-conns=1.
type BackupTx struct {
	tx *sql.Tx
}

// ApplyBackup runs f inside one SQLite IMMEDIATE transaction.
func (s *Store) ApplyBackup(f func(*BackupTx) error) error {
	return s.tx(func(tx *sql.Tx) error {
		return f(&BackupTx{tx: tx})
	})
}

// Setting reads a setting inside the restore transaction.
func (b *BackupTx) Setting(key string) (string, bool, error) {
	var v string
	err := b.tx.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetSetting writes a setting inside the restore transaction.
func (b *BackupTx) SetSetting(key, value string) error {
	_, err := b.tx.Exec("INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// Passthrough reads a raw passthrough entry inside the restore transaction.
func (b *BackupTx) Passthrough(name string) ([]byte, bool, error) {
	var data []byte
	err := b.tx.QueryRow("SELECT data FROM backup_passthrough WHERE name = ?", name).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// SetPassthrough saves a raw passthrough entry inside the restore transaction.
func (b *BackupTx) SetPassthrough(name string, data []byte) error {
	_, err := b.tx.Exec(`INSERT INTO backup_passthrough (name, data, time) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET data = excluded.data, time = excluded.time`, name, data, now())
	return err
}

// KeepOnly removes everything a backup can hold except the books and sources
// at the given addresses. Kept books keep their cached chapters, and kept
// sources their certificate permission.
func (b *BackupTx) KeepOnly(bookURLs, sourceURLs map[string]bool) error {
	for _, table := range []string{"replace_rules", "bookmarks", "read_records", "search_keywords", "dict_rules", "book_groups", "backup_passthrough"} {
		if _, err := b.tx.Exec("DELETE FROM " + table); err != nil {
			return err
		}
	}
	for _, t := range []struct {
		table string
		keep  map[string]bool
	}{{"books", bookURLs}, {"book_sources", sourceURLs}} {
		urls, err := query(b.tx, "SELECT url FROM "+t.table, func(r *sql.Rows) (string, error) {
			var u string
			err := r.Scan(&u)
			return u, err
		})
		if err != nil {
			return err
		}
		for _, u := range urls {
			if t.keep[u] {
				continue
			}
			if t.table == "books" {
				if err := bumpCacheVersion(b.tx, u); err != nil {
					return err
				}
			}
			if _, err := b.tx.Exec("DELETE FROM "+t.table+" WHERE url = ?", u); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteSetting removes a setting inside the restore transaction.
func (b *BackupTx) DeleteSetting(key string) error {
	_, err := b.tx.Exec("DELETE FROM settings WHERE key = ?", key)
	return err
}

// UpsertBook writes a book without cascade-deleting chapters for the same URL.
// If a different URL already owns the same (name, author), the old row is
// replaced to satisfy the unique index (bookmarks stay attached by name/author).
func (b *BackupTx) UpsertBook(book *model.Book) error {
	var conflictURL string
	err := b.tx.QueryRow("SELECT url FROM books WHERE name = ? AND author = ? AND url <> ?",
		book.Name, book.Author, book.URL).Scan(&conflictURL)
	if err == nil {
		if err := bumpCacheVersion(b.tx, conflictURL); err != nil {
			return err
		}
		if _, err := b.tx.Exec("DELETE FROM books WHERE url = ?", conflictURL); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var oldName, oldAuthor string
	err = b.tx.QueryRow("SELECT name, author FROM books WHERE url = ?", book.URL).Scan(&oldName, &oldAuthor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	cols := bookArgs(book)
	if _, err := b.tx.Exec(upsert("books", "url", cols), values(cols)...); err != nil {
		return err
	}
	if oldName != "" || oldAuthor != "" {
		return RenameBookmarks(b.tx, oldName, oldAuthor, book.Name, book.Author)
	}
	return nil
}

// UpsertSource writes a book source while preserving local allow_bad_cert.
func (b *BackupTx) UpsertSource(src *model.BookSource) error {
	cols := sourceArgs(src)
	q := upsert("book_sources", "url", cols)
	// Preserve an existing allow_bad_cert = 1 on restore.
	for i := 0; i < len(q); i++ {
		const target = "allow_bad_cert = excluded.allow_bad_cert"
		if i+len(target) <= len(q) && q[i:i+len(target)] == target {
			q = q[:i] + "allow_bad_cert = max(allow_bad_cert, excluded.allow_bad_cert)" + q[i+len(target):]
			break
		}
	}
	_, err := b.tx.Exec(q, values(cols)...)
	return err
}

// UpsertReplaceRule writes a replacement rule by primary key.
func (b *BackupTx) UpsertReplaceRule(r *model.ReplaceRule) error {
	return saveReplaceRules(b.tx, r)
}

// UpsertBookmark writes a bookmark by primary key.
func (b *BackupTx) UpsertBookmark(bm *model.Bookmark) error {
	cols := bookmarkArgs(bm)
	_, err := b.tx.Exec(upsert("bookmarks", "time", cols), values(cols)...)
	return err
}

// UpsertDictRule writes a dictionary rule by primary key.
func (b *BackupTx) UpsertDictRule(r *model.DictRule) error {
	return saveDictRules(b.tx, r)
}

// UpsertReadRecord merges a reading record. For the local device, read_time is
// only updated when the backup value is strictly larger.
func (b *BackupTx) UpsertReadRecord(r ReadRecordRow, localDeviceID string) error {
	if localDeviceID != "" && r.DeviceID == localDeviceID {
		_, err := b.tx.Exec(`INSERT INTO read_records (device_id, book_name, read_time, last_read)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(device_id, book_name) DO UPDATE SET
				read_time = CASE WHEN excluded.read_time > read_records.read_time THEN excluded.read_time ELSE read_records.read_time END,
				last_read = MAX(read_records.last_read, excluded.last_read)`,
			r.DeviceID, r.BookName, r.ReadTime, r.LastRead)
		return err
	}
	_, err := b.tx.Exec(`INSERT INTO read_records (device_id, book_name, read_time, last_read)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(device_id, book_name) DO UPDATE SET
			read_time = excluded.read_time,
			last_read = excluded.last_read`,
		r.DeviceID, r.BookName, r.ReadTime, r.LastRead)
	return err
}

// UpsertSearchKeyword writes a search keyword by primary key.
func (b *BackupTx) UpsertSearchKeyword(kw SearchKeyword) error {
	_, err := b.tx.Exec(`INSERT INTO search_keywords (word, uses, last_use)
		VALUES (?, ?, ?)
		ON CONFLICT(word) DO UPDATE SET uses = excluded.uses, last_use = excluded.last_use`,
		kw.Word, kw.Usage, kw.LastUseTime)
	return err
}

// UpsertBookGroup writes a book group by primary key.
func (b *BackupTx) UpsertBookGroup(g BookGroup) error {
	_, err := b.tx.Exec(`INSERT INTO book_groups (id, name, cover, sort, enable_refresh, show, book_sort, extra)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			cover = excluded.cover,
			sort = excluded.sort,
			enable_refresh = excluded.enable_refresh,
			show = excluded.show,
			book_sort = excluded.book_sort,
			extra = excluded.extra`,
		g.GroupID, g.GroupName, g.Cover, g.Order, g.EnableRefresh, g.Show, g.BookSort, g.Extra)
	return err
}
