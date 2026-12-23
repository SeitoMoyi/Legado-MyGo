// Package export writes books to Android-compatible TXT and EPUB streams.
package export

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"legado-mygo/core/content"
	"legado-mygo/core/model"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

const (
	FormatTXT  = "txt"
	FormatEPUB = "epub"

	// MissingText is Android's body text for a chapter that was never cached.
	MissingText = "null"

	DefaultCharset         = "UTF-8"
	DefaultParagraphIndent = "　　"
)

// Charsets mirrors Android's AppConst.charsets for TXT export.
var Charsets = []string{"UTF-8", "GB2312", "GB18030", "GBK", "Unicode", "UTF-16", "UTF-16LE", "ASCII"}

var ErrEmptySelection = errors.New("没有选中可导出的章节")

type Options struct {
	Format              string // "txt" or "epub"
	Charset             string // TXT charset (Android exportCharset)
	UseReplace          bool   // exportUseReplace; also requires book.UseReplaceRule()
	NoChapterName       bool   // exportNoChapterName (TXT titles)
	ParagraphIndent     string // ReadBookConfig.paragraphIndent, default "　　"
	FileNameRule        string // bookExportFileName (JS)
	EpisodeFileNameRule string // episodeExportFileName (JS)
	CustomExport        bool   // enableCustomExport: apply Scope; EPUB splits by EpubSize
	Scope               string // 1-based ranges such as "1-5,8,10-18"; empty = all
	EpubSize            int    // chapters per EPUB part when CustomExport is on
	ToWebDAV            bool   // webDavCacheBackup (upload handled by caller)
}

type Deps struct {
	// Content returns the stored text of a chapter; ok is false when it is not cached.
	Content func(ch *model.Chapter) (raw string, ok bool, err error)
	// Local reads a chapter of a local book from its file when not cached. Leave
	// it nil for other books.
	Local func(ch *model.Chapter) (string, error)
	// Cover returns cover image bytes when available (optional).
	Cover func(ctx context.Context) ([]byte, error)
	// Image loads an online picture by its absolute address, with the source's
	// ",{...}" options if it has any (optional).
	Image func(ctx context.Context, ch *model.Chapter, absURL string) ([]byte, error)

	Rules       content.RuleSet
	DisableRule func(*model.ReplaceRule) error
	Progress    func(done, total int)
}

type Part struct {
	Index    int // 1-based export part number
	FileName string
	Chapters []*model.Chapter
}

// ParseScope parses a 1-based range list like "1-5,8,10-18" into sorted, unique
// zero-based positions. Invalid entries return an error.
func ParseScope(scope string) ([]int, error) {
	s := strings.TrimSpace(scope)
	if s == "" {
		return nil, nil
	}
	seen := map[int]bool{}
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("章节范围格式不正确：%q", scope)
		}
		parts := strings.Split(item, "-")
		var left, right int
		switch len(parts) {
		case 1:
			n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil || n < 1 {
				return nil, fmt.Errorf("章节范围格式不正确：%q", scope)
			}
			left, right = n, n
		case 2:
			l, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			r, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if e1 != nil || e2 != nil || l < 1 || r < l || r-l > 1000000 {
				return nil, fmt.Errorf("章节范围格式不正确：%q", scope)
			}
			left, right = l, r
		default:
			return nil, fmt.Errorf("章节范围格式不正确：%q", scope)
		}
		for i := left; i <= right; i++ {
			seen[i-1] = true
		}
	}
	out := make([]int, 0, len(seen))
	for pos := range seen {
		out = append(out, pos)
	}
	sort.Ints(out)
	return out, nil
}

// SelectChapters applies CustomExport's Scope to the ordered chapter list.
func SelectChapters(all []*model.Chapter, opts Options) ([]*model.Chapter, error) {
	if !opts.CustomExport || strings.TrimSpace(opts.Scope) == "" {
		if len(all) == 0 {
			return nil, ErrEmptySelection
		}
		return all, nil
	}
	positions, err := ParseScope(opts.Scope)
	if err != nil {
		return nil, err
	}
	var out []*model.Chapter
	for _, p := range positions {
		if p >= 0 && p < len(all) {
			out = append(out, all[p])
		}
	}
	if len(out) == 0 {
		return nil, ErrEmptySelection
	}
	return out, nil
}

// PlanParts splits the selected chapters into output files and names them.
func PlanParts(b *model.Book, selected []*model.Chapter, opts Options) ([]Part, error) {
	if len(selected) == 0 {
		return nil, ErrEmptySelection
	}
	suffix := FormatTXT
	if strings.EqualFold(opts.Format, FormatEPUB) {
		suffix = FormatEPUB
	}
	if suffix == FormatEPUB && opts.CustomExport {
		size := opts.EpubSize
		if size < 1 {
			size = 1
		}
		var parts []Part
		for start, idx := 0, 1; start < len(selected); start, idx = start+size, idx+1 {
			end := min(start+size, len(selected))
			parts = append(parts, Part{
				Index:    idx,
				FileName: FileName(b, suffix, idx, opts.EpisodeFileNameRule),
				Chapters: selected[start:end],
			})
		}
		return parts, nil
	}
	return []Part{{Index: 1, FileName: FileName(b, suffix, 0, opts.FileNameRule), Chapters: selected}}, nil
}

// FileName computes an export filename with Android's JS rule and fallbacks.
// epubIndex <= 0 names a whole book export; > 0 names a split part (1-based).
func FileName(b *model.Book, suffix string, epubIndex int, rule string) string {
	name := ""
	author := ""
	if b != nil {
		name = b.Name
		author = text.BookAuthor(b.Author)
	}
	def := fmt.Sprintf("%s 作者：%s.%s", name, author, suffix)
	if epubIndex > 0 {
		def = fmt.Sprintf("%s 作者：%s [%d].%s", name, author, epubIndex, suffix)
	}
	out := def
	if strings.TrimSpace(rule) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		rt := script.New(ctx)
		rt.SetBudget(5 * time.Second)
		idxVar := any("")
		if epubIndex > 0 {
			idxVar = epubIndex
		}
		v, err := rt.Eval(rule, map[string]any{"name": name, "author": author, "epubIndex": idxVar})
		cancel()
		if err == nil && v != nil {
			base := strings.TrimSpace(script.Text(v))
			if base != "" && base != "null" {
				if !strings.HasSuffix(strings.ToLower(base), "."+strings.ToLower(suffix)) {
					base += "." + suffix
				}
				out = base
			}
		}
	}
	return NormalizeFileName(out, suffix)
}

// NormalizeFileName replaces filesystem-illegal characters and caps length.
func NormalizeFileName(name, suffix string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	suffix = "." + strings.TrimPrefix(suffix, ".")
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, strings.ToLower(suffix)) {
		name += suffix
	}
	const maxRunes = 150
	base := strings.TrimSuffix(name, suffix)
	if runes := []rune(base); len(runes) > maxRunes-len([]rune(suffix)) {
		keep := max(1, maxRunes-len([]rune(suffix)))
		base = strings.Trim(string(runes[:keep]), " .")
	}
	return base + suffix
}

func paragraphIndent(opts Options) string {
	if opts.ParagraphIndent != "" {
		return opts.ParagraphIndent
	}
	return DefaultParagraphIndent
}

func displayIntro(b *model.Book) string {
	if b == nil {
		return ""
	}
	if strings.TrimSpace(b.CustomIntro) != "" {
		return b.CustomIntro
	}
	return b.Intro
}

// processChapter runs replacement and returns the title and trimmed body lines.
func processChapter(ctx context.Context, b *model.Book, ch *model.Chapter, raw string, opts Options, deps Deps) (string, []string, error) {
	chCopy := &model.Chapter{
		BookURL: ch.BookURL, URL: ch.URL, Title: ch.Title, IsVolume: ch.IsVolume,
		Index: ch.Index, IsVip: false, ResourceURL: ch.ResourceURL,
	}
	res, err := content.Process(ctx, raw, b, chCopy, deps.Rules, content.Options{
		UseReplaceRule:   opts.UseReplace && b.UseReplaceRule(),
		ChineseConverter: content.ChineseOff,
		KeepSameTitle:    false,
		DisableRule:      deps.DisableRule,
	})
	if err != nil {
		return "", nil, err
	}
	title := strings.TrimSpace(res.Title)
	var lines []string
	for _, ln := range strings.Split(strings.ReplaceAll(res.Text, "\u00a0", " "), "\n") {
		trimmed := strings.TrimFunc(ln, func(r rune) bool { return r <= 0x20 || r == '\u3000' })
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return title, lines, nil
}

func chapterRaw(ch *model.Book, chp *model.Chapter, deps Deps) (string, error) {
	if deps.Content != nil {
		raw, ok, err := deps.Content(chp)
		if err != nil {
			return "", err
		}
		if ok {
			return raw, nil
		}
	}
	if deps.Local != nil {
		return deps.Local(chp)
	}
	if chp.IsVolume {
		return "", nil
	}
	return MissingText, nil
}

func txtHeader(b *model.Book) string {
	author := ""
	if b != nil {
		author = text.BookAuthor(b.Author)
	}
	name := ""
	if b != nil {
		name = b.Name
	}
	return fmt.Sprintf("%s\n作者：%s\n简介：\n%s", name, author, text.FormatHTML(displayIntro(b)))
}
