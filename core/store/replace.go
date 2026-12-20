package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

// ErrReplaceRuleNotFound means a rule changed or was deleted before an action.
var ErrReplaceRuleNotFound = errors.New("替换规则不存在")

type replaceRow struct{ extra string }

func replaceColumns(r *model.ReplaceRule, row *replaceRow) []column {
	return []column{
		{"id", &r.ID}, {"name", &r.Name}, {"grp", &r.Group}, {"pattern", &r.Pattern},
		{"replacement", &r.Replacement}, {"scope", &r.Scope}, {"scope_title", &r.ScopeTitle},
		{"scope_content", &r.ScopeContent}, {"exclude_scope", &r.ExcludeScope},
		{"enabled", &r.IsEnabled}, {"is_regex", &r.IsRegex},
		{"timeout_ms", &r.TimeoutMillisecond}, {"sort", &r.Order}, {"extra", &row.extra},
	}
}

func scanReplace(rows *sql.Rows) (*model.ReplaceRule, error) {
	r, row := &model.ReplaceRule{}, &replaceRow{}
	if err := rows.Scan(pointers(replaceColumns(r, row))...); err != nil {
		return nil, err
	}
	if row.extra != "" {
		v, err := jre.ParseJSON(row.extra)
		if err != nil {
			return nil, fmt.Errorf("替换规则 %d 的扩展字段无效：%w", r.ID, err)
		}
		r.Extra, _ = v.(*jre.Object)
	}
	return r, nil
}

func replaceArgs(r *model.ReplaceRule) []column {
	row := &replaceRow{}
	if r.Extra != nil {
		row.extra = jre.JSON(r.Extra)
	}
	return replaceColumns(r, row)
}

func (s *Store) replaceRules(where string, args ...any) ([]*model.ReplaceRule, error) {
	cols := names(replaceColumns(&model.ReplaceRule{}, &replaceRow{}), "")
	return query(s.db, "SELECT "+cols+" FROM replace_rules "+where, scanReplace, args...)
}

// ReplaceRules lists every rule in replacement order.
func (s *Store) ReplaceRules() ([]*model.ReplaceRule, error) {
	return s.replaceRules("ORDER BY sort, id")
}

// ReplaceRule returns nil when there is no rule with that ID.
func (s *Store) ReplaceRule(id int64) (*model.ReplaceRule, error) {
	return first(s.replaceRules("WHERE id = ?", id))
}

// SaveReplaceRules adds rules or replaces rules with the same IDs.
func (s *Store) SaveReplaceRules(list ...*model.ReplaceRule) error {
	return s.tx(func(tx *sql.Tx) error { return saveReplaceRules(tx, list...) })
}

func saveReplaceRules(tx *sql.Tx, list ...*model.ReplaceRule) error {
	if len(list) == 0 {
		return nil
	}
	st, err := tx.Prepare(upsert("replace_rules", "id", replaceColumns(&model.ReplaceRule{}, &replaceRow{})))
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range list {
		if r == nil {
			continue
		}
		if _, err := st.Exec(values(replaceArgs(r))...); err != nil {
			return err
		}
	}
	return nil
}

// DeleteReplaceRules removes rules by ID.
func (s *Store) DeleteReplaceRules(ids ...int64) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec("DELETE FROM replace_rules WHERE id = ?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetReplaceRuleEnabled switches one rule.
func (s *Store) SetReplaceRuleEnabled(id int64, on bool) error {
	res, err := s.db.Exec("UPDATE replace_rules SET enabled = ? WHERE id = ?", on, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrReplaceRuleNotFound
	}
	return err
}

// SetReplaceRulesEnabled switches a group of rules, all or none.
func (s *Store) SetReplaceRulesEnabled(ids []int64, on bool) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE replace_rules SET enabled = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		for _, id := range ids {
			res, err := st.Exec(on, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err == nil && n == 0 {
				return ErrReplaceRuleNotFound
			}
		}
		return nil
	})
}

// ReorderReplaceRules writes a complete order, starting at zero.
func (s *Store) ReorderReplaceRules(ids []int64) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE replace_rules SET sort = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		seen := make(map[int64]bool, len(ids))
		for order, id := range ids {
			if seen[id] {
				return fmt.Errorf("替换规则 %d 重复出现在排序中", id)
			}
			seen[id] = true
			res, err := st.Exec(order, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err == nil && n == 0 {
				return ErrReplaceRuleNotFound
			}
		}
		return nil
	})
}

// EnabledReplaceRules lists the enabled rules that apply to a book and origin.
func (s *Store) EnabledReplaceRules(bookName, origin string) ([]*model.ReplaceRule, error) {
	all, err := s.replaceRules("WHERE enabled = 1 ORDER BY sort, id")
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if replaceRuleApplies(r, bookName, origin) {
			out = append(out, r)
		}
	}
	return out, nil
}

// EnabledReplaceRulesForContent lists the body rules for a book and origin.
func (s *Store) EnabledReplaceRulesForContent(bookName, origin string) ([]*model.ReplaceRule, error) {
	return s.enabledReplaceRulesFor(bookName, origin, true)
}

// EnabledReplaceRulesForTitle lists the title rules for a book and origin.
func (s *Store) EnabledReplaceRulesForTitle(bookName, origin string) ([]*model.ReplaceRule, error) {
	return s.enabledReplaceRulesFor(bookName, origin, false)
}

func (s *Store) enabledReplaceRulesFor(bookName, origin string, content bool) ([]*model.ReplaceRule, error) {
	all, err := s.EnabledReplaceRules(bookName, origin)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if content && r.ScopeContent || !content && r.ScopeTitle {
			out = append(out, r)
		}
	}
	return out, nil
}

func replaceRuleApplies(r *model.ReplaceRule, bookName, origin string) bool {
	if r.Scope != "" && !strings.Contains(r.Scope, bookName) && !strings.Contains(r.Scope, origin) {
		return false
	}
	if r.ExcludeScope != "" && (strings.Contains(r.ExcludeScope, bookName) || strings.Contains(r.ExcludeScope, origin)) {
		return false
	}
	return true
}
