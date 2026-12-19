package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

func (a *App) tocPanelView(
	heading string,
	chapters *myui.Signal[[]*model.Chapter],
	currentIdx int,
	onClose func(),
	onSelect func(ch *model.Chapter),
) {
	c := myui.Current()
	reversed := myui.NewSignal(false)

	ordered := myui.NewMemoFunc(func() []*model.Chapter {
		src := chapters.Get()
		if !reversed.Get() {
			return src
		}
		out := make([]*model.Chapter, len(src))
		for i := range src {
			out[i] = src[len(src)-1-i]
		}
		return out
	}, nil)

	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	).Children(func() {
		// Header
		myui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
			s.Dynamic(func() s.Attr {
				ins := c.SafeArea().Get()
				return s.Padding(12+ins.Top, 16, 12, 16)
			}),
			s.Gap(8),
		).Children(func() {
			myui.Button("返回").Label("关闭目录").OnClick(onClose)
			myui.Text(heading).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.Grow(1), s.SingleLine(true))
			myui.Text(func() string {
				return fmt.Sprintf("共 %d 章", len(chapters.Get()))
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			myui.Button(func() string {
				if reversed.Get() {
					return "正序"
				}
				return "倒序"
			}).OnClick(func() {
				reversed.Update(func(v bool) bool { return !v })
			})
		})

		myui.List(ordered, func(ch *model.Chapter) string {
			return fmt.Sprintf("%d:%s", ch.Index, ch.URL)
		}, func(ch *model.Chapter, _ myui.ListRow) {
			item := ch
			isCurrent := item.Index == currentIdx
			cached := false
			if a.cfg.Store != nil && item.BookURL != "" && item.URL != "" {
				_, cached, _ = a.cfg.Store.Content(item)
			}
			myui.Row().Label("章节:" + item.Title).OnClick(func() {
				onSelect(item)
			}).Style(
				s.Width(s.Fill),
				s.Padding(12, 16),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					if isCurrent {
						return s.Background(s.Palette.Selection)
					}
					return s.Background(s.Transparent)
				}),
			).Children(func() {
				myui.Text(fmt.Sprintf("%d.", item.Index+1)).Style(
					s.FontSize(12),
					s.TextColor(s.Palette.TextMuted),
					s.NoShrink(true),
				)
				myui.Text(item.Title).Style(
					s.Grow(1),
					s.SingleLine(true),
					s.FontSize(14),
					s.Dynamic(func() s.Attr {
						if isCurrent {
							return s.Of(s.TextColor(s.Palette.Accent), s.FontWeight(s.Semibold))
						}
						return s.TextColor(s.Palette.Text)
					}),
				)
				if cached {
					myui.Badge("已缓存")
				}
			})
		}).Style(s.Grow(1), s.Width(s.Fill))
	})
}
