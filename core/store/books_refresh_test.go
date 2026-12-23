package store

import (
	"errors"
	"testing"

	"legado-mygo/core/model"
)

func cloneBookForTest(t *testing.T, b *model.Book) *model.Book {
	t.Helper()
	cp, err := model.ParseBook(b.JSON())
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func TestSaveRefreshedBookKeepsUserAndReaderFields(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	orig := &model.Book{
		URL: "https://src.test/b/1", TocURL: "https://src.test/b/1/toc-old",
		Origin: "https://src.test", OriginName: "旧源名", Name: "旧书名", Author: "作者",
		Kind: "玄幻", CoverURL: "https://src.test/cover-old.jpg", Intro: "旧简介",
		Charset: "utf-8", Type: model.BookText | model.BookUpdateError,
		Group: 4, LatestChapterTitle: "第1章", TotalChapterNum: 1,
		DurChapterTitle: "第1章", DurChapterIndex: 0, DurChapterPos: 0, DurChapterTime: 100,
		WordCount: "10万", CanUpdate: true, Order: 3, OriginOrder: 7,
		ReadConfig: &model.ReadConfig{ReverseToc: true}, SyncTime: 555,
	}
	orig.SetVariableJSON(`{"k":"old"}`)
	if err := s.SaveBook(orig); err != nil {
		t.Fatal(err)
	}

	// Snapshot taken before network work starts.
	refreshed := cloneBookForTest(t, orig)
	refreshed.DurChapterTitle = "旧快照进度"
	refreshed.TotalChapterNum = 99 // simulate stale fields overwritten by Toc

	// Meanwhile the user and reader change their fields on the shelf row.
	cur := cloneBookForTest(t, orig)
	cur.CustomTag = "用户标签"
	cur.CustomCoverURL = "https://img.test/custom.jpg"
	cur.CustomIntro = "用户简介"
	cur.CanUpdate = false
	cur.Group = 128
	cur.Order = 42
	cur.SyncTime = 8888
	cur.ReadConfig = &model.ReadConfig{ReSegment: true, UseReplaceRule: nil}
	if err := s.SaveBook(cur); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(cur.URL, 12, 345, "第13章"); err != nil {
		t.Fatal(err)
	}
	cur.DurChapterIndex, cur.DurChapterPos, cur.DurChapterTitle = 12, 345, "第13章"
	savedBefore, _ := s.Book(cur.URL)
	cur.DurChapterTime = savedBefore.DurChapterTime

	// Refreshed source fields as Engine.Toc / Info produce them.
	refreshed.TocURL = "https://src.test/b/1/toc-new"
	refreshed.OriginName = "新源名"
	refreshed.Name = "新书名"
	refreshed.Kind = "仙侠"
	refreshed.CoverURL = "https://src.test/cover-new.jpg"
	refreshed.Intro = "新简介"
	refreshed.WordCount = "20万"
	refreshed.LatestChapterTitle = "第20章"
	refreshed.LatestChapterTime = 777
	refreshed.LastCheckTime = 778
	refreshed.LastCheckCount = 19
	refreshed.TotalChapterNum = 20
	refreshed.DurChapterTitle = "目录规则算出的标题"
	refreshed.CanUpdate = true // stale snapshot value; must be overridden by cur

	chs := []*model.Chapter{
		{BookURL: orig.URL, URL: "https://src.test/c/13", Title: "第13章", Index: 12},
		{BookURL: orig.URL, URL: "https://src.test/c/20", Title: "第20章", Index: 19},
	}
	oldChs := []*model.Chapter{
		{URL: "https://src.test/c/1", Title: "第1章", Index: 0},
	}
	if err := s.ReplaceChapters(cur.URL, oldChs); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(oldChs[0], "不该留下的正文"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(chs[0], "第十三章已缓存正文"); err != nil {
		t.Fatal(err)
	}

	ok, err := s.SaveRefreshedBook(orig.URL, refreshed, chs)
	if err != nil || !ok {
		t.Fatalf("SaveRefreshedBook = %v, %v", ok, err)
	}

	got, err := s.Book(orig.URL)
	if err != nil || got == nil {
		t.Fatalf("Book = %v, %v", got, err)
	}
	for _, b := range []*model.Book{got, refreshed} {
		if b.CustomTag != "用户标签" || b.CustomCoverURL != "https://img.test/custom.jpg" ||
			b.CustomIntro != "用户简介" || b.CanUpdate || b.Group != 128 || b.Order != 42 ||
			b.SyncTime != 8888 || b.OriginOrder != 7 || b.Charset != "utf-8" {
			t.Errorf("kept user fields lost: %+v", b)
		}
		if b.ReadConfig == nil || !b.ReadConfig.ReSegment || b.ReadConfig.ReverseToc {
			t.Errorf("ReadConfig = %+v, want cur's", b.ReadConfig)
		}
		if b.DurChapterIndex != 12 || b.DurChapterPos != 345 || b.DurChapterTitle != "第13章" ||
			b.DurChapterTime != cur.DurChapterTime {
			t.Errorf("progress overwritten: idx=%d pos=%d title=%q time=%d", b.DurChapterIndex, b.DurChapterPos, b.DurChapterTitle, b.DurChapterTime)
		}
		if b.Type&model.BookUpdateError != 0 {
			t.Errorf("BookUpdateError not cleared: %d", b.Type)
		}
		if b.Name != "新书名" || b.Intro != "新简介" || b.CoverURL != "https://src.test/cover-new.jpg" ||
			b.TocURL != "https://src.test/b/1/toc-new" || b.Kind != "仙侠" || b.WordCount != "20万" ||
			b.TotalChapterNum != 20 || b.LatestChapterTitle != "第20章" ||
			b.LatestChapterTime != 777 || b.LastCheckTime != 778 || b.LastCheckCount != 19 ||
			b.OriginName != "新源名" {
			t.Errorf("source fields not applied: %+v", b)
		}
	}

	list, _ := s.Chapters(orig.URL)
	if len(list) != 2 || list[0].URL != "https://src.test/c/13" || list[1].URL != "https://src.test/c/20" {
		t.Fatalf("chapters = %+v", list)
	}
	if txt, ok, _ := s.Content(&model.Chapter{BookURL: orig.URL, URL: "https://src.test/c/13"}); !ok || txt != "第十三章已缓存正文" {
		t.Errorf("surviving cached text = %q, %v", txt, ok)
	}
	if _, ok, _ := s.Content(&model.Chapter{BookURL: orig.URL, URL: "https://src.test/c/1"}); ok {
		t.Error("removed chapter text not pruned")
	}
}

func TestSaveRefreshedBookDeletedAndOriginChanged(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := &model.Book{URL: "https://src.test/a", TocURL: "https://src.test/a", Origin: "https://src.test", Name: "书", Author: "甲", CanUpdate: true}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBook(b.URL); err != nil {
		t.Fatal(err)
	}
	chs := []*model.Chapter{{URL: "https://src.test/c/1", Title: "第1章"}}
	if ok, err := s.SaveRefreshedBook(b.URL, b, chs); err != nil || ok {
		t.Fatalf("deleted row: ok=%v err=%v, want false, nil", ok, err)
	}
	if got, _ := s.Book(b.URL); got != nil {
		t.Fatal("deleted book came back")
	}
	if ch, _ := s.Chapters(b.URL); len(ch) != 0 {
		t.Fatalf("chapters written for deleted book: %d", len(ch))
	}
	if err := s.MarkBookUpdateError(b.URL); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Book(b.URL); got != nil {
		t.Fatal("MarkBookUpdateError recreated a deleted book")
	}

	// Source switched meanwhile (same book URL, new origin).
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	switched := cloneBookForTest(t, b)
	switched.Origin = "https://other.test"
	switched.Name = "切换来源后的书"
	if err := s.SaveBook(switched); err != nil {
		t.Fatal(err)
	}
	stale := cloneBookForTest(t, b)
	stale.Name = "旧来源网络结果"
	ok, err := s.SaveRefreshedBook(b.URL, stale, chs)
	if err != nil || ok {
		t.Fatalf("origin changed: ok=%v err=%v, want false, nil", ok, err)
	}
	got, _ := s.Book(b.URL)
	if got == nil || got.Origin != "https://other.test" || got.Name != "切换来源后的书" {
		t.Fatalf("source-switched row modified: %+v", got)
	}
	if ch, _ := s.Chapters(b.URL); len(ch) != 0 {
		t.Fatal("chapters replaced after source switch")
	}
}

func TestSaveRefreshedBookURLChangeAndDuplicates(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := &model.Book{URL: "https://src.test/old", TocURL: "https://src.test/old", Origin: "https://src.test", Name: "原名", Author: "作者", CanUpdate: true}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	ch1 := &model.Chapter{URL: "https://src.test/c/1", Title: "第一章", Index: 0}
	ch2 := &model.Chapter{URL: "https://src.test/c/2", Title: "第二章", Index: 1}
	if err := s.ReplaceChapters(b.URL, []*model.Chapter{ch1, ch2}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(ch1, "已缓存第一章正文"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContent(ch2, "将被替换的第二章正文"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBookmark(&model.Bookmark{BookName: "原名", BookAuthor: "作者", ChapterIndex: 0, ChapterName: "第一章"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(b.URL, 3, 77, "读到一半"); err != nil {
		t.Fatal(err)
	}

	// preUpdateJs changed bookUrl and TocURL; Info/Toc also renamed the book.
	refreshed := cloneBookForTest(t, b)
	refreshed.URL = "https://src.test/new"
	refreshed.TocURL = "https://src.test/new-toc"
	refreshed.Name = "新名"
	newCh1 := &model.Chapter{URL: "https://src.test/c/1", Title: "第一章", Index: 0}
	newCh3 := &model.Chapter{URL: "https://src.test/c/3", Title: "第三章", Index: 1}
	ok, err := s.SaveRefreshedBook(b.URL, refreshed, []*model.Chapter{newCh1, newCh3})
	if err != nil || !ok {
		t.Fatalf("URL change save = %v, %v", ok, err)
	}
	if old, _ := s.Book(b.URL); old != nil {
		t.Fatal("row at old URL still present")
	}
	got, _ := s.Book("https://src.test/new")
	if got == nil || got.Name != "新名" || got.TocURL != "https://src.test/new-toc" {
		t.Fatalf("row at new URL = %+v", got)
	}
	if got.DurChapterIndex != 3 || got.DurChapterPos != 77 || got.DurChapterTitle != "读到一半" {
		t.Errorf("progress lost after URL change: %+v", got)
	}
	if refreshed.DurChapterIndex != 3 {
		t.Errorf("kept values not copied into passed book: %+v", refreshed.DurChapterIndex)
	}
	chs, _ := s.Chapters("https://src.test/new")
	if len(chs) != 2 || chs[0].BookURL != "https://src.test/new" {
		t.Fatalf("chapters at new URL = %+v", chs)
	}
	if txt, ok, _ := s.Content(&model.Chapter{BookURL: "https://src.test/new", URL: "https://src.test/c/1"}); !ok || txt != "已缓存第一章正文" {
		t.Errorf("cached text not carried to new URL: %q, %v", txt, ok)
	}
	if _, ok, _ := s.Content(&model.Chapter{BookURL: "https://src.test/new", URL: "https://src.test/c/2"}); ok {
		t.Error("stale chapter text kept after URL change")
	}
	bms, _ := s.BookmarksFor("新名", "作者")
	if len(bms) != 1 {
		t.Fatalf("bookmarks not renamed: %+v", bms)
	}

	// New URL already belongs to another book: reject without touching either.
	other := &model.Book{URL: "https://src.test/taken", Origin: "https://src.test", Name: "别的书", Author: "乙"}
	if err := s.SaveBook(other); err != nil {
		t.Fatal(err)
	}
	collide := cloneBookForTest(t, got)
	collide.URL = other.URL
	if ok, err := s.SaveRefreshedBook(got.URL, collide, []*model.Chapter{{URL: "x", Title: "x"}}); !errors.Is(err, ErrDuplicateBook) || ok {
		t.Fatalf("colliding URL = %v, %v, want ErrDuplicateBook", ok, err)
	}
	if still, _ := s.Book("https://src.test/new"); still == nil {
		t.Fatal("original row lost after failed URL collision")
	}
	if o, _ := s.Book(other.URL); o == nil || o.Name != "别的书" {
		t.Fatal("other book overwritten by URL collision")
	}

	// Duplicate name+author still rejected and rolls back URL change.
	collideName := cloneBookForTest(t, got)
	collideName.URL = "https://src.test/free"
	collideName.Name = "别的书"
	collideName.Author = "乙"
	if ok, err := s.SaveRefreshedBook(got.URL, collideName, nil); !errors.Is(err, ErrDuplicateBook) || ok {
		t.Fatalf("duplicate name+author = %v, %v, want ErrDuplicateBook", ok, err)
	}
	if atFree, _ := s.Book("https://src.test/free"); atFree != nil {
		t.Fatal("failed duplicate transaction left row at new URL")
	}
	if still, _ := s.Book(got.URL); still == nil || still.Name != "新名" {
		t.Fatal("original row changed by failed duplicate transaction")
	}
}

func TestMarkBookUpdateErrorOnlyTouchesFlag(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := &model.Book{
		URL: "https://src.test/m", Origin: "https://src.test", Name: "书", Author: "作者",
		Type: model.BookText | model.BookAudio, Group: 16, CanUpdate: false,
		DurChapterIndex: 5, DurChapterPos: 99, CustomTag: "tag",
	}
	if err := s.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkBookUpdateError(b.URL); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Book(b.URL)
	if got == nil || got.Type&model.BookUpdateError == 0 || got.Type&model.BookAudio == 0 {
		t.Fatalf("Type after MarkBookUpdateError = %d", got.Type)
	}
	if got.Group != 16 || got.CanUpdate || got.DurChapterIndex != 5 || got.DurChapterPos != 99 || got.CustomTag != "tag" {
		t.Fatalf("other fields changed: %+v", got)
	}
}
