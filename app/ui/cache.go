package ui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/download"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

type cacheBookRow struct {
	Book     *model.Book
	Stats    store.CacheBookStats
	State    download.BookState
	HasState bool
}

// Counting a big shelf takes a while, and adding up the sizes longer, so a
// running download refreshes them only this often.
const (
	cacheRefreshInterval = 500 * time.Millisecond
	cacheSizeInterval    = 5 * time.Second
)

type cacheUI struct {
	app *App

	rows      *myui.Signal[[]cacheBookRow]
	totalSize *myui.Signal[int64]
	loadErr   *myui.Signal[string]
	loading   *myui.Signal[bool]
	busy      *myui.Signal[bool]
	status    *myui.Signal[string]
	revision  *myui.Signal[int]

	choiceOpen    *myui.Signal[bool]
	choiceURL     *myui.Signal[string]
	choiceName    *myui.Signal[string]
	choiceCurrent *myui.Signal[int]
	choiceTotal   *myui.Signal[int]
	rangeOpen     *myui.Signal[bool]
	rangeStart    *myui.Signal[string]
	rangeEnd      *myui.Signal[string]
	rangeErr      *myui.Signal[string]
	confirmOpen   *myui.Signal[bool]
	confirmAll    *myui.Signal[bool]
	confirmURL    *myui.Signal[string]
	confirmName   *myui.Signal[string]

	mu        sync.Mutex
	scheduled bool
	changedAt time.Time
	refreshMu sync.Mutex
	refreshID uint64
	sizedAt   time.Time
}

func newCacheUI(app *App) *cacheUI {
	return &cacheUI{
		app:           app,
		rows:          myui.NewSignalFunc([]cacheBookRow(nil), nil),
		totalSize:     myui.NewSignal(int64(0)),
		loadErr:       myui.NewSignal(""),
		loading:       myui.NewSignal(false),
		busy:          myui.NewSignal(false),
		status:        myui.NewSignal(""),
		revision:      myui.NewSignal(0),
		choiceOpen:    myui.NewSignal(false),
		choiceURL:     myui.NewSignal(""),
		choiceName:    myui.NewSignal(""),
		choiceCurrent: myui.NewSignal(0),
		choiceTotal:   myui.NewSignal(0),
		rangeOpen:     myui.NewSignal(false),
		rangeStart:    myui.NewSignal("1"),
		rangeEnd:      myui.NewSignal("1"),
		rangeErr:      myui.NewSignal(""),
		confirmOpen:   myui.NewSignal(false),
		confirmAll:    myui.NewSignal(false),
		confirmURL:    myui.NewSignal(""),
		confirmName:   myui.NewSignal(""),
	}
}

// changed coalesces download updates so the UI refreshes at a bounded rate.
func (c *cacheUI) changed(string) {
	c.mu.Lock()
	if c.scheduled {
		c.mu.Unlock()
		return
	}
	c.scheduled = true
	// The first change after a pause shows at once, so buttons feel immediate.
	wait := max(20*time.Millisecond, cacheRefreshInterval-time.Since(c.changedAt))
	c.mu.Unlock()
	time.AfterFunc(wait, func() {
		c.mu.Lock()
		c.scheduled = false
		c.changedAt = time.Now()
		c.mu.Unlock()
		c.app.post(func() {
			c.revision.Update(func(v int) int { return v + 1 })
			if c.app.screen.Peek() == ScreenCache {
				c.refresh(time.Since(c.sizedAt) > cacheSizeInterval)
			}
		})
	})
}

func (c *cacheUI) openScreen() {
	if c.app.settingsPage != nil {
		c.app.settingsPage.Set(settingsHome)
	}
	c.app.screen.Set(ScreenCache)
	c.refresh(true)
}

func (c *cacheUI) closeScreen() {
	if c.app.settingsPage != nil {
		c.app.settingsPage.Set(settingsHome)
	}
	c.app.screen.Set(ScreenMain)
}

func (c *cacheUI) refresh(sizes bool) {
	storeDB, eng := c.app.cfg.Store, c.app.cfg.Engine
	if storeDB == nil {
		return
	}
	c.refreshMu.Lock()
	c.refreshID++
	run := c.refreshID
	c.refreshMu.Unlock()
	c.loading.Set(true)
	if sizes {
		c.sizedAt = time.Now()
	}
	cacheDir := ""
	if eng != nil {
		cacheDir = eng.CacheDir
	}
	go func() {
		var errs []string
		books, err := storeDB.Books()
		if err != nil {
			errs = append(errs, "读取书架失败："+err.Error())
		}
		stats, err := storeDB.AllCacheStats()
		if err != nil {
			errs = append(errs, "统计缓存失败："+err.Error())
		}
		var size int64
		if sizes {
			dbSize, err := storeDB.CacheSize()
			if err != nil {
				errs = append(errs, "统计缓存大小失败："+err.Error())
			}
			fileSize, err := download.DirSize(cacheDir)
			if err != nil {
				errs = append(errs, "统计缓存文件失败："+err.Error())
			}
			if c.app.covers != nil {
				coverSize, coverErr := c.app.covers.diskSize()
				if coverErr != nil {
					errs = append(errs, "统计封面缓存大小失败："+coverErr.Error())
				}
				fileSize = max(fileSize-coverSize, 0)
			}
			size = dbSize + fileSize
		}
		states := c.app.download.States()
		rows := make([]cacheBookRow, 0, len(books))
		for _, b := range books {
			if b == nil || local.IsLocal(b) {
				continue
			}
			st, has := states[b.URL]
			rows = append(rows, cacheBookRow{Book: b, Stats: stats[b.URL], State: st, HasState: has})
		}
		c.app.post(func() {
			c.refreshMu.Lock()
			stale := run != c.refreshID
			c.refreshMu.Unlock()
			if stale {
				return
			}
			c.rows.Set(rows)
			if sizes {
				c.totalSize.Set(size)
			}
			c.loadErr.Set(strings.Join(errs, "；"))
			c.loading.Set(false)
		})
	}()
}

func (c *cacheUI) allStart() {
	for _, row := range c.rows.Peek() {
		if row.Book != nil {
			c.app.download.StartRange(row.Book.URL, 0, -1)
		}
	}
}

func (c *cacheUI) allPause() {
	for _, row := range c.rows.Peek() {
		if row.Book != nil && row.HasState && row.State.Status == download.StatusRunning {
			c.app.download.Pause(row.Book.URL)
		}
	}
}

func (c *cacheUI) openChoices(bookURL, name string, current, total int) {
	if bookURL == "" || total <= 0 {
		c.app.Toast("没有目录，请先刷新目录", true)
		return
	}
	if current < 0 {
		current = 0
	}
	if current >= total {
		current = total - 1
	}
	c.choiceURL.Set(bookURL)
	c.choiceName.Set(name)
	c.choiceCurrent.Set(current)
	c.choiceTotal.Set(total)
	c.choiceOpen.Set(true)
}

func (c *cacheUI) openBookDownload(b *model.Book) {
	if b == nil || local.IsLocal(b) {
		return
	}
	c.openChoices(b.URL, b.Name, b.DurChapterIndex, b.TotalChapterNum)
}

func (c *cacheUI) chooseAfter(limit int) {
	url, current, total := c.choiceURL.Peek(), c.choiceCurrent.Peek(), c.choiceTotal.Peek()
	if current+1 >= total {
		c.app.Toast("后面没有可缓存的章节", false)
		return
	}
	start, end := current+1, total-1
	if limit > 0 && start+limit-1 < end {
		end = start + limit - 1
	}
	c.app.download.StartRange(url, start, end)
	c.choiceOpen.Set(false)
	c.app.Toast(fmt.Sprintf("已加入缓存队列：第 %d–%d 章", start+1, end+1), false)
}

func (c *cacheUI) chooseAll() {
	url, total := c.choiceURL.Peek(), c.choiceTotal.Peek()
	if total <= 0 {
		c.app.Toast("没有可缓存的章节", false)
		return
	}
	c.app.download.StartRange(url, 0, total-1)
	c.choiceOpen.Set(false)
	c.app.Toast("已加入全部章节的缓存队列", false)
}

func (c *cacheUI) openRange() {
	url, current, total := c.choiceURL.Peek(), c.choiceCurrent.Peek(), c.choiceTotal.Peek()
	if url == "" || total <= 0 {
		return
	}
	c.choiceOpen.Set(false)
	c.rangeStart.Set(strconv.Itoa(current + 1))
	c.rangeEnd.Set(strconv.Itoa(total))
	c.rangeErr.Set("")
	c.rangeOpen.Set(true)
}

func (c *cacheUI) submitRange() {
	url, total := c.choiceURL.Peek(), c.choiceTotal.Peek()
	start, err1 := strconv.Atoi(strings.TrimSpace(c.rangeStart.Peek()))
	end, err2 := strconv.Atoi(strings.TrimSpace(c.rangeEnd.Peek()))
	switch {
	case err1 != nil || err2 != nil:
		c.rangeErr.Set("请输入有效的章节数字")
		return
	case start < 1 || end < 1 || start > total || end > total:
		c.rangeErr.Set(fmt.Sprintf("章节范围必须在 1–%d 之间", total))
		return
	case start > end:
		c.rangeErr.Set("起始章不能大于结束章")
		return
	}
	c.app.download.StartRange(url, start-1, end-1)
	c.rangeOpen.Set(false)
	c.app.Toast(fmt.Sprintf("已加入缓存队列：第 %d–%d 章", start, end), false)
}

func (c *cacheUI) askClearBook(row cacheBookRow) {
	if row.Book == nil {
		return
	}
	c.confirmAll.Set(false)
	c.confirmURL.Set(row.Book.URL)
	c.confirmName.Set(row.Book.Name)
	c.confirmOpen.Set(true)
}

func (c *cacheUI) askClearAll() {
	c.confirmAll.Set(true)
	c.confirmURL.Set("")
	c.confirmName.Set("")
	c.confirmOpen.Set(true)
}

func (c *cacheUI) confirmClear() {
	all, url := c.confirmAll.Peek(), c.confirmURL.Peek()
	c.confirmOpen.Set(false)
	if c.busy.Peek() {
		return
	}
	c.busy.Set(true)
	c.status.Set("正在清理缓存...")
	go func() {
		var err error
		if all {
			err = c.app.download.ClearAll()
			var coverErr error
			if c.app.covers != nil {
				coverErr = c.app.covers.Clear()
			}
			protected := []string{c.app.cfg.DBPath, c.app.cfg.UserDataDir}
			cacheDir := ""
			if c.app.cfg.Engine != nil {
				cacheDir = c.app.cfg.Engine.CacheDir
			}
			_, fileErr := download.ClearCacheDir(cacheDir, protected...)
			err = errors.Join(err, coverErr, fileErr)
		} else {
			err = c.app.download.ClearBook(url)
		}
		c.app.post(func() {
			if all && c.app.reader != nil {
				c.app.reader.images.Reset()
			}
			c.busy.Set(false)
			c.status.Set("")
			if err != nil {
				c.app.Toast("清理缓存失败："+err.Error(), true)
				c.loadErr.Set("清理缓存失败：" + err.Error())
			} else {
				c.loadErr.Set("")
				if all {
					c.app.Toast("已清理全部离线缓存", false)
				} else {
					c.app.Toast("已清理本书的离线缓存", false)
				}
			}
			c.revision.Update(func(v int) int { return v + 1 })
			c.refresh(true)
		})
	}()
}

func cacheStatusText(row cacheBookRow) string {
	if row.HasState {
		switch row.State.Status {
		case download.StatusRunning:
			return fmt.Sprintf("缓存中 · 完成 %d · 等待 %d · 下载中 %d", row.State.Completed, row.State.Pending, row.State.Active)
		case download.StatusPaused:
			return fmt.Sprintf("已暂停 · 等待 %d", row.State.Pending)
		case download.StatusFailed:
			if row.State.Failed > 0 {
				return fmt.Sprintf("完成 %d · 失败 %d", row.State.Completed, row.State.Failed)
			}
			return "缓存失败"
		case download.StatusDone:
			return "已完成"
		case download.StatusCancelled:
			return "已取消"
		}
	}
	if row.Stats.Total > 0 && row.Stats.Cached >= row.Stats.Total {
		return "已完成"
	}
	if row.Stats.Cached > 0 {
		return "已有缓存"
	}
	return "未开始"
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (c *cacheUI) screenView() {
	myui.Shortcut(0, myui.KeyEscape, func() { c.closeScreen() })
	myui.Shortcut(0, myui.KeyBack, func() { c.closeScreen() })
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		myui.Column().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border), s.Padding(10, 16), s.Gap(8),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				kit.Button("返回", kit.Outline, kit.SM, func() { c.closeScreen() }).Label("返回设置")
				myui.Text("离线缓存").Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
				myui.Text(func() string { return "占用：" + humanBytes(c.totalSize.Get()) }).Style(
					s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				myui.PrimaryButton("全部开始").Disabled(c.busy).OnClick(c.allStart)
				myui.Button("全部暂停").Disabled(func() bool { return c.busy.Get() || len(c.rows.Get()) == 0 }).OnClick(c.allPause)
				myui.Button("清理全部缓存").Disabled(c.busy).OnClick(c.askClearAll)
			})
		})
		myui.Show(func() bool { return c.loadErr.Get() != "" }, func() {
			myui.Text(c.loadErr).Style(
				s.Width(s.Fill), s.Padding(8, 16), s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border), s.FontSize(12), s.TextColor(s.Palette.Danger),
			)
		})
		myui.Show(c.busy, func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Spinner().Label("正在清理缓存")
				myui.Text(c.status).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		myui.Show(func() bool { return c.loading.Get() && len(c.rows.Get()) == 0 }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Justify(s.Center)).Children(func() {
				myui.Spinner().Label("正在读取缓存")
				myui.Text("正在读取缓存...").Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			})
		}, func() {
			myui.Show(func() bool { return len(c.rows.Get()) == 0 }, func() {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(32)).Children(func() {
					myui.Text("书架没有在线书籍").Style(s.FontSize(17), s.FontWeight(s.Semibold))
				})
			}, func() {
				myui.List(c.rows, func(row cacheBookRow) string {
					if row.Book == nil {
						return ""
					}
					return row.Book.URL
				}, func(row cacheBookRow, _ myui.ListRow) {
					c.bookRow(row)
				}).Style(s.Grow(1), s.Width(s.Fill), s.MaxWidth(960), s.Margin(0, s.AutoMargin), s.Padding(12, 16))
			})
		})
	})
}

func (c *cacheUI) bookRow(row cacheBookRow) {
	if row.Book == nil {
		return
	}
	b := row.Book
	ratio := float64(0)
	if row.Stats.Total > 0 {
		ratio = float64(row.Stats.Cached) / float64(row.Stats.Total)
		if ratio > 1 {
			ratio = 1
		}
	}
	myui.Column().Style(
		s.Width(s.Fill), s.Padding(14), s.Margin(0, 0, 10, 0), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(10), s.Gap(8),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			myui.Text(b.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.Grow(1), s.SingleLine(true))
			myui.Text(fmt.Sprintf("%d/%d 章", row.Stats.Cached, row.Stats.Total)).Style(
				s.FontSize(12), s.TextColor(s.Palette.Accent), s.NoShrink(true),
			)
		})
		myui.Text(func() string {
			meta := b.Author
			if meta == "" {
				meta = "未知作者"
			}
			return meta + " · " + cacheStatusText(row)
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		myui.ProgressBar(ratio).Label("缓存进度："+b.Name).Style(s.Width(s.Fill), s.Height(8))
		if row.HasState && row.State.Error != "" {
			myui.Text(row.State.Error).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		}
		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
			running := row.HasState && row.State.Status == download.StatusRunning
			paused := row.HasState && row.State.Status == download.StatusPaused
			startText := "开始"
			if row.Stats.Cached > 0 {
				startText = "继续"
			}
			if paused {
				startText = "继续"
			}
			myui.PrimaryButton(func() string {
				if running {
					return "缓存中"
				}
				return startText
			}).Label(startText + "缓存:" + b.Name).Disabled(func() bool { return running || c.busy.Get() }).OnClick(func() {
				if paused {
					c.app.download.Resume(b.URL)
				} else {
					c.app.download.StartRange(b.URL, 0, -1)
				}
			})
			myui.Button("暂停").Label("暂停:" + b.Name).Disabled(func() bool { return !running || c.busy.Get() }).OnClick(func() {
				c.app.download.Pause(b.URL)
			})
			myui.Button("取消").Label("取消:" + b.Name).Disabled(func() bool {
				return !row.HasState || row.State.Status == download.StatusCancelled || c.busy.Get()
			}).OnClick(func() {
				c.app.download.Cancel(b.URL)
			})
			if row.HasState && row.State.Failed > 0 {
				myui.Button("重试失败").Label("重试失败:" + b.Name).Disabled(c.busy).OnClick(func() {
					c.app.download.RetryFailed(b.URL)
				})
			}
			myui.Button("清理").Label("清理此书的缓存:" + b.Name).Disabled(c.busy).OnClick(func() {
				c.askClearBook(row)
			})
		})
	})
}

func (c *cacheUI) dialogs() {
	keyboardDialog(c.choiceOpen, func(panel myui.Element) {
		panel.Label("选择缓存范围").Style(s.Width(440), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("离线缓存 · "+c.choiceName.Peek()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			return fmt.Sprintf("共 %d 章，当前进度按第 %d 章计算", c.choiceTotal.Get(), c.choiceCurrent.Get()+1)
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			myui.PrimaryButton("后面 50 章").OnClick(func() { c.chooseAfter(50) })
			myui.Button("后面全部").OnClick(func() { c.chooseAfter(0) })
			myui.Button("全部").OnClick(c.chooseAll)
			myui.Button("指定范围").OnClick(c.openRange)
			myui.Button("取消").OnClick(func() { c.choiceOpen.Set(false) })
		})
	})
	keyboardDialog(c.rangeOpen, func(panel myui.Element) {
		panel.Label("缓存指定章节").Style(s.Width(420), s.MaxWidth(s.Percent(92)), s.Gap(12))
		myui.Text("缓存指定范围 · "+c.choiceName.Peek()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(fmt.Sprintf("章节编号为 1–%d，首尾都包含。", c.choiceTotal.Peek())).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			myui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				myui.Text("起始章").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.TextInput(c.rangeStart).ReturnKey(myui.ReturnNext).OnSubmit(c.submitRange).Label("输入起始章").Style(s.Width(s.Fill))
			})
			myui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				myui.Text("结束章").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				myui.TextInput(c.rangeEnd).ReturnKey(myui.ReturnGo).OnSubmit(c.submitRange).Label("输入结束章").Style(s.Width(s.Fill))
			})
		})
		myui.Show(func() bool { return c.rangeErr.Get() != "" }, func() {
			myui.Text(c.rangeErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("取消").OnClick(func() { c.rangeOpen.Set(false) })
			myui.PrimaryButton("开始缓存").OnClick(c.submitRange)
		})
	})
	keyboardDialog(c.confirmOpen, func(panel myui.Element) {
		panel.Label("确认清理缓存").Style(s.Width(440), s.MaxWidth(s.Percent(92)), s.Gap(12))
		if c.confirmAll.Peek() {
			myui.Text("清理全部离线缓存？").Style(s.FontSize(17), s.FontWeight(s.Bold))
			myui.Text("将删除全部已缓存章节和应用缓存文件，不会影响书架、阅读进度、登录和 Cookie。").Style(
				s.FontSize(13), s.TextColor(s.Palette.TextMuted),
			)
		} else {
			myui.Text("清理《"+c.confirmName.Peek()+"》的缓存？").Style(s.FontSize(17), s.FontWeight(s.Bold))
			myui.Text("只会删除这本书已缓存的章节，不会移出书架或清除阅读进度。").Style(
				s.FontSize(13), s.TextColor(s.Palette.TextMuted),
			)
		}
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			myui.Button("取消").OnClick(func() { c.confirmOpen.Set(false) })
			myui.PrimaryButton("确认清理").Disabled(c.busy).OnClick(c.confirmClear)
		})
	})
}

func (c *cacheUI) settingsControls() {
	myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
		myui.Text("下载线程").Style(s.Width(84), s.FontSize(13))
		myui.Button("−").Label("减少下载线程").OnClick(func() {
			c.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount--; return p })
		})
		myui.Text(func() string { return fmt.Sprintf("%d", c.app.prefs.Get().ThreadCount) }).Style(
			s.Width(40), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold),
		)
		myui.Button("+").Label("增加下载线程").OnClick(func() {
			c.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.ThreadCount++; return p })
		})
	})
	myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
		myui.Text("阅读预读").Style(s.Width(84), s.FontSize(13))
		myui.Button("−").Label("减少预读章数").OnClick(func() {
			c.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.PreDownloadNum--; return p })
		})
		myui.Text(func() string { return fmt.Sprintf("%d 章", c.app.prefs.Get().PreDownloadNum) }).Style(
			s.Width(40), s.Align(s.Center), s.FontSize(13), s.FontWeight(s.Semibold),
		)
		myui.Button("+").Label("增加预读章数").OnClick(func() {
			c.app.updatePrefs(func(p ReaderPrefs) ReaderPrefs { p.PreDownloadNum++; return p })
		})
	})
}
