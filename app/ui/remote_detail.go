package ui

import (
	"context"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/remote"
	"legado-mygo/locales"
)

func (r *remoteUI) detailRemoteMenuItems(m *myui.Menu) {
	if r == nil || r.app.detailBook.Peek() == nil {
		return
	}
	b := r.app.detailBook.Peek()
	if local.IsLocal(b) {
		m.Item(locales.RemoteDetailUpload()).OnClick(func() {
			cur := r.app.detailBook.Peek()
			if cur != nil {
				r.askUpload(cur.Clone())
			}
		})
	}
	if remote.RemoteOriginOf(b) != "" {
		m.Item(locales.RemoteDetailCheckUpdate()).OnClick(func() {
			cur := r.app.detailBook.Peek()
			if cur != nil {
				r.checkDetailUpdate(cur.URL)
			}
		})
	}
}

func (r *remoteUI) detailDialogs() {
	keyboardDialog(r.upConfirmOpen, func(panel myui.Element) {
		panel.Label(locales.RemoteDetailUploadTitle()).Style(s.Width(440), s.MaxWidth(s.Percent(94)), s.Gap(12))
		myui.Text(locales.RemoteDetailUploadTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.RemoteDetailUploadBody()).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { r.upConfirmOpen.Set(false) })
			kit.PlainPrimaryButton(locales.RemoteDetailUploadConfirm()).Disabled(r.upBusy).OnClick(func() {
				b := r.upBook.Peek()
				r.upConfirmOpen.Set(false)
				if b != nil {
					r.uploadToWebDAV(b.Clone())
				}
			})
		})
	})

	keyboardDialog(r.updConfirmOpen, func(panel myui.Element) {
		panel.Label(locales.RemoteDetailUpdateTitle()).Style(s.Width(440), s.MaxWidth(s.Percent(94)), s.Gap(12))
		myui.Text(locales.RemoteDetailUpdateTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold))
		myui.Text(locales.RemoteDetailUpdateBody()).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			kit.PlainButton(locales.KitCancel()).OnClick(func() { r.updConfirmOpen.Set(false) })
			kit.PlainPrimaryButton(locales.RemoteDetailUpdateConfirm()).Disabled(r.updBusy).OnClick(func() {
				b := r.updBook.Peek()
				r.updConfirmOpen.Set(false)
				if b != nil {
					r.updateFromRemote(b.Clone())
				}
			})
		})
	})
}

func (r *remoteUI) askUpload(b *model.Book) {
	if b == nil || r.upBusy.Peek() {
		return
	}
	r.upBook.Set(b.Clone())
	r.upConfirmOpen.Set(true)
}

func (r *remoteUI) uploadToWebDAV(b *model.Book) {
	if b == nil || r.upBusy.Peek() {
		return
	}
	r.upBusy.Set(true)
	r.app.Toast(locales.RemoteDetailUploading(), false)
	db := r.app.cfg.Store
	sec := r.secrets()
	dial := r.dial()
	go func() {
		c, err := remote.ClientForServer(db, sec, remote.DefaultServerID, dial, 60*time.Second)
		if err == nil {
			_, err = c.UploadBook(context.Background(), db, b.Clone(), nil)
		}
		var updated *model.Book
		if err == nil {
			updated, _ = db.Book(b.URL)
		}
		r.app.post(func() {
			r.upBusy.Set(false)
			if err != nil {
				r.app.Toast(remoteFormatError(err), true)
				return
			}
			if updated != nil {
				if cur := r.app.detailBook.Peek(); cur != nil && cur.URL == updated.URL {
					r.app.detailBook.Set(updated.Clone())
				}
			}
			r.app.reloadShelf()
			r.app.Toast(locales.RemoteDetailUploaded(), false)
		})
	}()
}

func (r *remoteUI) checkDetailUpdate(bookURL string) {
	if r.updBusy.Peek() {
		return
	}
	r.updBusy.Set(true)
	r.app.Toast(locales.RemoteDetailCheckingUpdate(), false)
	db := r.app.cfg.Store
	sec := r.secrets()
	dial := r.dial()
	var fallback *model.Book
	if cur := r.app.detailBook.Peek(); cur != nil && cur.URL == bookURL {
		fallback = cur.Clone()
	}
	go func() {
		book, err := db.Book(bookURL)
		if err == nil && book == nil && fallback != nil {
			book = fallback
		}
		var status *remote.UpdateStatus
		if err == nil && book != nil {
			var c *remote.Client
			c, err = remote.ClientForRemoteURL(db, sec, book.Origin, dial, 30*time.Second)
			if err == nil {
				status, err = c.CheckUpdate(context.Background(), book)
			}
		} else if err == nil {
			err = remote.ErrNotRemoteBook
		}
		r.app.post(func() {
			r.updBusy.Set(false)
			if err != nil {
				r.app.Toast(remoteFormatError(err), true)
				return
			}
			if status == nil || !status.Found {
				r.app.Toast(locales.RemoteDetailUpdateMissing(), false)
				return
			}
			if !status.Newer {
				r.app.Toast(locales.RemoteDetailUpdateLatest(), false)
				return
			}
			r.updBook.Set(book.Clone())
			r.updConfirmOpen.Set(true)
		})
	}()
}

func (r *remoteUI) updateFromRemote(b *model.Book) {
	if b == nil || r.updBusy.Peek() {
		return
	}
	r.updBusy.Set(true)
	db := r.app.cfg.Store
	sec := r.secrets()
	dial := r.dial()
	go func() {
		updated := false
		c, err := remote.ClientForRemoteURL(db, sec, b.Origin, dial, 60*time.Second)
		if err == nil {
			updated, err = c.UpdateFromRemote(context.Background(), db, b, nil)
		}
		saved, _ := db.Book(b.URL)
		r.app.post(func() {
			r.updBusy.Set(false)
			if err != nil {
				r.app.Toast(remoteFormatError(err), true)
				return
			}
			if !updated {
				r.app.Toast(locales.RemoteDetailUpdateLatest(), false)
				return
			}
			r.app.reloadShelf()
			if saved != nil && r.app.screen.Peek() == ScreenDetail {
				if cur := r.app.detailBook.Peek(); cur != nil && cur.URL == saved.URL {
					r.app.detailBook.Set(saved.Clone())
					r.app.refreshDetail()
				}
			}
			r.app.Toast(locales.RemoteDetailUpdated(), false)
		})
	}()
}
