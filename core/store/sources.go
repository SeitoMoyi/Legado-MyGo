package store

import (
	"database/sql"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

// sourceRow carries the parts of a source that are stored as JSON.
type sourceRow struct {
	explore, search, info, toc, content, review, extra, unsupported string
}

func sourceColumns(s *model.BookSource, r *sourceRow) []column {
	return []column{
		{"url", &s.URL}, {"name", &s.Name}, {"grp", &s.Group}, {"type", &s.Type},
		{"url_pattern", &s.BookURLPattern}, {"custom_order", &s.CustomOrder},
		{"enabled", &s.Enabled}, {"enabled_explore", &s.EnabledExplore}, {"js_lib", &s.JSLib},
		{"enabled_cookies", &s.EnabledCookies}, {"concurrent_rate", &s.ConcurrentRate},
		{"header", &s.Header}, {"login_url", &s.LoginURL}, {"login_ui", &s.LoginUI},
		{"login_check_js", &s.LoginCheckJS}, {"cover_decode_js", &s.CoverDecodeJS},
		{"comment", &s.Comment}, {"variable_comment", &s.VariableComment},
		{"last_update_time", &s.LastUpdateTime}, {"respond_time", &s.RespondTime},
		{"weight", &s.Weight}, {"explore_url", &s.ExploreURL}, {"explore_screen", &s.ExploreScreen},
		{"rule_explore", &r.explore}, {"search_url", &s.SearchURL}, {"rule_search", &r.search},
		{"rule_info", &r.info}, {"rule_toc", &r.toc}, {"rule_content", &r.content},
		{"rule_review", &r.review}, {"extra", &r.extra}, {"unsupported", &r.unsupported},
		{"allow_bad_cert", &s.AllowBadCert},
	}
}

var jsonParts = []struct {
	key string
	get func(*sourceRow) *string
}{
	{"ruleExplore", func(r *sourceRow) *string { return &r.explore }},
	{"ruleSearch", func(r *sourceRow) *string { return &r.search }},
	{"ruleBookInfo", func(r *sourceRow) *string { return &r.info }},
	{"ruleToc", func(r *sourceRow) *string { return &r.toc }},
	{"ruleContent", func(r *sourceRow) *string { return &r.content }},
	{"ruleReview", func(r *sourceRow) *string { return &r.review }},
}

func scanSource(rows *sql.Rows) (*model.BookSource, error) {
	s, r := &model.BookSource{}, &sourceRow{}
	if err := rows.Scan(pointers(sourceColumns(s, r))...); err != nil {
		return nil, err
	}
	// The rules go through the same reader as an import does.
	o := jre.NewObject()
	o.Set("bookSourceUrl", s.URL)
	for _, p := range jsonParts {
		if text := *p.get(r); text != "" {
			v, err := jre.ParseJSON(text)
			if err != nil {
				return nil, err
			}
			o.Set(p.key, v)
		}
	}
	if r.extra != "" {
		v, err := jre.ParseJSON(r.extra)
		if err != nil {
			return nil, err
		}
		if e, ok := v.(*jre.Object); ok {
			for _, k := range e.Keys() {
				if _, ok := o.Get(k); !ok {
					x, _ := e.Get(k)
					o.Set(k, x)
				}
			}
		}
	}
	p, err := model.SourceFromObject(o)
	if err != nil {
		return nil, err
	}
	s.Explore, s.Search, s.Info, s.Toc, s.Content, s.Review = p.Explore, p.Search, p.Info, p.Toc, p.Content, p.Review
	s.Extra = p.Extra
	return s, nil
}

func sourceArgs(s *model.BookSource) []column {
	r := &sourceRow{unsupported: s.Unsupported()}
	o := s.Object()
	for _, p := range jsonParts {
		if v, ok := o.Get(p.key); ok && v != nil {
			*p.get(r) = jre.JSON(v)
		}
	}
	if s.Extra != nil {
		r.extra = jre.JSON(s.Extra)
	}
	return sourceColumns(s, r)
}

func (s *Store) sources(where string, args ...any) ([]*model.BookSource, error) {
	cols := names(sourceColumns(&model.BookSource{}, &sourceRow{}), "")
	return query(s.db, "SELECT "+cols+" FROM book_sources "+where, scanSource, args...)
}

// Sources lists every source in the user's order.
func (s *Store) Sources() ([]*model.BookSource, error) {
	return s.sources("ORDER BY custom_order, rowid")
}

// SearchableSources lists the ones a search should ask.
func (s *Store) SearchableSources() ([]*model.BookSource, error) {
	return s.sources("WHERE enabled = 1 AND unsupported = '' AND trim(search_url) <> '' ORDER BY custom_order, rowid")
}

// Source returns nil when there is no such source.
func (s *Store) Source(url string) (*model.BookSource, error) {
	return first(s.sources("WHERE url = ?", url))
}

// SaveSources adds or replaces sources, all or none. The local choice about
// certificates survives an update.
func (s *Store) SaveSources(list ...*model.BookSource) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, b := range list {
			cols := sourceArgs(b)
			q := strings.Replace(upsert("book_sources", "url", cols), "= excluded.allow_bad_cert",
				"= max(allow_bad_cert, excluded.allow_bad_cert)", 1)
			if _, err := tx.Exec(q, values(cols)...); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetSourceEnabled switches a source on or off.
func (s *Store) SetSourceEnabled(url string, on bool) error {
	_, err := s.db.Exec("UPDATE book_sources SET enabled = ? WHERE url = ?", on, url)
	return err
}

// MoveSourceToTop gives a source an order before every other source.
func (s *Store) MoveSourceToTop(url string) error {
	return s.tx(func(tx *sql.Tx) error {
		var order int64
		if err := tx.QueryRow("SELECT COALESCE(MIN(custom_order), 0) - 1 FROM book_sources").Scan(&order); err != nil {
			return err
		}
		result, err := tx.Exec("UPDATE book_sources SET custom_order = ? WHERE url = ?", order, url)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
}

// SetAllowBadCert records the user's choice for one source.
func (s *Store) SetAllowBadCert(url string, on bool) error {
	_, err := s.db.Exec("UPDATE book_sources SET allow_bad_cert = ? WHERE url = ?", on, url)
	return err
}

// DeleteSource removes a source with the values its scripts saved.
func (s *Store) DeleteSource(url string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM book_sources WHERE url = ?", url); err != nil {
			return err
		}
		v := "v_" + url + "_"
		_, err := tx.Exec("DELETE FROM cache WHERE substr(key, 1, length(?)) = ? OR key IN (?, ?, ?)",
			v, v, "sourceVariable_"+url, "loginHeader_"+url, "userInfo_"+url)
		return err
	})
}
