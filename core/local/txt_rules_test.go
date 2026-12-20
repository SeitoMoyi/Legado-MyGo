package local

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func TestDefaultAndroidTxtTocRulesAllCompile(t *testing.T) {
	rules := DefaultAndroidTxtTocRules()
	if len(rules) != 26 {
		t.Fatalf("got %d default rules, want 26", len(rules))
	}
	seen := map[int64]bool{}
	enabled := 0
	for _, r := range rules {
		if r == nil {
			t.Fatal("nil default rule")
		}
		if seen[r.ID] {
			t.Fatalf("duplicate id %d", r.ID)
		}
		seen[r.ID] = true
		if r.ID >= 0 {
			t.Fatalf("default id should be negative: %+v", r)
		}
		if r.Enable {
			enabled++
		}
		if err := r.Validate(); err != nil {
			t.Errorf("default rule %q invalid: %v", r.Name, err)
		}
		if _, err := jre.CompileRegex(r.TextPattern()); err != nil {
			t.Errorf("default rule %q does not compile: %v", r.Name, err)
		}
	}
	if enabled != 12 {
		t.Fatalf("enabled defaults = %d, want 12", enabled)
	}
	if strings.TrimSpace(rules[0].Rule) == "" || rules[len(rules)-1].Enable {
		t.Fatalf("unexpected default flags: first=%+v last=%+v", rules[0], rules[len(rules)-1])
	}
}

func TestEnsureDefaultTxtTocRulesSeedsOnlyWhenEmpty(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := EnsureDefaultTxtTocRules(db); err != nil {
		t.Fatal(err)
	}
	n, err := db.TxtTocRuleCount()
	if err != nil || n != 26 {
		t.Fatalf("count = %d, %v", n, err)
	}
	// Removing one default rule is a user choice; restarting must not re-add it.
	if err := db.DeleteTxtTocRules(-2); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDefaultTxtTocRules(db); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.TxtTocRuleCount(); n != 25 {
		t.Fatalf("defaults were reseeded over user changes: %d", n)
	}
	// Empty database is seeded again.
	d2, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if err := db.DeleteTxtTocRules(-1, -3, -4, -5, -6, -7, -8, -9, -10, -11, -12, -13, -14, -15, -16, -17, -18, -19, -20, -21, -22, -23, -24, -25, -100); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.TxtTocRuleCount(); n != 0 {
		t.Fatalf("setup count = %d", n)
	}
	if err := EnsureDefaultTxtTocRules(db); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.TxtTocRuleCount(); n != 26 {
		t.Fatalf("reseeding empty db count = %d", n)
	}
}

func TestPickTXTOCRuleOrderingTiesSpacingAndDisabled(t *testing.T) {
	dense := &model.TxtTocRule{Name: "密集", Rule: `标`, SerialNumber: 0, Enable: true}
	spread := &model.TxtTocRule{Name: "稀疏", Rule: `^章`, SerialNumber: 10, Enable: true}
	disabled := &model.TxtTocRule{Name: "停用", Rule: `^第.+章$`, SerialNumber: 5, Enable: false}
	sample := "标标标\n标标\n" + strings.Repeat("章", 1) + "\n" + strings.Repeat("字", 1100) + "\n章\n" + strings.Repeat("字", 1100) + "\n章\n" + strings.Repeat("字", 1100) + "\n章\n"
	// dense has far more raw matches in the first 4 runes, but the 1000-rune
	// spacing rule counts only one; spread has four spaced matches.
	chosen := pickTXTOCRule(sample, []*model.TxtTocRule{dense, spread, disabled})
	if chosen != spread {
		t.Fatalf("chosen = %+v, want spread rule", chosen)
	}
	// Equal counts: lower serial number (earlier in ordered list) wins because
	// Android iterates reversed with >=.
	low := &model.TxtTocRule{Name: "低序", Rule: `^第.+章$`, SerialNumber: 1, Enable: true}
	high := &model.TxtTocRule{Name: "高序", Rule: `^第.+章`, SerialNumber: 9, Enable: true}
	tieSample := "第一章\n" + strings.Repeat("字", 1200) + "\n第二章\n"
	if got := pickTXTOCRule(tieSample, []*model.TxtTocRule{low, high}); got != low {
		t.Fatalf("tie chosen = %+v, want lower serial %q", got, low.Name)
	}
	if got := pickTXTOCRule(sample, []*model.TxtTocRule{disabled}); got != nil {
		t.Fatalf("disabled rule chosen: %+v", got)
	}
	// Raw match count really exceeds one for dense; proves spacing applied.
	re, err := jre.CompileRegex(dense.TextPattern())
	if err != nil {
		t.Fatal(err)
	}
	matches, err := re.FindAll(sample)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) < 3 {
		t.Fatalf("dense raw matches = %d", len(matches))
	}
}

func TestCustomTxtTocRuleDBImportReparseAndSplitLong(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := EnsureDefaultTxtTocRules(db); err != nil {
		t.Fatal(err)
	}
	// Disable defaults so only our custom rule can match.
	all, err := db.TxtTocRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		r.Enable = false
	}
	if err := db.SaveTxtTocRules(all...); err != nil {
		t.Fatal(err)
	}
	custom := &model.TxtTocRule{ID: 1001, Name: "方括号标题", Rule: `^【.+】$`, SerialNumber: 0, Enable: true}
	if err := db.SaveTxtTocRule(custom); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	small := filepath.Join(dir, "small.txt")
	sample := "前言内容\n【甲】\n甲正文\n" + strings.Repeat(strings.Repeat("字数", 20)+"\n", 200) + "\n【乙】\n乙正文\n"
	if err := os.WriteFile(small, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	book, chs, err := ImportToStore(db, small)
	if err != nil {
		t.Fatal(err)
	}
	if book.TocURL != custom.Rule {
		t.Fatalf("import TocURL = %q, want %q", book.TocURL, custom.Rule)
	}
	if len(chs) != 3 || chs[0].Title != "前言" || chs[1].Title != "【甲】" || chs[2].Title != "【乙】" {
		t.Fatalf("chapters = %+v", chs)
	}
	body, err := ReadTXTChapter(book, chs[1])
	if err != nil || !strings.HasPrefix(body, "【甲】\n") || !strings.Contains(body, "甲正文") {
		t.Fatalf("chapter body = %q, err=%v", body, err)
	}

	// Explicit empty TocURL on reparse means default size chunking.
	book.TocURL = ""
	book.DurChapterIndex = 99
	book.DurChapterPos = 123
	book.SetSplitLongChapter(true)
	parsed, err := ReparseTXTChapters(db, book)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) < 2 || !strings.HasPrefix(parsed[0].Title, "第1章") {
		t.Fatalf("size chunk chapters = %+v", parsed)
	}
	stored, _ := db.Book(book.URL)
	if stored == nil || stored.TocURL != "" || stored.DurChapterIndex != len(parsed)-1 || stored.DurChapterPos != 0 {
		t.Fatalf("stored book after clamp = %+v", stored)
	}
	if stored.TotalChapterNum != len(parsed) || stored.DurChapterTitle != parsed[len(parsed)-1].Title {
		t.Fatalf("stored metadata = %+v", stored)
	}
	if dbChs, _ := db.Chapters(book.URL); len(dbChs) != len(parsed) {
		t.Fatalf("stored chapters = %d, want %d", len(dbChs), len(parsed))
	}

	// Explicit custom rule reparse restores heading chapters.
	book.TocURL = custom.Rule
	book.DurChapterIndex = 1
	parsed, err = ReparseTXTChapters(db, book)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 3 || parsed[1].Title != "【甲】" {
		t.Fatalf("custom reparse = %+v", parsed)
	}
	// Chapters() follows the book's TocURL too.
	book.TocURL = `^【乙】$`
	only, err := Chapters(book)
	if err != nil || len(only) != 2 || only[1].Title != "【乙】" {
		t.Fatalf("Chapters with explicit rule = %+v, %v", only, err)
	}

	// Long chapter splitting: > 102400 bytes -> 10 KB chunks with (1), (2), ...
	longPath := filepath.Join(dir, "long.txt")
	line := "雨落在青石板上，檐下灯笼轻轻摇曳，老船夫三更准时开船。\n"
	var sb strings.Builder
	sb.WriteString("第一章 长卷\n")
	for i := 0; i < 4000; i++ {
		sb.WriteString(line)
	}
	if err := os.WriteFile(longPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	longBook := &model.Book{
		URL: longPath, Origin: model.LocalOrigin, OriginName: "long.txt", Name: "长卷",
		Type: model.BookText | model.BookLocal, Charset: "UTF-8", TocURL: `^第.+章.*$`,
	}
	longBook.SetSplitLongChapter(true)
	splitChs, err := ReparseTXTChapters(db, longBook)
	if err != nil {
		t.Fatal(err)
	}
	if len(splitChs) < 2 {
		t.Fatalf("long chapter was not split: %d", len(splitChs))
	}
	for i, ch := range splitChs {
		want := "第一章 长卷(" + itoa(i+1) + ")"
		if ch.Title != want {
			t.Fatalf("split chapter %d title = %q, want %q", i, ch.Title, want)
		}
		if i < len(splitChs)-1 && ch.End-ch.Start > txtNoTocChunkBytes+200 {
			t.Fatalf("chunk %d too big: %d bytes", i, ch.End-ch.Start)
		}
	}
	// Turning split off yields the single original chapter.
	longBook.SetSplitLongChapter(false)
	whole, err := ReparseTXTChapters(db, longBook)
	if err != nil {
		t.Fatal(err)
	}
	if len(whole) != 1 || whole[0].Title != "第一章 长卷" {
		t.Fatalf("split off chapters = %+v", whole)
	}
	// Verify a split chunk is readable and valid UTF-8.
	longBook.SetSplitLongChapter(true)
	splitChs, _ = ReparseTXTChapters(db, longBook)
	text, err := ReadTXTChapter(longBook, splitChs[0])
	if err != nil || !utf8.ValidString(text) || !strings.Contains(text, "雨落在青石板上") {
		t.Fatalf("split chunk body invalid: len=%d err=%v", len(text), err)
	}
}

func TestTXTEncodingOffsetsWithCustomRule(t *testing.T) {
	dir := t.TempDir()
	sample := "开头简介\n【第一章】\n雨落在青石板上。\n" + strings.Repeat("间隔", 600) + "\n【第二章】\n灯火摇曳。\n"
	rule := `^【第.+章】$`
	cases := []struct {
		name   string
		encode func([]byte) ([]byte, error)
	}{
		{"gbk", func(b []byte) ([]byte, error) { return simplifiedchinese.GBK.NewEncoder().Bytes(b) }},
		{"utf16le", func(b []byte) ([]byte, error) {
			return unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(b)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.encode([]byte(sample))
			if err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(dir, tc.name+".txt")
			if err := os.WriteFile(p, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			book := &model.Book{
				URL: p, Origin: model.LocalOrigin, OriginName: tc.name + ".txt", Name: tc.name,
				Type: model.BookText | model.BookLocal, TocURL: rule,
			}
			chs, err := Chapters(book)
			if err != nil {
				t.Fatal(err)
			}
			if len(chs) != 3 || chs[0].Title != "前言" || chs[1].Title != "【第一章】" || chs[2].Title != "【第二章】" {
				t.Fatalf("chapters = %+v (charset %s)", chs, book.Charset)
			}
			b1, err := ReadTXTChapter(book, chs[1])
			if err != nil || !strings.HasPrefix(b1, "【第一章】\n") || !strings.Contains(b1, "雨落在青石板上") {
				t.Fatalf("ch1 = %q, err=%v", b1, err)
			}
			b2, err := ReadTXTChapter(book, chs[2])
			if err != nil || !strings.Contains(b2, "灯火摇曳") {
				t.Fatalf("ch2 = %q, err=%v", b2, err)
			}
		})
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
