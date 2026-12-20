package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"legado-mygo/core/model"
)

type sourceGroupRow struct {
	url   string
	group string
}

func sourceOrderTx(tx *sql.Tx) ([]string, error) {
	rows, err := tx.Query("SELECT url FROM book_sources ORDER BY custom_order, rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, err
		}
		out = append(out, url)
	}
	return out, rows.Err()
}

func saveSourceOrderTx(tx *sql.Tx, order []string) error {
	stmt, err := tx.Prepare("UPDATE book_sources SET custom_order = ? WHERE url = ?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, url := range order {
		if _, err := stmt.Exec(i, url); err != nil {
			return err
		}
	}
	return nil
}

// ReorderSources saves a complete order and renumbers it uniquely. Existing
// duplicate customOrder values are resolved by the current rowid tie-break.
func (s *Store) ReorderSources(order []string) error {
	return s.tx(func(tx *sql.Tx) error {
		current, err := sourceOrderTx(tx)
		if err != nil {
			return err
		}
		if len(order) != len(current) {
			return fmt.Errorf("书源顺序不完整")
		}
		have := make(map[string]bool, len(current))
		for _, url := range current {
			have[url] = true
		}
		seen := make(map[string]bool, len(order))
		for _, url := range order {
			if !have[url] || seen[url] {
				return fmt.Errorf("书源顺序包含未知或重复的书源")
			}
			seen[url] = true
		}
		return saveSourceOrderTx(tx, order)
	})
}

// MoveSource moves one source by delta places in customOrder order.
func (s *Store) MoveSource(url string, delta int) error {
	return s.tx(func(tx *sql.Tx) error {
		order, err := sourceOrderTx(tx)
		if err != nil {
			return err
		}
		from := -1
		for i, item := range order {
			if item == url {
				from = i
				break
			}
		}
		if from < 0 {
			return fmt.Errorf("找不到书源")
		}
		to := from + delta
		if to < 0 {
			to = 0
		}
		if to >= len(order) {
			to = len(order) - 1
		}
		if to != from {
			order[from], order[to] = order[to], order[from]
		}
		return saveSourceOrderTx(tx, order)
	})
}

// MoveSources puts selected sources at the start or end while keeping their
// relative order. Every source receives a unique customOrder.
func (s *Store) MoveSources(urls []string, toTop bool) error {
	if len(urls) == 0 {
		return nil
	}
	selected := make(map[string]bool, len(urls))
	for _, url := range urls {
		selected[url] = true
	}
	return s.tx(func(tx *sql.Tx) error {
		current, err := sourceOrderTx(tx)
		if err != nil {
			return err
		}
		moved := make([]string, 0, len(urls))
		rest := make([]string, 0, len(current))
		for _, url := range current {
			if selected[url] {
				moved = append(moved, url)
			} else {
				rest = append(rest, url)
			}
		}
		if len(moved) == 0 {
			return nil
		}
		var order []string
		if toTop {
			order = append(moved, rest...)
		} else {
			order = append(rest, moved...)
		}
		return saveSourceOrderTx(tx, order)
	})
}

func (s *Store) setSourcesFlag(urls []string, column string, on bool) error {
	if len(urls) == 0 {
		return nil
	}
	switch column {
	case "enabled", "enabled_explore":
	default:
		return fmt.Errorf("无效的书源字段")
	}
	return s.tx(func(tx *sql.Tx) error {
		stmt, err := tx.Prepare("UPDATE book_sources SET " + column + " = ? WHERE url = ?")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, url := range urls {
			if _, err := stmt.Exec(on, url); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetSourcesEnabled switches several sources in one transaction.
func (s *Store) SetSourcesEnabled(urls []string, on bool) error {
	return s.setSourcesFlag(urls, "enabled", on)
}

// SetSourceExploreEnabled switches one source's explore entry.
func (s *Store) SetSourceExploreEnabled(url string, on bool) error {
	_, err := s.db.Exec("UPDATE book_sources SET enabled_explore = ? WHERE url = ?", on, url)
	return err
}

// SetSourcesExploreEnabled switches several explore entries in one transaction.
func (s *Store) SetSourcesExploreEnabled(urls []string, on bool) error {
	return s.setSourcesFlag(urls, "enabled_explore", on)
}

func deleteSourceTx(tx *sql.Tx, url string) error {
	if _, err := tx.Exec("DELETE FROM book_sources WHERE url = ?", url); err != nil {
		return err
	}
	v := "v_" + url + "_"
	_, err := tx.Exec("DELETE FROM cache WHERE substr(key, 1, length(?)) = ? OR key IN (?, ?, ?)",
		v, v, "sourceVariable_"+url, "loginHeader_"+url, "userInfo_"+url)
	return err
}

// DeleteSources removes sources and their cached values in one transaction.
func (s *Store) DeleteSources(urls []string) error {
	if len(urls) == 0 {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		for _, url := range urls {
			if err := deleteSourceTx(tx, url); err != nil {
				return err
			}
		}
		return nil
	})
}

func sourceGroupsTx(tx *sql.Tx) ([]sourceGroupRow, error) {
	rows, err := tx.Query("SELECT url, grp FROM book_sources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sourceGroupRow
	for rows.Next() {
		var r sourceGroupRow
		if err := rows.Scan(&r.url, &r.group); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func groupsArg(groups []string) []string {
	return model.SplitSourceGroups(strings.Join(groups, ","))
}

// AddSourceGroups adds groups to selected sources in one transaction.
func (s *Store) AddSourceGroups(urls, groups []string) error {
	groups = groupsArg(groups)
	if len(urls) == 0 || len(groups) == 0 {
		return nil
	}
	selected := make(map[string]bool, len(urls))
	for _, url := range urls {
		selected[url] = true
	}
	return s.tx(func(tx *sql.Tx) error {
		rows, err := sourceGroupsTx(tx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if !selected[row.url] {
				continue
			}
			src := &model.BookSource{Group: row.group}
			src.AddSourceGroups(groups...)
			if src.Group != row.group {
				if _, err := tx.Exec("UPDATE book_sources SET grp = ? WHERE url = ?", src.Group, row.url); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// RemoveSourceGroups removes groups from selected sources in one transaction.
func (s *Store) RemoveSourceGroups(urls, groups []string) error {
	groups = groupsArg(groups)
	if len(urls) == 0 || len(groups) == 0 {
		return nil
	}
	selected := make(map[string]bool, len(urls))
	for _, url := range urls {
		selected[url] = true
	}
	return s.tx(func(tx *sql.Tx) error {
		rows, err := sourceGroupsTx(tx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if !selected[row.url] {
				continue
			}
			src := &model.BookSource{Group: row.group}
			src.RemoveSourceGroups(groups...)
			if src.Group != row.group {
				if _, err := tx.Exec("UPDATE book_sources SET grp = ? WHERE url = ?", src.Group, row.url); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// RenameSourceGroup replaces one group name wherever it occurs. Sources are
// kept even when the old group was their only group.
func (s *Store) RenameSourceGroup(oldName, newName string) error {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	if oldName == "" {
		return errors.New("原分组名称不能为空")
	}
	parts := model.SplitSourceGroups(newName)
	if len(parts) != 1 || parts[0] != newName {
		return errors.New("新分组名称不能为空或包含分隔符")
	}
	if oldName == newName {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		rows, err := sourceGroupsTx(tx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			src := &model.BookSource{Group: row.group}
			if !src.HasSourceGroup(oldName) {
				continue
			}
			src.RemoveSourceGroups(oldName)
			src.AddSourceGroups(newName)
			if _, err := tx.Exec("UPDATE book_sources SET grp = ? WHERE url = ?", src.Group, row.url); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteSourceGroup removes a group from sources without deleting the sources.
func (s *Store) DeleteSourceGroup(group string) error {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		rows, err := sourceGroupsTx(tx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			src := &model.BookSource{Group: row.group}
			if !src.HasSourceGroup(group) {
				continue
			}
			src.RemoveSourceGroups(group)
			if _, err := tx.Exec("UPDATE book_sources SET grp = ? WHERE url = ?", src.Group, row.url); err != nil {
				return err
			}
		}
		return nil
	})
}
