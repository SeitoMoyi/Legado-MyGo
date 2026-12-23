package store

import (
	"database/sql"
	"errors"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

type bookRow struct{ variable, config, extra string }

func bookColumns(b *model.Book, r *bookRow) []column {
	return []column{
		{"url", &b.URL}, {"toc_url", &b.TocURL}, {"origin", &b.Origin}, {"origin_name", &b.OriginName},
		{"name", &b.Name}, {"author", &b.Author}, {"kind", &b.Kind}, {"custom_tag", &b.CustomTag},
		{"cover_url", &b.CoverURL}, {"custom_cover_url", &b.CustomCoverURL}, {"intro", &b.Intro},
		{"custom_intro", &b.CustomIntro}, {"charset", &b.Charset}, {"type", &b.Type}, {"grp", &b.Group},
		{"latest_chapter_title", &b.LatestChapterTitle}, {"latest_chapter_time", &b.LatestChapterTime},
		{"last_check_time", &b.LastCheckTime}, {"last_check_count", &b.LastCheckCount},
		{"total_chapter_num", &b.TotalChapterNum}, {"dur_chapter_title", &b.DurChapterTitle},
		{"dur_chapter_index", &b.DurChapterIndex}, {"dur_chapter_pos", &b.DurChapterPos},
		{"dur_chapter_time", &b.DurChapterTime}, {"word_count", &b.WordCount}, {"can_update", &b.CanUpdate},
		{"sort", &b.Order}, {"origin_order", &b.OriginOrder}, {"variable", &r.variable},
		{"read_config", &r.config}, {"sync_time", &b.SyncTime}, {"extra", &r.extra},
	}
}

func scanBook(rows *sql.Rows) (*model.Book, error) {
	b, r := &model.Book{}, &bookRow{}
	if err := rows.Scan(pointers(bookColumns(b, r))...); err != nil {
		return nil, err
	}
	b.SetVariableJSON(r.variable)
	var err error
	if b.ReadConfig, err = model.ParseReadConfig(r.config); err != nil {
		return nil, err
	}
	if r.extra != "" {
		v, err := jre.ParseJSON(r.extra)
		if err != nil {
			return nil, err
		}
		b.Extra, _ = v.(*jre.Object)
	}
	return b, nil
}

func bookArgs(b *model.Book) []column {
	r := &bookRow{variable: b.VariableJSON()}
	if b.ReadConfig != nil {
		r.config = model.RuleJSON(b.ReadConfig)
	}
	if b.Extra != nil {
		r.extra = jre.JSON(b.Extra)
	}
	return bookColumns(b, r)
}

func (s *Store) books(where string, args ...any) ([]*model.Book, error) {
	cols := names(bookColumns(&model.Book{}, &bookRow{}), "")
	return query(s.db, "SELECT "+cols+" FROM books "+where, scanBook, args...)
}

// Books lists the shelf, the book read last first.
func (s *Store) Books() ([]*model.Book, error) {
	return s.books("ORDER BY dur_chapter_time DESC, rowid")
}

// Book returns nil when there is no such book.
func (s *Store) Book(url string) (*model.Book, error) { return first(s.books("WHERE url = ?", url)) }

// BookByName finds a book by its name and author.
func (s *Store) BookByName(name, author string) (*model.Book, error) {
	return first(s.books("WHERE name = ? AND author = ?", name, author))
}

// ErrDuplicateBook means another book has the same name and author.
var ErrDuplicateBook = errors.New("书架上已有同名同作者的书")

// SaveBook adds a book, or replaces the one with the same address.
func (s *Store) SaveBook(b *model.Book) error {
	return s.tx(func(tx *sql.Tx) error { return saveBook(tx, b) })
}

func saveBook(tx *sql.Tx, b *model.Book) error {
	var other string
	err := tx.QueryRow("SELECT url FROM books WHERE name = ? AND author = ? AND url <> ?", b.Name, b.Author, b.URL).Scan(&other)
	if err == nil {
		return ErrDuplicateBook
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var oldName, oldAuthor string
	err = tx.QueryRow("SELECT name, author FROM books WHERE url = ?", b.URL).Scan(&oldName, &oldAuthor)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !exists && b.Order == 0 {
		var minOrder int
		if err := tx.QueryRow("SELECT COALESCE(MIN(sort), 0) FROM books").Scan(&minOrder); err != nil {
			return err
		}
		b.Order = minOrder - 1
	}
	cols := bookArgs(b)
	_, err = tx.Exec(upsert("books", "url", cols), values(cols)...)
	if err != nil {
		return err
	}
	if oldName != "" || oldAuthor != "" {
		return RenameBookmarks(tx, oldName, oldAuthor, b.Name, b.Author)
	}
	return nil
}

// SaveRefreshedBook saves a book and its chapters after network work in one
// transaction. It rereads the row at oldURL and keeps the fields owned by the
// user or reader, copying them into b. It returns false without writing when
// the row was deleted or switched to another source meanwhile. When preUpdateJs
// changed b.URL, the row key moves in place so cached text follows it.
func (s *Store) SaveRefreshedBook(oldURL string, b *model.Book, chapters []*model.Chapter) (bool, error) {
	saved := false
	err := s.tx(func(tx *sql.Tx) error {
		cols := names(bookColumns(&model.Book{}, &bookRow{}), "")
		cur, err := first(query(tx, "SELECT "+cols+" FROM books WHERE url = ?", scanBook, oldURL))
		if err != nil {
			return err
		}
		if cur == nil || cur.Origin != b.Origin {
			return nil
		}
		b.CustomTag = cur.CustomTag
		b.CustomCoverURL = cur.CustomCoverURL
		b.CustomIntro = cur.CustomIntro
		b.Charset = cur.Charset
		b.Type = (b.Type &^ model.BookUpdateError) | (cur.Type & model.BookNotShelf)
		b.Group = cur.Group
		b.DurChapterTitle = cur.DurChapterTitle
		b.DurChapterIndex = cur.DurChapterIndex
		b.DurChapterPos = cur.DurChapterPos
		b.DurChapterTime = cur.DurChapterTime
		b.CanUpdate = cur.CanUpdate
		b.Order = cur.Order
		b.OriginOrder = cur.OriginOrder
		b.ReadConfig = cur.ReadConfig
		b.SyncTime = cur.SyncTime
		if b.URL == "" {
			b.URL = oldURL
		}
		if b.URL != oldURL {
			var n int
			if err := tx.QueryRow("SELECT count(*) FROM books WHERE url = ?", b.URL).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return ErrDuplicateBook
			}
			if _, err := tx.Exec("UPDATE books SET url = ? WHERE url = ?", b.URL, oldURL); err != nil {
				return err
			}
			for _, u := range []string{oldURL, b.URL} {
				if err := bumpCacheVersion(tx, u); err != nil {
					return err
				}
			}
		}
		if err := saveBook(tx, b); err != nil {
			return err
		}
		if err := replaceChapters(tx, b.URL, chapters); err != nil {
			return err
		}
		saved = true
		return nil
	})
	return saved, err
}

// MarkBookUpdateError sets only the update-error flag on the book at url.
func (s *Store) MarkBookUpdateError(url string) error {
	_, err := s.db.Exec("UPDATE books SET type = type | ? WHERE url = ?", model.BookUpdateError, url)
	return err
}

// SwitchBook puts b with its chapters in the place of the book at oldURL, all
// or nothing. The text kept of the old book goes with it.
func (s *Store) SwitchBook(oldURL string, b *model.Book, chapters []*model.Chapter) error {
	return s.tx(func(tx *sql.Tx) error {
		var oldName, oldAuthor string
		if err := tx.QueryRow("SELECT name, author FROM books WHERE url = ?", oldURL).Scan(&oldName, &oldAuthor); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if b.URL != oldURL {
			var n int
			if err := tx.QueryRow("SELECT count(*) FROM books WHERE url = ?", b.URL).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return ErrDuplicateBook
			}
		}
		for _, url := range []string{oldURL, b.URL} {
			if err := bumpCacheVersion(tx, url); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM books WHERE url = ?", oldURL); err != nil {
			return err
		}
		if err := saveBook(tx, b); err != nil {
			return err
		}
		if err := RenameBookmarks(tx, oldName, oldAuthor, b.Name, b.Author); err != nil {
			return err
		}
		return replaceChapters(tx, b.URL, chapters)
	})
}

// MoveLocalBook gives a local book another file address, name and origin name.
// Its chapters and reading progress stay with it.
func (s *Store) MoveLocalBook(oldURL, newURL, name, originName string) error {
	return s.tx(func(tx *sql.Tx) error {
		var oldName, oldAuthor string
		if err := tx.QueryRow("SELECT name, author FROM books WHERE url = ?", oldURL).Scan(&oldName, &oldAuthor); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		var n int
		err := tx.QueryRow(`SELECT count(*) FROM books WHERE url <> ?1 AND (url = ?2 OR
			(name = ?3 AND author = (SELECT author FROM books WHERE url = ?1)))`, oldURL, newURL, name).Scan(&n)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrDuplicateBook
		}
		_, err = tx.Exec("UPDATE books SET url = ?, name = ?, origin_name = ? WHERE url = ? AND origin = ?",
			newURL, name, originName, oldURL, model.LocalOrigin)
		if err != nil {
			return err
		}
		return RenameBookmarks(tx, oldName, oldAuthor, name, oldAuthor)
	})
}

// DeleteBook removes a book with its chapters and their text.
func (s *Store) DeleteBook(url string) error {
	return s.tx(func(tx *sql.Tx) error {
		if err := bumpCacheVersion(tx, url); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM books WHERE url = ?", url)
		return err
	})
}

// SaveProgress stores where the reader is; pos counts UTF-16 units.
func (s *Store) SaveProgress(url string, index, pos int, title string) error {
	_, err := s.db.Exec("UPDATE books SET dur_chapter_index = ?, dur_chapter_pos = ?, dur_chapter_title = ?, dur_chapter_time = ? WHERE url = ?",
		index, pos, title, now(), url)
	return err
}

func chapterColumns(c *model.Chapter, variable *string) []column {
	return []column{
		{"book_url", &c.BookURL}, {"url", &c.URL}, {"title", &c.Title}, {"is_volume", &c.IsVolume},
		{"base_url", &c.BaseURL}, {"idx", &c.Index}, {"is_vip", &c.IsVip}, {"is_pay", &c.IsPay},
		{"resource_url", &c.ResourceURL}, {"tag", &c.Tag}, {"word_count", &c.WordCount},
		{"start", &c.Start}, {"end", &c.End}, {"start_fragment", &c.StartFragmentID},
		{"end_fragment", &c.EndFragmentID}, {"variable", variable},
	}
}

func scanChapter(rows *sql.Rows) (*model.Chapter, error) {
	c, v := &model.Chapter{}, ""
	err := rows.Scan(pointers(chapterColumns(c, &v))...)
	c.SetVariableJSON(v)
	return c, err
}

func (s *Store) chapters(where string, args ...any) ([]*model.Chapter, error) {
	v := ""
	cols := names(chapterColumns(&model.Chapter{}, &v), "")
	return query(s.db, "SELECT "+cols+" FROM chapters "+where, scanChapter, args...)
}

// Chapters lists the chapters of a book in order.
func (s *Store) Chapters(bookURL string) ([]*model.Chapter, error) {
	return s.chapters("WHERE book_url = ? ORDER BY idx", bookURL)
}

// Chapter returns nil when the book has no chapter at that index.
func (s *Store) Chapter(bookURL string, index int) (*model.Chapter, error) {
	return first(s.chapters("WHERE book_url = ? AND idx = ?", bookURL, index))
}

// ReplaceChapters swaps the whole list. Text that was already fetched stays
// with the chapters that are still there.
func (s *Store) ReplaceChapters(bookURL string, list []*model.Chapter) error {
	return s.tx(func(tx *sql.Tx) error { return replaceChapters(tx, bookURL, list) })
}

func replaceChapters(tx *sql.Tx, bookURL string, list []*model.Chapter) error {
	if _, err := tx.Exec("DELETE FROM chapters WHERE book_url = ?", bookURL); err != nil {
		return err
	}
	v := ""
	st, err := tx.Prepare(upsert("chapters", "book_url, url", chapterColumns(&model.Chapter{}, &v)))
	if err != nil {
		return err
	}
	defer st.Close()
	for _, c := range list {
		c.BookURL = bookURL
		v := c.VariableJSON()
		if _, err := st.Exec(values(chapterColumns(c, &v))...); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM chapter_contents WHERE book_url = ? AND url NOT IN (SELECT url FROM chapters WHERE book_url = ?)", bookURL, bookURL)
	if err != nil {
		return err
	}
	_, err = tx.Exec("DELETE FROM chapter_same_title_disabled WHERE book_url = ? AND chapter_url NOT IN (SELECT url FROM chapters WHERE book_url = ?)", bookURL, bookURL)
	return err
}

// UpdateChapter saves what reading the text changed, such as the title.
func (s *Store) UpdateChapter(c *model.Chapter) error {
	_, err := s.db.Exec("UPDATE chapters SET title = ?, word_count = ?, variable = ?, resource_url = ?, tag = ?, is_vip = ?, is_pay = ? WHERE book_url = ? AND url = ?",
		c.Title, c.WordCount, c.VariableJSON(), c.ResourceURL, c.Tag, c.IsVip, c.IsPay, c.BookURL, c.URL)
	return err
}

// Content returns the saved text of a chapter.
func (s *Store) Content(c *model.Chapter) (text string, ok bool, err error) {
	err = s.db.QueryRow("SELECT content FROM chapter_contents WHERE book_url = ? AND url = ?", c.BookURL, c.URL).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return text, err == nil, err
}

// SaveContent keeps the text of a chapter for reading offline.
func (s *Store) SaveContent(c *model.Chapter, text string) error {
	return saveChapterContent(s.db, c.BookURL, c.URL, text)
}

func searchColumns(b *model.SearchBook, variable *string) []column {
	return []column{
		{"url", &b.URL}, {"origin", &b.Origin}, {"origin_name", &b.OriginName}, {"origin_order", &b.OriginOrder},
		{"type", &b.Type}, {"name", &b.Name}, {"author", &b.Author}, {"kind", &b.Kind}, {"cover_url", &b.CoverURL},
		{"intro", &b.Intro}, {"word_count", &b.WordCount}, {"latest_chapter_title", &b.LatestChapterTitle},
		{"toc_url", &b.TocURL}, {"time", &b.Time}, {"variable", variable},
	}
}

// SaveSearchBooks remembers search results.
func (s *Store) SaveSearchBooks(list ...*model.SearchBook) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, b := range list {
			v := b.VariableJSON()
			cols := searchColumns(b, &v)
			if _, err := tx.Exec(upsert("search_books", "url", cols), values(cols)...); err != nil {
				return err
			}
		}
		return nil
	})
}

// SearchBooks finds remembered results for a book, for changing its source.
func (s *Store) SearchBooks(name, author string) ([]*model.SearchBook, error) {
	v := ""
	return query(s.db, "SELECT "+names(searchColumns(&model.SearchBook{}, &v), "")+" FROM search_books WHERE name = ? AND author = ? ORDER BY origin_order",
		func(rows *sql.Rows) (*model.SearchBook, error) {
			b, v := &model.SearchBook{}, ""
			err := rows.Scan(pointers(searchColumns(b, &v))...)
			b.SetVariableJSON(v)
			return b, err
		}, name, author)
}
