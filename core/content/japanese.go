package content

import (
	"strings"
	"unicode"

	"legado-mygo/core/model"
)

// conversion says which lines of a text are converted between the Chinese
// scripts. Japanese shares its characters with both, so converting it writes
// words that do not exist (違う as 违う).
type conversion int

const (
	convertAll     conversion = iota
	convertChecked            // each line on its own, Japanese ones are kept
	convertNone
)

// shortText is the number of letters below which a text alone does not show
// its language: a page with only a picture, or a heading.
const shortText = 50

// conversionFor decides for the lines of one chapter. Chinese translations keep
// a few Japanese names and Japanese has lines without kana, so a text that is
// mostly one language is treated as that language throughout. Texts with both,
// such as a translation printed under each original line, go line by line.
func conversionFor(lines []string, book *model.Book) conversion {
	all, japanese := 0, 0
	for _, line := range lines {
		if isImageMarkerLine(line) {
			continue
		}
		kana, han := countLetters(line)
		all += kana + han
		if mostlyJapanese(kana, han) {
			japanese += kana + han
		}
	}
	switch {
	case japanese > 0 && japanese*4 >= all*3:
		return convertNone
	case all < shortText:
		if japaneseBook(book) {
			return convertNone
		}
		return convertChecked
	case japanese*4 <= all:
		return convertAll
	default:
		return convertChecked
	}
}

// titleConversionFor decides for a chapter list. Titles are short and often
// have no kana, so the language of the book itself comes first.
func titleConversionFor(titles []string, book *model.Book) conversion {
	if japaneseBook(book) {
		return convertNone
	}
	return conversionFor(titles, nil)
}

// japaneseBook reports whether a book's name and introduction are Japanese.
func japaneseBook(book *model.Book) bool {
	return book != nil && mostlyJapanese(countLetters(book.Name+book.Intro))
}

// mostlyJapanese reports whether kana make up a fifth of the letters, which
// nearly every Japanese sentence passes.
func mostlyJapanese(kana, han int) bool {
	return kana > 0 && kana*5 >= kana+han
}

// countLetters counts kana and Chinese characters. The marks ・ and ー, which
// Chinese text uses too, are neither.
func countLetters(s string) (kana, han int) {
	for _, r := range s {
		switch {
		case r < 0x2E80:
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.Is(unicode.Han, r):
			han++
		}
	}
	return kana, han
}

// convert converts a text line by line, leaving picture lines alone.
func (c conversion) convert(s string, mode int) string {
	if c == convertNone || mode != ChineseTraditionalToSimplified && mode != ChineseSimplifiedToTraditional {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if isImageMarkerLine(line) || c == convertChecked && mostlyJapanese(countLetters(line)) {
			continue
		}
		lines[i] = convertChinese(line, mode)
	}
	return strings.Join(lines, "\n")
}
