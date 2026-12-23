package ui

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

const (
	readTimeIdleLimit    = 5 * time.Minute
	readTimeSaveEvery    = 30 * time.Second
	readRecordEnabledKey = model.SettingEnableReadRecord
)

type readSaveJob struct {
	book    string
	elapsed time.Duration
	at      int64
}

// readTimeTracker counts active reading time. It is independent of UI signals
// and serializes database writes so a final close can wait for them.
type readTimeTracker struct {
	mu    sync.Mutex
	ioMu  sync.Mutex
	wg    sync.WaitGroup
	store *store.Store

	deviceID func() string
	now      func() time.Time
	onError  func(error)

	enabled       bool
	visible       bool
	windowFocused bool
	appActive     bool
	suspended     bool
	book          string
	active        bool
	lastTick      time.Time
	lastInput     time.Time
	pending       time.Duration
	timer         *time.Timer
	closed        bool
}

func newReadTimeTracker(db *store.Store, enabled bool, deviceID func() string, onError func(error)) *readTimeTracker {
	return &readTimeTracker{
		store:         db,
		deviceID:      deviceID,
		now:           time.Now,
		onError:       onError,
		enabled:       enabled,
		windowFocused: true,
		appActive:     true,
	}
}

func (a *App) readDeviceID() string {
	if a.cfg.Engine == nil {
		return ""
	}
	return a.cfg.Engine.DeviceID()
}

func (a *App) readTimeError(err error) {
	if err == nil {
		return
	}
	a.Toast(locales.ReadtimeSaveFailed(formatError(err)), true)
}

// SetWindowFocused lets the platform report whether this app's window has
// focus. Platforms that do not report it leave the default enabled.
func (a *App) SetWindowFocused(focused bool) {
	if a.readTime != nil {
		a.readTime.setWindowFocused(focused)
	}
}

// SetAppActive lets the platform report foreground/background changes.
func (a *App) SetAppActive(active bool) {
	if a.readTime != nil {
		a.readTime.setAppActive(active)
	}
	if !active && a.reader != nil {
		a.post(func() { a.reader.stopAutoRead() })
	}
	// A phone may end an app in the background without a word.
	if !active && a.reader != nil && a.reader.open {
		a.reader.persistProgress()
		a.progressSync.pushOnClose(pushOnCloseTimeout)
	}
}

// SetSuspended pauses reading time while the system is suspended.
func (a *App) SetSuspended(suspended bool) {
	if a.readTime != nil {
		a.readTime.setSuspended(suspended)
	}
	if suspended && a.reader != nil {
		a.post(func() { a.reader.stopAutoRead() })
	}
}

func (t *readTimeTracker) allowedLocked() bool {
	return !t.closed && t.visible && t.enabled && t.windowFocused && t.appActive && !t.suspended && t.book != ""
}

func (t *readTimeTracker) takeElapsedLocked(now time.Time) time.Duration {
	if !t.active {
		return 0
	}
	window := now.Sub(t.lastTick)
	remaining := t.lastInput.Add(readTimeIdleLimit).Sub(t.lastTick)
	if remaining < window {
		window = remaining
	}
	if window < 0 {
		window = 0
	}
	t.lastTick = now
	return window
}

func (t *readTimeTracker) scheduleSaveLocked(now time.Time) {
	if t.timer != nil || !t.active || t.closed {
		return
	}
	delay := readTimeSaveEvery
	if remaining := t.lastInput.Add(readTimeIdleLimit).Sub(now); remaining < delay {
		delay = remaining
	}
	if delay <= 0 {
		return
	}
	t.timer = time.AfterFunc(delay, t.saveTick)
}

func (t *readTimeTracker) stopTimerLocked() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

func (t *readTimeTracker) emitPendingLocked(now time.Time) {
	elapsed := t.pending
	t.pending = 0
	if elapsed.Milliseconds() <= 0 || t.book == "" || t.store == nil || t.deviceID == nil {
		return
	}
	job := readSaveJob{book: t.book, elapsed: elapsed, at: now.UnixMilli()}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.ioMu.Lock()
		err := t.write(job)
		t.ioMu.Unlock()
		if err != nil && t.onError != nil {
			t.onError(err)
		}
	}()
}

func (t *readTimeTracker) write(job readSaveJob) error {
	if t.store == nil || t.deviceID == nil {
		return nil
	}
	milliseconds := job.elapsed.Milliseconds()
	if milliseconds <= 0 {
		return nil
	}
	id := strings.TrimSpace(t.deviceID())
	if id == "" {
		return errors.New(locales.ReadtimeDeviceIDMissing())
	}
	return t.store.AddReadTime(id, job.book, milliseconds, job.at)
}

func (t *readTimeTracker) startActivityLocked(now time.Time) {
	if t.active || !t.allowedLocked() {
		return
	}
	t.active = true
	t.lastTick = now
	t.lastInput = now
	t.pending = 0
	t.scheduleSaveLocked(now)
}

func (t *readTimeTracker) finishActivityLocked(now time.Time) {
	if !t.active {
		return
	}
	t.pending += t.takeElapsedLocked(now)
	t.active = false
	t.stopTimerLocked()
	t.emitPendingLocked(now)
}

func (t *readTimeTracker) reconcileLocked(now time.Time) {
	if t.active && !t.allowedLocked() {
		t.finishActivityLocked(now)
		return
	}
	if !t.active && t.allowedLocked() {
		t.startActivityLocked(now)
	}
}

func (t *readTimeTracker) enter(book string) {
	if t == nil || strings.TrimSpace(book) == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	now := t.now()
	if t.book != "" {
		t.finishActivityLocked(now)
	}
	t.visible = true
	t.book = book
	t.reconcileLocked(now)
}

func (t *readTimeTracker) leave() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	now := t.now()
	t.finishActivityLocked(now)
	t.visible = false
	t.book = ""
	t.pending = 0
}

func (t *readTimeTracker) input() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	now := t.now()
	t.pending += t.takeElapsedLocked(now)
	t.lastInput = now
	if t.active {
		t.scheduleSaveLocked(now)
	}
}

func (t *readTimeTracker) saveTick() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	now := t.now()
	if !t.active {
		return
	}
	t.pending += t.takeElapsedLocked(now)
	t.emitPendingLocked(now)
	t.scheduleSaveLocked(now)
}

func (t *readTimeTracker) setEnabled(enabled bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.enabled == enabled {
		return
	}
	t.enabled = enabled
	t.reconcileLocked(t.now())
}

func (t *readTimeTracker) setWindowFocused(focused bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.windowFocused == focused {
		return
	}
	t.windowFocused = focused
	t.reconcileLocked(t.now())
}

func (t *readTimeTracker) setAppActive(active bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.appActive == active {
		return
	}
	t.appActive = active
	t.reconcileLocked(t.now())
}

func (t *readTimeTracker) setSuspended(suspended bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.suspended == suspended {
		return
	}
	t.suspended = suspended
	t.reconcileLocked(t.now())
}

// close flushes the final interval synchronously after all queued writes.
func (t *readTimeTracker) close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	now := t.now()
	if t.active {
		t.pending += t.takeElapsedLocked(now)
		t.active = false
	}
	t.stopTimerLocked()
	var job readSaveJob
	hasJob := t.pending.Milliseconds() > 0 && t.book != "" && t.store != nil && t.deviceID != nil
	if hasJob {
		job = readSaveJob{book: t.book, elapsed: t.pending, at: now.UnixMilli()}
	}
	t.pending = 0
	t.visible = false
	t.book = ""
	t.closed = true
	t.mu.Unlock()

	t.wg.Wait()
	if hasJob {
		t.ioMu.Lock()
		err := t.write(job)
		t.ioMu.Unlock()
		if err != nil && t.onError != nil {
			t.onError(err)
		}
	}
}

func (t *readTimeTracker) waitWrites() {
	if t != nil {
		t.wg.Wait()
	}
}

// noteReaderInput is the single touch point used throughout reader.go.
func (rs *readerState) noteReaderInput() {
	if rs != nil && rs.app != nil && rs.app.readTime != nil {
		rs.app.readTime.input()
	}
}

func parseReadRecordEnabled(raw string, ok bool) bool {
	if !ok || strings.TrimSpace(raw) == "" {
		return true
	}
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	return value
}

// loadDetailReadTime refreshes the book-detail total without blocking the UI.
func (a *App) loadDetailReadTime(bookName string) {
	if a.detailReadTime == nil {
		return
	}
	a.detailReadTime.Set(0)
	if a.cfg.Store == nil || strings.TrimSpace(bookName) == "" {
		return
	}
	go func() {
		total, err := a.cfg.Store.ReadTimeForBook(bookName)
		a.post(func() {
			if b := a.detailBook.Peek(); b == nil || b.Name != bookName {
				return
			}
			if err != nil {
				a.Toast(locales.ReadtimeLoadFailed(formatError(err)), true)
				return
			}
			a.detailReadTime.Set(total)
		})
	}()
}

// formatReadDuration matches ReadRecordActivity.formatDuring on Android.
func formatReadDuration(milliseconds int64) string {
	if milliseconds < 0 {
		milliseconds = 0
	}
	days := milliseconds / (1000 * 60 * 60 * 24)
	hours := milliseconds % (1000 * 60 * 60 * 24) / (1000 * 60 * 60)
	minutes := milliseconds % (1000 * 60 * 60) / (1000 * 60)
	seconds := milliseconds % (1000 * 60) / 1000
	var parts []string
	if days > 0 {
		parts = append(parts, locales.ReadtimeDays(int(days)))
	}
	if hours > 0 {
		parts = append(parts, locales.ReadtimeHours(int(hours)))
	}
	if minutes > 0 {
		parts = append(parts, locales.ReadtimeMinutes(int(minutes)))
	}
	if seconds > 0 {
		parts = append(parts, locales.ReadtimeSeconds(int(seconds)))
	}
	if len(parts) == 0 {
		return locales.ReadtimeZero()
	}
	return strings.Join(parts, locales.ReadtimeSeparator())
}
