package store

import (
	"database/sql"
	"errors"
	"fmt"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

// ErrRuleSubNotFound means a subscription changed or was deleted before an action.
var ErrRuleSubNotFound = errors.New("规则订阅不存在")

type ruleSubRow struct{ extra string }

func ruleSubColumns(r *model.RuleSub, row *ruleSubRow) []column {
	return []column{
		{"id", &r.ID}, {"name", &r.Name}, {"url", &r.URL}, {"type", &r.Type},
		{"custom_order", &r.CustomOrder}, {"auto_update", &r.AutoUpdate},
		{"update_time", &r.Update}, {"extra", &row.extra},
	}
}

func scanRuleSub(rows *sql.Rows) (*model.RuleSub, error) {
	r, row := &model.RuleSub{}, &ruleSubRow{}
	if err := rows.Scan(pointers(ruleSubColumns(r, row))...); err != nil {
		return nil, err
	}
	if row.extra != "" {
		v, err := jre.ParseJSON(row.extra)
		if err != nil {
			return nil, fmt.Errorf("规则订阅 %d 的扩展字段无效：%w", r.ID, err)
		}
		r.Extra, _ = v.(*jre.Object)
	}
	return r, nil
}

func ruleSubArgs(r *model.RuleSub) []column {
	row := &ruleSubRow{}
	if r.Extra != nil {
		row.extra = jre.JSON(r.Extra)
	}
	return ruleSubColumns(r, row)
}

func (s *Store) ruleSubs(where string, args ...any) ([]*model.RuleSub, error) {
	cols := names(ruleSubColumns(&model.RuleSub{}, &ruleSubRow{}), "")
	return query(s.db, "SELECT "+cols+" FROM rule_subs "+where, scanRuleSub, args...)
}

// RuleSubs lists every subscription in display order.
func (s *Store) RuleSubs() ([]*model.RuleSub, error) {
	return s.ruleSubs("ORDER BY custom_order ASC, id ASC")
}

// RuleSub returns nil when there is no subscription with that ID.
func (s *Store) RuleSub(id int64) (*model.RuleSub, error) {
	return first(s.ruleSubs("WHERE id = ?", id))
}

// RuleSubByURL returns the first subscription with that exact address, or nil.
func (s *Store) RuleSubByURL(url string) (*model.RuleSub, error) {
	return first(s.ruleSubs("WHERE url = ? ORDER BY custom_order ASC, id ASC", url))
}

// OtherRuleSubByURL returns another row with the same address, or nil.
func (s *Store) OtherRuleSubByURL(url string, excludeID int64) (*model.RuleSub, error) {
	return first(s.ruleSubs("WHERE url = ? AND id <> ? ORDER BY custom_order ASC, id ASC LIMIT 1", url, excludeID))
}

// MaxRuleSubOrder returns the largest custom_order, or 0 when empty.
func (s *Store) MaxRuleSubOrder() (int, error) {
	var n int
	err := s.db.QueryRow("SELECT COALESCE(MAX(custom_order), 0) FROM rule_subs").Scan(&n)
	return n, err
}

// SaveRuleSub adds one subscription or replaces the row with the same ID.
func (s *Store) SaveRuleSub(r *model.RuleSub) error {
	return s.SaveRuleSubs(r)
}

// SaveRuleSubs adds subscriptions or replaces rows with the same IDs.
func (s *Store) SaveRuleSubs(list ...*model.RuleSub) error {
	return s.tx(func(tx *sql.Tx) error { return saveRuleSubs(tx, list...) })
}

func saveRuleSubs(tx *sql.Tx, list ...*model.RuleSub) error {
	if len(list) == 0 {
		return nil
	}
	st, err := tx.Prepare(upsert("rule_subs", "id", ruleSubColumns(&model.RuleSub{}, &ruleSubRow{})))
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range list {
		if r == nil {
			continue
		}
		if _, err := st.Exec(values(ruleSubArgs(r))...); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRuleSubs removes subscriptions by ID.
func (s *Store) DeleteRuleSubs(ids ...int64) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec("DELETE FROM rule_subs WHERE id = ?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReorderRuleSubs writes a complete order, numbered from 1 as Android does.
func (s *Store) ReorderRuleSubs(ids []int64) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE rule_subs SET custom_order = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		seen := make(map[int64]bool, len(ids))
		for order, id := range ids {
			if seen[id] {
				return fmt.Errorf("规则订阅 %d 重复出现在排序中", id)
			}
			seen[id] = true
			res, err := st.Exec(order+1, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err == nil && n == 0 {
				return ErrRuleSubNotFound
			}
		}
		return nil
	})
}

func (b *BackupTx) UpsertRuleSub(r *model.RuleSub) error {
	cols := ruleSubColumns(r, &ruleSubRow{})
	_, err := b.tx.Exec(upsert("rule_subs", "id", cols), values(ruleSubArgs(r))...)
	return err
}
