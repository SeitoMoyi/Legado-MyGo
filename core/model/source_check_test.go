package model

import (
	"reflect"
	"strings"
	"testing"
)

func TestBookSourceCloneKeepsIndependentExtras(t *testing.T) {
	s, err := ParseSource(`{"bookSourceUrl":"https://a.example","bookSourceName":"A","customUnknown":{"k":1},"ruleSearch":{"bookList":".a","myRuleField":"x"},"ruleReview":{"reviewUrl":"r"}}`)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Clone()
	c.Name = "B"
	c.Search.BookList = ".b"
	c.Search.Extra.Set("myRuleField", "y")
	c.Extra.Set("customUnknown", "changed")

	if s.Name != "A" || s.Search.BookList != ".a" {
		t.Fatalf("original mutated: %+v", s)
	}
	if v, _ := s.Extra.Get("customUnknown"); v == "changed" {
		t.Fatal("Extra map shared")
	}
	if v, _ := s.Search.Extra.Get("myRuleField"); v != "x" {
		t.Fatalf("rule Extra shared: %v", v)
	}
	if c.Review == nil || c.Review.Value == nil {
		t.Fatal("review lost")
	}
}

func TestInvalidGroupsAndErrorComments(t *testing.T) {
	s := &BookSource{Group: "我的分组,搜索失效,js失效,校验超时,搜索链接规则为空,发现正文失效", Comment: "用户备注第一段\n\n第二段"}
	if !s.HasInvalidGroup() {
		t.Fatal("expected invalid groups")
	}
	s.RemoveInvalidGroups()
	if s.Group != "我的分组,搜索链接规则为空" {
		t.Fatalf("unexpected groups after cleanup: %q", s.Group)
	}
	s.RemoveInvalidGroups() // idempotent
	if s.Group != "我的分组,搜索链接规则为空" {
		t.Fatalf("not idempotent: %q", s.Group)
	}

	s.AddErrorComment("timeout")
	s.AddErrorComment("second failure")
	s.AddErrorComment("third")
	if !stringsHasPrefixCount(s.Comment, "// Error: ", 3) {
		t.Fatalf("expected 3 error blocks: %q", s.Comment)
	}
	s.RemoveErrorComment()
	if s.Comment != "用户备注第一段\n\n第二段" {
		t.Fatalf("user comment damaged: %q", s.Comment)
	}
	if s.HasInvalidGroup() {
		t.Fatal("搜索链接规则为空 is not a failure group")
	}

	s.Group = "自己的分组,网站失效"
	s.RemoveInvalidGroups()
	if !reflect.DeepEqual(s.SourceGroups(), []string{"自己的分组"}) {
		t.Fatalf("own group lost: %q", s.Group)
	}
}

func stringsHasPrefixCount(text, prefix string, want int) bool {
	n := 0
	for _, part := range strings.Split(text, "\n\n") {
		if strings.HasPrefix(part, prefix) {
			n++
		}
	}
	return n == want
}

func TestErrorCommentOfSeveralParagraphsGoesAway(t *testing.T) {
	s := &BookSource{Comment: "我的备注"}
	s.AddErrorComment("第一段\n\n第二段")
	s.RemoveErrorComment()
	if s.Comment != "我的备注" {
		t.Fatalf("comment = %q", s.Comment)
	}
}
