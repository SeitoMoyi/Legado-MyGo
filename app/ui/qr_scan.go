package ui

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

// QRScanner is one live camera preview created by Config.OpenQRScanner.
type QRScanner interface {
	View() myui.NativeWebView
	Close()
}

type qrScanSession struct {
	scanner QRScanner
	handled atomic.Bool
	once    sync.Once
}

func (s *qrScanSession) close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.scanner != nil {
			s.scanner.Close()
		}
	})
}

type qrScanState struct {
	session *myui.Signal[*qrScanSession]
	err     *myui.Signal[string]

	returnImport bool

	mu      sync.Mutex
	current *qrScanSession
}

func newQRScanState() *qrScanState {
	return &qrScanState{
		session: myui.NewSignal[*qrScanSession](nil),
		err:     myui.NewSignal(""),
	}
}

func (q *qrScanState) set(s *qrScanSession) {
	q.mu.Lock()
	q.current = s
	q.mu.Unlock()
	q.session.Set(s)
}

func (q *qrScanState) active() *qrScanSession {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.current
}

func (a *App) canScanCamera() bool {
	return a.cfg.CanScanCamera && a.cfg.OpenQRScanner != nil
}

func (a *App) startSourceQRImport() {
	if a.canScanCamera() {
		a.openSourceScanner()
		return
	}
	a.pickSourceQRImage(false)
}

func (a *App) openSourceScanner() {
	if !a.canScanCamera() {
		msg := locales.QrCameraUnsupported()
		if a.sourceImport.open.Peek() {
			a.sourceImport.err.Set(msg)
		} else {
			a.sourcesStatus.Set(msg)
		}
		a.Toast(msg, true)
		return
	}
	if a.qrScan.active() != nil {
		a.closeQRScanner()
	}
	session := &qrScanSession{}
	scanner, err := a.cfg.OpenQRScanner(func(text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		if !session.handled.CompareAndSwap(false, true) {
			return
		}
		a.post(func() {
			if a.qrScan.active() != session {
				return
			}
			a.finishQRScanning(session, text)
		})
	})
	if err != nil || scanner == nil {
		if err == nil {
			err = fmt.Errorf("%s", locales.QrCameraOpenFailed())
		}
		msg := locales.QrCameraOpenFailedPrefix() + formatError(err)
		if errors.Is(err, errors.ErrUnsupported) {
			msg = locales.QrCameraUnsupported()
		}
		a.Toast(msg, true)
		if a.sourceImport.open.Peek() {
			a.sourceImport.err.Set(msg)
		}
		return
	}
	session.scanner = scanner
	a.qrScan.err.Set("")
	a.qrScan.returnImport = a.sourceImport.open.Peek()
	if a.qrScan.returnImport {
		a.sourceImport.open.Set(false)
	}
	a.qrScan.set(session)
	a.screen.Set(ScreenQRScan)
}

func (a *App) finishQRScanning(session *qrScanSession, text string) {
	if a.qrScan.active() != session {
		return
	}
	a.closeQRScanner()
	a.openSourceImport(text)
}

func (a *App) closeQRScanner() {
	q := a.qrScan
	if q == nil {
		return
	}
	session := q.active()
	reopen := q.returnImport
	q.returnImport = false
	q.set(nil)
	if session != nil {
		session.close()
	}
	q.err.Set("")
	if a.screen.Peek() == ScreenQRScan {
		a.screen.Set(ScreenMain)
	}
	if reopen && a.sourceImport != nil && !a.sourceImport.open.Peek() {
		a.sourceImport.open.Set(true)
	}
}

func (a *App) pickSourceQRImage(fromScanner bool) {
	go func() {
		paths, err := a.cfg.PickFiles(locales.QrPickImageTitle(), []string{"png", "jpg", "jpeg", "webp", "gif"})
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
				a.Toast(locales.QrPickFailedPrefix()+err.Error(), true)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		text, derr := decodeQRFromFile(paths[0])
		if derr != nil {
			msg := locales.QrRecognizeFailedPrefix() + derr.Error()
			a.post(func() {
				if fromScanner {
					if a.qrScan.active() == nil {
						return
					}
					a.qrScan.err.Set(msg)
					return
				}
				if a.sourceImport.open.Peek() {
					a.sourceImport.err.Set(msg)
				} else {
					a.sourcesStatus.Set(msg)
				}
				a.Toast(msg, true)
			})
			return
		}
		a.post(func() {
			if fromScanner {
				if a.qrScan.active() == nil {
					return
				}
				a.closeQRScanner()
			}
			a.openSourceImport(text)
		})
	}()
}

func (a *App) qrScanView() {
	q := a.qrScan
	myui.Shortcut(0, myui.KeyEscape, func() { a.closeQRScanner() })
	myui.Shortcut(0, myui.KeyBack, func() { a.closeQRScanner() })
	myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		myui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
			s.Padding(10, 12), s.Gap(8), s.Wrap(true), s.Align(s.Center),
		).Children(func() {
			kit.PlainButton(locales.KitCancel()).Label(locales.QrCancel()).OnClick(func() { a.closeQRScanner() })
			myui.Text(locales.QrScanTitle()).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true))
			myui.Spacer()
			kit.PlainButton(locales.QrPickFromAlbum()).Label(locales.QrPickFromImage()).OnClick(func() {
				a.pickSourceQRImage(true)
			})
		})
		myui.Show(func() bool { return q.err.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface), s.Padding(8, 12)).Children(func() {
				myui.Text(q.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
		})
		myui.Dynamic(func() {
			session := q.session.Get()
			if session == nil || session.scanner == nil {
				myui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).Children(func() {
					myui.Text(locales.QrOpeningCamera()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
				return
			}
			myui.WebView(session.scanner.View()).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		})
		myui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface), s.Padding(8, 12)).Children(func() {
			myui.Text(locales.QrScanHint()).Style(
				s.FontSize(12), s.TextColor(s.Palette.TextMuted),
			)
		})
	})
}
