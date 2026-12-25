package ui

import (
	"testing"

	myui "github.com/egoist/mygo/ui"
)

func TestDefaultClickActionsMatchAndroid(t *testing.T) {
	want := [9]int{2, 2, 1, 2, 0, 1, 2, 1, 1}
	if got := defaultClickActions(); got != want {
		t.Fatalf("default click actions = %v, want %v", got, want)
	}
}

func TestNormalizeClickActionsRepairsOnlyWhenMenuIsMissing(t *testing.T) {
	ok := defaultClickActions()
	if got, repaired := normalizeClickActions(ok); repaired || got != ok {
		t.Fatalf("valid actions changed: %v, repaired=%v", got, repaired)
	}
	missing := [9]int{-1, 1, 2, 3, 4, 10, -1, 1, 2}
	got, repaired := normalizeClickActions(missing)
	if !repaired || got[clickZoneCenter] != clickActionMenu {
		t.Fatalf("missing menu was not repaired: %v, repaired=%v", got, repaired)
	}
}

func TestHitTapZoneCoversAllNineRegions(t *testing.T) {
	const width, height = 360, 720
	for row := 0; row < 3; row++ {
		for col := 0; col < 3; col++ {
			x := (float32(col) + 0.5) * width / 3
			y := (float32(row) + 0.5) * height / 3
			if got, want := hitTapZone(x, y, width, height), row*3+col; got != want {
				t.Errorf("(%v,%v) zone = %d, want %d", x, y, got, want)
			}
		}
	}
	for _, point := range []myui.Point{{X: -1, Y: 20}, {X: 10, Y: -1}, {X: width, Y: 10}, {X: 10, Y: height}} {
		if got := hitTapZone(point.X, point.Y, width, height); got != -1 {
			t.Errorf("outside point %v zone = %d, want -1", point, got)
		}
	}
}

func TestReadingTapZoneUsesSafeArea(t *testing.T) {
	size := myui.Size{Width: 420, Height: 760}
	insets := myui.Insets{Top: 40, Right: 20, Bottom: 20, Left: 20}
	// The surface is 380 x 700, and the event is placed inside it.
	for _, tc := range []struct {
		x, y float32
		want int
	}{
		{0, 0, 0}, {125, 232, 0}, {128, 232, 1}, {125, 235, 3},
		{252, 350, 4}, {255, 350, 5}, {379, 699, 8},
		{-15, 100, 0}, {-15, 350, 3}, {395, 350, 5}, {395, 600, 8}, // beside it
		{100, -1, -1}, {100, 700, -1},
	} {
		if got := readingTapZone(myui.PointerEvent{X: tc.x, Y: tc.y}, size, insets); got != tc.want {
			t.Errorf("(%v,%v) zone = %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestClickActionMenuOnlyOffersImplementedFeatures(t *testing.T) {
	for _, disabled := range []string{"朗读", "搜索内容", "同步"} {
		for _, def := range clickActionDefs {
			if def.Label == disabled {
				t.Fatalf("unsupported action %q is offered", disabled)
			}
		}
	}
	if got := clickActionName(clickActionChapterList); got != "目录" {
		t.Fatalf("chapter list action = %q", got)
	}
	if got := clickActionName(clickActionRefresh); got != "刷新本章" {
		t.Fatalf("refresh action = %q", got)
	}
	if got := clickActionName(clickActionBookmark); got != "添加书签" {
		t.Fatalf("bookmark action name = %q", got)
	}
	if got := clickActionName(6); got != "不支持的操作" {
		t.Fatalf("unknown action name = %q", got)
	}
}
