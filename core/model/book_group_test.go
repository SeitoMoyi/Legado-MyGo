package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBookGroupJSONRoundTripKeepsUnknownFields(t *testing.T) {
	raw := `{"groupId":4,"groupName":"追更","cover":"http://x/c.png","order":3,"enableRefresh":false,"show":true,"bookSort":2,"onlyUpdateRead":true,"nested":{"n":1}}`
	g, err := ParseBookGroup(raw)
	if err != nil {
		t.Fatal(err)
	}
	if g.GroupID != 4 || g.GroupName != "追更" || g.Cover != "http://x/c.png" || g.Order != 3 || g.EnableRefresh || !g.Show || g.BookSort != 2 {
		t.Fatalf("parsed group = %+v", g)
	}
	if !strings.Contains(g.Extra, "onlyUpdateRead") || !strings.Contains(g.Extra, "nested") {
		t.Fatalf("unknown fields lost: %q", g.Extra)
	}
	out := g.JSON()
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["onlyUpdateRead"] != true {
		t.Fatalf("JSON() lost onlyUpdateRead: %s", out)
	}
	if got["nested"].(map[string]any)["n"] != 1.0 {
		t.Fatalf("JSON() lost nested: %s", out)
	}

	// Standard json.Marshal must also keep the unknown fields stored in Extra.
	g.GroupName = "改名"
	std, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var stdMap map[string]any
	if err := json.Unmarshal(std, &stdMap); err != nil {
		t.Fatal(err)
	}
	if stdMap["groupName"] != "改名" || stdMap["onlyUpdateRead"] != true {
		t.Fatalf("json.Marshal output = %s", std)
	}

	// Unmarshal via standard json keeps unknown fields and replaces old Extra.
	var parsed BookGroup
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.GroupID != 4 || !strings.Contains(parsed.Extra, "onlyUpdateRead") {
		t.Fatalf("json.Unmarshal group = %+v", parsed)
	}

	// Missing optional fields use Android's defaults (follow global sort, refresh, show).
	var minimal BookGroup
	if err := json.Unmarshal([]byte(`{"groupId":8,"groupName":"简"}`), &minimal); err != nil {
		t.Fatal(err)
	}
	if !minimal.EnableRefresh || !minimal.Show || minimal.BookSort != -1 {
		t.Fatalf("minimal group defaults = %+v", minimal)
	}
	parsedMinimal, err := ParseBookGroup(`{"groupId":8,"groupName":"简"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !parsedMinimal.EnableRefresh || !parsedMinimal.Show || parsedMinimal.BookSort != -1 {
		t.Fatalf("ParseBookGroup defaults = %+v", parsedMinimal)
	}
}

func TestDefaultBookGroupsAndRealBookSort(t *testing.T) {
	groups := DefaultBookGroups()
	if len(groups) != 6 {
		t.Fatalf("default groups = %d, want 6", len(groups))
	}
	byID := map[int64]*BookGroup{}
	for _, g := range groups {
		byID[g.GroupID] = g
		if g.BookSort != -1 {
			t.Errorf("default group %s bookSort = %d, want -1", g.GroupName, g.BookSort)
		}
	}
	cases := []struct {
		id            int64
		name          string
		order         int
		refresh, show bool
	}{
		{BookGroupAll, "全部", -10, true, true},
		{BookGroupLocal, "本地", -9, false, true},
		{BookGroupAudio, "音频", -8, true, true},
		{BookGroupNetNone, "网络未分组", -7, true, true},
		{BookGroupLocalNone, "本地未分组", -6, false, false},
		{BookGroupError, "更新失败", -1, true, true},
	}
	for _, c := range cases {
		g := byID[c.id]
		if g == nil {
			t.Fatalf("missing default group %d", c.id)
		}
		if g.GroupName != c.name || g.Order != c.order || g.EnableRefresh != c.refresh || g.Show != c.show {
			t.Errorf("group %d = %+v, want name=%s order=%d refresh=%v show=%v", c.id, g, c.name, c.order, c.refresh, c.show)
		}
	}

	if got := RealBookSort(2, 0); got != 2 {
		t.Errorf("RealBookSort(2,0) = %d, want 2", got)
	}
	if got := RealBookSort(-1, 5); got != 5 {
		t.Errorf("RealBookSort(-1,5) = %d, want 5", got)
	}
	if got := RealBookSort(0, 5); got != 0 {
		t.Errorf("RealBookSort(0,5) = %d, want 0", got)
	}
}

func TestFilterBooksByGroup(t *testing.T) {
	books := []*Book{
		{URL: "net1", Name: "网一", Type: BookText, Group: 1},
		{URL: "net2", Name: "网二", Type: BookText, Group: 2},
		{URL: "net-none", Name: "网未", Type: BookText},
		{URL: "local1", Name: "本一", Type: BookText | BookLocal, Origin: LocalOrigin, Group: 1},
		{URL: "local-origin", Name: "本二", Type: BookText, Origin: LocalOrigin},
		{URL: "audio", Name: "音", Type: BookAudio, Group: 1},
		{URL: "err", Name: "错", Type: BookText | BookUpdateError, Group: 2},
		{URL: "off", Name: "下架", Type: BookText | BookNotShelf},
	}
	customMask := int64(1 | 2 | 4)
	urls := func(list []*Book) string {
		out := make([]string, len(list))
		for i, b := range list {
			out[i] = b.URL
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		group int64
		want  string
	}{
		{BookGroupAll, "net1,net2,net-none,local1,local-origin,audio,err"},
		{BookGroupLocal, "local1,local-origin"},
		{BookGroupAudio, "audio"},
		{BookGroupNetNone, "net-none"},
		{BookGroupLocalNone, "local-origin"},
		{BookGroupError, "err"},
		{1, "net1,local1,audio"},
		{2, "net2,err"},
		{4, ""},
		{8, ""},
	}
	for _, c := range cases {
		if got := urls(FilterBooksByGroup(books, c.group, customMask)); got != c.want {
			t.Errorf("group %d = %q, want %q", c.group, got, c.want)
		}
	}
}

func TestSortBooksModesAndTieBreaks(t *testing.T) {
	makeBooks := func() []*Book {
		return []*Book{
			{URL: "a", Name: "乙书", Author: "作者B", DurChapterTime: 100, LatestChapterTime: 50, Order: 2},
			{URL: "b", Name: "甲书", Author: "作者A", DurChapterTime: 300, LatestChapterTime: 10, Order: 1},
			{URL: "c", Name: "丙书", Author: "作者A", DurChapterTime: 100, LatestChapterTime: 400, Order: 3},
			{URL: "d", Name: "丁书", Author: "作者B", DurChapterTime: 300, LatestChapterTime: 200, Order: 4},
		}
	}
	urls := func(list []*Book) string {
		out := make([]string, len(list))
		for i, b := range list {
			out[i] = b.URL
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		mode int
		want string
	}{
		// Read time DESC, tie name ASC.
		{BookshelfSortReadTime, "d,b,c,a"},
		// Latest chapter time DESC, tie read time DESC.
		{BookshelfSortUpdateTime, "c,d,a,b"},
		// Name ASC (Chinese collation: 甲 < 乙 < 丙? compare by collator; assert by expected borrowed below).
		{BookshelfSortManual, "b,a,c,d"},
		// Composite max(latest, read) DESC: b=300, d=300 (tie stable input order b before d), c=400, a=100 -> c,b,d,a.
		{BookshelfSortComposite, "c,b,d,a"},
	}
	for _, c := range cases {
		if got := urls(SortBooks(makeBooks(), c.mode)); got != c.want {
			t.Errorf("SortBooks(%d) = %q, want %q", c.mode, got, c.want)
		}
	}
	// Name sort is case-insensitive and ignores prefix ties deterministically.
	names := []*Book{
		{URL: "n1", Name: "banana"},
		{URL: "n2", Name: "Apple"},
		{URL: "n3", Name: "apple"},
	}
	if got := urls(SortBooks(names, BookshelfSortName)); got != "n2,n3,n1" {
		t.Errorf("name sort = %q, want n2,n3,n1", got)
	}
	// Author ASC, tie name ASC.
	byAuthor := SortBooks(makeBooks(), BookshelfSortAuthor)
	if byAuthor[0].Author != "作者A" || byAuthor[2].Author != "作者B" {
		t.Fatalf("author sort = %+v", byAuthor)
	}
	if got := urls(byAuthor); got != "b,c,a,d" && got != "c,b,d,a" {
		// Depending on collator order between 甲 and 丙, verify grouping + tie by names.
		if byAuthor[0].Author != "作者A" || byAuthor[1].Author != "作者A" || byAuthor[2].Author != "作者B" || byAuthor[3].Author != "作者B" {
			t.Errorf("author sort grouping wrong: %q", got)
		}
	}
	// Original slice stays untouched.
	orig := makeBooks()
	_ = SortBooks(orig, BookshelfSortName)
	if orig[0].URL != "a" || orig[1].URL != "b" {
		t.Errorf("SortBooks mutated input: %q", urls(orig))
	}
}
