package source

import (
	"fmt"
	"testing"

	"legado-mygo/core/model"
)

func tocOf(titles ...string) (l []*model.Chapter) {
	for i, t := range titles {
		l = append(l, &model.Chapter{Title: t, Index: i})
	}
	return
}

func TestMatchChapter(t *testing.T) {
	var long, half []string
	for i := range 400 {
		long = append(long, fmt.Sprintf("第%d章", i+1))
		if i%2 == 1 {
			half = append(half, fmt.Sprintf("第%d章", i+1))
		}
	}
	volumes := []string{"第一卷", "第一章 起", "第二章 承", "第二卷", "第一章 起", "第二章 承"}
	for _, c := range []struct {
		name  string
		index int
		title string
		total int
		toc   []string
		want  int
	}{
		{"start", 0, "第一章", 3, volumes, 0},
		{"no chapters", 7, "第八章", 9, nil, 7},
		{"same name, other number style", 2, "第三章 渡口（求月票）", 4, []string{"公告", "1、楔子", "2、江上", "3、渡口", "4、雾散"}, 3},
		{"number only", 2, "第三章 甲乙", 4, []string{"公告", "序", "第1章 丙", "第2章 丁", "第3章 戊"}, 4},
		{"repeated titles", 5, "第二章 承", 6, volumes, 5},
		{"repeated titles, one page more", 5, "第二章 承", 6, append([]string{"公告"}, volumes...), 6},
		{"unknown title", 3, "番外", 4, []string{"a", "b"}, 1},
		{"half as many chapters", 299, "第300章", 400, half, 149},
		{"same list", 299, "第300章", 400, long, 299},
	} {
		if got := MatchChapter(c.index, c.title, c.total, tocOf(c.toc...)); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
