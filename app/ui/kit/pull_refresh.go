package kit

import (
	"math"

	myui "github.com/egoist/mygo/ui"
)

const desktopPullRefreshDistance float32 = 64

// PullToRefresh attaches shared pull-to-refresh behavior to a scrollable
// element (ScrollView or List) for both mobile touch and desktop mouse drag.
// On mobile it uses MyGo's native touch PullToRefresh; on desktop, dragging
// downward with the primary mouse button while scrolled to the top triggers
// onRefresh on release.
func PullToRefresh(el myui.Element, scroll *myui.ScrollState, refreshing *myui.Signal[bool], onRefresh func()) myui.Element {
	el.PullToRefresh(refreshing, onRefresh)

	var (
		armed        bool
		startX       float32
		startY       float32
		maxPullY     float32
		horizontalOk bool
	)
	el.OnPointer(func(ev myui.PointerEvent) {
		if ev.Pointer == myui.PointerTouch {
			return
		}
		switch ev.Kind {
		case myui.PointerPress:
			if ev.Button != 0 || (refreshing != nil && refreshing.Peek()) {
				armed = false
				return
			}
			atTop := scroll == nil || scroll.Y() <= 0.5
			armed = atTop
			startX, startY = ev.X, ev.Y
			maxPullY = 0
			horizontalOk = true
		case myui.PointerMove:
			if !armed {
				return
			}
			dy := ev.Y - startY
			dx := float32(math.Abs(float64(ev.X - startX)))
			if dy > maxPullY {
				maxPullY = dy
			}
			if dx > 24 && dy < dx*1.5 {
				horizontalOk = false
			}
		case myui.PointerRelease:
			if !armed {
				return
			}
			armed = false
			dy := ev.Y - startY
			dx := float32(math.Abs(float64(ev.X - startX)))
			if !horizontalOk || dy < desktopPullRefreshDistance || dy < dx*1.5 {
				return
			}
			if scroll != nil && scroll.Y() > 0.5 {
				return
			}
			if refreshing != nil {
				if refreshing.Peek() {
					return
				}
				refreshing.Set(true)
			}
			if onRefresh != nil {
				onRefresh()
			}
		case myui.PointerCancel:
			armed = false
		}
	})
	return el
}
