package model

import (
	"errors"
	"fmt"
	"strings"

	"legado-mygo/core/jre"
)

// Values of BookSource.Type.
const (
	SourceText  = 0
	SourceAudio = 1
	SourceImage = 2
	SourceFile  = 3
)

// BookSource describes one web site and the rules that read it.
type BookSource struct {
	URL             string       `json:"bookSourceUrl"`
	Name            string       `json:"bookSourceName"`
	Group           string       `json:"bookSourceGroup,omitempty"`
	Type            int          `json:"bookSourceType"`
	BookURLPattern  string       `json:"bookUrlPattern,omitempty"`
	CustomOrder     int          `json:"customOrder"`
	Enabled         bool         `json:"enabled"`
	EnabledExplore  bool         `json:"enabledExplore"`
	JSLib           string       `json:"jsLib,omitempty"`
	EnabledCookies  bool         `json:"enabledCookieJar"`
	ConcurrentRate  string       `json:"concurrentRate,omitempty"`
	Header          string       `json:"header,omitempty"`
	LoginURL        string       `json:"loginUrl,omitempty"`
	LoginUI         string       `json:"loginUi,omitempty"`
	LoginCheckJS    string       `json:"loginCheckJs,omitempty"`
	CoverDecodeJS   string       `json:"coverDecodeJs,omitempty"`
	Comment         string       `json:"bookSourceComment,omitempty"`
	VariableComment string       `json:"variableComment,omitempty"`
	LastUpdateTime  int64        `json:"lastUpdateTime"`
	RespondTime     int64        `json:"respondTime"`
	Weight          int          `json:"weight"`
	ExploreURL      string       `json:"exploreUrl,omitempty"`
	ExploreScreen   string       `json:"exploreScreen,omitempty"`
	Explore         *ListRule    `json:"ruleExplore,omitempty"`
	SearchURL       string       `json:"searchUrl,omitempty"`
	Search          *ListRule    `json:"ruleSearch,omitempty"`
	Info            *InfoRule    `json:"ruleBookInfo,omitempty"`
	Toc             *TocRule     `json:"ruleToc,omitempty"`
	Content         *ContentRule `json:"ruleContent,omitempty"`
	Review          *RawRule     `json:"ruleReview,omitempty"`

	// Extra holds fields this program does not know.
	Extra *jre.Object `json:"-"`
	// AllowBadCert lets this source use a server whose certificate does not
	// check out. It is a local choice and is not exported.
	AllowBadCert bool `json:"-"`
}

// ListRule reads a list of books, from a search or an explore page.
type ListRule struct {
	CheckKeyword string `json:"checkKeyWord,omitempty"`
	BookList     string `json:"bookList,omitempty"`
	Name         string `json:"name,omitempty"`
	Author       string `json:"author,omitempty"`
	Intro        string `json:"intro,omitempty"`
	Kind         string `json:"kind,omitempty"`
	LastChapter  string `json:"lastChapter,omitempty"`
	UpdateTime   string `json:"updateTime,omitempty"`
	BookURL      string `json:"bookUrl,omitempty"`
	CoverURL     string `json:"coverUrl,omitempty"`
	WordCount    string `json:"wordCount,omitempty"`

	Extra *jre.Object `json:"-"`
}

// InfoRule reads the page of a book.
type InfoRule struct {
	Init         string `json:"init,omitempty"`
	Name         string `json:"name,omitempty"`
	Author       string `json:"author,omitempty"`
	Intro        string `json:"intro,omitempty"`
	Kind         string `json:"kind,omitempty"`
	LastChapter  string `json:"lastChapter,omitempty"`
	UpdateTime   string `json:"updateTime,omitempty"`
	CoverURL     string `json:"coverUrl,omitempty"`
	TocURL       string `json:"tocUrl,omitempty"`
	WordCount    string `json:"wordCount,omitempty"`
	CanRename    string `json:"canReName,omitempty"`
	DownloadURLs string `json:"downloadUrls,omitempty"`

	Extra *jre.Object `json:"-"`
}

// TocRule reads the chapter list.
type TocRule struct {
	PreUpdateJS string `json:"preUpdateJs,omitempty"`
	ChapterList string `json:"chapterList,omitempty"`
	ChapterName string `json:"chapterName,omitempty"`
	ChapterURL  string `json:"chapterUrl,omitempty"`
	FormatJS    string `json:"formatJs,omitempty"`
	IsVolume    string `json:"isVolume,omitempty"`
	IsVip       string `json:"isVip,omitempty"`
	IsPay       string `json:"isPay,omitempty"`
	UpdateTime  string `json:"updateTime,omitempty"`
	NextTocURL  string `json:"nextTocUrl,omitempty"`

	Extra *jre.Object `json:"-"`
}

// ContentRule reads the text of a chapter.
type ContentRule struct {
	Content        string `json:"content,omitempty"`
	Title          string `json:"title,omitempty"`
	NextContentURL string `json:"nextContentUrl,omitempty"`
	WebJS          string `json:"webJs,omitempty"`
	SourceRegex    string `json:"sourceRegex,omitempty"`
	ReplaceRegex   string `json:"replaceRegex,omitempty"`
	ImageStyle     string `json:"imageStyle,omitempty"`
	ImageDecode    string `json:"imageDecode,omitempty"`
	PayAction      string `json:"payAction,omitempty"`

	Extra *jre.Object `json:"-"`
}

// RawRule is a rule that is stored and exported but never run.
type RawRule struct{ Value any }

func (r *RawRule) fromJSON(v any) bool { r.Value = v; return true }
func (r *RawRule) toJSON() any         { return r.Value }

// ruleObject accepts an object, or a string that holds one, as old exports do.
func ruleObject(v any) *jre.Object {
	if s, ok := v.(string); ok {
		o, err := parseObject(s)
		if err != nil {
			return nil
		}
		return o
	}
	o, _ := v.(*jre.Object)
	return o
}

func (r *ListRule) fromJSON(v any) bool {
	o := ruleObject(v)
	if o != nil {
		r.Extra = decode(o, r)
	}
	return o != nil
}
func (r *InfoRule) fromJSON(v any) bool {
	o := ruleObject(v)
	if o != nil {
		r.Extra = decode(o, r)
	}
	return o != nil
}
func (r *TocRule) fromJSON(v any) bool {
	o := ruleObject(v)
	if o != nil {
		r.Extra = decode(o, r)
	}
	return o != nil
}
func (r *ContentRule) fromJSON(v any) bool {
	o := ruleObject(v)
	if o != nil {
		r.Extra = decode(o, r)
	}
	return o != nil
}

func (r *ListRule) toJSON() any    { return encode(r, r.Extra) }
func (r *InfoRule) toJSON() any    { return encode(r, r.Extra) }
func (r *TocRule) toJSON() any     { return encode(r, r.Extra) }
func (r *ContentRule) toJSON() any { return encode(r, r.Extra) }

// Rules that are missing read as empty ones.
func (s *BookSource) SearchRule() *ListRule  { return orEmpty(s.Search) }
func (s *BookSource) ExploreRule() *ListRule { return orEmpty(s.Explore) }
func (s *BookSource) InfoRule() *InfoRule    { return orEmpty(s.Info) }
func (s *BookSource) TocRule() *TocRule      { return orEmpty(s.Toc) }
func (s *BookSource) ContentRule() *ContentRule {
	return orEmpty(s.Content)
}

func orEmpty[T any](p *T) *T {
	if p == nil {
		return new(T)
	}
	return p
}

// Unsupported says why the source cannot be used here, or "".
func (s *BookSource) Unsupported() string {
	switch s.Type {
	case SourceText:
		return ""
	case SourceAudio:
		return "音频书源不支持"
	case SourceImage:
		return "图片（漫画）书源不支持"
	case SourceFile:
		return "下载类书源不支持"
	}
	return fmt.Sprintf("未知类型 %d 的书源不支持", s.Type)
}

// SourceFromObject reads a source from parsed JSON.
func SourceFromObject(o *jre.Object) (*BookSource, error) {
	s := &BookSource{Enabled: true, EnabledExplore: true, EnabledCookies: true, RespondTime: 180000}
	s.Extra = decode(o, s)
	if v, ok := o.Get("enabledCookieJar"); ok && v == nil {
		s.EnabledCookies = false
	}
	if strings.TrimSpace(s.URL) == "" {
		return nil, fmt.Errorf("书源 %q 没有 bookSourceUrl", s.Name)
	}
	return s, nil
}

// ParseSource reads one source.
func ParseSource(text string) (*BookSource, error) {
	o, err := parseObject(text)
	if err != nil {
		return nil, fmt.Errorf("书源不是有效的 JSON：%w", err)
	}
	return SourceFromObject(o)
}

// ParseSources reads an exported file: one source, or a list of them. Sources
// that cannot be read are reported, and the others are still returned.
func ParseSources(text string) (list []*BookSource, err error) {
	text = strings.TrimPrefix(text, "\ufeff")
	v, err := jre.ParseJSON(text)
	if err != nil {
		return nil, fmt.Errorf("书源不是有效的 JSON：%w", err)
	}
	items, ok := v.([]any)
	if !ok {
		items = []any{v}
	}
	var bad []error
	for i, it := range items {
		o, ok := it.(*jre.Object)
		if !ok {
			bad = append(bad, fmt.Errorf("第 %d 项不是对象", i+1))
			continue
		}
		s, err := SourceFromObject(o)
		if err != nil {
			bad = append(bad, fmt.Errorf("第 %d 项：%w", i+1, err))
			continue
		}
		list = append(list, s)
	}
	return list, errors.Join(bad...)
}

// Object is the source as an ordered JSON object, as Android exports it.
func (s *BookSource) Object() *jre.Object { return encode(s, s.Extra) }

// JSON writes the source for export.
func (s *BookSource) JSON() string { return jre.JSON(s.Object()) }

// RuleJSON writes one rule group, or "" when it is missing.
func RuleJSON(r any) string {
	if e, ok := r.(encoder); ok {
		return jre.JSON(e.toJSON())
	}
	return ""
}
