package source

import (
	"context"
	"strings"
	"unicode"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/text"
)

// FindByName searches the first page for the books with exactly this name.
// The author is left to the user: some sources do not tell it in a search.
func (e *Engine) FindByName(ctx context.Context, src *model.BookSource, name string) ([]*model.SearchBook, error) {
	if err := e.usable(src); err != nil {
		return nil, err
	}
	return e.task(ctx, src).search(name, 1, func(n, _ string) bool { return n == name }, false)
}

// MigrateBook moves what the user did with old over to the same book of
// another source, whose chapters are toc.
func MigrateBook(old, book *model.Book, toc []*model.Chapter) {
	i := MatchChapter(old.DurChapterIndex, old.DurChapterTitle, old.TotalChapterNum, toc)
	book.DurChapterIndex, book.DurChapterTitle = i, ""
	if i < len(toc) {
		book.DurChapterTitle = toc[i].Title
	}
	book.DurChapterPos = old.DurChapterPos
	book.DurChapterTime = old.DurChapterTime
	book.Group = old.Group
	book.Order = old.Order
	book.CustomCoverURL = old.CustomCoverURL
	book.CustomIntro = old.CustomIntro
	book.CustomTag = old.CustomTag
	book.CanUpdate = old.CanUpdate
	book.ReadConfig = old.ReadConfig
	if strings.TrimSpace(book.Author) == "" {
		book.Author = old.Author
	}
	book.TotalChapterNum = len(toc)
	if len(toc) > 0 {
		book.LatestChapterTitle = toc[len(toc)-1].Title
	}
}

const numerals = `\d零〇一二两三四五六七八九十百千万壹贰叁肆伍陆柒捌玖拾佰仟`

var (
	chapterNum1 = jre.MustRegex(`.*?第([` + numerals + `]+)[章节篇回集话]`)
	chapterNum2 = jre.MustRegex(`^(?:[` + numerals + `]+[,:、])*([` + numerals + `]+)(?:[,:、]|\.[^\d])`)
	// The number in front of a title, unless it is all there is.
	chapterLead = jre.MustRegex(`^.*?第(?:[` + numerals + `]+)[章节篇回集话](?!$)|^(?:[` + numerals + `]+[,:、])*(?:[` + numerals + `]+)(?:[,:、](?!$)|\.(?=[^\d]))`)
	// What is added in brackets before or after a title.
	chapterNote = jre.MustRegex(`(?!^)(?:[〖【《〔\[{(][^〖【《〔\[{()〕》】〗\]}]+)?[)〕》】〗\]}]$|^[〖【《〔\[{(](?:[^〖【《〔\[{()〕》】〗\]}]+[〕》】〗\]})])?(?!$)`)
)

func withoutSpace(s string) string {
	return strings.Join(strings.Fields(text.ToHalfWidth(s)), "")
}

func chapterNumber(title string) int {
	title = withoutSpace(title)
	for _, re := range []*jre.Regex{chapterNum1, chapterNum2} {
		if m, err := re.Find(title); err == nil && m != nil {
			return text.ParseNumber(m.Group(1))
		}
	}
	return -1
}

// pureTitle is the set of letters in a title without its number and notes.
func pureTitle(title string) map[rune]bool {
	title = chapterNote.MustReplace(chapterLead.MustReplace(withoutSpace(title), ""), "")
	set := map[rune]bool{}
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			set[r] = true
		}
	}
	return set
}

func similarity(a, b map[rune]bool) float64 {
	both := 0
	for r := range a {
		if b[r] {
			both++
		}
	}
	if n := len(a) + len(b) - both; n > 0 {
		return float64(both) / float64(n)
	}
	return 0
}

// MatchChapter finds the chapter read last, number index of total with this
// title, in another list of chapters. It looks near the same place, first for
// the title and then for the chapter number in it, as Android does.
func MatchChapter(index int, title string, total int, toc []*model.Chapter) int {
	if index <= 0 {
		return 0
	}
	if len(toc) == 0 {
		return index
	}
	last := len(toc) - 1
	// Android divides the wrong way round here, so it looks in the wrong
	// place when the two lists differ much in length.
	scaled := index
	if total > 0 {
		scaled = index * len(toc) / total
	}
	from, to := max(0, min(index, scaled)-10), min(last, max(index, scaled)+10)

	best, at := 0.0, 0
	if name := pureTitle(title); len(name) > 0 {
		for i := from; i <= to; i++ {
			s := similarity(name, pureTitle(toc[i].Title))
			// Of equal titles, as in books of several volumes, the one
			// nearest to the old place.
			if s > best || s == best && s > 0 && distance(i, scaled) < distance(at, scaled) {
				best, at = s, i
			}
		}
	}
	if best > 0.96 {
		return at
	}
	if num := chapterNumber(title); num > 0 {
		found := -1
		for i := from; i <= to; i++ {
			if chapterNumber(toc[i].Title) == num && (found < 0 || distance(i, scaled) < distance(found, scaled)) {
				found = i
			}
		}
		if found >= 0 {
			return found
		}
	}
	return min(last, index)
}

func distance(a, b int) int { return max(a-b, b-a) }
