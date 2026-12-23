package content

import (
	"context"
	"strings"
	"testing"
	"time"

	"legado-mygo/core/model"
)

func testReplaceRule(id int64, name, pattern, replacement string, regex, content, title bool) *model.ReplaceRule {
	return &model.ReplaceRule{
		ID: id, Name: name, Pattern: pattern, Replacement: replacement,
		ScopeContent: content, ScopeTitle: title, IsRegex: regex,
		IsEnabled: true, TimeoutMillisecond: 3000,
	}
}

func TestProcessOrderTitleRulesConversionAndReplacement(t *testing.T) {
	titleRule := testReplaceRule(1, "title", "體", "T", false, false, true)
	contentRule := testReplaceRule(2, "content", "體驗", "X", false, true, false)
	book := &model.Book{Name: "书名"}
	chapter := &model.Chapter{Title: "体验", Index: 0}
	res, err := Process(context.Background(), "书名 体验\n  体验 foo \n", book, chapter,
		RuleSet{Content: []*model.ReplaceRule{contentRule}, Title: []*model.ReplaceRule{titleRule}},
		Options{UseReplaceRule: true, ChineseConverter: ChineseSimplifiedToTraditional})
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "T驗" {
		t.Errorf("title = %q, want T驗", res.Title)
	}
	if res.Text != "X foo\n" {
		t.Errorf("text = %q, want X foo newline", res.Text)
	}
	if len(res.Applied) != 2 || res.Applied[0].ID != 1 || res.Applied[1].ID != 2 {
		t.Fatalf("applied = %+v", res.Applied)
	}
}

func TestLiteralRegexGroupsAndJavaScriptReplacement(t *testing.T) {
	literal := testReplaceRule(1, "literal", ".", "", false, true, false)
	scriptRule := testReplaceRule(2, "script", `(\d)`, `@js: result*2`, true, true, false)
	res, err := Process(context.Background(), "a1.b2", &model.Book{}, &model.Chapter{}, RuleSet{
		Content: []*model.ReplaceRule{literal, scriptRule},
	}, Options{UseReplaceRule: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "a2b4" {
		t.Fatalf("text = %q, want a2b4", res.Text)
	}
	if len(res.Applied) != 2 {
		t.Fatalf("applied = %d", len(res.Applied))
	}

	grouped := testReplaceRule(3, "group", `(\w+)-(\d+)`, `$2:$1`, true, true, false)
	got, err := Process(context.Background(), "ab-12", &model.Book{}, &model.Chapter{}, RuleSet{
		Content: []*model.ReplaceRule{grouped},
	}, Options{UseReplaceRule: true})
	if err != nil || got.Text != "12:ab" {
		t.Fatalf("group replacement = %q, %v", got.Text, err)
	}
}

func TestTitleBlankResultIsIgnored(t *testing.T) {
	rule := testReplaceRule(1, "blank", "Keep", "", true, false, true)
	title, applied, err := ProcessTitle(context.Background(), "Keep", []*model.ReplaceRule{rule}, Options{UseReplaceRule: true})
	if err != nil {
		t.Fatal(err)
	}
	if title != "Keep" || len(applied) != 0 {
		t.Fatalf("title=%q applied=%d", title, len(applied))
	}
}

func TestProcessTitlesReportsBrokenRuleOnceForList(t *testing.T) {
	rule := testReplaceRule(1, "bad", "a", "$9", true, true, true)
	var notices []string
	titles, err := ProcessTitles(context.Background(), nil, []string{"aaa", "aaa", "aaa"}, []*model.ReplaceRule{rule}, Options{
		UseReplaceRule: true,
		Notify:         func(s string) { notices = append(notices, s) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 || len(titles) != 3 || titles[0] != "aaa" || titles[2] != "aaa" {
		t.Fatalf("titles=%q notices=%q", titles, notices)
	}
}

func TestRuleTimeoutDisablesAndNotifiesOnce(t *testing.T) {
	rule := testReplaceRule(1, "slow", "a", "@js: java.lang.Thread.sleep(200); result", true, true, false)
	rule.TimeoutMillisecond = 10
	disabled := 0
	var notices []string
	res, err := Process(context.Background(), "aaa", &model.Book{}, &model.Chapter{}, RuleSet{
		Content: []*model.ReplaceRule{rule},
	}, Options{
		UseReplaceRule: true,
		DisableRule: func(r *model.ReplaceRule) error {
			disabled++
			if r != rule {
				t.Errorf("disabled another rule")
			}
			return nil
		},
		Notify: func(s string) { notices = append(notices, s) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "aaa" || rule.IsEnabled || disabled != 1 || len(notices) != 1 || !strings.Contains(notices[0], "超时") || !strings.Contains(notices[0], "已停用") {
		t.Fatalf("text=%q enabled=%v disabled=%d notices=%q", res.Text, rule.IsEnabled, disabled, notices)
	}
}

func TestRuleErrorIsReportedOnceAndSkipped(t *testing.T) {
	rule := testReplaceRule(1, "bad", "a", "$9", true, true, true)
	titleRule := *rule
	var notices []string
	res, err := Process(context.Background(), "aaa", &model.Book{}, &model.Chapter{Title: "Different"}, RuleSet{
		Content: []*model.ReplaceRule{rule}, Title: []*model.ReplaceRule{&titleRule},
	}, Options{UseReplaceRule: true, Notify: func(s string) { notices = append(notices, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "aaa" || res.Title != "Different" || len(notices) != 1 || !strings.Contains(notices[0], "已跳过") {
		t.Fatalf("text=%q title=%q notices=%q", res.Text, res.Title, notices)
	}
}

func TestProcessHonorsCancellation(t *testing.T) {
	rule := testReplaceRule(1, "slow", "a", "@js: java.lang.Thread.sleep(200); result", true, true, false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err := Process(ctx, "aaa", &model.Book{}, &model.Chapter{}, RuleSet{Content: []*model.ReplaceRule{rule}}, Options{UseReplaceRule: true})
	if err == nil {
		t.Fatal("Process ignored a cancelled context")
	}
}

// The shown title is converted before the rules run, and the body's heading is
// matched with the rules but without the conversion, as on Android.
func TestTitleConvertsBeforeRules(t *testing.T) {
	rule := testReplaceRule(1, "title", "体验", "T", false, false, true)
	opts := Options{UseReplaceRule: true, ChineseConverter: ChineseSimplifiedToTraditional}
	title, _, err := ProcessTitle(context.Background(), "体验", []*model.ReplaceRule{rule}, opts)
	if err != nil || title != "體驗" {
		t.Fatalf("title = %q, %v", title, err)
	}
	list, err := ProcessTitles(context.Background(), nil, []string{"体验"}, []*model.ReplaceRule{rule}, opts)
	if err != nil || list[0] != "體驗" {
		t.Fatalf("titles = %q, %v", list, err)
	}
	res, err := Process(context.Background(), "T\n正文", &model.Book{Name: "书"}, &model.Chapter{Title: "体验"},
		RuleSet{Title: []*model.ReplaceRule{rule}}, opts)
	if err != nil || res.Title != "體驗" || res.Text != "正文" {
		t.Fatalf("res = %+v, %v", res, err)
	}
}

func TestRemoveDuplicateTitleDefaultKeepAndEdges(t *testing.T) {
	book := &model.Book{Name: "书名"}
	chapter := &model.Chapter{Title: "第一章 雨夜"}
	raw := "书名 第一章 雨夜\n正文"
	res, err := Process(context.Background(), raw, book, chapter, RuleSet{}, Options{})
	if err != nil || res.Text != "正文" || !res.SameTitleRemoved {
		t.Fatalf("default res = %+v, %v", res, err)
	}

	res, err = Process(context.Background(), raw, book, chapter, RuleSet{}, Options{KeepSameTitle: true})
	if err != nil || res.Text != raw || res.SameTitleRemoved {
		t.Fatalf("keep res = %+v, %v", res, err)
	}

	// An empty book name must not leave an empty alternative inside the star.
	res, err = Process(context.Background(), "第一章 雨夜\n正文", &model.Book{}, chapter, RuleSet{}, Options{})
	if err != nil || res.Text != "正文" || !res.SameTitleRemoved {
		t.Fatalf("empty book name res = %+v, %v", res, err)
	}

	// Spaces inside the chapter title match any run of whitespace.
	spaced := &model.Chapter{Title: "第一章   雨夜"}
	res, err = Process(context.Background(), "第一章 雨夜\n正文", book, spaced, RuleSet{}, Options{})
	if err != nil || res.Text != "正文" || !res.SameTitleRemoved {
		t.Fatalf("spaced title res = %+v, %v", res, err)
	}

	for _, title := range []string{"", "  \t"} {
		ch := &model.Chapter{Title: title}
		res, err = Process(context.Background(), "  正文", book, ch, RuleSet{}, Options{})
		if err != nil || res.Text != "  正文" || res.SameTitleRemoved {
			t.Fatalf("title %q res = %+v, %v", title, res, err)
		}
	}

	res, err = Process(context.Background(), "null", book, chapter, RuleSet{}, Options{})
	if err != nil || res.Text != "null" || res.SameTitleRemoved {
		t.Fatalf("null res = %+v, %v", res, err)
	}
}

func TestReplacedTitleFallbackMatchesLiteralText(t *testing.T) {
	rule := testReplaceRule(1, "title", "旧标题", "a+b", false, false, true)
	book := &model.Book{Name: "书"}
	chapter := &model.Chapter{Title: "第一章 旧标题"}
	raw := "第一章 a+b\n正文"
	opts := Options{UseReplaceRule: true}
	res, err := Process(context.Background(), raw, book, chapter, RuleSet{Title: []*model.ReplaceRule{rule}}, opts)
	if err != nil || res.Title != "第一章 a+b" || res.Text != "正文" || !res.SameTitleRemoved {
		t.Fatalf("fallback res = %+v, %v", res, err)
	}

	res, err = Process(context.Background(), raw, book, chapter, RuleSet{Title: []*model.ReplaceRule{rule}}, Options{UseReplaceRule: true, KeepSameTitle: true})
	if err != nil || res.Text != raw || res.SameTitleRemoved {
		t.Fatalf("fallback kept res = %+v, %v", res, err)
	}

	// Without replacement rules the second pass does not look for the replaced title.
	res, err = Process(context.Background(), raw, book, chapter, RuleSet{Title: []*model.ReplaceRule{rule}}, Options{})
	if err != nil || res.Text != raw || res.SameTitleRemoved {
		t.Fatalf("rules off res = %+v, %v", res, err)
	}
}

func TestImageMarkerLinesSurviveChineseConversion(t *testing.T) {
	book := &model.Book{Name: "书名"}
	chapter := &model.Chapter{Title: "标题"}
	raw := "簡體測試\n<img src=\"epub://插圖/圖片.png\" alt=\"舊圖\">\n體驗"
	res, err := Process(context.Background(), raw, book, chapter, RuleSet{}, Options{ChineseConverter: ChineseTraditionalToSimplified})
	if err != nil {
		t.Fatal(err)
	}
	want := "简体测试\n<img src=\"epub://插圖/圖片.png\" alt=\"舊圖\">\n体验"
	if res.Text != want {
		t.Errorf("t2s text = %q, want %q", res.Text, want)
	}

	tradRaw := "简体测试\n<img src=\"epub://插图/图片.png\" alt=\"旧图\">\n体验"
	res, err = Process(context.Background(), tradRaw, book, chapter, RuleSet{}, Options{ChineseConverter: ChineseSimplifiedToTraditional})
	if err != nil {
		t.Fatal(err)
	}
	wantTrad := "簡體測試\n<img src=\"epub://插图/图片.png\" alt=\"旧图\">\n體驗"
	if res.Text != wantTrad {
		t.Errorf("s2t text = %q, want %q", res.Text, wantTrad)
	}
}
