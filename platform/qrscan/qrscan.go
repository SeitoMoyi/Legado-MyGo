// Package qrscan connects MyGo's camera plugin to the app UI for live QR scanning.
package qrscan

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	myui "github.com/egoist/mygo/ui"
)

var _ myui.NativeWebView = (*camera.Camera)(nil)

// Supported reports whether this build and platform can show the camera plugin.
func Supported() bool {
	return mygo.Native("camera").Available()
}

// Scanner owns one live camera preview and destroys it when closed.
type Scanner struct {
	cam  *camera.Camera
	once sync.Once
}

// Open starts a live camera preview in win. onCode is called on the main thread
// for each QR code the camera sees.
func Open(win *mygo.Window, onCode func(string)) (*Scanner, error) {
	cam, err := camera.New(win, camera.Options{OnCode: func(code camera.Code) {
		if onCode != nil {
			onCode(code.Text)
		}
	}})
	if err != nil {
		return nil, err
	}
	return &Scanner{cam: cam}, nil
}

// View returns the native preview view for myui.WebView.
func (s *Scanner) View() myui.NativeWebView {
	return s.cam
}

// Close stops the camera and removes its preview. It is safe to call more than once.
func (s *Scanner) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.cam != nil {
			s.cam.Destroy()
		}
	})
}
