package store

import (
	"database/sql"
	"errors"
	"fmt"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

// ErrTxtTocRuleNotFound means a rule changed or was deleted before an action.
var ErrTxtTocRuleNotFound = errors.New("TXT目录规则不存在")

type txtTocRuleRow struct{ extra string }

func txtTocRuleColumns(r *model.TxtTocRule, row *txtTocRuleRow) []column {
	return []column{
		{"id", &r.ID}, {"name", &r.Name}, {"rule", &r.Rule},
		{"example", &r.Example}, {"sort", &r.SerialNumber},
		{"enabled", &r.Enable}, {"extra", &row.extra},
	}
}

func scanTxtTocRule(rows *sql.Rows) (*model.TxtTocRule, error) {
	r, row := &model.TxtTocRule{}, &txtTocRuleRow{}
	if err := rows.Scan(pointers(txtTocRuleColumns(r, row))...); err != nil {
		return nil, err
	}
	if row.extra != "" {
		v, err := jre.ParseJSON(row.extra)
		if err != nil {
			return nil, fmt.Errorf("TXT目录规则 %d 的扩展字段无效：%w", r.ID, err)
		}
		r.Extra, _ = v.(*jre.Object)
	}
	return r, nil
}

func txtTocRuleArgs(r *model.TxtTocRule) []column {
	row := &txtTocRuleRow{}
	if r.Extra != nil {
		row.extra = jre.JSON(r.Extra)
	}
	return txtTocRuleColumns(r, row)
}

func (s *Store) txtTocRules(where string, args ...any) ([]*model.TxtTocRule, error) {
	cols := names(txtTocRuleColumns(&model.TxtTocRule{}, &txtTocRuleRow{}), "")
	return query(s.db, "SELECT "+cols+" FROM txt_toc_rules "+where, scanTxtTocRule, args...)
}

// TxtTocRules lists every rule in display order.
func (s *Store) TxtTocRules() ([]*model.TxtTocRule, error) {
	return s.txtTocRules("ORDER BY sort ASC, id ASC")
}

// EnabledTxtTocRules lists the enabled rules in display order.
func (s *Store) EnabledTxtTocRules() ([]*model.TxtTocRule, error) {
	return s.txtTocRules("WHERE enabled = 1 ORDER BY sort ASC, id ASC")
}

// TxtTocRule returns nil when there is no rule with that ID.
func (s *Store) TxtTocRule(id int64) (*model.TxtTocRule, error) {
	return first(s.txtTocRules("WHERE id = ?", id))
}

// TxtTocRuleCount counts all stored rules, enabled or not.
func (s *Store) TxtTocRuleCount() (int, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(*) FROM txt_toc_rules").Scan(&n)
	return n, err
}

// SaveTxtTocRule adds one rule or replaces the rule with the same ID.
func (s *Store) SaveTxtTocRule(r *model.TxtTocRule) error {
	return s.SaveTxtTocRules(r)
}

// SaveTxtTocRules adds rules or replaces rules with the same IDs.
func (s *Store) SaveTxtTocRules(list ...*model.TxtTocRule) error {
	return s.tx(func(tx *sql.Tx) error { return saveTxtTocRules(tx, list...) })
}

func saveTxtTocRules(tx *sql.Tx, list ...*model.TxtTocRule) error {
	if len(list) == 0 {
		return nil
	}
	st, err := tx.Prepare(upsert("txt_toc_rules", "id", txtTocRuleColumns(&model.TxtTocRule{}, &txtTocRuleRow{})))
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range list {
		if r == nil {
			continue
		}
		if _, err := st.Exec(values(txtTocRuleArgs(r))...); err != nil {
			return err
		}
	}
	return nil
}

// DeleteTxtTocRules removes rules by ID.
func (s *Store) DeleteTxtTocRules(ids ...int64) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec("DELETE FROM txt_toc_rules WHERE id = ?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ResetDefaultTxtTocRules replaces the default rules (negative IDs) with
// defaults and keeps user rules (non-negative IDs), like Android's
// DefaultData.importDefaultTocRules.
func (s *Store) ResetDefaultTxtTocRules(defaults []*model.TxtTocRule) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM txt_toc_rules WHERE id < 0"); err != nil {
			return err
		}
		return saveTxtTocRules(tx, defaults...)
	})
}

// ReorderTxtTocRules writes a complete order, numbered from 1 as Android's
// rule dialog does.
func (s *Store) ReorderTxtTocRules(ids []int64) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE txt_toc_rules SET sort = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		seen := make(map[int64]bool, len(ids))
		for order, id := range ids {
			if seen[id] {
				return fmt.Errorf("TXT目录规则 %d 重复出现在排序中", id)
			}
			seen[id] = true
			res, err := st.Exec(order+1, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err == nil && n == 0 {
				return ErrTxtTocRuleNotFound
			}
		}
		return nil
	})
}
