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
	titles *myui.Signal[map[string]string],
	currentIdx int,
	onClose func(),
	onSelect func(ch *model.Chapter),
	book *model.Book,
	onBookmarkJump func(*model.Bookmark),
) {
	reversed := myui.NewSignal(false)
	tab := myui.NewSignal(0)
	type cacheState struct {
		urls map[string]bool
		err  string
	}
	cached := myui.NewMemoFunc(func() cacheState {
		_ = a.cache.revision.Get()
		chs := chapters.Get()
		if len(chs) == 0 || chs[0] == nil || chs[0].BookURL == "" {
			return cacheState{}
		}
		if a.cfg.Store == nil {
			return cacheState{}
		}
		urls, err := a.cfg.Store.CachedChapterURLs(chs[0].BookURL)
		if err != nil {
			return cacheState{err: "读取缓存状态失败：" + err.Error()}
		}
		return cacheState{urls: urls}
	}, nil)
	type tocEntry struct {
		chapter *model.Chapter
		title   string
	}

	ordered := myui.NewMemoFunc(func() []tocEntry {
		src := chapters.Get()
		display := map[string]string(nil)
		if titles != nil {
			display = titles.Get()
		}
		out := make([]tocEntry, len(src))
		for i := range src {
			idx := i
			if reversed.Get() {
				idx = len(src) - 1 - i
			}
			ch := src[idx]
			title := ch.Title
			if t := display[chapterTitleKey(ch)]; t != "" {
				title = t
			}
			out[i] = tocEntry{chapter: ch, title: title}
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
			s.Padding(12, 16),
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

		myui.Show(func() bool { return book != nil }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(6, 12), s.Gap(6),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			).Children(func() {
				myui.Button("目录").Label("切换到目录").OnClick(func() { tab.Set(0) }).Style(s.Dynamic(func() s.Attr {
					if tab.Get() == 0 {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
				myui.Button("书签").Label("切换到书签").OnClick(func() { tab.Set(1) }).Style(s.Dynamic(func() s.Attr {
					if tab.Get() == 1 {
						return selectedButtonStyle()
					}
					return s.Of()
				}))
			})
		})
		myui.Show(func() bool { return cached.Get().err != "" }, func() {
			myui.Text(func() string { return cached.Get().err }).Style(
				s.Width(s.Fill), s.Padding(6, 16), s.FontSize(12), s.TextColor(s.Palette.Danger),
			)
		})

		myui.List(ordered, func(entry tocEntry) string {
			return fmt.Sprintf("%d:%s", entry.chapter.Index, entry.chapter.URL)
		}, func(entry tocEntry, _ myui.ListRow) {
			item := entry.chapter
			displayTitle := entry.title
			isCurrent := item.Index == currentIdx
			myui.Row().Label("章节:"+displayTitle).OnClick(func() {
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
				myui.Text(displayTitle).Style(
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
				myui.Show(func() bool { return cached.Get().urls[item.URL] }, func() {
					myui.Badge("已缓存")
				})
			})
		}).Style(s.Grow(1), s.Width(s.Fill))

		myui.Show(func() bool { return tab.Get() == 1 && book != nil }, func() {
			a.tocBookmarksPanel(heading, book, tab, onClose, onBookmarkJump)
		})
	})
}
