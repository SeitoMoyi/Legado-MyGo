//go:build android

package volumekeys

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

var (
	plugin = mygo.Native("volumekeys")

	mu      sync.Mutex
	handler func(dir int)
	active  bool
	cancel  context.CancelFunc
)

// Supported reports whether this platform supports hardware volume-key page turning.
func Supported() bool { return plugin.Available() }

// SetHandler registers the callback invoked on volume key presses (-1 = up/prev, +1 = down/next).
func SetHandler(fn func(dir int)) {
	mu.Lock()
	handler = fn
	mu.Unlock()
}

// SetActive enables or disables hardware volume-key interception.
func SetActive(on bool) {
	mu.Lock()
	if active == on {
		mu.Unlock()
		return
	}
	active = on
	if cancel != nil {
		cancel()
		cancel = nil
	}
	var ctx context.Context
	if on {
		ctx, cancel = context.WithCancel(context.Background())
	}
	mu.Unlock()

	go func() {
		callCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
		_ = plugin.Call(callCtx, "setEnabled", map[string]bool{"enabled": on}, nil)
		done()
		if !on {
			return
		}
		for ctx.Err() == nil {
			var key string
			if err := plugin.Call(ctx, "next", nil, &key); err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(150 * time.Millisecond)
				continue
			}
			dir := 0
			switch key {
			case "up":
				dir = -1
			case "down":
				dir = 1
			}
			if dir != 0 {
				mu.Lock()
				fn := handler
				mu.Unlock()
				if fn != nil {
					fn(dir)
				}
			}
		}
	}()
}
