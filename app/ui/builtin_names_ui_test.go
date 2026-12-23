package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/backup"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

var builtinGroupNames = []struct {
	id     int64
	zh, en string
}{
	{model.BookGroupAll, "全部", "All"},
	{model.BookGroupLocal, "本地", "Local"},
	{model.BookGroupAudio, "音频", "Audio"},
	{model.BookGroupNetNone, "网络未分组", "Online ungrouped"},
	{model.BookGroupLocalNone, "本地未分组", "Local ungrouped"},
	{model.BookGroupError, "更新失败", "Update failed"},
}

func storedGroup(t *testing.T, db *store.Store, id int64) *model.BookGroup {
	t.Helper()
	groups, err := db.BookGroups()
	if err != nil {
		t.Fatal(err)
	}
	g := findBookGroup(groups, id)
	if g == nil {
		t.Fatalf("group %d missing", id)
	}
	return g
}

func openGroupManager(t *testing.T, tt *myui.Tester, m locales.Messages) {
	t.Helper()
	click(t, tt, m.ShelfMoreOptions())
	click(t, tt, m.ShelfMenuManageGroups())
	settle(tt)
}

func wantFound(t *testing.T, tt *myui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("%q not shown; texts=%q", label, tt.Texts())
		}
	}
}

func TestBuiltinGroupNamesFollowLanguage(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "names.db"), nil)
	// A custom group stays as the user wrote it, even with a built-in name.
	if _, err := db.AddCustomBookGroup("音频", -1, true); err != nil {
		t.Fatal(err)
	}
	// A tab shows only while its group has books.
	for name, typ := range map[string]int{
		"失败书": model.BookText | model.BookUpdateError,
		"有声书": model.BookAudio,
		"硬盘书": model.BookText | model.BookLocal,
	} {
		saveShelfBook(t, app, db, shelfBookForTest(name, "http://names.test/"+name, "http://names.test", typ))
	}
	app.reloadBookGroups()
	tt := myui.NewTester(app.View, 1000, 1600)
	t.Cleanup(tt.Close)

	for _, lang := range []string{"zh-Hans", "en", "zh-Hans"} {
		tt.SetLocale(lang)
		settle(tt)
		m := locales.In(lang)
		name := func(i int) string {
			if lang == "en" {
				return builtinGroupNames[i].en
			}
			return builtinGroupNames[i].zh
		}
		for i, g := range builtinGroupNames {
			if g.id != model.BookGroupLocalNone { // hidden by default
				wantFound(t, tt, m.ShelfGroupTabA11y(name(i)))
			}
		}
		wantFound(t, tt, m.ShelfGroupTabA11y("音频"))

		click(t, tt, m.ShelfGroupTabA11y(name(1)))
		click(t, tt, m.ShelfRefreshTOC())
		settle(tt)
		if want := m.ShelfGroupRefreshDisabled(name(1)); !tt.HasText(want) {
			t.Errorf("%s: message %q missing: %q", lang, want, tt.Texts())
		}

		openGroupManager(t, tt, m)
		for i := range builtinGroupNames {
			if !tt.HasExactText(name(i)) {
				t.Errorf("%s: manager lacks %q: %q", lang, name(i), tt.Texts())
			}
			wantFound(t, tt, m.GroupShowA11y(name(i)), m.GroupMoveUpA11y(name(i)), m.GroupMoveDownA11y(name(i)), m.GroupEditA11y(name(i)))
		}
		if lang == "en" {
			for _, g := range builtinGroupNames {
				if g.zh != "音频" && tt.HasExactText(g.zh) {
					t.Errorf("Chinese group name %q in the English UI: %q", g.zh, tt.Texts())
				}
			}
		}
		click(t, tt, m.GroupClose())
		settle(tt)
	}
	for _, g := range builtinGroupNames {
		if got := storedGroup(t, db, g.id).GroupName; got != g.zh {
			t.Errorf("stored name of group %d = %q, want %q", g.id, got, g.zh)
		}
	}
	assertCleanTester(t, tt)
}

func TestBuiltinGroupEditorKeepsStoredName(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "edit.db"), nil)
	saveShelfBook(t, app, db, shelfBookForTest("硬盘书", "http://edit.test/1", "http://edit.test", model.BookText|model.BookLocal))
	tt := myui.NewTester(app.View, 1000, 1600)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	en, zh := locales.In("en"), locales.In("zh-Hans")

	openEditor := func(m locales.Messages, name string) {
		t.Helper()
		// The last groups are below the edge of the list.
		tt.Scroll(myui.Point{X: 500, Y: 800}, 0, -3000)
		settle(tt)
		for range 20 {
			if tt.Click(m.GroupEditA11y(name)) == nil {
				break
			}
			tt.Scroll(myui.Point{X: 500, Y: 800}, 0, 80)
			settle(tt)
		}
		settle(tt)
		if err := tt.Focus(m.GroupNameLabel()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := tt.TextInputState().Text; got != name {
			t.Fatalf("editor filled with %q, want %q", got, name)
		}
	}
	openGroupManager(t, tt, en)

	// Saving other settings leaves every stored name alone.
	for _, g := range builtinGroupNames {
		openEditor(en, g.en)
		click(t, tt, en.ShelfSortAuthor())
		click(t, tt, en.GroupSave())
		settle(tt)
		if got := storedGroup(t, db, g.id); got.GroupName != g.zh || got.BookSort != model.BookshelfSortAuthor {
			t.Errorf("saved unchanged: name %q sort %d, want %q sorted by author", got.GroupName, got.BookSort, g.zh)
		}
		if want := en.GroupSaved(g.en); !tt.HasText(want) {
			t.Errorf("message %q missing: %q", want, tt.Texts())
		}
	}

	// Also when the language changes while the editor is open.
	openEditor(en, "All")
	tt.SetLocale("zh-Hans")
	settle(tt)
	click(t, tt, zh.GroupSave())
	settle(tt)
	if got := storedGroup(t, db, model.BookGroupAll).GroupName; got != "全部" {
		t.Errorf("stored name after a language change = %q", got)
	}
	if want := zh.GroupSaved("全部"); !tt.HasText(want) {
		t.Errorf("message %q missing: %q", want, tt.Texts())
	}

	// A name the user chose shows as it is in both languages.
	tt.SetLocale("en")
	settle(tt)
	openEditor(en, "Local")
	setReplaceField(t, tt, en.GroupNameLabel(), "My files")
	click(t, tt, en.GroupSave())
	settle(tt)
	if got := storedGroup(t, db, model.BookGroupLocal).GroupName; got != "My files" {
		t.Errorf("renamed group stored as %q", got)
	}
	for _, lang := range []string{"en", "zh-Hans"} {
		tt.SetLocale(lang)
		settle(tt)
		m := locales.In(lang)
		wantFound(t, tt, m.GroupEditA11y("My files"), m.ShelfGroupTabA11y("My files"))
	}
	assertCleanTester(t, tt)
}

func TestLocalBookAuthorFollowsLanguage(t *testing.T) {
	dir := t.TempDir()
	txt := filepath.Join(dir, "山谷.txt")
	if err := os.WriteFile(txt, []byte("第一章 晨雾\n晨雾弥漫在山谷之间。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "author.db"), func(string, []string) ([]string, error) {
		return []string{txt}, nil
	})
	// An online book that really has this author is not touched.
	online := shelfBookForTest("在线书", "http://author.test/1", "http://author.test", model.BookText)
	online.Author, online.LatestChapterTitle = local.DefaultTXTAuthor, ""
	saveShelfBook(t, app, db, online)
	tt := myui.NewTester(app.View, 420, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	settle(tt)

	importTXT := func() *model.Book {
		t.Helper()
		click(t, tt, locales.In("en").ShelfImportLocal())
		var book *model.Book
		waitUntil(t, tt, 5*time.Second, "book imported", func() bool {
			book, _ = db.BookByName("山谷", local.DefaultTXTAuthor)
			return book != nil && !app.shelfBusy.Peek() && tt.HasText("山谷")
		})
		return book
	}
	book := importTXT()
	bm := model.NewBookmark(book.Name, book.Author, 0, 0, "第一章 晨雾", "晨雾")
	if err := db.SaveBookmark(bm); err != nil {
		t.Fatal(err)
	}

	count := func(text string) int {
		n := 0
		for _, s := range tt.Texts() {
			if s == text || strings.HasPrefix(s, text+" · ") {
				n++
			}
		}
		return n
	}
	for _, c := range []struct{ lang, author, other string }{
		{"zh-Hans", "本地书籍", "Local book"},
		{"en", "Local book", "本地书籍"},
	} {
		m := locales.In(c.lang)
		tt.SetLocale(c.lang)
		settle(tt)

		// List: the row and the drawn cover, for the local and the online book.
		app.setShelfLayout(model.BookshelfLayoutList)
		settle(tt)
		wantLocal, wantOnline := 2, 2
		if c.lang == "zh-Hans" {
			wantLocal, wantOnline = 4, 0
		}
		if got, other := count(c.author), count(c.other); got != wantLocal || other != wantOnline {
			t.Errorf("%s list: %d×%q and %d×%q, want %d and %d; texts=%q", c.lang, got, c.author, other, c.other, wantLocal, wantOnline, tt.Texts())
		}
		// Grid: only the drawn covers.
		app.setShelfLayout(model.BookshelfLayout3)
		settle(tt)
		if got, other := count(c.author), count(c.other); got != wantLocal/2 || other != wantOnline/2 {
			t.Errorf("%s grid: %d×%q and %d×%q; texts=%q", c.lang, got, c.author, other, c.other, tt.Texts())
		}

		app.openDetail(book, true)
		waitUntil(t, tt, 3*time.Second, "detail", func() bool { return tt.HasText(m.DetailAuthor(c.author)) })
		tt.Key(0, myui.KeyEscape)
		settle(tt)

		app.tab.Set(TabSettings)
		app.openAllBookmarks()
		waitUntil(t, tt, 3*time.Second, "bookmark header", func() bool { return tt.HasExactText("山谷(" + c.author + ")") })
		app.closeAllBookmarks()
		app.tab.Set(TabShelf)
		settle(tt)
	}

	// Importing again in English still finds the same book.
	importTXT()
	books, err := db.Books()
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 2 {
		t.Errorf("%d books after importing again, want 2", len(books))
	}
	assertCleanTester(t, tt)
}

func TestBackupFromEnglishUIKeepsChineseNames(t *testing.T) {
	app, _, _, _ := newBackupTestApp(t, nil)
	txt := filepath.Join(t.TempDir(), "山谷.txt")
	if err := os.WriteFile(txt, []byte("第一章 晨雾\n晨雾弥漫在山谷之间。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var saved []byte
	app.cfg.SaveFile = func(name string, data []byte) (string, error) {
		saved = slices.Clone(data)
		return name, nil
	}
	tt := myui.NewTester(app.View, 1000, 1600)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	en := locales.In("en")
	app.ImportLocalFiles([]string{txt})
	waitUntil(t, tt, 5*time.Second, "book imported", func() bool { return tt.HasText("Local book") })

	openGroupManager(t, tt, en)
	click(t, tt, en.GroupEditA11y("All"))
	settle(tt)
	click(t, tt, en.GroupSave())
	settle(tt)
	click(t, tt, en.GroupClose())
	settle(tt)

	app.backup.backupToLocalFile()
	waitUntil(t, tt, 5*time.Second, "backup saved", func() bool { return tt.HasText(en.BackupSavedLocalToast()) })
	parsed, err := backup.Parse(saved)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range builtinGroupNames {
		if !slices.ContainsFunc(parsed.BookGroups, func(g backup.BookGroupRecord) bool { return g.GroupID == want.id && g.GroupName == want.zh }) {
			t.Errorf("backup lacks group %d named %q", want.id, want.zh)
		}
	}
	if len(parsed.Books) != 1 || parsed.Books[0].Author != "本地书籍" {
		t.Errorf("backup books = %+v", parsed.Books)
	}
}

func TestLocalAuthorLabels(t *testing.T) {
	var shown, online string
	author := myui.NewSignal("")
	tt := myui.NewTester(func() {
		myui.Text(func() string {
			shown = bookAuthorLabel(&model.Book{Origin: model.LocalOrigin, Type: model.BookText | model.BookLocal, Author: author.Get()})
			online = bookAuthorLabel(&model.Book{Origin: "https://a.example", Author: author.Get()})
			return shown
		})
	}, 360, 200)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	for stored, want := range map[string]string{
		local.DefaultTXTAuthor: "Local book", local.DefaultEPUBAuthor: "Unknown author", "鲁迅": "鲁迅",
	} {
		author.Set(stored)
		settle(tt)
		if shown != want || !tt.HasText(want) {
			t.Errorf("local book by %q shows %q, want %q", stored, shown, want)
		}
		if online != stored {
			t.Errorf("online book by %q shows %q", stored, online)
		}
	}
}
