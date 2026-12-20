package store

import (
	"database/sql"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

type dictRuleRow struct{ extra string }

func dictRuleColumns(r *model.DictRule, row *dictRuleRow) []column {
	return []column{
		{"name", &r.Name}, {"url_rule", &r.URLRule}, {"show_rule", &r.ShowRule},
		{"enabled", &r.Enabled}, {"sort", &r.SortNumber}, {"extra", &row.extra},
	}
}

func scanDictRule(rows *sql.Rows) (*model.DictRule, error) {
	r, row := &model.DictRule{}, &dictRuleRow{}
	if err := rows.Scan(pointers(dictRuleColumns(r, row))...); err != nil {
		return nil, err
	}
	if row.extra != "" {
		v, err := jre.ParseJSON(row.extra)
		if err != nil {
			return nil, err
		}
		r.Extra, _ = v.(*jre.Object)
	}
	return r, nil
}

func dictRuleArgs(r *model.DictRule) []column {
	row := &dictRuleRow{}
	if r.Extra != nil {
		row.extra = jre.JSON(r.Extra)
	}
	return dictRuleColumns(r, row)
}

func (s *Store) dictRules(where string, args ...any) ([]*model.DictRule, error) {
	cols := names(dictRuleColumns(&model.DictRule{}, &dictRuleRow{}), "")
	return query(s.db, "SELECT "+cols+" FROM dict_rules "+where, scanDictRule, args...)
}

// DictRules lists every dictionary rule in display order.
func (s *Store) DictRules() ([]*model.DictRule, error) {
	return s.dictRules("ORDER BY sort, name")
}

// EnabledDictRules lists the rules used by the dictionary dialog.
func (s *Store) EnabledDictRules() ([]*model.DictRule, error) {
	return s.dictRules("WHERE enabled = 1 ORDER BY sort, name")
}

// DictRule returns nil when there is no rule with that name.
func (s *Store) DictRule(name string) (*model.DictRule, error) {
	return first(s.dictRules("WHERE name = ?", name))
}

// SaveDictRules adds rules or replaces rules with the same names.
func (s *Store) SaveDictRules(list ...*model.DictRule) error {
	return s.tx(func(tx *sql.Tx) error { return saveDictRules(tx, list...) })
}

func saveDictRules(tx *sql.Tx, list ...*model.DictRule) error {
	if len(list) == 0 {
		return nil
	}
	st, err := tx.Prepare(upsert("dict_rules", "name", dictRuleColumns(&model.DictRule{}, &dictRuleRow{})))
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range list {
		if r == nil {
			continue
		}
		if _, err := st.Exec(values(dictRuleArgs(r))...); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceDictRule saves r under its name, removing oldName when the rule was
// renamed, all in one transaction.
func (s *Store) ReplaceDictRule(oldName string, r *model.DictRule) error {
	return s.tx(func(tx *sql.Tx) error {
		if oldName != "" && oldName != r.Name {
			if _, err := tx.Exec("DELETE FROM dict_rules WHERE name = ?", oldName); err != nil {
				return err
			}
		}
		return saveDictRules(tx, r)
	})
}

// DeleteDictRules removes rules by name.
func (s *Store) DeleteDictRules(names ...string) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, name := range names {
			if _, err := tx.Exec("DELETE FROM dict_rules WHERE name = ?", name); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReorderDictRules puts the rules in this order, numbered from 1 as Android's
// upSortNumber does.
func (s *Store) ReorderDictRules(names []string) error {
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare("UPDATE dict_rules SET sort = ? WHERE name = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		for i, name := range names {
			if _, err := st.Exec(i+1, name); err != nil {
				return err
			}
		}
		return nil
	})
}

// ImportDefaultDictRules adds Android's default dictionary rules, replacing
// rules with the same names and keeping user rules.
func (s *Store) ImportDefaultDictRules() error {
	return s.SaveDictRules(model.DefaultDictRules()...)
}
