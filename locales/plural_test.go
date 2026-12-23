package locales

import "testing"

func TestEnglishCountsUseSingularForOne(t *testing.T) {
	en := In("en")
	for _, c := range []struct{ got, want string }{
		{en.ShelfImportedCount(1), "Imported 1 local book"},
		{en.ShelfImportedCount(2), "Imported 2 local books"},
		{en.ShelfGroupCount(0), "0 books in this group"},
		{en.ShelfGroupCount(1), "1 book in this group"},
		{en.TocChapterCount(1), "1 chapter"},
		{en.TocChapterCount(400), "400 chapters"},
		{en.SearchStatusSkipped(1), " (1 unsupported source skipped)"},
		{en.ReplaceImportSkipped(1), " (1 invalid entry skipped)"},
		{en.SourceExportAllDesc(1), "1 source will be exported, including disabled sources and sources outside the current filter."},
		{In("zh-Hans").ShelfImportedCount(1), "已导入 1 本本地书籍"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
