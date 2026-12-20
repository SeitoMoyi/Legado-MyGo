package store

import (
	"path/filepath"
	"slices"
	"testing"

	"legado-mygo/core/model"
)

func openManageStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "sources.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func sourceList(t *testing.T, s *Store) []*model.BookSource {
	t.Helper()
	list, err := s.Sources()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func sourceURLs(list []*model.BookSource) []string {
	out := make([]string, len(list))
	for i, src := range list {
		out[i] = src.URL
	}
	return out
}

func TestSourceOrderRenumbersCollisionsAndDrivesSearchOrder(t *testing.T) {
	s := openManageStore(t)
	mk := func(url, name string, order int) *model.BookSource {
		return &model.BookSource{URL: url, Name: name, Enabled: true, EnabledExplore: true,
			SearchURL: "/s", CustomOrder: order}
	}
	a, b, c := mk("https://a.test", "A", 5), mk("https://b.test", "B", 5), mk("https://c.test", "C", 1)
	if err := s.SaveSources(a, b, c); err != nil {
		t.Fatal(err)
	}
	if got := sourceURLs(sourceList(t, s)); !slices.Equal(got, []string{c.URL, a.URL, b.URL}) {
		// The order column is custom_order first; insertion rowid breaks ties.
		t.Fatalf("initial order = %v", got)
	}
	if err := s.ReorderSources([]string{c.URL, b.URL, a.URL}); err != nil {
		t.Fatal(err)
	}
	got := sourceList(t, s)
	if want := []string{c.URL, b.URL, a.URL}; !slices.Equal(sourceURLs(got), want) {
		t.Fatalf("after move = %v, want %v", sourceURLs(got), want)
	}
	for i, src := range got {
		if src.CustomOrder != i {
			t.Fatalf("source %s customOrder = %d, want %d", src.URL, src.CustomOrder, i)
		}
	}
	searchable, err := s.SearchableSources()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{c.URL, b.URL, a.URL}; !slices.Equal(sourceURLs(searchable), want) {
		t.Fatalf("SearchableSources order = %v, want %v", sourceURLs(searchable), want)
	}

	if err := s.MoveSources([]string{a.URL, c.URL}, false); err != nil {
		t.Fatal(err)
	}
	if got := sourceURLs(sourceList(t, s)); !slices.Equal(got, []string{b.URL, c.URL, a.URL}) {
		t.Fatalf("after MoveSources bottom = %v", got)
	}
	if err := s.MoveSources([]string{b.URL}, true); err != nil {
		t.Fatal(err)
	}
	if got := sourceURLs(sourceList(t, s)); !slices.Equal(got, []string{b.URL, c.URL, a.URL}) {
		t.Fatalf("after MoveSources top = %v", got)
	}
	order := []string{c.URL, b.URL, a.URL}
	if err := s.ReorderSources(order); err != nil {
		t.Fatal(err)
	}
	if got := sourceURLs(sourceList(t, s)); !slices.Equal(got, order) {
		t.Fatalf("after ReorderSources = %v, want %v", got, order)
	}
	if err := s.ReorderSources([]string{a.URL}); err == nil {
		t.Fatal("incomplete order was accepted")
	}
}

func TestSourceBatchOperationsAreTransactions(t *testing.T) {
	s := openManageStore(t)
	mk := func(url, name, group string) *model.BookSource {
		return &model.BookSource{URL: url, Name: name, Group: group, Enabled: true, EnabledExplore: false,
			SearchURL: "/s"}
	}
	a, b, c := mk("https://a.test", "A", "甲,乙"), mk("https://b.test", "B", "乙；丙"), mk("https://c.test", "C", "")
	a.Extra = nil
	if err := s.SaveSources(a, b, c); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSourcesExploreEnabled([]string{a.URL, b.URL}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSourceGroups([]string{a.URL, c.URL}, []string{"丁,甲"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSourceGroups([]string{a.URL, b.URL}, []string{"乙"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameSourceGroup("丙", "新丙"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSourceGroup("甲"); err != nil {
		t.Fatal(err)
	}
	gotA, _ := s.Source(a.URL)
	gotB, _ := s.Source(b.URL)
	gotC, _ := s.Source(c.URL)
	if gotA.Group != "丁" || !gotA.EnabledExplore {
		t.Fatalf("A = %+v", gotA)
	}
	if gotB.Group != "新丙" || gotC.Group != "丁" {
		t.Fatalf("groups: B=%q C=%q", gotB.Group, gotC.Group)
	}

	if _, err := s.db.Exec(`CREATE TRIGGER fail_b BEFORE UPDATE OF enabled ON book_sources
		WHEN url = 'https://b.test' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSourcesEnabled([]string{a.URL, b.URL}, false); err == nil {
		t.Fatal("batch enable unexpectedly succeeded")
	}
	gotA, _ = s.Source(a.URL)
	if !gotA.Enabled {
		t.Fatal("first source changed despite failed transaction")
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_b"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSourcesEnabled([]string{a.URL, b.URL}, false); err != nil {
		t.Fatal(err)
	}

	if err := s.CachePut("v_"+a.URL+"_k", "value", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSources([]string{a.URL, b.URL}); err != nil {
		t.Fatal(err)
	}
	if got := sourceList(t, s); len(got) != 1 || got[0].URL != c.URL {
		t.Fatalf("after delete = %v", sourceURLs(got))
	}
	if _, ok := s.CacheGet("v_" + a.URL + "_k"); ok {
		t.Fatal("batch delete left source cache behind")
	}
}
