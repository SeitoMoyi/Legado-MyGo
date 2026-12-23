package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"legado-mygo/core/model"
)

// WebDavTag is Android's BookType.webDavTag prefix on a local book's origin.
const WebDavTag = "webDav::"

// SortKey chooses how a remote folder is ordered.
type SortKey int

const (
	// SortTime is Android's RemoteBookSort.Default (last modified time).
	SortTime SortKey = iota
	// SortName sorts by natural file name order (AlphanumComparator).
	SortName
)

// ErrNotRemoteBook means a book has no webDav:: origin.
var ErrNotRemoteBook = errors.New("这本书不是 WebDAV 远程书籍")

// Book is one remote file or folder, mirroring Android's RemoteBook.
type Book struct {
	Filename    string
	Path        string
	Size        int64
	LastModify  int64 // epoch milliseconds, like Android
	ContentType string
	OnShelf     bool
	IsDir       bool
}

// OriginURL builds Android's origin for a WebDAV book: webDav::<url> with an
// optional ,{"serverID":id} CustomUrl attribute when serverID is not the default
// WebDAV (-1). For default WebDAV Android passes null serverID, so only the URL
// is stored.
func OriginURL(rawURL string, serverID int64) string {
	if serverID == DefaultServerID || serverID == 0 {
		return WebDavTag + rawURL
	}
	return WebDavTag + rawURL + ",{\"serverID\":" + strconv.FormatInt(serverID, 10) + "}"
}

// ParseOrigin extracts the file URL and server ID from a webDav:: origin. When
// no serverID attribute is present, serverID is DefaultServerID. Android's
// CustomUrl separator is a comma followed by an optional-space `{`.
func ParseOrigin(origin string) (rawURL string, serverID int64, ok bool) {
	if !strings.HasPrefix(origin, WebDavTag) {
		return "", 0, false
	}
	rest := origin[len(WebDavTag):]
	serverID = DefaultServerID
	for i := len(rest) - 1; i >= 0; i-- {
		if rest[i] != ',' {
			continue
		}
		tail := strings.TrimSpace(rest[i+1:])
		if !strings.HasPrefix(tail, "{") {
			continue
		}
		dec := json.NewDecoder(bytes.NewBufferString(tail))
		dec.UseNumber()
		var attrs map[string]any
		if err := dec.Decode(&attrs); err != nil {
			continue
		}
		if tok, err := dec.Token(); err != io.EOF || tok != nil {
			continue
		}
		rawURL = strings.TrimSpace(rest[:i])
		if v, exists := attrs["serverID"]; exists && v != nil {
			if id, parsed := numberToInt64(v); parsed {
				serverID = id
			}
		}
		return rawURL, serverID, rawURL != ""
	}
	rawURL = strings.TrimSpace(rest)
	return rawURL, serverID, rawURL != ""
}

func numberToInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		if f, err := n.Float64(); err == nil {
			return int64(f), true
		}
	case float64:
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i, err == nil
	}
	return 0, false
}

// CleanRemoteURL returns the plain URL from either a bare URL with an optional
// CustomUrl JSON tail or a full webDav:: origin string.
func CleanRemoteURL(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, WebDavTag)
	for i := strings.LastIndexByte(s, ','); i >= 0; i = strings.LastIndexByte(s[:i], ',') {
		if strings.HasPrefix(strings.TrimSpace(s[i+1:]), "{") {
			return strings.TrimSpace(s[:i])
		}
	}
	return strings.TrimSpace(s)
}

// RemoteOriginOf returns the file URL of a webDav:: origin, or "" for others.
func RemoteOriginOf(b *model.Book) string {
	if b == nil {
		return ""
	}
	u, _, ok := ParseOrigin(b.Origin)
	if !ok {
		return ""
	}
	return u
}

// SortBooks returns a sorted copy of list, with folders first in every mode,
// matching Android's RemoteBookViewModel sorting (Name/Time x ascending).
func SortBooks(list []*Book, key SortKey, ascending bool) []*Book {
	out := append([]*Book(nil), list...)
	sort.SliceStable(out, func(i, j int) bool {
		return lessBook(out[i], out[j], key, ascending)
	})
	return out
}

func lessBook(a, b *Book, key SortKey, ascending bool) bool {
	if a.IsDir != b.IsDir {
		return a.IsDir
	}
	if key == SortName {
		c := compareAlphanum(a.Filename, b.Filename)
		if c != 0 {
			if ascending {
				return c < 0
			}
			return c > 0
		}
		return a.LastModify > b.LastModify
	}
	if a.LastModify != b.LastModify {
		if ascending {
			return a.LastModify < b.LastModify
		}
		return a.LastModify > b.LastModify
	}
	return compareAlphanum(a.Filename, b.Filename) < 0
}

// FilterBooks returns books whose file name contains query. Blank query keeps all.
func FilterBooks(list []*Book, query string) []*Book {
	if strings.TrimSpace(query) == "" {
		return append([]*Book(nil), list...)
	}
	out := make([]*Book, 0, len(list))
	for _, b := range list {
		if strings.Contains(b.Filename, query) {
			out = append(out, b)
		}
	}
	return out
}

// compareAlphanum mirrors Android's AlphanumComparator: numeric chunks compare
// by chunk length then digits, other chunks by plain string order.
func compareAlphanum(s1, s2 string) int {
	i1, i2 := 0, 0
	for i1 < len(s1) && i2 < len(s2) {
		c1 := nextChunk(s1, &i1)
		c2 := nextChunk(s2, &i2)
		var res int
		if isASCIIDigit(c1[0]) && isASCIIDigit(c2[0]) {
			res = len(c1) - len(c2)
			if res == 0 {
				res = strings.Compare(c1, c2)
			}
		} else {
			res = strings.Compare(c1, c2)
		}
		if res != 0 {
			return res
		}
	}
	return len(s1) - len(s2)
}

func nextChunk(s string, pos *int) string {
	start := *pos
	firstDigit := isASCIIDigit(s[start])
	p := start + 1
	for p < len(s) {
		d := isASCIIDigit(s[p])
		if d != firstDigit {
			break
		}
		p++
	}
	*pos = p
	return s[start:p]
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// MarkOnShelf marks non-folder books already on the shelf (by file name like
// Android's LocalBook.isOnBookShelf, or by matching WebDAV origin URL).
func MarkOnShelf(list []*Book, shelf []*model.Book) {
	if len(list) == 0 || len(shelf) == 0 {
		return
	}
	names := make(map[string]bool, len(shelf))
	origins := make(map[string]bool, len(shelf))
	for _, b := range shelf {
		if b == nil {
			continue
		}
		if b.OriginName != "" {
			names[b.OriginName] = true
		}
		if u := RemoteOriginOf(b); u != "" {
			origins[u] = true
		}
	}
	for _, item := range list {
		if item == nil || item.IsDir {
			continue
		}
		item.OnShelf = names[item.Filename] || origins[item.Path]
	}
}

// FindShelfBookForRemote returns the shelf book matching a remote entry, by
// exact remote origin URL first and otherwise by OriginName (like Android's
// LocalBook.isOnBookShelf / getBookByFileName).
func FindShelfBookForRemote(item *Book, shelf []*model.Book) *model.Book {
	if item == nil || item.IsDir {
		return nil
	}
	var byName *model.Book
	for _, b := range shelf {
		if b == nil {
			continue
		}
		if u := RemoteOriginOf(b); u != "" && u == item.Path {
			return b
		}
		if b.OriginName == item.Filename && byName == nil {
			byName = b
		}
	}
	return byName
}

// FileExt returns the extension without dot, keeping case like Android's
// substringAfterLast(".").
func FileExt(name string) string {
	ext := filepath.Ext(name)
	if ext == "" {
		return ""
	}
	return ext[1:]
}
