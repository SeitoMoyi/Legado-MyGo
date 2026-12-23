package store

// migrations run in order, each in its own transaction. Never edit one that
// has shipped; add a new one.
var migrations = []string{`
CREATE TABLE book_sources (
	url TEXT PRIMARY KEY, name TEXT NOT NULL, grp TEXT NOT NULL DEFAULT '',
	type INTEGER NOT NULL DEFAULT 0, url_pattern TEXT NOT NULL DEFAULT '',
	custom_order INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1, enabled_explore INTEGER NOT NULL DEFAULT 1,
	js_lib TEXT NOT NULL DEFAULT '', enabled_cookies INTEGER NOT NULL DEFAULT 1,
	concurrent_rate TEXT NOT NULL DEFAULT '', header TEXT NOT NULL DEFAULT '',
	login_url TEXT NOT NULL DEFAULT '', login_ui TEXT NOT NULL DEFAULT '',
	login_check_js TEXT NOT NULL DEFAULT '', cover_decode_js TEXT NOT NULL DEFAULT '',
	comment TEXT NOT NULL DEFAULT '', variable_comment TEXT NOT NULL DEFAULT '',
	last_update_time INTEGER NOT NULL DEFAULT 0, respond_time INTEGER NOT NULL DEFAULT 180000,
	weight INTEGER NOT NULL DEFAULT 0,
	explore_url TEXT NOT NULL DEFAULT '', explore_screen TEXT NOT NULL DEFAULT '',
	rule_explore TEXT NOT NULL DEFAULT '', search_url TEXT NOT NULL DEFAULT '',
	rule_search TEXT NOT NULL DEFAULT '', rule_info TEXT NOT NULL DEFAULT '',
	rule_toc TEXT NOT NULL DEFAULT '', rule_content TEXT NOT NULL DEFAULT '',
	rule_review TEXT NOT NULL DEFAULT '', extra TEXT NOT NULL DEFAULT '',
	unsupported TEXT NOT NULL DEFAULT '', allow_bad_cert INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX book_sources_order ON book_sources(custom_order);

CREATE TABLE books (
	url TEXT PRIMARY KEY, toc_url TEXT NOT NULL DEFAULT '',
	origin TEXT NOT NULL DEFAULT 'loc_book', origin_name TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT '', custom_tag TEXT NOT NULL DEFAULT '',
	cover_url TEXT NOT NULL DEFAULT '', custom_cover_url TEXT NOT NULL DEFAULT '',
	intro TEXT NOT NULL DEFAULT '', custom_intro TEXT NOT NULL DEFAULT '',
	charset TEXT NOT NULL DEFAULT '', type INTEGER NOT NULL DEFAULT 0,
	grp INTEGER NOT NULL DEFAULT 0,
	latest_chapter_title TEXT NOT NULL DEFAULT '', latest_chapter_time INTEGER NOT NULL DEFAULT 0,
	last_check_time INTEGER NOT NULL DEFAULT 0, last_check_count INTEGER NOT NULL DEFAULT 0,
	total_chapter_num INTEGER NOT NULL DEFAULT 0,
	dur_chapter_title TEXT NOT NULL DEFAULT '', dur_chapter_index INTEGER NOT NULL DEFAULT 0,
	dur_chapter_pos INTEGER NOT NULL DEFAULT 0, dur_chapter_time INTEGER NOT NULL DEFAULT 0,
	word_count TEXT NOT NULL DEFAULT '', can_update INTEGER NOT NULL DEFAULT 1,
	sort INTEGER NOT NULL DEFAULT 0, origin_order INTEGER NOT NULL DEFAULT 0,
	variable TEXT NOT NULL DEFAULT '', read_config TEXT NOT NULL DEFAULT '',
	sync_time INTEGER NOT NULL DEFAULT 0, extra TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX books_name_author ON books(name, author);

CREATE TABLE chapters (
	book_url TEXT NOT NULL REFERENCES books(url) ON DELETE CASCADE ON UPDATE CASCADE,
	url TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', is_volume INTEGER NOT NULL DEFAULT 0,
	base_url TEXT NOT NULL DEFAULT '', idx INTEGER NOT NULL,
	is_vip INTEGER NOT NULL DEFAULT 0, is_pay INTEGER NOT NULL DEFAULT 0,
	resource_url TEXT NOT NULL DEFAULT '', tag TEXT NOT NULL DEFAULT '',
	word_count TEXT NOT NULL DEFAULT '', start INTEGER NOT NULL DEFAULT 0, end INTEGER NOT NULL DEFAULT 0,
	start_fragment TEXT NOT NULL DEFAULT '', end_fragment TEXT NOT NULL DEFAULT '',
	variable TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (book_url, url)
) WITHOUT ROWID;
CREATE UNIQUE INDEX chapters_index ON chapters(book_url, idx);

CREATE TABLE chapter_contents (
	book_url TEXT NOT NULL REFERENCES books(url) ON DELETE CASCADE ON UPDATE CASCADE,
	url TEXT NOT NULL, content TEXT NOT NULL, time INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (book_url, url)
);

CREATE TABLE search_books (
	url TEXT PRIMARY KEY, origin TEXT NOT NULL REFERENCES book_sources(url) ON DELETE CASCADE ON UPDATE CASCADE,
	origin_name TEXT NOT NULL DEFAULT '', origin_order INTEGER NOT NULL DEFAULT 0,
	type INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT '', cover_url TEXT NOT NULL DEFAULT '', intro TEXT NOT NULL DEFAULT '',
	word_count TEXT NOT NULL DEFAULT '', latest_chapter_title TEXT NOT NULL DEFAULT '',
	toc_url TEXT NOT NULL DEFAULT '', time INTEGER NOT NULL DEFAULT 0, variable TEXT NOT NULL DEFAULT ''
);
CREATE INDEX search_books_origin ON search_books(origin);

CREATE TABLE search_keywords (word TEXT PRIMARY KEY, uses INTEGER NOT NULL DEFAULT 1, last_use INTEGER NOT NULL DEFAULT 0);
CREATE TABLE cookies (domain TEXT PRIMARY KEY, cookie TEXT NOT NULL);
CREATE TABLE cache (key TEXT PRIMARY KEY, value BLOB, deadline INTEGER NOT NULL DEFAULT 0);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE txt_toc_rules (
	id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', rule TEXT NOT NULL DEFAULT '',
	example TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT -1, enabled INTEGER NOT NULL DEFAULT 1
);

-- The tables below have no screens yet. They exist so that a backup from
-- Android can be taken in without losing anything.
CREATE TABLE book_groups (
	id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', cover TEXT NOT NULL DEFAULT '',
	sort INTEGER NOT NULL DEFAULT 0, enable_refresh INTEGER NOT NULL DEFAULT 1,
	show INTEGER NOT NULL DEFAULT 1, book_sort INTEGER NOT NULL DEFAULT -1, extra TEXT NOT NULL DEFAULT ''
);
CREATE TABLE bookmarks (
	time INTEGER PRIMARY KEY, book_name TEXT NOT NULL DEFAULT '', book_author TEXT NOT NULL DEFAULT '',
	chapter_index INTEGER NOT NULL DEFAULT 0, chapter_pos INTEGER NOT NULL DEFAULT 0,
	chapter_name TEXT NOT NULL DEFAULT '', book_text TEXT NOT NULL DEFAULT '',
	content TEXT NOT NULL DEFAULT '', extra TEXT NOT NULL DEFAULT ''
);
CREATE INDEX bookmarks_book ON bookmarks(book_name, book_author);
CREATE TABLE replace_rules (
	id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', grp TEXT NOT NULL DEFAULT '',
	pattern TEXT NOT NULL DEFAULT '', replacement TEXT NOT NULL DEFAULT '', scope TEXT NOT NULL DEFAULT '',
	scope_title INTEGER NOT NULL DEFAULT 0, scope_content INTEGER NOT NULL DEFAULT 1,
	exclude_scope TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1,
	is_regex INTEGER NOT NULL DEFAULT 1, timeout_ms INTEGER NOT NULL DEFAULT 3000,
	sort INTEGER NOT NULL DEFAULT 0, extra TEXT NOT NULL DEFAULT ''
);
CREATE TABLE read_records (
	device_id TEXT NOT NULL, book_name TEXT NOT NULL, read_time INTEGER NOT NULL DEFAULT 0,
	last_read INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (device_id, book_name)
);
CREATE TABLE dict_rules (
	name TEXT PRIMARY KEY, url_rule TEXT NOT NULL DEFAULT '', show_rule TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1, sort INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE backup_passthrough (name TEXT PRIMARY KEY, data BLOB NOT NULL, time INTEGER NOT NULL DEFAULT 0);
`, `
-- Internal generations for guarded offline-cache writes. The rows are kept
-- after a book is deleted so a late write cannot match a new book at the same
-- address.
CREATE TABLE cache_versions (
	book_url TEXT PRIMARY KEY,
	version INTEGER NOT NULL DEFAULT 0
);
`, `
ALTER TABLE dict_rules ADD COLUMN extra TEXT NOT NULL DEFAULT '';
`, `
CREATE TABLE chapter_same_title_disabled (
	book_url TEXT NOT NULL,
	chapter_url TEXT NOT NULL,
	PRIMARY KEY (book_url, chapter_url),
	FOREIGN KEY (book_url) REFERENCES books(url) ON DELETE CASCADE ON UPDATE CASCADE
);
`, `
ALTER TABLE txt_toc_rules ADD COLUMN extra TEXT NOT NULL DEFAULT '';
`, `
CREATE TABLE rule_subs (
	id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '',
	type INTEGER NOT NULL DEFAULT 0, custom_order INTEGER NOT NULL DEFAULT 0,
	auto_update INTEGER NOT NULL DEFAULT 0, update_time INTEGER NOT NULL DEFAULT 0,
	extra TEXT NOT NULL DEFAULT ''
);
`}
