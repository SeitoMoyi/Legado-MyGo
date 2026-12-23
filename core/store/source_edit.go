package store

import (
	"database/sql"
	"errors"
	"strings"

	"legado-mygo/core/model"
)

// ErrSourceURLExists is returned when a new or renamed source URL already
// belongs to another source.
var ErrSourceURLExists = errors.New("书源地址已存在")

func sourceURLExistsTx(tx *sql.Tx, url string) (bool, error) {
	var one int
	err := tx.QueryRow("SELECT 1 FROM book_sources WHERE url = ?", url).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// SaveEditedSource writes src. When oldURL is non-empty and refers to an
// existing source, the row is updated in place so rowid, custom_order and
// ON UPDATE CASCADE rows (search_books) survive; when src.URL differs from
// oldURL, books and cached variables/login marks move to the new URL.
func (s *Store) SaveEditedSource(src *model.BookSource, oldURL string) error {
	saved := src.Clone()
	return s.tx(func(tx *sql.Tx) error {
		existingOrder := 0
		existsOld := false
		if oldURL != "" {
			err := tx.QueryRow("SELECT custom_order FROM book_sources WHERE url = ?", oldURL).Scan(&existingOrder)
			if err == nil {
				existsOld = true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}

		cols := sourceArgs(saved)
		if !existsOld {
			exists, err := sourceURLExistsTx(tx, saved.URL)
			if err != nil {
				return err
			}
			if exists {
				return ErrSourceURLExists
			}
			var maxOrder sql.NullInt64
			if err := tx.QueryRow("SELECT MAX(custom_order) FROM book_sources").Scan(&maxOrder); err != nil {
				return err
			}
			saved.CustomOrder = 0
			if maxOrder.Valid {
				saved.CustomOrder = int(maxOrder.Int64) + 1
			}
			_, err = tx.Exec(upsert("book_sources", "url", cols), values(cols)...)
			return err
		}

		saved.CustomOrder = existingOrder
		if saved.URL != oldURL {
			exists, err := sourceURLExistsTx(tx, saved.URL)
			if err != nil {
				return err
			}
			if exists {
				return ErrSourceURLExists
			}
		}

		set := make([]string, 0, len(cols))
		args := make([]any, 0, len(cols)+1)
		vals := values(cols)
		for i, c := range cols {
			if c.name == "allow_bad_cert" {
				set = append(set, "allow_bad_cert = max(allow_bad_cert, ?)")
			} else {
				set = append(set, c.name+" = ?")
			}
			args = append(args, vals[i])
		}
		args = append(args, oldURL)
		if _, err := tx.Exec("UPDATE book_sources SET "+strings.Join(set, ", ")+" WHERE url = ?", args...); err != nil {
			return err
		}
		if saved.URL == oldURL {
			return nil
		}

		if _, err := tx.Exec("UPDATE books SET origin = ?, origin_name = ? WHERE origin = ?", saved.URL, saved.Name, oldURL); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE search_books SET origin_name = ? WHERE origin = ?", saved.Name, saved.URL); err != nil {
			return err
		}
		vOld, vNew := "v_"+oldURL+"_", "v_"+saved.URL+"_"
		if _, err := tx.Exec("UPDATE OR REPLACE cache SET key = ? || substr(key, length(?) + 1) WHERE substr(key, 1, length(?)) = ?", vNew, vOld, vOld, vOld); err != nil {
			return err
		}
		for _, prefix := range []string{"sourceVariable_", "loginSaved_", "loginHeader_", "userInfo_"} {
			if _, err := tx.Exec("UPDATE OR REPLACE cache SET key = ? WHERE key = ?", prefix+saved.URL, prefix+oldURL); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateSourceCheckResult writes only the fields a source check may change, so
// concurrent edits or order changes are not overwritten.
func (s *Store) UpdateSourceCheckResult(url, group, comment string, respondTime int64) error {
	_, err := s.db.Exec("UPDATE book_sources SET grp = ?, comment = ?, respond_time = ? WHERE url = ?", group, comment, respondTime, url)
	return err
}
