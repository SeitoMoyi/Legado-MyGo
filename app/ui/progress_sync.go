package ui

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"

	"legado-mygo/core/backup"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const (
	sessionSyncTimeout  = 15 * time.Second
	progressSyncTimeout = 20 * time.Second
	pushOnCloseTimeout  = 10 * time.Second
)

type progressSyncState struct {
	app *App

	confirmOpen   *myui.Signal[bool]
	confirmTitle  *myui.Signal[string]
	confirmBody   *myui.Signal[string]
	confirmAction string // "jump" or "rollback"
	confirmRemote backup.BookProgress
	confirmRun    uint64

	sessionRun uint64
	sessionCtx context.Context
	cancelFn   context.CancelFunc
	lastUpIdx  int
	lastUpPos  int
	hasLastUp  bool
	offAct     func()
	offNet     func()

	// The last position pushed when leaving, so that closing the window and
	// then quitting, or leaving the app repeatedly, sends it once.
	pushMu   sync.Mutex
	pushSeq  uint64
	pushed   pushedProgress
	pushLock sync.Mutex // one push at a time, in order
}

type pushedProgress struct {
	url      string
	idx, pos int
}

func newProgressSyncState(a *App) *progressSyncState {
	return &progressSyncState{
		app:          a,
		confirmOpen:  myui.NewSignal(false),
		confirmTitle: myui.NewSignal(""),
		confirmBody:  myui.NewSignal(""),
	}
}

func (ps *progressSyncState) enabled() bool {
	if ps.app.backup == nil || !ps.app.backup.isWebDAVConfigured() {
		return false
	}
	return readBoolSetting(ps.app.cfg.Store, model.SettingSyncBookProgress, true)
}

func (ps *progressSyncState) plusEnabled() bool {
	return readBoolSetting(ps.app.cfg.Store, model.SettingSyncBookProgressPlus, false)
}

func (ps *progressSyncState) currentLocalProgress() (backup.BookProgress, *model.Book, int, bool) {
	rs := ps.app.reader
	if rs == nil || !rs.inShelf {
		return backup.BookProgress{}, nil, 0, false
	}
	b := rs.book.Peek()
	if b == nil {
		return backup.BookProgress{}, nil, 0, false
	}
	chs := rs.chapters.Peek()
	idx := rs.chapterIdx.Peek()
	title := ""
	if idx >= 0 && idx < len(chs) && chs[idx] != nil {
		title = chs[idx].Title
	}
	return backup.BookProgress{
		Name:            b.Name,
		Author:          b.Author,
		DurChapterIndex: idx,
		DurChapterPos:   rs.charPos.Peek(),
		DurChapterTime:  time.Now().UnixMilli(),
		DurChapterTitle: title,
	}, b, len(chs), true
}

func (ps *progressSyncState) cancelSession() {
	if ps.cancelFn != nil {
		ps.cancelFn()
		ps.cancelFn = nil
	}
	ps.sessionCtx = nil
	if ps.offAct != nil {
		ps.offAct()
		ps.offAct = nil
	}
	if ps.offNet != nil {
		ps.offNet()
		ps.offNet = nil
	}
	ps.hasLastUp = false
	ps.sessionRun++
}

func (ps *progressSyncState) recordUploaded(idx, pos int) {
	ps.lastUpIdx = idx
	ps.lastUpPos = pos
	ps.hasLastUp = true
}

// uploadSessionProgress uploads localP silently, saves the sync time, and posts
// recordUploaded for the live session. Errors are swallowed.
func (ps *progressSyncState) uploadSessionProgress(ctx context.Context, client *backup.WebDAVClient, bookURL string, localP backup.BookProgress, run uint64) {
	if ctx.Err() != nil {
		return
	}
	if err := client.UploadProgress(ctx, localP); err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}
	_ = ps.app.cfg.Store.SetBookSyncTime(bookURL, time.Now().UnixMilli())
	ps.app.post(func() {
		if run == ps.sessionRun {
			ps.recordUploaded(localP.DurChapterIndex, localP.DurChapterPos)
		}
	})
}

func (ps *progressSyncState) startSessionWatchers(ctx context.Context, run uint64) {
	// Periodic 5-minute background upload while reading (only when progress changed).
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ps.app.post(func() {
					if run != ps.sessionRun || ps.app.screen.Peek() != ScreenReader || !ps.enabled() {
						return
					}
					localP, b, _, ok := ps.currentLocalProgress()
					if !ok {
						return
					}
					if ps.hasLastUp && localP.DurChapterIndex == ps.lastUpIdx && localP.DurChapterPos == ps.lastUpPos {
						return
					}
					client, err := ps.app.backup.clientFromStore()
					if err != nil {
						return
					}
					bookURL := b.URL
					go func() {
						upCtx, cancel := context.WithTimeout(ctx, sessionSyncTimeout)
						defer cancel()
						ps.uploadSessionProgress(upCtx, client, bookURL, localP, run)
					}()
				})
			}
		}
	}()

	// Sync-plus mode: re-check on foreground activation or network recovery.
	ps.offAct = mygo.App.OnActivate(func(visible bool) {
		if !visible {
			return
		}
		ps.app.post(func() {
			if run == ps.sessionRun && ps.app.screen.Peek() == ScreenReader && ps.plusEnabled() {
				ps.checkSyncBidirectional(run)
			}
		})
	})
	ps.offNet = mygo.Network.OnChanged(func(status mygo.NetworkStatus) {
		if !status.Online {
			return
		}
		ps.app.post(func() {
			if run == ps.sessionRun && ps.app.screen.Peek() == ScreenReader && ps.plusEnabled() {
				ps.checkSyncBidirectional(run)
			}
		})
	})
}

func (ps *progressSyncState) runTwoWayCheck(parent context.Context, client *backup.WebDAVClient, bookURL string, localP backup.BookProgress, total int, plus bool, run uint64) {
	ctx, cancel := context.WithTimeout(parent, sessionSyncTimeout)
	defer cancel()
	remote, err := client.DownloadProgress(ctx, localP.Name, localP.Author)
	if err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}
	action := backup.DecideProgressSync(localP, remote, total, plus, false)
	if action == backup.SyncUpload {
		ps.uploadSessionProgress(ctx, client, bookURL, localP, run)
		return
	}
	ps.app.post(func() {
		if run != ps.sessionRun {
			return
		}
		ps.applyAction(action, localP, remote, false)
	})
}

func (ps *progressSyncState) checkSyncBidirectional(run uint64) {
	ctx := ps.sessionCtx
	if ctx == nil || ctx.Err() != nil || !ps.enabled() {
		return
	}
	localP, b, total, ok := ps.currentLocalProgress()
	if !ok {
		return
	}
	client, err := ps.app.backup.clientFromStore()
	if err != nil {
		return
	}
	go ps.runTwoWayCheck(ctx, client, b.URL, localP, total, true, run)
}

func (ps *progressSyncState) syncOnOpen() {
	ps.cancelSession()
	ps.pushMu.Lock()
	ps.pushed = pushedProgress{}
	ps.pushMu.Unlock()
	if !ps.enabled() {
		return
	}
	localP, b, total, ok := ps.currentLocalProgress()
	if !ok {
		return
	}
	client, err := ps.app.backup.clientFromStore()
	if err != nil {
		return
	}
	run := ps.sessionRun
	ctx, cancel := context.WithCancel(context.Background())
	ps.sessionCtx = ctx
	ps.cancelFn = cancel
	ps.recordUploaded(localP.DurChapterIndex, localP.DurChapterPos)
	plus := ps.plusEnabled()
	bookURL := b.URL
	ps.startSessionWatchers(ctx, run)
	go ps.runTwoWayCheck(ctx, client, bookURL, localP, total, plus, run)
}

// pushOnClose uploads the open book's progress when the reader, the window or
// the app is left.
func (ps *progressSyncState) pushOnClose(timeout time.Duration) {
	if ps.app.reader == nil || !ps.app.reader.open || !ps.enabled() {
		return
	}
	localP, b, _, ok := ps.currentLocalProgress()
	if !ok {
		return
	}
	client, err := ps.app.backup.clientFromStore()
	if err != nil {
		return
	}
	plus := ps.plusEnabled()
	bookURL := b.URL
	at := pushedProgress{url: bookURL, idx: localP.DurChapterIndex, pos: localP.DurChapterPos}
	ps.pushMu.Lock()
	if ps.pushed == at {
		ps.pushMu.Unlock()
		return
	}
	ps.pushed = at
	ps.pushSeq++
	seq := ps.pushSeq
	ps.pushMu.Unlock()
	failed := func() {
		ps.pushMu.Lock()
		if ps.pushSeq == seq {
			ps.pushed = pushedProgress{}
		}
		ps.pushMu.Unlock()
	}
	ps.app.uploads.Add(1)
	go func() {
		defer ps.app.uploads.Done()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		ps.pushLock.Lock()
		defer ps.pushLock.Unlock()
		if plus {
			remote, err := client.DownloadProgress(ctx, localP.Name, localP.Author)
			if err != nil {
				failed()
				return
			}
			if remote != nil && backup.CompareProgress(*remote, localP) >= 0 {
				return
			}
		}
		if err := client.UploadProgress(ctx, localP); err != nil {
			failed()
			return
		}
		_ = ps.app.cfg.Store.SetBookSyncTime(bookURL, time.Now().UnixMilli())
	}()
}

func (ps *progressSyncState) pullManual() {
	if !ps.enabled() {
		ps.app.Toast(locales.SyncNotEnabled(), false)
		return
	}
	localP, _, total, ok := ps.currentLocalProgress()
	if !ok {
		ps.app.Toast(locales.SyncShelfOnly(), false)
		return
	}
	client, err := ps.app.backup.clientFromStore()
	if err != nil {
		ps.app.Toast(formatError(err), true)
		return
	}
	run := ps.sessionRun
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), progressSyncTimeout)
		defer cancel()
		remote, err := client.DownloadProgress(ctx, localP.Name, localP.Author)
		ps.app.post(func() {
			if run != ps.sessionRun {
				return
			}
			if err != nil {
				ps.app.Toast(formatError(err), true)
				return
			}
			if remote == nil {
				ps.app.Toast(locales.SyncNoCloudProgress(), false)
				return
			}
			action := backup.DecideProgressSync(localP, remote, total, false, true)
			ps.applyAction(action, localP, remote, true)
		})
	}()
}

func (ps *progressSyncState) pushManual() {
	if !ps.enabled() {
		ps.app.Toast(locales.SyncNotEnabled(), false)
		return
	}
	localP, b, _, ok := ps.currentLocalProgress()
	if !ok {
		ps.app.Toast(locales.SyncShelfOnly(), false)
		return
	}
	client, err := ps.app.backup.clientFromStore()
	if err != nil {
		ps.app.Toast(formatError(err), true)
		return
	}
	bookURL := b.URL
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), progressSyncTimeout)
		defer cancel()
		if err := client.UploadProgress(ctx, localP); err != nil {
			ps.app.post(func() { ps.app.Toast(formatError(err), true) })
			return
		}
		_ = ps.app.cfg.Store.SetBookSyncTime(bookURL, time.Now().UnixMilli())
		ps.app.post(func() { ps.app.Toast(locales.SyncUploadSuccess(), false) })
	}()
}

func (ps *progressSyncState) applyAction(action backup.SyncAction, localP backup.BookProgress, remote *backup.BookProgress, manual bool) {
	switch action {
	case backup.SyncNone:
		if manual {
			ps.app.Toast(locales.SyncAlreadyLatest(), false)
		}
	case backup.SyncOutOfBounds:
		if manual {
			ps.app.Toast(locales.SyncCloudOutOfBounds(), true)
		}
	case backup.SyncJump:
		if remote != nil {
			ps.jumpTo(*remote)
			ps.app.Toast(locales.SyncLatestApplied(), false)
		}
	case backup.SyncConfirmJump:
		if remote != nil {
			ps.confirmAction = "jump"
			ps.confirmRemote = *remote
			ps.confirmRun = ps.sessionRun
			ps.confirmTitle.Set(locales.SyncNewCloudProgressTitle())
			ps.confirmBody.Set(locales.SyncConfirmJumpBody(remote.DurChapterTitle, localP.DurChapterTitle))
			ps.confirmOpen.Set(true)
		}
	case backup.SyncConfirmRollback:
		if remote != nil {
			ps.confirmAction = "rollback"
			ps.confirmRemote = *remote
			ps.confirmRun = ps.sessionRun
			ps.confirmTitle.Set(locales.SyncConfirmRollbackTitle())
			ps.confirmBody.Set(locales.SyncConfirmRollbackBody(localP.DurChapterTitle, remote.DurChapterTitle))
			ps.confirmOpen.Set(true)
		}
	}
}

func (ps *progressSyncState) jumpTo(p backup.BookProgress) {
	rs := ps.app.reader
	if rs == nil {
		return
	}
	rs.loadChapter(p.DurChapterIndex, p.DurChapterPos, false)
	if b := rs.book.Peek(); b != nil && ps.app.cfg.Store != nil {
		_ = ps.app.cfg.Store.SaveProgressWithSync(b.URL, p.DurChapterIndex, p.DurChapterPos, p.DurChapterTitle, time.Now().UnixMilli())
	}
}

// pullAllOnLaunch pulls newer remote progress files for shelf books in the background.
func (ps *progressSyncState) pullAllOnLaunch() {
	if !ps.enabled() || ps.app.cfg.Store == nil {
		return
	}
	client, err := ps.app.backup.clientFromStore()
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), progressSyncTimeout)
		defer cancel()
		files, err := client.ListProgressFiles(ctx)
		if err != nil || len(files) == 0 {
			return
		}
		fileMap := make(map[string]backup.RemoteFile, len(files))
		for _, f := range files {
			fileMap[f.Name] = f
		}
		books, err := ps.app.cfg.Store.Books()
		if err != nil {
			return
		}
		updated := false
		for _, b := range books {
			fn := backup.ProgressFileName(b.Name, b.Author)
			rf, ok := fileMap[fn]
			if !ok {
				continue
			}
			if rf.LastModify.UnixMilli() <= b.SyncTime {
				continue
			}
			remote, err := client.DownloadProgressFile(ctx, fn)
			if err != nil || remote == nil {
				continue
			}
			localP := backup.BookProgress{
				Name:            b.Name,
				Author:          b.Author,
				DurChapterIndex: b.DurChapterIndex,
				DurChapterPos:   b.DurChapterPos,
			}
			if backup.CompareProgress(*remote, localP) > 0 {
				if b.TotalChapterNum <= 0 || remote.DurChapterIndex < b.TotalChapterNum {
					_ = ps.app.cfg.Store.SaveProgressWithSync(b.URL, remote.DurChapterIndex, remote.DurChapterPos, remote.DurChapterTitle, rf.LastModify.UnixMilli())
					updated = true
				}
			}
		}
		if updated {
			ps.app.post(ps.app.reloadShelf)
		}
	}()
}

func (ps *progressSyncState) dialog() {
	keyboardDialog(ps.confirmOpen, func(panel myui.Element) {
		panel.Style(s.Width(340), s.MaxWidth(480), s.Padding(16), s.Gap(10))
		myui.Text(ps.confirmTitle).Style(s.FontSize(16), s.FontWeight(s.Bold))
		myui.Text(ps.confirmBody).Style(s.FontSize(13))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() {
				ps.confirmOpen.Set(false)
			})
			kit.PlainPrimaryButton(locales.SyncAction()).OnClick(func() {
				ps.confirmOpen.Set(false)
				if ps.confirmRun != ps.sessionRun {
					return
				}
				ps.jumpTo(ps.confirmRemote)
				ps.app.Toast(locales.SyncCompleted(), false)
			})
		})
	})
}
