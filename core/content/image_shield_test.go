package content

import (
	"context"
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func TestReplacementAndConversionLeaveImageTagsIntact(t *testing.T) {
	tag := `<img src="https://img.example/體驗.png,{"headers":{"Referer":"體驗.com"}}" alt="體驗">`
	rule := testReplaceRule(1, "img-shield", "體驗", "替换", false, true, false)
	book := &model.Book{Name: "测试书"}
	ch := &model.Chapter{Title: "體驗", Index: 0}
	body := "體驗前文 <img src=\"https://img.example/a.png\"> 體驗后文\n" + tag + "\n體驗末行"
	res, err := Process(context.Background(), body, book, ch,
		RuleSet{Content: []*model.ReplaceRule{rule}},
		Options{UseReplaceRule: true, ChineseConverter: ChineseSimplifiedToTraditional})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, tag) {
		t.Fatalf("image tag with Chinese/JSON options was altered:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, `<img src="https://img.example/a.png">`) {
		t.Fatalf("simple image tag was altered:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "替換") || strings.Count(res.Text, "體驗") != 3 {
		t.Fatalf("image options alt or tag body was rewritten unexpectedly:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, "替换後文") || !strings.Contains(res.Text, "替换末行") {
		t.Fatalf("text outside image tags was not replaced: %q", res.Text)
	}
}
