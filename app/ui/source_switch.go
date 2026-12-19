package ui

import (
	"context"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
)

// sourceCandidate is a matching result from another enabled text source.
type sourceCandidate struct {
	src  *model.BookSource
	book *model.SearchBook
}

// openSourceSwitch searches other enabled sources for the current title and
// author. It deliberately keeps the current book open until the user chooses
// a result, so a failed lookup cannot disturb the detail screen.
func (a *App) openSourceSwitch() {
	book := a.detailBook.Peek()
	if book == nil || a.cfg.Store == nil || a.cfg.Engine == nil || a.sourceSwitchBusy.Peek() {
		return
	}
	sources, err := a.cfg.Store.SearchableSources()
	if err != nil {
		a.sourceSwitchErr.Set("读取书源失败：" + err.Error())
		a.sourceSwitchOpen.Set(true)
		return
	}
	var usable []*model.BookSource
	for _, src := range sources {
		if src.URL != book.Origin {
			usable = append(usable, src)
		}
	}
	a.sourceSwitchOpen.Set(true)
	a.sourceSwitchBusy.Set(true)
	a.sourceSwitchErr.Set("")
	a.sourceSwitchCandidates.Set(nil)
	if a.sourceSwitchCancel != nil {
		a.sourceSwitchCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	a.sourceSwitchCancel = cancel
	go func() {
		defer cancel()
		var mu sync.Mutex
		var found []*sourceCandidate
		var failed int
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for _, src := range usable {
			src := src
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-sem }()
				match, err := a.cfg.Engine.Find(ctx, src, book.Name, book.Author)
				mu.Lock()
				if err != nil || match == nil {
					failed++
				} else {
					found = append(found, &sourceCandidate{src: src, book: match})
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		a.post(func() {
			if a.sourceSwitchOpen.Peek() == false {
				return
			}
			a.sourceSwitchBusy.Set(false)
			a.sourceSwitchCandidates.Set(found)
			if len(found) == 0 {
				if len(usable) == 0 {
					a.sourceSwitchErr.Set("没有其他可搜索的书源")
				} else if failed == len(usable) {
					a.sourceSwitchErr.Set("其他书源都没有找到同名书籍")
				}
			}
		})
	}()
}

func (a *App) chooseSource(c *sourceCandidate) {
	if c == nil || c.book == nil {
		return
	}
	book := c.book.Book()
	if old := a.detailBook.Peek(); old != nil {
		book.DurChapterTitle = old.DurChapterTitle
		book.DurChapterIndex = old.DurChapterIndex
		book.DurChapterPos = old.DurChapterPos
		book.DurChapterTime = old.DurChapterTime
	}
	a.sourceSwitchOpen.Set(false)
	a.sourceSwitchBusy.Set(false)
	if a.sourceSwitchCancel != nil {
		a.sourceSwitchCancel()
		a.sourceSwitchCancel = nil
	}
	a.detailBook.Set(book)
	a.detailSource.Set(nil)
	a.detailChapters.Set(nil)
	a.detailInShelf.Set(false)
	if src, err := a.cfg.Store.Source(book.Origin); err == nil && canLogin(src) {
		a.detailSource.Set(src)
	}
	a.loadDetailAsync(book, false)
	a.Toast("已切换到「"+c.src.Name+"」，可重新加入书架", false)
}

func (a *App) sourceSwitchDialog() {
	myui.Dialog(a.sourceSwitchOpen, func(panel myui.Element) {
		panel.Label("换源").Style(s.Width(520), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("换源 · "+func() string {
			if b := a.detailBook.Peek(); b != nil {
				return b.Name
			}
			return ""
		}()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Show(a.sourceSwitchBusy, func() {
			myui.Text("正在其他书源中查找...").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		}, func() {
			candidates := a.sourceSwitchCandidates.Get()
			myui.Show(func() bool { return len(candidates) == 0 && a.sourceSwitchErr.Get() != "" }, func() {
				myui.Text(a.sourceSwitchErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
			}, func() {
				myui.List(a.sourceSwitchCandidates, func(c *sourceCandidate) string { return c.src.URL }, func(c *sourceCandidate, _ myui.ListRow) {
					myui.Row().Style(s.Width(s.Fill), s.Padding(8, 0), s.Gap(10), s.Align(s.Center)).Children(func() {
						myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							myui.Text(c.src.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold))
							myui.Text(strings.TrimSpace(c.book.Name+" · "+c.book.Author)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						})
						myui.Button("使用").OnClick(func() { a.chooseSource(c) })
					})
				}).Style(s.Width(s.Fill), s.MaxHeight(380))
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("关闭").OnClick(func() { a.sourceSwitchOpen.Set(false) })
		})
	})
}
