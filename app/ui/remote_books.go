package ui

import (
	"context"
	"errors"
	stdnet "net"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/remote"
	"legado-mygo/locales"
)

type remoteDirItem struct {
	Path string
	Name string
}

type remoteUI struct {
	app *App

	serverID *myui.Signal[int64]
	dirs     *myui.Signal[[]remoteDirItem]
	items    *myui.Signal[[]*remote.Book]
	query    *myui.Signal[string]
	sortKey  *myui.Signal[remote.SortKey]
	sortAsc  *myui.Signal[bool]
	selected *myui.Signal[map[string]bool]

	loading      *myui.Signal[bool]
	loadErr      *myui.Signal[string]
	busy         *myui.Signal[bool]
	progress     *myui.Signal[float64]
	showProgress *myui.Signal[bool]

	serversOpen *myui.Signal[bool]
	serversList *myui.Signal[[]remote.Server]

	editOpen        *myui.Signal[bool]
	editID          *myui.Signal[int64]
	editName        *myui.Signal[string]
	editURL         *myui.Signal[string]
	editUser        *myui.Signal[string]
	editPass        *myui.Signal[string]
	editErr         *myui.Signal[string]
	editBusy        *myui.Signal[bool]
	editFromServers *myui.Signal[bool]

	delOpen        *myui.Signal[bool]
	delID          *myui.Signal[int64]
	delName        *myui.Signal[string]
	delFromServers *myui.Signal[bool]

	redlOpen *myui.Signal[bool]
	redlItem *myui.Signal[*remote.Book]

	upConfirmOpen  *myui.Signal[bool]
	upBook         *myui.Signal[*model.Book]
	upBusy         *myui.Signal[bool]
	updConfirmOpen *myui.Signal[bool]
	updBook        *myui.Signal[*model.Book]
	updBusy        *myui.Signal[bool]

	mu         sync.Mutex
	listRun    uint64
	jobRun     uint64
	listCancel context.CancelFunc
	jobCancel  context.CancelFunc
}

func newRemoteUI(a *App) *remoteUI {
	return &remoteUI{
		app:             a,
		serverID:        myui.NewSignal(remote.DefaultServerID),
		dirs:            myui.NewSignalFunc([]remoteDirItem(nil), nil),
		items:           myui.NewSignalFunc([]*remote.Book(nil), nil),
		query:           myui.NewSignal(""),
		sortKey:         myui.NewSignal(remote.SortTime),
		sortAsc:         myui.NewSignal(false),
		selected:        myui.NewSignalFunc(map[string]bool{}, nil),
		loading:         myui.NewSignal(false),
		loadErr:         myui.NewSignal(""),
		busy:            myui.NewSignal(false),
		progress:        myui.NewSignal(0.0),
		showProgress:    myui.NewSignal(false),
		serversOpen:     myui.NewSignal(false),
		serversList:     myui.NewSignalFunc([]remote.Server(nil), nil),
		editOpen:        myui.NewSignal(false),
		editID:          myui.NewSignal(int64(0)),
		editName:        myui.NewSignal(""),
		editURL:         myui.NewSignal(""),
		editUser:        myui.NewSignal(""),
		editPass:        myui.NewSignal(""),
		editErr:         myui.NewSignal(""),
		editBusy:        myui.NewSignal(false),
		editFromServers: myui.NewSignal(false),
		delOpen:         myui.NewSignal(false),
		delID:           myui.NewSignal(int64(0)),
		delName:         myui.NewSignal(""),
		delFromServers:  myui.NewSignal(false),
		redlOpen:        myui.NewSignal(false),
		redlItem:        myui.NewSignal[*remote.Book](nil),
		upConfirmOpen:   myui.NewSignal(false),
		upBook:          myui.NewSignal[*model.Book](nil),
		upBusy:          myui.NewSignal(false),
		updConfirmOpen:  myui.NewSignal(false),
		updBook:         myui.NewSignal[*model.Book](nil),
		updBusy:         myui.NewSignal(false),
	}
}

func (r *remoteUI) secrets() host.Secrets {
	if r.app.cfg.Engine != nil {
		return r.app.cfg.Engine.Host.Secrets
	}
	return nil
}

func (r *remoteUI) dial() func(context.Context, string, string) (stdnet.Conn, error) {
	if r.app.cfg.Engine != nil && r.app.cfg.Engine.Net != nil {
		return r.app.cfg.Engine.Net.Dial
	}
	return nil
}

func (r *remoteUI) clientForServer(serverID int64) (*remote.Client, error) {
	return remote.ClientForServer(r.app.cfg.Store, r.secrets(), serverID, r.dial(), 30*time.Second)
}

func (r *remoteUI) downloadRootDir() string {
	if d := strings.TrimSpace(r.app.cfg.UserDataDir); d != "" {
		return d
	}
	if p := strings.TrimSpace(r.app.cfg.DBPath); p != "" {
		return filepath.Join(filepath.Dir(p), "local-books")
	}
	return ""
}

func (r *remoteUI) openScreen() {
	r.serverID.Set(remote.SelectedServerID(r.app.cfg.Store))
	r.dirs.Set(nil)
	r.query.Set("")
	r.selected.Set(map[string]bool{})
	r.loadErr.Set("")
	r.app.screen.Set(ScreenRemoteBooks)
	r.reload()
}

func (r *remoteUI) closeScreen() {
	r.mu.Lock()
	r.listRun++
	if r.listCancel != nil {
		r.listCancel()
		r.listCancel = nil
	}
	r.mu.Unlock()
	r.app.screen.Set(ScreenMain)
}

// goBack mirrors Android's back handling: leave the current folder first, and
// close the remote page only when already at the books root.
func (r *remoteUI) goBack() {
	if len(r.dirs.Peek()) > 0 {
		r.goUp()
		return
	}
	r.closeScreen()
}

func (r *remoteUI) goUp() {
	stack := r.dirs.Peek()
	if len(stack) == 0 {
		return
	}
	r.dirs.Set(append([]remoteDirItem(nil), stack[:len(stack)-1]...))
	r.query.Set("")
	r.selected.Set(map[string]bool{})
	r.reload()
}

func (r *remoteUI) openDir(item *remote.Book) {
	if item == nil || !item.IsDir || r.busy.Peek() {
		return
	}
	r.dirs.Set(append(append([]remoteDirItem(nil), r.dirs.Peek()...), remoteDirItem{Path: item.Path, Name: item.Filename}))
	r.query.Set("")
	r.selected.Set(map[string]bool{})
	r.reload()
}

func (r *remoteUI) pathText() string {
	base := "/"
	if r.serverID.Get() == remote.DefaultServerID {
		base = "books/"
	}
	stack := r.dirs.Get()
	if len(stack) == 0 {
		return base
	}
	names := make([]string, 0, len(stack))
	for _, d := range stack {
		names = append(names, d.Name)
	}
	return base + strings.Join(names, "/") + "/"
}

func (r *remoteUI) reload() {
	if r.busy.Peek() {
		return
	}
	id := r.serverID.Peek()
	stack := r.dirs.Peek()
	folderURL := ""
	if len(stack) > 0 {
		folderURL = stack[len(stack)-1].Path
	}

	r.mu.Lock()
	r.listRun++
	run := r.listRun
	if r.listCancel != nil {
		r.listCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.listCancel = cancel
	r.mu.Unlock()

	r.loading.Set(true)
	r.loadErr.Set("")
	go func() {
		c, err := r.clientForServer(id)
		var list []*remote.Book
		if err == nil {
			list, err = c.List(ctx, folderURL)
		}
		if err == nil {
			shelf, _ := r.app.cfg.Store.Books()
			remote.MarkOnShelf(list, shelf)
		}
		msg := ""
		if err != nil {
			msg = remoteFormatError(err)
		}
		r.app.post(func() {
			r.mu.Lock()
			current := run == r.listRun
			r.mu.Unlock()
			if !current {
				return
			}
			r.loading.Set(false)
			if err != nil {
				r.items.Set(nil)
				r.loadErr.Set(msg)
				return
			}
			r.items.Set(list)
			r.pruneSelection(list)
		})
	}()
}

func (r *remoteUI) pruneSelection(list []*remote.Book) {
	sel := r.selected.Peek()
	if len(sel) == 0 {
		return
	}
	valid := make(map[string]bool, len(list))
	for _, b := range list {
		if b != nil {
			valid[b.Path] = true
		}
	}
	out := make(map[string]bool, len(sel))
	for k := range sel {
		if valid[k] {
			out[k] = true
		}
	}
	r.selected.Set(out)
}

func (r *remoteUI) sortCheck(key remote.SortKey) {
	if r.sortKey.Peek() == key {
		r.sortAsc.Set(!r.sortAsc.Peek())
		return
	}
	r.sortAsc.Set(true)
	r.sortKey.Set(key)
}

func (r *remoteUI) visibleItems() []*remote.Book {
	return remote.FilterBooks(remote.SortBooks(r.items.Get(), r.sortKey.Get(), r.sortAsc.Get()), r.query.Get())
}

func (r *remoteUI) toggleSelect(item *remote.Book) {
	if item == nil || item.IsDir || item.OnShelf || r.busy.Peek() {
		return
	}
	next := make(map[string]bool, len(r.selected.Peek())+1)
	for k, v := range r.selected.Peek() {
		next[k] = v
	}
	if next[item.Path] {
		delete(next, item.Path)
	} else {
		next[item.Path] = true
	}
	r.selected.Set(next)
}

func (r *remoteUI) selectAllVisible() {
	if r.busy.Peek() {
		return
	}
	next := make(map[string]bool, len(r.selected.Peek()))
	for k, v := range r.selected.Peek() {
		next[k] = v
	}
	for _, b := range r.visibleItems() {
		if b != nil && !b.IsDir && !b.OnShelf {
			next[b.Path] = true
		}
	}
	r.selected.Set(next)
}

func (r *remoteUI) downloadSelected() {
	if r.busy.Peek() {
		return
	}
	sel := r.selected.Peek()
	list := make([]*remote.Book, 0, len(sel))
	for _, b := range r.items.Peek() {
		if b != nil && !b.IsDir && !b.OnShelf && sel[b.Path] {
			cp := *b
			list = append(list, &cp)
		}
	}
	r.downloadBatch(list)
}

func (r *remoteUI) downloadBatch(list []*remote.Book) {
	if len(list) == 0 || r.busy.Peek() {
		return
	}
	r.mu.Lock()
	if r.jobCancel != nil {
		r.jobCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.jobCancel = cancel
	r.jobRun++
	jobID := r.jobRun
	r.mu.Unlock()

	sid := r.serverID.Peek()
	destDir := r.downloadRootDir()
	r.busy.Set(true)
	r.showProgress.Set(true)
	r.progress.Set(0)
	r.loadErr.Set("")

	go func() {
		c, clientErr := r.clientForServer(sid)
		okCount, failCount := 0, 0
		firstErr := ""
		for _, rb := range list {
			if ctx.Err() != nil {
				break
			}
			var err error
			if clientErr != nil {
				err = clientErr
			} else {
				lastSent := int64(-1)
				_, err = c.DownloadAndImport(ctx, r.app.cfg.Store, rb, destDir, func(done, total int64) {
					if total <= 0 {
						return
					}
					if done-total != 0 && done-lastSent < 256*1024 {
						return
					}
					lastSent = done
					ratio := float64(done) / float64(total)
					r.app.post(func() {
						r.mu.Lock()
						cur := jobID == r.jobRun
						r.mu.Unlock()
						if cur {
							r.progress.Set(ratio)
						}
					})
				})
			}
			if err != nil {
				if ctx.Err() != nil {
					break
				}
				failCount++
				if firstErr == "" {
					firstErr = remoteFormatError(err)
				}
			} else {
				okCount++
			}
		}
		canceled := ctx.Err() != nil
		shelfList, _ := r.app.cfg.Store.Books()
		r.app.post(func() {
			r.mu.Lock()
			if jobID != r.jobRun {
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
			r.busy.Set(false)
			r.showProgress.Set(false)
			r.selected.Set(map[string]bool{})
			if shelfList != nil {
				r.app.books.Set(shelfList)
			}
			switch {
			case canceled:
				r.app.Toast(formatError(context.Canceled), false)
			case failCount == 0 && okCount > 0:
				r.app.Toast(locales.RemoteDownloadDone(okCount), false)
			case okCount > 0:
				msg := locales.RemoteDownloadPartial(okCount, failCount, firstErr)
				r.loadErr.Set(msg)
				r.app.Toast(msg, true)
			case failCount > 0:
				msg := locales.RemoteDownloadPartial(okCount, failCount, firstErr)
				r.loadErr.Set(msg)
				r.app.Toast(msg, true)
			}
			r.reload()
		})
	}()
}

func (r *remoteUI) cancelDownload() {
	r.mu.Lock()
	cancel := r.jobCancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *remoteUI) screenView() {
	myui.Shortcut(0, myui.KeyEscape, func() { r.goBack() })
	myui.Shortcut(0, myui.KeyBack, func() { r.goBack() })
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		subpageHeader(locales.RemoteMenuOpen(), func() string { return r.pathText() }, locales.RemoteBack(), func() { r.goBack() }, func() {
			kit.IconButton(kit.RefreshCw(), locales.RemoteRefresh(), kit.Ghost, func() { r.reload() }).Disabled(r.loading)
			overflowMenu(locales.RemoteMoreOptions(), func(m *myui.Menu) {
				m.Item(locales.RemoteSortByName()).OnClick(func() { r.sortCheck(remote.SortName) })
				m.Item(locales.RemoteSortByTime()).OnClick(func() { r.sortCheck(remote.SortTime) })
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Padding(4, 16, 8, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
			kit.PlainButton(locales.RemoteUpFolder()).Disabled(func() bool {
				return len(r.dirs.Get()) == 0 || r.busy.Get()
			}).OnClick(func() { r.goUp() })
			kit.PlainButton(locales.RemoteServerConfig()).Disabled(func() bool { return r.busy.Get() }).OnClick(func() {
				r.openServersDialog()
			})
			kit.Badge(func() string {
				label := locales.RemoteSortByTime()
				if r.sortKey.Get() == remote.SortName {
					label = locales.RemoteSortByName()
				}
				if r.sortAsc.Get() {
					return label + " · " + locales.RemoteSortAscBadge()
				}
				return label + " · " + locales.RemoteSortDescBadge()
			}, kit.Neutral)
		})
		myui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 16, 8, 16)).Children(func() {
			myui.TextInput(r.query).Placeholder(locales.RemoteFilterPlaceholder()).Label(locales.RemoteFilterInputLabel()).Style(s.Width(s.Fill))
		})
		myui.Show(func() bool { return r.loadErr.Get() != "" }, func() {
			myui.Text(r.loadErr).Style(
				s.Width(s.Fill), s.Padding(8, 16), s.FontSize(12), s.TextColor(s.Palette.Danger),
			)
		})
		myui.Show(r.showProgress, func() {
			myui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 16), s.Gap(6), s.Background(s.Palette.Surface)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					myui.Spinner().Label(locales.RemoteDownloading())
					myui.Text(locales.RemoteDownloading()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					kit.PlainButton(locales.RemoteCancelDownload()).OnClick(func() { r.cancelDownload() })
				})
				myui.ProgressBar(r.progress).Label(locales.RemoteDownloading()).Style(s.Width(s.Fill), s.Height(6))
			})
		})
		r.listContent()
	})
}

func (r *remoteUI) listContent() {
	myui.Show(func() bool { return r.loading.Get() && len(r.items.Get()) == 0 }, func() {
		myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
			myui.Spinner().Label(locales.RemoteLoading())
			myui.Text(locales.RemoteLoading()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		})
	}, func() {
		myui.Show(func() bool { return len(r.visibleItems()) == 0 }, func() {
			myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(10)).Children(func() {
				myui.Text(func() string {
					if strings.TrimSpace(r.query.Get()) != "" {
						return locales.RemoteEmptyFilter()
					}
					return locales.RemoteEmptyFolder()
				}).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
				kit.PlainButton(locales.RemoteRefresh()).OnClick(func() { r.reload() })
			})
		}, func() {
			myui.List(func() []*remote.Book { return r.visibleItems() }, func(b *remote.Book) string {
				if b == nil {
					return ""
				}
				return b.Path
			}, func(b *remote.Book, _ myui.ListRow) {
				if b != nil {
					r.bookRow(b)
				}
			}).Style(s.Grow(1), s.Width(s.Fill), s.MaxWidth(960), s.Margin(0, s.AutoMargin), s.Padding(4, 16))
			myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Padding(8, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				kit.PlainPrimaryButton(func() string { return locales.RemoteAddSelected(len(r.selected.Get())) }).Disabled(func() bool {
					return r.busy.Get() || len(r.selected.Get()) == 0
				}).OnClick(func() { r.downloadSelected() })
				kit.PlainButton(locales.RemoteSelectAll()).Disabled(func() bool { return r.busy.Get() }).OnClick(func() {
					r.selectAllVisible()
				})
				kit.PlainButton(locales.RemoteCancelSelect()).Disabled(func() bool {
					return r.busy.Get() || len(r.selected.Get()) == 0
				}).OnClick(func() { r.selected.Set(map[string]bool{}) })
			})
		})
	})
}

func (r *remoteUI) bookRow(b *remote.Book) {
	myui.Column().Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Margin(0, 0, 8, 0), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL), s.Gap(6),
	).Children(func() {
		if b.IsDir {
			myui.ButtonBase().Label(locales.RemoteOpenFolderA11y(b.Filename)).OnClick(func() { r.openDir(b) }).Style(
				kit.ButtonStyle(kit.Ghost, kit.MD), s.Width(s.Fill), s.Padding(6, 4), s.Justify(s.Start),
			).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					myui.Icon(kit.FolderOpen()).Style(s.Width(20), s.Height(20))
					myui.Text(b.Filename).Style(s.Grow(1), s.FontSize(15), s.SingleLine(true))
					kit.Badge(locales.RemoteFolderBadge(), kit.Neutral)
					myui.Icon(kit.ChevronRight()).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
				})
			})
			return
		}
		a11y := locales.RemoteToggleSelectA11y(b.Filename)
		onClick := func() { r.toggleSelect(b) }
		if b.OnShelf {
			a11y = locales.RemoteOpenBookA11y(b.Filename)
			onClick = func() { r.openOnShelfBook(b) }
		}
		myui.ButtonBase().Label(a11y).Disabled(r.busy).OnClick(onClick).Style(
			kit.ButtonStyle(kit.Ghost, kit.MD), s.Width(s.Fill), s.Padding(6, 4), s.Justify(s.Start),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				if b.OnShelf {
					myui.Icon(kit.BookOpen()).Style(s.Width(20), s.Height(20))
				} else {
					myui.Show(func() bool { return r.selected.Get()[b.Path] }, func() {
						myui.Icon(kit.Check()).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.Accent))
					}, func() {
						myui.Icon(kit.Download()).Style(s.Width(20), s.Height(20))
					})
				}
				myui.Text(b.Filename).Style(s.Grow(1), s.FontSize(15), s.SingleLine(true))
				if b.OnShelf {
					kit.Badge(locales.RemoteOnShelfBadge(), kit.Success)
				}
			})
		})
		myui.Text(humanBytes(b.Size)+" · "+strings.ToUpper(remote.FileExt(b.Filename))).Style(
			s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		)
		if b.OnShelf {
			myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				kit.PlainButton(locales.RemoteRedownload()).Label(locales.RemoteRedownloadA11y(b.Filename)).Disabled(r.busy).OnClick(func() {
					r.redlItem.Set(b)
					r.redlOpen.Set(true)
				})
			})
		}
	})
}

func (r *remoteUI) openOnShelfBook(item *remote.Book) {
	shelf, _ := r.app.cfg.Store.Books()
	found := remote.FindShelfBookForRemote(item, shelf)
	if found == nil {
		r.app.Toast(locales.RemoteErrNotRemoteBook(), true)
		return
	}
	r.app.openDetail(found, true)
}

func (r *remoteUI) dialogs() {
	keyboardDialog(r.serversOpen, func(panel myui.Element) {
		panel.Label(locales.RemoteServerConfig()).Style(s.Width(460), s.MaxWidth(s.Percent(94)), s.Gap(10))
		myui.Text(locales.RemoteServerConfig()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(340)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				myui.ButtonBase().Label(locales.RemoteDefaultServerName()).OnClick(func() { r.selectServer(remote.DefaultServerID) }).Style(
					kit.ButtonStyle(kit.Secondary, kit.MD), s.Width(s.Fill), s.Padding(10, 12), s.Justify(s.Start),
				).Children(func() {
					myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						myui.Text(locales.RemoteDefaultServerName()).Style(s.Grow(1), s.FontSize(14))
						myui.Show(func() bool { return r.serverID.Get() == remote.DefaultServerID }, func() {
							kit.Badge(locales.RemoteCurrentServer(), kit.Accent)
						})
					})
				})
				myui.For(r.serversList, func(srv remote.Server) int64 { return srv.ID }, func(srv remote.Server) {
					r.serverRow(srv)
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { r.serversOpen.Set(false) })
			kit.PlainPrimaryButton(locales.RemoteAddServer()).OnClick(func() { r.openEditServer(nil) })
		})
	})

	keyboardDialog(r.editOpen, func(panel myui.Element) {
		heading := locales.RemoteAddServerTitle()
		if r.editID.Peek() != 0 {
			heading = locales.RemoteEditServerTitle()
		}
		panel.Label(heading).Style(s.Width(440), s.MaxWidth(s.Percent(94)), s.Gap(10))
		myui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.TextInput(r.editName).Placeholder(locales.RemoteFieldServerName()).Label(locales.RemoteFieldServerName()).Style(s.Width(s.Fill))
		myui.TextInput(r.editURL).Placeholder("https://dav.example.com/dav/").Label(locales.RemoteFieldServerURL()).Style(s.Width(s.Fill))
		myui.TextInput(r.editUser).Placeholder(locales.RemoteFieldServerUser()).Label(locales.RemoteFieldServerUser()).Style(s.Width(s.Fill))
		myui.TextInput(r.editPass).Password(true).Placeholder(locales.RemoteFieldServerPassword()).Label(locales.RemoteFieldServerPassword()).Style(s.Width(s.Fill))
		if r.editID.Peek() != 0 {
			myui.Text(locales.RemoteFieldServerPasswordHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		myui.Show(func() bool { return r.editErr.Get() != "" }, func() {
			myui.Text(r.editErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).Disabled(r.editBusy).OnClick(func() { r.closeEditServer() })
			kit.PlainPrimaryButton(locales.RemoteSave()).Disabled(r.editBusy).OnClick(func() { r.saveServerForm() })
		})
	})

	keyboardDialog(r.delOpen, func(panel myui.Element) {
		panel.Label(locales.RemoteConfirmDeleteServerTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(94)), s.Gap(12))
		myui.Text(locales.RemoteConfirmDeleteServerTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string { return locales.RemoteConfirmDeleteServerBody(r.delName.Get()) }).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				r.delOpen.Set(false)
				if r.delFromServers.Peek() {
					r.serversOpen.Set(true)
				}
			})
			kit.PlainPrimaryButton(locales.ActionDelete()).OnClick(func() { r.confirmDeleteServer() })
		})
	})

	keyboardDialog(r.redlOpen, func(panel myui.Element) {
		panel.Label(locales.RemoteConfirmRedownloadTitle()).Style(s.Width(420), s.MaxWidth(s.Percent(94)), s.Gap(12))
		myui.Text(locales.RemoteConfirmRedownloadTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(func() string {
			if it := r.redlItem.Get(); it != nil {
				return locales.RemoteConfirmRedownloadBody(it.Filename)
			}
			return ""
		}).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { r.redlOpen.Set(false) })
			kit.PlainPrimaryButton(locales.RemoteRedownload()).OnClick(func() {
				it := r.redlItem.Peek()
				r.redlOpen.Set(false)
				if it != nil {
					cp := *it
					r.downloadBatch([]*remote.Book{&cp})
				}
			})
		})
	})
	r.detailDialogs()
}

func (r *remoteUI) serverRow(srv remote.Server) {
	myui.Column().Style(
		s.Width(s.Fill), s.Padding(8, 4), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(kit.Radius2XL), s.Gap(4),
	).Children(func() {
		myui.ButtonBase().Label(srv.Name).OnClick(func() { r.selectServer(srv.ID) }).Style(
			kit.ButtonStyle(kit.Ghost, kit.MD), s.Width(s.Fill), s.Padding(4, 10), s.Justify(s.Start),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				myui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					myui.Text(srv.Name).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true))
					myui.Text(srv.URL).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
				myui.Show(func() bool { return r.serverID.Get() == srv.ID }, func() {
					kit.Badge(locales.RemoteCurrentServer(), kit.Accent)
				})
			})
		})
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
			kit.IconButton(kit.Pencil(), locales.RemoteEditServerA11y(srv.Name), kit.Ghost, func() { r.openEditServer(&srv) })
			kit.IconButton(kit.Trash2(), locales.RemoteDeleteServerA11y(srv.Name), kit.Ghost, func() {
				r.delID.Set(srv.ID)
				r.delName.Set(srv.Name)
				r.delFromServers.Set(true)
				r.serversOpen.Set(false)
				r.delOpen.Set(true)
			})
		})
	})
}

func (r *remoteUI) openServersDialog() {
	r.serversOpen.Set(true)
	r.refreshServersList()
}

func (r *remoteUI) refreshServersList() {
	go func() {
		list, err := remote.Servers(r.app.cfg.Store)
		r.app.post(func() {
			if err == nil {
				r.serversList.Set(list)
			}
		})
	}()
}

func (r *remoteUI) selectServer(id int64) {
	if err := remote.SetSelectedServerID(r.app.cfg.Store, id); err != nil {
		r.app.Toast(formatError(err), true)
		return
	}
	r.serverID.Set(id)
	r.dirs.Set(nil)
	r.query.Set("")
	r.selected.Set(map[string]bool{})
	r.serversOpen.Set(false)
	r.reload()
}

func (r *remoteUI) openEditServer(srv *remote.Server) {
	r.serversOpen.Set(false)
	r.editErr.Set("")
	r.editPass.Set("")
	r.editBusy.Set(false)
	if srv == nil {
		r.editID.Set(0)
		r.editName.Set("")
		r.editURL.Set("")
		r.editUser.Set("")
	} else {
		r.editID.Set(srv.ID)
		r.editName.Set(srv.Name)
		r.editURL.Set(srv.URL)
		r.editUser.Set(srv.Username)
	}
	r.editFromServers.Set(true)
	r.editOpen.Set(true)
}

func (r *remoteUI) closeEditServer() {
	r.editOpen.Set(false)
	if r.editFromServers.Peek() {
		r.serversOpen.Set(true)
	}
}

func (r *remoteUI) saveServerForm() {
	if r.editBusy.Peek() {
		return
	}
	srv := remote.Server{
		ID:       r.editID.Peek(),
		Name:     r.editName.Peek(),
		URL:      strings.TrimSpace(r.editURL.Peek()),
		Username: strings.TrimSpace(r.editUser.Peek()),
	}
	rawPass := r.editPass.Peek()
	var passPtr *string
	if rawPass != "" || srv.ID == 0 {
		p := rawPass
		passPtr = &p
	}
	r.editBusy.Set(true)
	r.editErr.Set("")
	sec := r.secrets()
	db := r.app.cfg.Store
	go func() {
		_, err := remote.SaveServer(db, sec, srv, passPtr)
		list, listErr := remote.Servers(db)
		r.app.post(func() {
			r.editBusy.Set(false)
			if err != nil {
				r.editErr.Set(remoteFormatError(err))
				return
			}
			if listErr == nil {
				r.serversList.Set(list)
			}
			if srv.ID == r.serverID.Peek() {
				r.dirs.Set(nil)
				r.reload()
			}
			r.editOpen.Set(false)
			if r.editFromServers.Peek() {
				r.serversOpen.Set(true)
			}
			r.app.Toast(locales.RemoteServerSaved(), false)
		})
	}()
}

func (r *remoteUI) confirmDeleteServer() {
	id := r.delID.Peek()
	sec := r.secrets()
	db := r.app.cfg.Store
	r.delOpen.Set(false)
	go func() {
		err := remote.DeleteServer(db, sec, id)
		list, _ := remote.Servers(db)
		r.app.post(func() {
			if err != nil {
				r.app.Toast(remoteFormatError(err), true)
				return
			}
			if list != nil {
				r.serversList.Set(list)
			}
			r.serverID.Set(remote.SelectedServerID(db))
			r.dirs.Set(nil)
			if r.delFromServers.Peek() {
				r.serversOpen.Set(true)
			}
			r.reload()
			r.app.Toast(locales.RemoteServerDeleted(), false)
		})
	}()
}

func remoteFormatError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, remote.ErrServerNotFound):
		return locales.RemoteErrServerNotFound()
	case errors.Is(err, remote.ErrSecretsUnavailable):
		return locales.RemoteErrSecretsUnavailable()
	case errors.Is(err, remote.ErrServerURL):
		return locales.RemoteErrServerURL()
	case errors.Is(err, remote.ErrBadFileName):
		return locales.RemoteErrBadFileName()
	case errors.Is(err, remote.ErrNotLocalBook):
		return locales.RemoteErrNotLocalBook()
	case errors.Is(err, remote.ErrNoBookDir):
		return locales.RemoteErrNoBookDir()
	case errors.Is(err, remote.ErrNotRemoteBook):
		return locales.RemoteErrNotRemoteBook()
	case errors.Is(err, backup.ErrFileTooLarge):
		return locales.RemoteErrFileTooLarge()
	case errors.Is(err, backup.ErrUploadNotFile):
		return locales.RemoteErrUploadNotFile()
	default:
		return formatError(err)
	}
}
