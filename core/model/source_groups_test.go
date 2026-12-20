package model

import (
	"slices"
	"testing"
)

func TestSourceGroupsSplitAddRemoveAndCollect(t *testing.T) {
	src := &BookSource{Group: " 武侠, 免费；武侠; 连载，  "}
	got := src.SourceGroups()
	want := []string{"武侠", "免费", "连载"}
	if !slices.Equal(got, want) {
		t.Fatalf("SourceGroups = %v, want %v", got, want)
	}
	if !src.HasSourceGroup("免费") || src.HasSourceGroup("费") {
		t.Fatalf("HasSourceGroup did not match exact group")
	}

	src.AddSourceGroups("免费", "完结；新书")
	if src.Group != "武侠,免费,连载,完结,新书" {
		t.Fatalf("after AddSourceGroups = %q", src.Group)
	}
	src.RemoveSourceGroups("免费,新书")
	if src.Group != "武侠,连载,完结" {
		t.Fatalf("after RemoveSourceGroups = %q", src.Group)
	}
	src.RemoveSourceGroups("不存在")
	if src.Group != "武侠,连载,完结" {
		t.Fatalf("removing a missing group changed %q", src.Group)
	}

	all := CollectSourceGroups([]*BookSource{
		{Group: "乙,甲"},
		nil,
		{Group: "甲；丙"},
	})
	if !slices.Equal(all, []string{"乙", "甲", "丙"}) {
		t.Fatalf("CollectSourceGroups = %v", all)
	}
}
