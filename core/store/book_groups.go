package store

import (
	"database/sql"
	"errors"
	"strings"

	"legado-mygo/core/model"
)

// EnsureDefaultBookGroups adds missing system groups without touching existing ones.
func (s *Store) EnsureDefaultBookGroups() error {
	return s.tx(func(tx *sql.Tx) error {
		for _, g := range model.DefaultBookGroups() {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO book_groups
				(id, name, cover, sort, enable_refresh, show, book_sort, extra)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				g.GroupID, g.GroupName, g.Cover, g.Order, g.EnableRefresh, g.Show, g.BookSort, g.Extra); err != nil {
				return err
			}
		}
		return nil
	})
}

// BookGroups lists every group in display order.
func (s *Store) BookGroups() ([]*model.BookGroup, error) {
	return query(s.db, "SELECT id, name, cover, sort, enable_refresh, show, book_sort, extra FROM book_groups ORDER BY sort ASC, id ASC",
		func(r *sql.Rows) (*model.BookGroup, error) {
			g := &model.BookGroup{}
			err := r.Scan(&g.GroupID, &g.GroupName, &g.Cover, &g.Order, &g.EnableRefresh, &g.Show, &g.BookSort, &g.Extra)
			return g, err
		})
}

// SaveBookGroup writes a group by ID.
func (s *Store) SaveBookGroup(g *model.BookGroup) error {
	if g == nil {
		return errors.New("分组为空")
	}
	cols := []column{
		{"id", &g.GroupID}, {"name", &g.GroupName}, {"cover", &g.Cover},
		{"sort", &g.Order}, {"enable_refresh", &g.EnableRefresh}, {"show", &g.Show},
		{"book_sort", &g.BookSort}, {"extra", &g.Extra},
	}
	_, err := s.db.Exec(upsert("book_groups", "id", cols), values(cols)...)
	return err
}

// AddCustomBookGroup creates a custom group using the first unused positive bit.
func (s *Store) AddCustomBookGroup(name string, bookSort int, enableRefresh bool) (*model.BookGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("分组名称不能为空")
	}
	var out *model.BookGroup
	err := s.tx(func(tx *sql.Tx) error {
		ids, err := query(tx, "SELECT id FROM book_groups WHERE id > 0", func(r *sql.Rows) (int64, error) {
			var id int64
			err := r.Scan(&id)
			return id, err
		})
		if err != nil {
			return err
		}
		var used int64
		for _, id := range ids {
			used |= id
		}
		var bit int64 = 1
		for bit > 0 && bit <= 1<<62 && used&bit != 0 {
			bit <<= 1
		}
		if bit <= 0 || bit > 1<<62 {
			return errors.New("分组已达上限(63个)")
		}
		var maxOrder int
		if err := tx.QueryRow("SELECT COALESCE(MAX(sort), 0) FROM book_groups WHERE id >= 0").Scan(&maxOrder); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE books SET grp = grp & ?", ^bit); err != nil {
			return err
		}
		g := &model.BookGroup{
			GroupID:       bit,
			GroupName:     name,
			Order:         maxOrder + 1,
			EnableRefresh: enableRefresh,
			Show:          true,
			BookSort:      bookSort,
		}
		if _, err := tx.Exec(`INSERT INTO book_groups
			(id, name, cover, sort, enable_refresh, show, book_sort, extra)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			g.GroupID, g.GroupName, g.Cover, g.Order, g.EnableRefresh, g.Show, g.BookSort, g.Extra); err != nil {
			return err
		}
		out = g
		return nil
	})
	return out, err
}

// DeleteBookGroup removes a custom group and clears its bit from every book.
func (s *Store) DeleteBookGroup(groupID int64) error {
	if groupID <= 0 {
		return errors.New("不能删除系统分组")
	}
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM book_groups WHERE id = ?", groupID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE books SET grp = grp & ?", ^groupID)
		return err
	})
}

// ReorderBookGroups writes a complete group order, numbered from 1.
func (s *Store) ReorderBookGroups(ids []int64) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE book_groups SET sort = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		for i, id := range ids {
			if _, err := st.Exec(i+1, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateBookGroupBits stores a book's group bitmask.
func (s *Store) UpdateBookGroupBits(bookURL string, group int64) error {
	_, err := s.db.Exec("UPDATE books SET grp = ? WHERE url = ?", group, bookURL)
	return err
}

// ReorderBooks writes a complete book order, numbered from 1.
func (s *Store) ReorderBooks(urls []string) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE books SET sort = ? WHERE url = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		for i, url := range urls {
			if _, err := st.Exec(i+1, url); err != nil {
				return err
			}
		}
		return nil
	})
}

// MinBookOrder returns the smallest book order, or 0 when the shelf is empty.
func (s *Store) MinBookOrder() (int, error) {
	var minOrder int
	err := s.db.QueryRow("SELECT COALESCE(MIN(sort), 0) FROM books").Scan(&minOrder)
	return minOrder, err
}
