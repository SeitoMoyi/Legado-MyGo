package content

import (
	"context"
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func TestConversionLeavesImageTagsAndRulesCanRemoveThem(t *testing.T) {
	tag := `<img src="https://img.example/体验.png,{"headers":{"Referer":"体验.com"}}" alt="体验">`
	book := &model.Book{Name: "测试书"}
	ch := &model.Chapter{Title: "标题", Index: 0}
	body := "体验前文\n" + tag + "\n体验末行"
	opts := Options{UseReplaceRule: true, ChineseConverter: ChineseSimplifiedToTraditional}
	res, err := Process(context.Background(), body, book, ch, RuleSet{}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, tag) || !strings.Contains(res.Text, "體驗前文") || !strings.Contains(res.Text, "體驗末行") {
		t.Fatalf("conversion result:\n%s", res.Text)
	}
	rule := testReplaceRule(1, "去图片", `<img[^>]*>\n?`, "", true, true, false)
	res, err = Process(context.Background(), body, book, ch, RuleSet{Content: []*model.ReplaceRule{rule}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Text, "<img") || !strings.Contains(res.Text, "體驗末行") {
		t.Fatalf("the rule did not remove the picture:\n%s", res.Text)
	}
}
