package ui

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"legado-mygo/core/store"
)

type fakeReadClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeReadClock() *fakeReadClock {
	return &fakeReadClock{now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeReadClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeReadClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newClockTracker(t *testing.T) (*readTimeTracker, *store.Store, *fakeReadClock) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "readtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := newFakeReadClock()
	tracker := newReadTimeTracker(db, true, func() string { return "this-device" }, func(error) {})
	tracker.now = clock.Now
	t.Cleanup(tracker.close)
	return tracker, db, clock
}

func recordedTime(t *testing.T, db *store.Store, book string) int64 {
	t.Helper()
	total, err := db.ReadTimeForBook(book)
	if err != nil {
		t.Fatal(err)
	}
	return total
}

func TestReadTimeIdlePauseAndInputReset(t *testing.T) {
	tracker, db, clock := newClockTracker(t)
	tracker.enter("书甲")
	clock.Advance(3 * time.Minute)
	tracker.input()
	clock.Advance(10 * time.Minute)
	tracker.saveTick()
	tracker.waitWrites()

	if got := recordedTime(t, db, "书甲"); got != (8 * time.Minute).Milliseconds() {
		t.Fatalf("idle total = %d, want 8 minutes", got)
	}
	clock.Advance(30 * time.Minute)
	tracker.saveTick()
	tracker.waitWrites()
	if got := recordedTime(t, db, "书甲"); got != (8 * time.Minute).Milliseconds() {
		t.Fatalf("time counted after idle cutoff: %d", got)
	}
}

func TestReadTimeBackgroundAndFocus(t *testing.T) {
	tracker, db, clock := newClockTracker(t)
	tracker.enter("书甲")
	clock.Advance(2 * time.Minute)
	tracker.setAppActive(false)
	tracker.waitWrites()
	if got := recordedTime(t, db, "书甲"); got != (2 * time.Minute).Milliseconds() {
		t.Fatalf("background total = %d, want 2 minutes", got)
	}

	clock.Advance(20 * time.Minute)
	tracker.setWindowFocused(false)
	tracker.setAppActive(true)
	clock.Advance(20 * time.Minute)
	if got := recordedTime(t, db, "书甲"); got != (2 * time.Minute).Milliseconds() {
		t.Fatalf("inactive time was counted: %d", got)
	}

	tracker.setWindowFocused(true)
	clock.Advance(90 * time.Second)
	tracker.close()
	if got := recordedTime(t, db, "书甲"); got != (3*time.Minute + 30*time.Second).Milliseconds() {
		t.Fatalf("foreground+focus total = %d, want 3m30s", got)
	}
}

func TestReadTimeSuspendDoesNotCount(t *testing.T) {
	tracker, db, clock := newClockTracker(t)
	tracker.enter("书甲")
	clock.Advance(4 * time.Minute)
	tracker.setSuspended(true)
	tracker.waitWrites()
	clock.Advance(45 * time.Minute)
	tracker.setSuspended(false)
	clock.Advance(time.Minute)
	tracker.close()
	if got := recordedTime(t, db, "书甲"); got != (5 * time.Minute).Milliseconds() {
		t.Fatalf("suspend total = %d, want 5 minutes", got)
	}
}

func TestReadTimeBookSwitchAndPeriodicSave(t *testing.T) {
	tracker, db, clock := newClockTracker(t)
	tracker.enter("甲书")
	clock.Advance(30 * time.Second)
	tracker.saveTick()
	tracker.waitWrites()
	if got := recordedTime(t, db, "甲书"); got != (30 * time.Second).Milliseconds() {
		t.Fatalf("periodic save = %d, want 30s", got)
	}

	clock.Advance(time.Minute)
	tracker.enter("乙书")
	tracker.waitWrites()
	if got := recordedTime(t, db, "甲书"); got != 90_000 {
		t.Fatalf("switched-from book = %d, want 90s", got)
	}
	clock.Advance(2 * time.Minute)
	tracker.close()
	if got := recordedTime(t, db, "乙书"); got != 120_000 {
		t.Fatalf("switched-to book = %d, want 120s", got)
	}
}

func TestReadTimeCloseIsSynchronousAndIdempotent(t *testing.T) {
	tracker, db, clock := newClockTracker(t)
	tracker.enter("书甲")
	clock.Advance(45 * time.Second)
	tracker.close()
	if got := recordedTime(t, db, "书甲"); got != 45_000 {
		t.Fatalf("close did not flush synchronously: %d", got)
	}
	tracker.close()
	if got := recordedTime(t, db, "书甲"); got != 45_000 {
		t.Fatalf("second close changed total: %d", got)
	}
}

func TestReadTimeDisabledDoesNotCount(t *testing.T) {
	tracker, db, clock := newClockTracker(t)
	tracker.setEnabled(false)
	tracker.enter("书甲")
	clock.Advance(3 * time.Minute)
	tracker.close()
	if got := recordedTime(t, db, "书甲"); got != 0 {
		t.Fatalf("disabled tracker recorded %d", got)
	}
}

func TestFormatReadDurationMatchesAndroid(t *testing.T) {
	for _, tc := range []struct {
		ms   int64
		want string
	}{
		{0, "0秒"},
		{999, "0秒"},
		{1_000, "1秒"},
		{61_000, "1分钟1秒"},
		{3_661_000, "1小时1分钟1秒"},
		{90_061_000, "1天1小时1分钟1秒"},
	} {
		if got := formatReadDuration(tc.ms); got != tc.want {
			t.Errorf("formatReadDuration(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}
