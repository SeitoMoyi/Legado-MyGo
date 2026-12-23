package content

import (
	"context"
	"strings"
	"testing"

	"legado-mygo/core/model"
)

func TestJapaneseIsNotConverted(t *testing.T) {
	const (
		ja      = "違う。俺はそんなにできた人間じゃない。そんな風に言って貰える資格なんてない。"
		trad    = "「不對，我並不是那麼了不起的人，沒有資格讓妳對我說出這樣的話。」"
		simp    = "「不对，我并不是那么了不起的人，没有资格让妳对我说出这样的话。」"
		picture = `<img src="epub://item/圖.png">`
	)
	japanese := &model.Book{Name: "依依恋恋たる青春追録"}
	chinese := &model.Book{Name: "青春追錄"}
	many := func(s string) string { return strings.TrimSuffix(strings.Repeat(s+"\n", 6), "\n") }
	for _, c := range []struct {
		name              string
		book              *model.Book
		title, raw        string
		wantTitle, want   string
		mode              int
		wantConverterUsed bool
	}{
		{"Japanese chapter, with a line without kana", chinese, "後悔", many(ja) + "\n「無論、違約！」",
			"後悔", many(ja) + "\n「無論、違約！」", ChineseTraditionalToSimplified, false},
		{"Japanese chapter to traditional", japanese, "一章 再会", many("国の会議で決めたことだ。"),
			"一章 再会", many("国の会議で決めたことだ。"), ChineseSimplifiedToTraditional, false},
		{"Chinese chapter with a Japanese name", japanese, "後悔", many(trad) + "\n千反田える說。",
			"后悔", many(simp) + "\n千反田える说。", ChineseTraditionalToSimplified, true},
		{"original and translation in turn", chinese, "後悔", many(ja + "\n" + trad),
			"后悔", many(ja + "\n" + simp), ChineseTraditionalToSimplified, true},
		{"picture page of a Japanese book", japanese, "後書", picture,
			"後書", picture, ChineseTraditionalToSimplified, false},
		{"picture page of a Chinese book", chinese, "後記", picture + "\n圖",
			"后记", picture + "\n图", ChineseTraditionalToSimplified, true},
		{"conversion off", chinese, "後記", many(trad), "後記", many(trad), ChineseOff, false},
	} {
		res, err := Process(context.Background(), c.raw, c.book, &model.Chapter{Title: c.title}, RuleSet{},
			Options{ChineseConverter: c.mode, KeepSameTitle: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Title != c.wantTitle || res.Text != c.want || res.Converted != c.wantConverterUsed {
			t.Errorf("%s: got %q %q converted=%v", c.name, res.Title, res.Text, res.Converted)
		}
	}
}

func TestJapaneseChapterListIsNotConverted(t *testing.T) {
	titles := []string{"一章 後悔", "二章 約束したこと", "三章 風"}
	for _, c := range []struct {
		book *model.Book
		want string
	}{
		{&model.Book{Name: "追録", Intro: "高校時代にタイムリープした俺の話。"}, "一章 後悔|二章 約束したこと|三章 風"},
		{&model.Book{Name: "追錄", Intro: "回到高中時代的故事。"}, "一章 后悔|二章 約束したこと|三章 风"},
		{nil, "一章 后悔|二章 約束したこと|三章 风"},
	} {
		got, err := ProcessTitles(context.Background(), c.book, titles, nil, Options{ChineseConverter: ChineseTraditionalToSimplified})
		if err != nil {
			t.Fatal(err)
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("book %+v: %s, want %s", c.book, g, c.want)
		}
	}
}
