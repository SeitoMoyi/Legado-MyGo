package model

import (
	"encoding/json"
	"sort"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"legado-mygo/core/jre"
)

// System book group IDs.
const (
	BookGroupAll       int64 = -1
	BookGroupLocal     int64 = -2
	BookGroupAudio     int64 = -3
	BookGroupNetNone   int64 = -4
	BookGroupLocalNone int64 = -5
	BookGroupError     int64 = -11
)

// Bookshelf layout modes.
const (
	BookshelfLayoutList = 0
	BookshelfLayout3    = 1
	BookshelfLayout4    = 2
	BookshelfLayout5    = 3
	BookshelfLayout6    = 4
)

// Bookshelf sort modes.
const (
	BookshelfSortReadTime   = 0
	BookshelfSortUpdateTime = 1
	BookshelfSortName       = 2
	BookshelfSortManual     = 3
	BookshelfSortComposite  = 4
	BookshelfSortAuthor     = 5
)

// BookGroup is one bookshelf group as stored in book_groups and bookGroup.json.
type BookGroup struct {
	GroupID       int64  `json:"groupId"`
	GroupName     string `json:"groupName"`
	Cover         string `json:"cover,omitempty"`
	Order         int    `json:"order"`
	EnableRefresh bool   `json:"enableRefresh"`
	Show          bool   `json:"show"`
	BookSort      int    `json:"bookSort"`
	Extra         string `json:"-"`
}

var bookGroupKnownKeys = map[string]bool{
	"groupId": true, "groupName": true, "cover": true, "order": true,
	"enableRefresh": true, "show": true, "bookSort": true,
}

func (g *BookGroup) UnmarshalJSON(data []byte) error {
	type plain BookGroup
	p := plain{EnableRefresh: true, Show: true, BookSort: -1}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*g = BookGroup(p)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		for k := range raw {
			if bookGroupKnownKeys[k] {
				delete(raw, k)
			}
		}
		if len(raw) > 0 {
			if b, err := json.Marshal(raw); err == nil {
				g.Extra = string(b)
			}
		}
	}
	return nil
}

func (g BookGroup) MarshalJSON() ([]byte, error) {
	type plain BookGroup
	known, err := json.Marshal(plain(g))
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(known, &out); err != nil {
		return nil, err
	}
	if g.Extra != "" {
		var extra map[string]json.RawMessage
		if err := json.Unmarshal([]byte(g.Extra), &extra); err == nil {
			for k, v := range extra {
				if _, exists := out[k]; !exists {
					out[k] = v
				}
			}
		}
	}
	return json.Marshal(out)
}

// ParseBookGroup reads a group from Android's JSON form, keeping unknown fields.
func ParseBookGroup(text string) (*BookGroup, error) {
	o, err := parseObject(text)
	if err != nil {
		return nil, err
	}
	g := &BookGroup{EnableRefresh: true, Show: true, BookSort: -1}
	if extra := decode(o, g); extra != nil && len(extra.Keys()) > 0 {
		g.Extra = jre.JSON(extra)
	}
	return g, nil
}

// JSON writes the group with its unknown fields.
func (g *BookGroup) JSON() string {
	if g == nil {
		return "{}"
	}
	var extra *jre.Object
	if g.Extra != "" {
		if o, err := parseObject(g.Extra); err == nil {
			extra = o
		}
	}
	return jre.JSON(encode(g, extra))
}

// DefaultBookGroups returns the system groups every shelf starts with.
func DefaultBookGroups() []*BookGroup {
	return []*BookGroup{
		{GroupID: BookGroupAll, GroupName: "全部", Order: -10, EnableRefresh: true, Show: true, BookSort: -1},
		{GroupID: BookGroupLocal, GroupName: "本地", Order: -9, EnableRefresh: false, Show: true, BookSort: -1},
		{GroupID: BookGroupAudio, GroupName: "音频", Order: -8, EnableRefresh: true, Show: true, BookSort: -1},
		{GroupID: BookGroupNetNone, GroupName: "网络未分组", Order: -7, EnableRefresh: true, Show: true, BookSort: -1},
		{GroupID: BookGroupLocalNone, GroupName: "本地未分组", Order: -6, EnableRefresh: false, Show: false, BookSort: -1},
		{GroupID: BookGroupError, GroupName: "更新失败", Order: -1, EnableRefresh: true, Show: true, BookSort: -1},
	}
}

// RealBookSort picks a group's own sort, or the global one when it follows it.
func RealBookSort(groupSort, globalSort int) int {
	if groupSort >= 0 {
		return groupSort
	}
	return globalSort
}

func isLocalBook(b *Book) bool {
	return b.Origin == LocalOrigin || b.Type&BookLocal != 0
}

// FilterBooksByGroup returns shelf books that belong to groupID.
func FilterBooksByGroup(books []*Book, groupID int64, customMask int64) []*Book {
	out := make([]*Book, 0, len(books))
	for _, b := range books {
		if b == nil || b.Type&BookNotShelf != 0 {
			continue
		}
		match := false
		switch {
		case groupID == BookGroupAll:
			match = true
		case groupID == BookGroupLocal:
			match = isLocalBook(b)
		case groupID == BookGroupAudio:
			match = b.Type&BookAudio != 0
		case groupID == BookGroupNetNone:
			match = !isLocalBook(b) && b.Group&customMask == 0
		case groupID == BookGroupLocalNone:
			match = isLocalBook(b) && b.Group&customMask == 0
		case groupID == BookGroupError:
			match = b.Type&BookUpdateError != 0
		case groupID > 0:
			match = b.Group&groupID != 0
		}
		if match {
			out = append(out, b)
		}
	}
	return out
}

var shelfCollator = collate.New(language.SimplifiedChinese)

func lessText(a, b string) int {
	d := shelfCollator.CompareString(strings.ToLower(a), strings.ToLower(b))
	if d != 0 {
		return d
	}
	return strings.Compare(a, b)
}

// SortBooks returns a sorted copy of books for sortMode.
func SortBooks(books []*Book, sortMode int) []*Book {
	out := make([]*Book, len(books))
	copy(out, books)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch sortMode {
		case BookshelfSortUpdateTime:
			if a.LatestChapterTime != b.LatestChapterTime {
				return a.LatestChapterTime > b.LatestChapterTime
			}
			return a.DurChapterTime > b.DurChapterTime
		case BookshelfSortName:
			return lessText(a.Name, b.Name) < 0
		case BookshelfSortManual:
			if a.Order != b.Order {
				return a.Order < b.Order
			}
			return a.DurChapterTime > b.DurChapterTime
		case BookshelfSortComposite:
			at, bt := max(a.LatestChapterTime, a.DurChapterTime), max(b.LatestChapterTime, b.DurChapterTime)
			return at > bt
		case BookshelfSortAuthor:
			if d := lessText(a.Author, b.Author); d != 0 {
				return d < 0
			}
			return lessText(a.Name, b.Name) < 0
		default:
			if a.DurChapterTime != b.DurChapterTime {
				return a.DurChapterTime > b.DurChapterTime
			}
			return lessText(a.Name, b.Name) < 0
		}
	})
	return out
}
