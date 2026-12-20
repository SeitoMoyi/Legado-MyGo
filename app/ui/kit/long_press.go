package kit

import (
	"math"
	"time"

	myui "github.com/egoist/mygo/ui"
)

const (
	longPressDuration = 450 * time.Millisecond
	longPressSlop     = 10
)

// BindPress attaches click and cross-platform long-press handlers to el.
// Touch uses MyGo's native OnLongPress; desktop mouse triggers onLongPress
// after holding the primary button for 450ms without moving beyond 10px,
// suppressing the trailing OnClick on release.
func BindPress(el myui.Element, onClick, onLongPress func()) myui.Element {
	c := myui.Current()
	var (
		timer     func()
		startX    float32
		startY    float32
		longFired bool
	)
	cancel := func() {
		if timer != nil {
			timer()
			timer = nil
		}
	}
	triggerLong := func() {
		cancel()
		if longFired {
			return
		}
		longFired = true
		if onLongPress != nil {
			onLongPress()
		}
	}
	myui.OnCleanup(cancel)

	if onLongPress != nil {
		el.OnLongPress(triggerLong)
	}
	el.OnClick(func() {
		if longFired {
			longFired = false
			return
		}
		if onClick != nil {
			onClick()
		}
	})
	el.OnPointer(func(ev myui.PointerEvent) {
		if ev.Pointer == myui.PointerTouch || onLongPress == nil {
			return
		}
		switch ev.Kind {
		case myui.PointerPress:
			if ev.Button != 0 {
				return
			}
			cancel()
			longFired = false
			startX, startY = ev.X, ev.Y
			timer = c.After(longPressDuration, triggerLong)
		case myui.PointerMove:
			if timer == nil {
				return
			}
			dx := float64(ev.X - startX)
			dy := float64(ev.Y - startY)
			if math.Hypot(dx, dy) > longPressSlop {
				cancel()
			}
		case myui.PointerRelease, myui.PointerCancel:
			cancel()
		}
	})
	return el
}
