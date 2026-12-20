package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
)

// sourceCandidate is a matching result from another enabled text source.
type sourceCandidate struct {
	src  *model.BookSource
	book *model.SearchBook
}

// openSourceSwitch searches the other enabled sources for books of the same
// name. The book stays as it is until one is chosen and its chapters are here.
func (a *App) openSourceSwitch() {
	book := a.detailBook.Peek()
	if book == nil || a.cfg.Store == nil || a.cfg.Engine == nil {
		return
	}
	a.cancelSourceSwitch()
	a.sourceSwitchErr.Set("")
	a.sourceSwitchCandidates.Set(nil)
	a.sourceSwitchOpen.Set(true)
	sources, err := a.cfg.Store.SearchableSources()
	if err != nil {
		a.sourceSwitchErr.Set("读取书源失败：" + err.Error())
		return
	}
	var usable []*model.BookSource
	for _, src := range sources {
		if src.URL != book.Origin {
			usable = append(usable, src)
		}
	}
	if len(usable) == 0 {
		a.sourceSwitchErr.Set("没有其他可搜索的书源")
		return
	}

	a.sourceSwitchBusy.Set(true)
	ctx, cancel := context.WithCancel(context.Background())
	ctx = host.WithPromptScope(ctx, host.NewPromptScope())
	a.sourceSwitchCancel = cancel
	run, name := a.sourceSwitchRun, book.Name
	answered, failed, firstErr := 0, 0, ""
	sem := make(chan struct{}, searchThreads)
	for _, src := range usable {
		go func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			one, done := host.WithTimeout(ctx, searchTimeout)
			found, err := a.cfg.Engine.FindByName(one, src, name)
			done()
			<-sem
			a.post(func() {
				if run != a.sourceSwitchRun {
					return
				}
				if err != nil {
					failed++
					if firstErr == "" {
						firstErr = fmt.Sprintf("[%s] %s", src.Name, formatError(err))
					}
				}
				list := append([]*sourceCandidate(nil), a.sourceSwitchCandidates.Peek()...)
				for _, b := range found {
					list = append(list, &sourceCandidate{src: src, book: b})
				}
				a.sourceSwitchCandidates.Set(list)
				if answered++; answered < len(usable) {
					return
				}
				cancel()
				a.sourceSwitchBusy.Set(false)
				msg := ""
				if len(list) == 0 {
					msg = "其他书源都没有找到同名书籍"
				}
				if failed > 0 {
					msg = fmt.Sprintf("%d 个书源查找失败：%s", failed, firstErr)
				}
				a.sourceSwitchErr.Set(msg)
			})
		}()
	}
}

// cancelSourceSwitch ends what the dialog has going on.
func (a *App) cancelSourceSwitch() {
	a.sourceSwitchRun++
	if a.sourceSwitchCancel != nil {
		a.sourceSwitchCancel()
		a.sourceSwitchCancel = nil
	}
	a.sourceSwitchBusy.Set(false)
	a.sourceSwitchMoving.Set(false)
}

// chooseSource loads the chapters from the other source and then puts the
// book in the place of the old one, on the shelf too. If that fails, the old
// one stays.
func (a *App) chooseSource(c *sourceCandidate) {
	old := a.detailBook.Peek()
	if c == nil || c.book == nil || old == nil || a.sourceSwitchMoving.Peek() {
		return
	}
	a.cancelSourceSwitch()
	a.sourceSwitchErr.Set("")
	a.sourceSwitchMoving.Set(true)
	ctx, cancel := host.WithTimeout(context.Background(), 60*time.Second)
	a.sourceSwitchCancel = cancel
	run, book := a.sourceSwitchRun, c.book.Book()
	go func() {
		defer cancel()
		err := a.cfg.Engine.Info(ctx, c.src, book, false)
		var chs []*model.Chapter
		if err == nil {
			chs, err = a.cfg.Engine.Toc(ctx, c.src, book, false)
		}
		if err == nil && len(chs) == 0 {
			err = source.ErrNoChapters
		}
		a.post(func() {
			if run != a.sourceSwitchRun {
				return
			}
			if err == nil {
				err = a.replaceDetailBook(old, book, chs)
			}
			a.sourceSwitchMoving.Set(false)
			if errors.Is(err, store.ErrDuplicateBook) {
				a.sourceSwitchErr.Set("这本书在书架上已有另一条记录，没有换源")
				return
			}
			if err != nil {
				a.sourceSwitchErr.Set("换源失败，仍使用原书源：" + formatError(err))
				return
			}
			a.sourceSwitchOpen.Set(false)
			a.Toast("已切换到「"+c.src.Name+"」", false)
		})
	}()
}

func (a *App) replaceDetailBook(old, book *model.Book, chs []*model.Chapter) error {
	inShelf := a.detailInShelf.Peek()
	if inShelf {
		saved, err := a.cfg.Store.Book(old.URL)
		if err != nil {
			return err
		}
		if saved != nil {
			old = saved
		}
	}
	source.MigrateBook(old, book, chs)
	if inShelf {
		if err := a.cfg.Store.SwitchBook(old.URL, book, chs); err != nil {
			return err
		}
		a.reloadShelf()
	}
	if a.detailCancel != nil { // the old book may still be loading
		a.detailCancel()
		a.detailCancel = nil
	}
	a.detailRun++
	a.detailBusy.Set(false)
	a.detailErr.Set("")
	a.detailCertErr.Set(false)
	a.detailBook.Set(book)
	a.detailChapters.Set(chs)
	a.detailSource.Set(nil)
	if src, err := a.cfg.Store.Source(book.Origin); err == nil && canLogin(src) {
		a.detailSource.Set(src)
	}
	return nil
}

func (a *App) sourceSwitchDialog() {
	// The dialog closes by its button, by Escape or by a press outside.
	myui.Watch(a.sourceSwitchOpen.Get, func(open, was bool) {
		if was && !open {
			a.cancelSourceSwitch()
		}
	})
	keyboardDialog(a.sourceSwitchOpen, func(panel myui.Element) {
		panel.Label("换源").Style(s.Width(520), s.MaxWidth(s.Percent(92)), s.Gap(12))
		title := "换源"
		if b := a.detailBook.Peek(); b != nil {
			title += " · " + b.Name
			if b.Author != "" {
				title += "（" + b.Author + "）"
			}
		}
		myui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Show(func() bool { return a.sourceSwitchBusy.Get() || a.sourceSwitchMoving.Get() }, func() {
			myui.Text(func() string {
				if a.sourceSwitchMoving.Get() {
					return "正在获取新书源的目录..."
				}
				return "正在其他书源中查找..."
			}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		})
		myui.Show(func() bool { return a.sourceSwitchErr.Get() != "" }, func() {
			myui.Text(a.sourceSwitchErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger))
		})
		myui.List(a.sourceSwitchCandidates, func(c *sourceCandidate) string { return c.src.URL + "\n" + c.book.URL }, func(c *sourceCandidate, _ myui.ListRow) {
			myui.Row().Style(s.Width(s.Fill), s.Padding(8, 0), s.Gap(10), s.Align(s.Center)).Children(func() {
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					myui.Text(c.src.Name).Style(s.FontSize(14), s.FontWeight(s.Semibold))
					author := c.book.Author
					if author == "" {
						author = "未提供作者"
					}
					myui.Text(c.book.Name+" · "+author).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
				myui.Button("使用").Label("使用书源:" + c.src.Name).Disabled(a.sourceSwitchMoving).OnClick(func() { a.chooseSource(c) })
			})
		}).Style(s.Width(s.Fill), s.MaxHeight(380))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("关闭").OnClick(func() { a.sourceSwitchOpen.Set(false) })
		})
	})
}
