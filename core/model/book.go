package model

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"legado-mygo/core/jre"
)

// Bits of Book.Type.
const (
	BookText        = 0b1000
	BookUpdateError = 0b10000
	BookAudio       = 0b100000
	BookImage       = 0b1000000
	BookWebFile     = 0b10000000
	BookLocal       = 0b100000000
	BookArchive     = 0b1000000000
	BookNotShelf    = 0b10000000000

	bookKinds = BookText | BookImage | BookAudio | BookWebFile
	// LocalOrigin is the origin of a book that came from a file.
	LocalOrigin = "loc_book"
)

// BookType is the book type that belongs to a kind of source.
func (s *BookSource) BookType() int {
	switch s.Type {
	case SourceFile:
		return BookText | BookWebFile
	case SourceImage:
		return BookImage
	case SourceAudio:
		return BookAudio
	}
	return BookText
}

// Variables are the values that rules save with @put and java.put.
type Variables struct {
	mu sync.Mutex
	m  Strings
}

// RuleData is anything that rules can save values in.
type RuleData interface {
	Variable(key string) string
	PutVariable(key string, value *string)
}

func (v *Variables) Variable(key string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	s, _ := v.m.Get(key)
	return s
}

// PutVariable saves a value; nil removes it.
func (v *Variables) PutVariable(key string, value *string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if value == nil {
		v.m.Delete(key)
	} else {
		v.m.Set(key, *value)
	}
}

// VariableJSON is the stored form, "" when there are no values.
func (v *Variables) VariableJSON() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.m.Len() == 0 {
		return ""
	}
	return v.m.JSON()
}

// SetVariableJSON replaces all values. Text that is not a JSON object clears
// them.
func (v *Variables) SetVariableJSON(s string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.m = Strings{}
	if strings.TrimSpace(s) == "" {
		return
	}
	if m, err := StringMap(s); err == nil {
		v.m = *m
	}
}

// Book is a book on the shelf, or one that is being looked at.
type Book struct {
	URL                string `json:"bookUrl"`
	TocURL             string `json:"tocUrl"`
	Origin             string `json:"origin"`
	OriginName         string `json:"originName"`
	Name               string `json:"name"`
	Author             string `json:"author"`
	Kind               string `json:"kind,omitempty"`
	CustomTag          string `json:"customTag,omitempty"`
	CoverURL           string `json:"coverUrl,omitempty"`
	CustomCoverURL     string `json:"customCoverUrl,omitempty"`
	Intro              string `json:"intro,omitempty"`
	CustomIntro        string `json:"customIntro,omitempty"`
	Charset            string `json:"charset,omitempty"`
	Type               int    `json:"type"`
	Group              int64  `json:"group"`
	LatestChapterTitle string `json:"latestChapterTitle,omitempty"`
	LatestChapterTime  int64  `json:"latestChapterTime"`
	LastCheckTime      int64  `json:"lastCheckTime"`
	LastCheckCount     int    `json:"lastCheckCount"`
	TotalChapterNum    int    `json:"totalChapterNum"`
	DurChapterTitle    string `json:"durChapterTitle,omitempty"`
	DurChapterIndex    int    `json:"durChapterIndex"`
	// DurChapterPos counts UTF-16 units from the start of the chapter, so it
	// means the same thing here, on Android and in the web view.
	DurChapterPos  int         `json:"durChapterPos"`
	DurChapterTime int64       `json:"durChapterTime"`
	WordCount      string      `json:"wordCount,omitempty"`
	CanUpdate      bool        `json:"canUpdate"`
	Order          int         `json:"order"`
	OriginOrder    int         `json:"originOrder"`
	ReadConfig     *ReadConfig `json:"readConfig,omitempty"`
	SyncTime       int64       `json:"syncTime"`

	Variables `json:"-"`
	Extra     *jre.Object `json:"-"`

	// Pages already fetched, so the next step need not fetch them again.
	InfoHTML     string   `json:"-"`
	TocHTML      string   `json:"-"`
	DownloadURLs []string `json:"-"`
}

// ReadConfig holds the settings of one book.
type ReadConfig struct {
	ReverseToc       bool   `json:"reverseToc"`
	PageAnim         *int   `json:"pageAnim,omitempty"`
	ReSegment        bool   `json:"reSegment"`
	ImageStyle       string `json:"imageStyle,omitempty"`
	UseReplaceRule   *bool  `json:"useReplaceRule,omitempty"`
	DelTag           int64  `json:"delTag"`
	TTSEngine        string `json:"ttsEngine,omitempty"`
	SplitLongChapter bool   `json:"splitLongChapter"`

	Extra *jre.Object `json:"-"`
}

func (c *ReadConfig) fromJSON(v any) bool {
	o := ruleObject(v)
	if o != nil {
		c.SplitLongChapter = true
		c.Extra = decode(o, c)
	}
	return o != nil
}
func (c *ReadConfig) toJSON() any { return encode(c, c.Extra) }

// ParseBook reads a book from an Android backup.
func ParseBook(text string) (*Book, error) {
	o, err := parseObject(text)
	if err != nil {
		return nil, err
	}
	b := &Book{Origin: LocalOrigin, Type: BookText, CanUpdate: true}
	b.Extra = decode(o, b)
	if b.Extra != nil {
		if v, ok := b.Extra.Get("variable"); ok {
			b.SetVariableJSON(jre.ToString(v))
			b.Extra.Delete("variable")
		}
	}
	return b, nil
}

// JSON writes the book as Android does.
func (b *Book) JSON() string {
	o := encode(b, b.Extra)
	if s := b.VariableJSON(); s != "" {
		o.Set("variable", s)
	}
	return jre.JSON(o)
}

// SetSourceType replaces the bits that say what kind of book it is.
func (b *Book) SetSourceType(t int) { b.Type = b.Type&^bookKinds | t }

// ReverseToc says whether the user turned the chapter list around.
func (b *Book) ReverseToc() bool { return b.ReadConfig != nil && b.ReadConfig.ReverseToc }

// UseReplaceRule says whether replacement rules apply to this book. Without an
// explicit choice Android enables them except for image books and local EPUBs.
func (b *Book) UseReplaceRule() bool {
	if b == nil {
		return true
	}
	if b.ReadConfig != nil && b.ReadConfig.UseReplaceRule != nil {
		return *b.ReadConfig.UseReplaceRule
	}
	if b.Type&BookImage != 0 {
		return false
	}
	local := b.Origin == LocalOrigin || b.Type&BookLocal != 0
	name := strings.ToLower(b.OriginName)
	url := strings.ToLower(b.URL)
	if local && (strings.HasSuffix(name, ".epub") || strings.HasSuffix(url, ".epub")) {
		return false
	}
	return true
}

// SetUseReplaceRule stores the explicit per-book choice in ReadConfig.
func (b *Book) SetUseReplaceRule(on bool) {
	if b.ReadConfig == nil {
		b.ReadConfig = &ReadConfig{SplitLongChapter: true}
	}
	v := on
	b.ReadConfig.UseReplaceRule = &v
}

// SplitLongChapter says whether long TXT chapters are split into chunks. It is
// on by default when a book has no explicit setting.
func (b *Book) SplitLongChapter() bool {
	if b == nil || b.ReadConfig == nil {
		return true
	}
	return b.ReadConfig.SplitLongChapter
}

// SetSplitLongChapter stores the per-book long-chapter split choice.
func (b *Book) SetSplitLongChapter(on bool) {
	if b.ReadConfig == nil {
		b.ReadConfig = &ReadConfig{SplitLongChapter: true}
	}
	b.ReadConfig.SplitLongChapter = on
}

// SearchBook is one result of a search or an explore page.
type SearchBook struct {
	URL                string
	Origin             string
	OriginName         string
	OriginOrder        int
	Type               int
	Name               string
	Author             string
	Kind               string
	CoverURL           string
	Intro              string
	WordCount          string
	LatestChapterTitle string
	TocURL             string
	Time               int64

	Variables
	InfoHTML string
	TocHTML  string
}

// Book starts a book from a search result.
func (s *SearchBook) Book() *Book {
	b := &Book{
		Name: s.Name, Author: s.Author, Kind: s.Kind, URL: s.URL, Origin: s.Origin,
		OriginName: s.OriginName, Type: s.Type, WordCount: s.WordCount,
		LatestChapterTitle: s.LatestChapterTitle, CoverURL: s.CoverURL, Intro: s.Intro,
		TocURL: s.TocURL, OriginOrder: s.OriginOrder, CanUpdate: true,
		InfoHTML: s.InfoHTML, TocHTML: s.TocHTML,
	}
	b.SetVariableJSON(s.VariableJSON())
	return b
}

// Chapter is one entry of a chapter list.
type Chapter struct {
	URL             string
	Title           string
	IsVolume        bool
	BaseURL         string // relative addresses are resolved against this
	BookURL         string
	Index           int
	IsVip           bool
	IsPay           bool
	ResourceURL     string
	Tag             string // update time or other note
	WordCount       string
	Start, End      int64
	StartFragmentID string
	EndFragmentID   string

	Variables
}

// FormatWordCount turns a plain number into "12.3万字"; other text stays.
func FormatWordCount(s string) string {
	t := strings.TrimPrefix(s, "-")
	if t == "" || strings.Trim(t, "0123456789") != "" {
		return s
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil || n <= 0 {
		return ""
	}
	if n <= 10000 {
		return s + "字"
	}
	// One decimal, halves to even, as DecimalFormat does.
	f := float64(float32(n)*1.0) / 10000
	return strconv.FormatFloat(math.RoundToEven(f*10)/10, 'f', -1, 64) + "万字"
}

// ParseReadConfig reads the settings of one book; "" gives nil.
func ParseReadConfig(s string) (*ReadConfig, error) {
	if s == "" {
		return nil, nil
	}
	v, err := jre.ParseJSON(s)
	if err != nil {
		return nil, err
	}
	c := &ReadConfig{}
	c.fromJSON(v)
	return c, nil
}
