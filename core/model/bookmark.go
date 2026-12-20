package model

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"legado-mygo/core/jre"
)

// Bookmark is one Android Legado bookmark. Extra keeps JSON fields this
// program does not know.
type Bookmark struct {
	Time         int64  `json:"time"`
	BookName     string `json:"bookName"`
	BookAuthor   string `json:"bookAuthor"`
	ChapterIndex int    `json:"chapterIndex"`
	ChapterPos   int    `json:"chapterPos"`
	ChapterName  string `json:"chapterName"`
	BookText     string `json:"bookText"`
	Content      string `json:"content"`

	Extra *jre.Object `json:"-"`
}

var lastBookmarkTime atomic.Int64

// NextBookmarkTime gives an increasing millisecond timestamp for use as the
// primary key, even when several bookmarks are added in the same millisecond.
func NextBookmarkTime() int64 {
	for {
		now := time.Now().UnixMilli()
		last := lastBookmarkTime.Load()
		if now <= last {
			now = last + 1
		}
		if lastBookmarkTime.CompareAndSwap(last, now) {
			return now
		}
	}
}

// NewBookmark makes a bookmark for the given place.
func NewBookmark(bookName, bookAuthor string, chapterIndex, chapterPos int, chapterName, bookText string) *Bookmark {
	return &Bookmark{
		Time:         NextBookmarkTime(),
		BookName:     bookName,
		BookAuthor:   bookAuthor,
		ChapterIndex: chapterIndex,
		ChapterPos:   chapterPos,
		ChapterName:  chapterName,
		BookText:     bookText,
	}
}

// Object returns the Android JSON object, including unknown fields.
func (b *Bookmark) Object() *jre.Object { return encode(b, b.Extra) }

// JSON writes one bookmark as Android does.
func (b *Bookmark) JSON() string { return jre.JSON(b.Object()) }

// BookmarksJSON writes a list of bookmarks as a JSON array.
func BookmarksJSON(list []*Bookmark) string {
	items := make([]any, 0, len(list))
	for _, b := range list {
		if b != nil {
			items = append(items, b.Object())
		}
	}
	return jre.JSON(items)
}

// BookmarksMarkdown writes bookmarks as Android's Markdown export does.
func BookmarksMarkdown(list []*Bookmark) string {
	var sb strings.Builder
	name, author := "", ""
	for _, b := range list {
		if b == nil {
			continue
		}
		if b.BookName != name || b.BookAuthor != author {
			name, author = b.BookName, b.BookAuthor
			fmt.Fprintf(&sb, "## %s %s\n\n", b.BookName, b.BookAuthor)
		}
		fmt.Fprintf(&sb, "#### %s\n\n", b.ChapterName)
		fmt.Fprintf(&sb, "###### 原文\n %s\n\n", b.BookText)
		fmt.Fprintf(&sb, "###### 摘要\n %s\n\n", b.Content)
	}
	return sb.String()
}
