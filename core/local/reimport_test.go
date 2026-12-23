package local

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func customizeLocalBook(t *testing.T, db *store.Store, b *model.Book) *model.Book {
	t.Helper()
	pageAnim := 2
	useReplace := false
	val1, val2 := "林舟", "南港"
	extra, err := jre.ParseJSON(`{"futureField":"keep-me","futureNum":7}`)
	if err != nil {
		t.Fatal(err)
	}
	b.Name = "用户改过的书名"
	b.Author = "用户改过的作者"
	b.Kind = "标签甲,标签乙"
	b.CustomTag = "自定义标签"
	b.CoverURL = "file:///covers/file.jpg"
	b.CustomCoverURL = "file:///covers/user-custom.jpg"
	b.Intro = "文件自带简介"
	b.CustomIntro = "用户写的简介"
	b.Group = 1<<9 | 1<<4
	b.Order = -23
	b.OriginOrder = 11
	b.LastCheckCount = 4
	b.SyncTime = 1700000123456
	b.DurChapterTime = 1700000999999
	b.ReadConfig = &model.ReadConfig{
		ReverseToc:       true,
		PageAnim:         &pageAnim,
		ReSegment:        true,
		ImageStyle:       "full",
		UseReplaceRule:   &useReplace,
		DelTag:           3,
		TTSEngine:        "custom-tts",
		SplitLongChapter: false,
	}
	b.PutVariable("hero", &val1)
	b.PutVariable("city", &val2)
	b.Extra, _ = extra.(*jre.Object)
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}
	stored, err := db.Book(b.URL)
	if err != nil || stored == nil {
		t.Fatalf("reload book: %v", err)
	}
	return stored
}

func assertSameWholeBook(t *testing.T, want, got *model.Book) {
	t.Helper()
	// Copy the fields that legitimately refresh from the file onto want, then
	// compare the complete records (JSON covers every stored column, variable
	// and Extra).
	want.TotalChapterNum = got.TotalChapterNum
	want.LatestChapterTitle = got.LatestChapterTitle
	want.LatestChapterTime = got.LatestChapterTime
	want.LastCheckTime = got.LastCheckTime
	want.WordCount = got.WordCount
	if want.JSON() != got.JSON() || !reflect.DeepEqual(want.ReadConfig, got.ReadConfig) ||
		want.VariableJSON() != got.VariableJSON() {
		t.Fatalf("book record changed beyond file-derived fields:\nwant %s\ngot  %s", want.JSON(), got.JSON())
	}
}

func TestReimportTXTPreservesWholeRecordAndChosenRule(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "mixed.txt")
	content := "开篇引言内容\n第1章 默认规则的标题甲\n正文甲\n第2章 默认规则的标题乙\n正文乙\n" +
		"※甲卷※\n甲卷正文\n※乙卷※\n乙卷正文\n※丙卷※\n丙卷正文\n※丁卷※\n丁卷正文\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	first, _, err := ImportToStore(db, path)
	if err != nil {
		t.Fatal(err)
	}
	if first.TocURL == "" || first.TocURL == `^※.+※$` {
		t.Fatalf("precondition: initial import should auto-detect a non-custom rule, got %q", first.TocURL)
	}
	customRule := `^※.+※$`
	b := first
	b.TocURL = customRule
	b.DurChapterIndex = 2
	b.DurChapterPos = 57
	b.DurChapterTitle = "※乙卷※"
	before := customizeLocalBook(t, db, b)
	before.DurChapterTitle = "※乙卷※"
	if err := db.SaveBook(before); err != nil {
		t.Fatal(err)
	}
	before, _ = db.Book(b.URL)

	after, chs, err := ImportToStore(db, path)
	if err != nil {
		t.Fatalf("re-import failed: %v", err)
	}
	var titles []string
	for _, ch := range chs {
		titles = append(titles, ch.Title)
	}
	wantTitles := []string{"前言", "※甲卷※", "※乙卷※", "※丙卷※", "※丁卷※"}
	if !reflect.DeepEqual(titles, wantTitles) {
		t.Fatalf("re-import chapters = %q, want %q (chosen rule not used)", titles, wantTitles)
	}
	if after.TocURL != customRule || after.DurChapterIndex != 2 || after.DurChapterPos != 57 || after.DurChapterTitle != "※乙卷※" {
		t.Fatalf("re-import progress/rule mismatch: TocURL=%q idx=%d pos=%d title=%q", after.TocURL, after.DurChapterIndex, after.DurChapterPos, after.DurChapterTitle)
	}
	stored, err := db.Book(b.URL)
	if err != nil {
		t.Fatal(err)
	}
	assertSameWholeBook(t, before, after)
	assertSameWholeBook(t, before, stored)

	// Explicit empty TocURL (user chose size chunking) must not be re-detected.
	after.TocURL = ""
	after.DurChapterIndex = 0
	if err := db.SaveBook(after); err != nil {
		t.Fatal(err)
	}
	emptyBefore, _ := db.Book(b.URL)
	after2, sizeChs, err := ImportToStore(db, path)
	if err != nil {
		t.Fatal(err)
	}
	if after2.TocURL != "" {
		t.Fatalf("empty TocURL was re-detected as %q", after2.TocURL)
	}
	for _, ch := range sizeChs {
		if strings.HasSuffix(ch.Title, "标题甲") || strings.HasSuffix(ch.Title, "标题乙") {
			t.Fatalf("chapters split with auto-detected rule instead of size: %+v", sizeChs)
		}
	}
	if len(sizeChs) == 0 || sizeChs[0].Title != "第1章" {
		t.Fatalf("unexpected size chunk chapters: %+v", sizeChs)
	}
	assertSameWholeBook(t, emptyBefore, after2)
}

func TestReimportEPUBPreservesWholeRecord(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	p := filepath.Join(dir, "reimport.epub")
	writeTestEPUB(t, p, true)
	b, _, err := ImportToStore(db, p)
	if err != nil {
		t.Fatal(err)
	}
	b.DurChapterIndex = 2
	b.DurChapterPos = 42
	b.DurChapterTitle = "第三回 归途"
	before := customizeLocalBook(t, db, b)
	before.DurChapterTitle = "第三回 归途"
	if err := db.SaveBook(before); err != nil {
		t.Fatal(err)
	}
	before, _ = db.Book(b.URL)

	after, _, err := ImportToStore(db, p)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := db.Book(b.URL)
	assertSameWholeBook(t, before, after)
	assertSameWholeBook(t, before, stored)
	if after.DurChapterIndex != 2 || after.DurChapterPos != 42 {
		t.Fatalf("EPUB progress lost: %+v", after)
	}
}

func TestReimportFewerChaptersClampsIndex(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "shrink.txt")
	if err := os.WriteFile(path, []byte("第1章 一\n甲\n第2章 二\n乙\n第3章 三\n丙\n第4章 四\n丁\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, chs, err := ImportToStore(db, path)
	if err != nil || len(chs) != 4 {
		t.Fatalf("initial import: chs=%d err=%v", len(chs), err)
	}
	b.DurChapterIndex = 3
	b.DurChapterPos = 88
	b.DurChapterTitle = chs[3].Title
	b.DurChapterTime = 1700000555555
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("第1章 新一\n新正文一\n第2章 新二\n新正文二\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, chs2, err := ImportToStore(db, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(chs2) != 2 || after.TotalChapterNum != 2 || after.DurChapterIndex != 1 || after.DurChapterPos != 0 {
		t.Fatalf("shrink clamp failed: total=%d idx=%d pos=%d chs=%d", after.TotalChapterNum, after.DurChapterIndex, after.DurChapterPos, len(chs2))
	}
	if after.DurChapterTime != 1700000555555 {
		t.Fatalf("DurChapterTime changed on re-import: %d", after.DurChapterTime)
	}
}

func TestImportToStoreBookLookupErrorDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "lookup.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	path := filepath.Join(dir, "书.txt")
	if err := os.WriteFile(path, []byte("第1章 起\n正文\n第2章 落\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _, err := ImportToStore(db, path)
	if err != nil {
		t.Fatal(err)
	}
	b.Name = "绝不能被覆盖的书名"
	b.Group = 77
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("UPDATE books SET read_config = ? WHERE url = ?", "{broken json", b.URL); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ImportToStore(db, path); err == nil {
		t.Fatal("expected db.Book lookup error to fail re-import")
	}
	if _, err := raw.Exec("UPDATE books SET read_config = '' WHERE url = ?", b.URL); err != nil {
		t.Fatal(err)
	}
	kept, err := db.Book(b.URL)
	if err != nil || kept == nil {
		t.Fatalf("book missing after failed lookup: %v", err)
	}
	if kept.Name != "绝不能被覆盖的书名" || kept.Group != 77 {
		t.Fatalf("failed lookup overwrote existing book: name=%q group=%d", kept.Name, kept.Group)
	}
}

func TestImportToStorePersistentReadOnlySourceTwice(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	src := filepath.Join(dir, "readonly.txt")
	if err := os.WriteFile(src, []byte("第1章 起\n旧内容\n第2章 承\n旧内容二\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o444); err != nil {
		t.Fatal(err)
	}
	b1, chs1, err := ImportToStorePersistent(db, src, dataDir)
	if err != nil || len(chs1) != 2 {
		t.Fatalf("first import of read-only source failed: chs=%d err=%v", len(chs1), err)
	}
	durable := b1.URL
	fi, err := os.Stat(durable)
	if err != nil || fi.Mode().Perm()&0o200 == 0 {
		t.Fatalf("durable copy is not owner-writable: mode=%v err=%v", fi, err)
	}

	// Simulate an old version's read-only durable copy, and a read-only source.
	if err := os.Chmod(durable, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("第1章 新起\n新内容\n第2章 新承\n新内容二\n第3章 新转\n新内容三\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o444); err != nil {
		t.Fatal(err)
	}
	b2, chs2, err := ImportToStorePersistent(db, src, dataDir)
	if err != nil {
		t.Fatalf("second import over read-only copy failed: %v", err)
	}
	if b2.URL != durable || len(chs2) != 3 || b2.TotalChapterNum != 3 {
		t.Fatalf("second import did not refresh durable book: url=%q total=%d", b2.URL, b2.TotalChapterNum)
	}
	fi, err = os.Stat(durable)
	if err != nil || fi.Mode().Perm()&0o200 == 0 {
		t.Fatalf("replaced copy is not owner-writable: mode=%v err=%v", fi, err)
	}
}

func TestCopyFileFailureKeepsOldCopyAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "book.txt")
	old := []byte("旧副本完整内容")
	if err := os.WriteFile(dst, old, 0o644); err != nil {
		t.Fatal(err)
	}

	badSrc := filepath.Join(dir, "source-dir")
	if err := os.Mkdir(badSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(badSrc, dst); err == nil {
		t.Fatal("copying a directory as file should fail")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(old) {
		t.Fatalf("old copy damaged by failed copy: %q err=%v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !reflect.DeepEqual(names, []string{"book.txt", "source-dir"}) {
		t.Fatalf("temporary files left behind: %v", names)
	}

	// A read-only source can also replace a read-only destination.
	if err := os.Chmod(dst, 0o444); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(dir, "src.txt")
	if err := os.WriteFile(srcFile, []byte("新副本内容"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(srcFile, dst); err != nil {
		t.Fatalf("copy over read-only dst failed: %v", err)
	}
	got, _ = os.ReadFile(dst)
	if string(got) != "新副本内容" {
		t.Fatalf("dst content = %q", got)
	}
}

func TestReimportDetectsChangedCharsetUTF8ToGBK(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "encoding.txt")
	text := "第1章 江南夜雨\n雨落在青石板上，声音清脆。\n第2章 孤舟独影\n灯火映在水面上，缓缓摇曳。\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	first, chs1, err := ImportToStore(db, path)
	if err != nil {
		t.Fatal(err)
	}
	if first.Charset != "UTF-8" || len(chs1) != 2 {
		t.Fatalf("initial import: charset=%q chs=%d", first.Charset, len(chs1))
	}

	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, gbk, 0o644); err != nil {
		t.Fatal(err)
	}
	after, chs2, err := ImportToStore(db, path)
	if err != nil {
		t.Fatalf("re-import GBK file failed: %v", err)
	}
	if after.Charset != "GB18030" {
		t.Fatalf("charset after replacing UTF-8 with GBK = %q, want GB18030", after.Charset)
	}
	if len(chs2) != 2 || chs2[0].Title != chs1[0].Title || chs2[1].Title != chs1[1].Title {
		t.Fatalf("chapter titles = %+v, want %q / %q", chs2, chs1[0].Title, chs1[1].Title)
	}
	body, err := Content(after, chs2[1])
	if err != nil || !strings.Contains(body, "灯火映在水面上") {
		t.Fatalf("Content of re-imported GBK chapter = %q, err=%v", body, err)
	}
}

func TestReimportFallsBackWhenKeptRuleFails(t *testing.T) {
	t.Run("kept auto rule no longer matches", func(t *testing.T) {
		db, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := EnsureDefaultTxtTocRules(db); err != nil {
			t.Fatal(err)
		}
		custom := &model.TxtTocRule{ID: 1001, Name: "方括号标题", Rule: `^【.+】$`, SerialNumber: -100, Enable: true}
		if err := db.SaveTxtTocRule(custom); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "change-rule.txt")
		if err := os.WriteFile(path, []byte("第1章 旧一\n雨落下来了。\n第2章 旧二\n风吹过来了。\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		first, _, err := ImportToStore(db, path)
		if err != nil || first.TocURL == "" {
			t.Fatalf("initial auto rule should be non-empty: rule=%q err=%v", first.TocURL, err)
		}
		// Kept TocURL is the auto-detected rule from the old file; new file only
		// has 【...】 headings, which the kept rule does not match at all.
		if err := os.WriteFile(path, []byte("【第一回】\n雨落下来了。\n【第二回】\n风吹过来了。\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		after, chs, err := ImportToStore(db, path)
		if err != nil {
			t.Fatalf("re-import with non-matching kept rule failed: %v", err)
		}
		if after.TocURL != custom.Rule || len(chs) != 2 || chs[0].Title != "【第一回】" || chs[1].Title != "【第二回】" {
			t.Fatalf("fallback rule=%q chapters=%+v, want rule %q and 2 【】 chapters", after.TocURL, chs, custom.Rule)
		}
		stored, _ := db.Book(after.URL)
		if stored == nil || stored.TocURL != custom.Rule {
			t.Fatalf("fallback rule not stored: %+v", stored)
		}
	})

	t.Run("invalid kept rule", func(t *testing.T) {
		db, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		dir := t.TempDir()
		path := filepath.Join(dir, "bad-rule.txt")
		if err := os.WriteFile(path, []byte("第1章 起\n甲\n第2章 落\n乙\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		first, _, err := ImportToStore(db, path)
		if err != nil {
			t.Fatal(err)
		}
		first.TocURL = `([invalid`
		if err := db.SaveBook(first); err != nil {
			t.Fatal(err)
		}
		after, chs, err := ImportToStore(db, path)
		if err != nil {
			t.Fatalf("re-import with invalid stored rule must fall back, got error: %v", err)
		}
		if len(chs) < 2 || chs[len(chs)-1].Title != "第2章 落" || after.TocURL == `([invalid` {
			t.Fatalf("fallback after invalid rule: rule=%q chs=%+v", after.TocURL, chs)
		}
		stored, _ := db.Book(after.URL)
		if stored == nil || stored.TocURL != after.TocURL {
			t.Fatalf("stored rule mismatch: %+v vs %q", stored, after.TocURL)
		}
	})
}

func TestReimportClampUpdatesDurChapterTitle(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "title.txt")
	if err := os.WriteFile(path, []byte("\n第1章 一\n雨落下来了。\n第2章 二\n风吹过来了。\n第3章 三\n云飘过去了。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, chs, err := ImportToStore(db, path)
	if err != nil || len(chs) != 3 {
		t.Fatalf("initial import: chs=%d err=%v", len(chs), err)
	}
	b.DurChapterIndex = 2
	b.DurChapterPos = 19
	b.DurChapterTitle = "第3章 三"
	if err := db.SaveBook(b); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("\n第1章 唯一留下\n雨停下来了。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, chs2, err := ImportToStore(db, path)
	if err != nil || len(chs2) != 1 {
		t.Fatalf("re-import: chs=%d err=%v", len(chs2), err)
	}
	if after.DurChapterIndex != 0 || after.DurChapterPos != 0 || after.DurChapterTitle != "第1章 唯一留下" {
		t.Fatalf("clamped progress title = idx=%d pos=%d title=%q, want 0/0/第1章 唯一留下",
			after.DurChapterIndex, after.DurChapterPos, after.DurChapterTitle)
	}
	stored, _ := db.Book(after.URL)
	if stored == nil || stored.DurChapterTitle != "第1章 唯一留下" {
		t.Fatalf("stored DurChapterTitle = %+v", stored)
	}
}
