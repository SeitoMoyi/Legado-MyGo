// Package download runs offline chapter downloads and shared reader prefetches.
package download

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	corenet "legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
)

// Status is the visible state of one book's download queue.
type Status string

const (
	StatusRunning   Status = "running"
	StatusPaused    Status = "paused"
	StatusFailed    Status = "failed"
	StatusDone      Status = "done"
	StatusCancelled Status = "cancelled"
)

// Failure is one chapter that still needs the user's attention.
type Failure struct {
	Index    int
	Title    string
	URL      string
	Reason   string
	Attempts int
}

// BookState is a copy of one queue's state for the UI.
type BookState struct {
	BookURL   string
	Status    Status
	Pending   int
	Active    int
	Failed    int
	Completed int
	Error     string
	Errors    []string
}

// Options configures a Manager.
type Options struct {
	Threads    int
	PerSource  int
	RetryDelay time.Duration
	OnChange   func(BookState)
}

const maxAttempts = 3

// fetchTimeout limits one chapter, with all its pages, in the background. The
// reader brings its own limit.
const fetchTimeout = 2 * time.Minute

var (
	// ErrStaleCache ends work when the book or its chapter list changed.
	ErrStaleCache = errors.New("书籍或目录已更新，缓存已停止")
	// ErrNoEngine means the download manager has no engine.
	ErrNoEngine = errors.New("下载引擎未就绪")
	// errChapterGone ends one job: a new chapter list does not have it any more.
	errChapterGone = errors.New("章节已不在目录中")
	// ErrBookRemoved means the book is no longer on the bookshelf.
	ErrBookRemoved = errors.New("书籍已不在书架")
)

type sourceStopError struct{ reason string }

func (e *sourceStopError) Error() string { return e.reason }

type jobKind uint8

const (
	jobDownload jobKind = iota
	jobPrefetch
	jobPrepare
)

type job struct {
	kind       jobKind
	task       *bookTask
	epoch      uint64
	book       *model.Book
	chapter    *model.Chapter
	nextURL    string
	token      store.CacheToken
	attempts   int
	notBefore  time.Time
	ctx        context.Context
	start, end int
}

type jobRun struct {
	job         *job
	cancel      context.CancelFunc
	interrupted bool
}

type bookTask struct {
	url       string
	book      *model.Book
	chapters  []*model.Chapter
	token     store.CacheToken
	pending   []*job
	failed    map[string]Failure
	runs      map[*jobRun]struct{}
	status    Status
	err       string
	epoch     uint64
	loading   int
	completed int
	authRetry string
}

type fetchKey struct {
	bookURL  string
	origin   string
	revision int64
	chapter  string
	nextURL  string
}

type fetchCall struct {
	key      fetchKey
	done     chan struct{}
	cancel   context.CancelFunc
	refs     int
	finished bool
	silent   bool
	result   fetchResult
}

type fetchResult struct {
	body    string
	err     error
	saveErr error
	saved   bool
	stale   bool
}

type preparedTOC struct {
	book     *model.Book
	chapters []*model.Chapter
	token    store.CacheToken
}

// ContentResult is what a reader receives. SaveErr is separate so readable text
// is still shown when writing it to the offline store fails.
type ContentResult struct {
	Text    string
	SaveErr error
}

// Manager queues work per book and bounds network concurrency globally and per
// source. Two callers requesting the same chapter share one network fetch.
type Manager struct {
	store  *store.Store
	engine *source.Engine

	ctx    context.Context
	cancel context.CancelFunc

	mu           sync.Mutex
	closed       bool
	threads      int
	perSource    int
	retryDelay   time.Duration
	onChange     func(BookState)
	active       int
	sourceActive map[string]int
	tasks        map[string]*bookTask
	taskOrder    []string
	prefetch     []*job
	inflight     map[fetchKey]*fetchCall
	cached       map[fetchKey]bool
	wake         chan struct{}
	wg           sync.WaitGroup
	closeOnce    sync.Once
}

// New starts a download manager. The caller must Close it while the store is
// still open.
func New(db *store.Store, eng *source.Engine, opts Options) *Manager {
	if opts.Threads == 0 {
		opts.Threads = 8
	}
	if opts.RetryDelay <= 0 {
		opts.RetryDelay = 500 * time.Millisecond
	}
	// Downloads and prefetches never open a verification page by themselves.
	ctx, cancel := context.WithCancel(host.WithSilent(context.Background()))
	m := &Manager{
		store:        db,
		engine:       eng,
		ctx:          ctx,
		cancel:       cancel,
		threads:      clampThreads(opts.Threads),
		perSource:    opts.PerSource,
		retryDelay:   opts.RetryDelay,
		onChange:     opts.OnChange,
		sourceActive: map[string]int{},
		tasks:        map[string]*bookTask{},
		inflight:     map[fetchKey]*fetchCall{},
		cached:       map[fetchKey]bool{},
		wake:         make(chan struct{}, 1),
	}
	m.wg.Add(1)
	go m.loop()
	return m
}

func clampThreads(n int) int {
	if n < 1 {
		return 1
	}
	if n > 16 {
		return 16
	}
	return n
}

// SetThreads changes the overall concurrency immediately.
func (m *Manager) SetThreads(n int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.threads = clampThreads(n)
	m.mu.Unlock()
	m.wakeUp()
}

// Threads returns the current overall concurrency limit.
func (m *Manager) Threads() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.threads
}

// SetRetryDelay changes the delay between attempts. It is mainly for tests and
// diagnostics; zero uses the current value.
func (m *Manager) SetRetryDelay(d time.Duration) {
	if m == nil || d <= 0 {
		return
	}
	m.mu.Lock()
	m.retryDelay = d
	m.mu.Unlock()
	m.wakeUp()
}

func (m *Manager) wakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) loop() {
	defer m.wg.Done()
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	for {
		m.mu.Lock()
		wait := m.dispatchLocked()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			return
		}
		var timerC <-chan time.Time
		if wait > 0 {
			timer.Reset(wait)
			timerC = timer.C
		} else if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-timerC:
		}
		if wait > 0 && !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
}

func (m *Manager) perSourceLimitLocked() int {
	if m.perSource > 0 {
		return m.perSource
	}
	if m.threads < 4 {
		return m.threads
	}
	return 4
}

// dispatchLocked starts ready jobs up to both concurrency limits and returns
// how long to wait before the next delayed retry, or zero.
func (m *Manager) dispatchLocked() time.Duration {
	limit := m.perSourceLimitLocked()
	var earliest time.Time
	for m.active < m.threads {
		launched := false
		for _, url := range m.taskOrder {
			t := m.tasks[url]
			if t == nil || t.status != StatusRunning || t.loading > 0 {
				continue
			}
			for i := 0; i < len(t.pending); i++ {
				j := t.pending[i]
				if t.authRetry != "" && (j.chapter == nil || j.chapter.URL != t.authRetry) {
					continue
				}
				if !j.notBefore.IsZero() && time.Now().Before(j.notBefore) {
					if earliest.IsZero() || j.notBefore.Before(earliest) {
						earliest = j.notBefore
					}
					continue
				}
				if m.sourceActive[j.book.Origin] >= limit {
					continue
				}
				t.pending = append(t.pending[:i], t.pending[i+1:]...)
				m.startDownloadLocked(t, j)
				launched = true
				break
			}
			if launched {
				break
			}
		}
		if launched {
			continue
		}
		for i := 0; i < len(m.prefetch); i++ {
			j := m.prefetch[i]
			if j.ctx != nil && j.ctx.Err() != nil {
				m.prefetch = append(m.prefetch[:i], m.prefetch[i+1:]...)
				i--
				continue
			}
			if m.sourceActive[j.book.Origin] >= limit {
				continue
			}
			m.prefetch = append(m.prefetch[:i], m.prefetch[i+1:]...)
			m.startPrefetchLocked(j)
			launched = true
			break
		}
		if !launched {
			break
		}
	}
	if !earliest.IsZero() {
		if d := time.Until(earliest); d > 0 {
			return d
		}
	}
	return 0
}

func (m *Manager) startDownloadLocked(t *bookTask, j *job) {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &jobRun{job: j, cancel: cancel}
	t.runs[r] = struct{}{}
	m.active++
	m.sourceActive[j.book.Origin]++
	m.wg.Add(1)
	go m.runDownload(ctx, r)
}

func (m *Manager) startPrefetchLocked(j *job) {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &jobRun{job: j, cancel: cancel}
	m.active++
	m.sourceActive[j.book.Origin]++
	m.wg.Add(1)
	go m.runPrefetch(ctx, j, r)
}

func (m *Manager) releaseSlotLocked(r *jobRun) {
	m.active--
	if n := m.sourceActive[r.job.book.Origin] - 1; n > 0 {
		m.sourceActive[r.job.book.Origin] = n
	} else {
		delete(m.sourceActive, r.job.book.Origin)
	}
}

func (m *Manager) runDownload(ctx context.Context, r *jobRun) {
	defer m.wg.Done()
	j := r.job
	t := j.task
	var (
		res  fetchResult
		prep *preparedTOC
		err  error
	)
	if j.kind == jobPrepare {
		prep, err = m.prepareOne(ctx, j)
	} else {
		res, err = m.downloadOne(ctx, j)
	}

	m.mu.Lock()
	delete(t.runs, r)
	m.releaseSlotLocked(r)
	if t.epoch != j.epoch || m.closed {
		closed := m.closed
		m.mu.Unlock()
		if !closed {
			m.wakeUp()
		}
		return
	}
	if r.interrupted && (err != nil || j.kind == jobPrepare) {
		if t.status == StatusRunning || t.status == StatusPaused {
			t.pending = append(t.pending, j)
		}
		m.mu.Unlock()
		m.emit(t.url)
		m.wakeUp()
		return
	}
	if j.kind == jobPrepare {
		m.finishPrepareLocked(t, j, prep, err)
		m.mu.Unlock()
		m.emit(t.url)
		m.wakeUp()
		return
	}
	if err != nil {
		j.attempts++
		if errors.Is(err, errChapterGone) {
			m.finalizeTaskLocked(t)
		} else if isStale(err) {
			// A queued StartRange reloads the current token; let that load
			// replace this obsolete request instead of cancelling its queue.
			if t.loading == 0 {
				m.stopTaskLocked(t, StatusCancelled, err.Error())
			}
		} else if stop := sourceStop(err); stop != "" {
			m.stopTaskLocked(t, StatusFailed, stop)
		} else if authFailure(err) {
			t.authRetry = j.chapter.URL
			if j.attempts < maxAttempts {
				j.notBefore = time.Now().Add(m.retryDelay)
				t.pending = append(t.pending, j)
			} else {
				reason := err.Error()
				t.failed[j.chapter.URL] = Failure{Index: j.chapter.Index, Title: j.chapter.Title, URL: j.chapter.URL, Reason: reason, Attempts: j.attempts}
				m.stopTaskLocked(t, StatusFailed, "需要登录、验证或证书有问题，已停止缓存："+reason)
			}
		} else if j.attempts < maxAttempts {
			j.notBefore = time.Now().Add(m.retryDelay)
			t.pending = append(t.pending, j)
		} else {
			reason := err.Error()
			t.failed[j.chapter.URL] = Failure{Index: j.chapter.Index, Title: j.chapter.Title, URL: j.chapter.URL, Reason: reason, Attempts: j.attempts}
			m.finalizeTaskLocked(t)
		}
	} else if res.saveErr != nil {
		j.attempts++
		if j.attempts < maxAttempts {
			j.notBefore = time.Now().Add(m.retryDelay)
			t.pending = append(t.pending, j)
		} else {
			reason := "保存缓存失败：" + res.saveErr.Error()
			t.failed[j.chapter.URL] = Failure{Index: j.chapter.Index, Title: j.chapter.Title, URL: j.chapter.URL, Reason: reason, Attempts: j.attempts}
			m.finalizeTaskLocked(t)
		}
	} else {
		t.completed++
		delete(t.failed, j.chapter.URL)
		t.authRetry = ""
		m.finalizeTaskLocked(t)
	}
	m.mu.Unlock()
	m.emit(t.url)
	m.wakeUp()
}

func (m *Manager) downloadOne(ctx context.Context, j *job) (fetchResult, error) {
	if m.engine == nil {
		return fetchResult{}, ErrNoEngine
	}
	current, ok, err := m.store.CacheToken(j.book.URL)
	if err != nil {
		return fetchResult{}, err
	}
	if !ok || current != j.token {
		return fetchResult{}, ErrStaleCache
	}
	src, err := m.store.Source(j.token.Origin)
	if err != nil {
		return fetchResult{}, err
	}
	if src == nil {
		return fetchResult{}, &sourceStopError{reason: "找不到对应书源，已停止缓存"}
	}
	if !src.Enabled {
		return fetchResult{}, &sourceStopError{reason: "书源已停用，已停止缓存"}
	}
	if why := src.Unsupported(); why != "" {
		return fetchResult{}, &sourceStopError{reason: why}
	}
	if ok, err := m.store.HasChapter(j.chapter); err != nil {
		return fetchResult{}, err
	} else if !ok {
		return fetchResult{}, errChapterGone
	}
	res := m.fetchShared(ctx, src, j.book, j.chapter, j.nextURL, j.token, false)
	if res.err != nil {
		return res, res.err
	}
	if res.stale {
		if now, ok, err := m.store.CacheToken(j.book.URL); err == nil && ok && now == j.token {
			return res, errChapterGone
		}
		return res, ErrStaleCache
	}
	return res, nil
}

func (m *Manager) prepareOne(ctx context.Context, j *job) (*preparedTOC, error) {
	if m.engine == nil {
		return nil, ErrNoEngine
	}
	current, ok, err := m.store.CacheToken(j.book.URL)
	if err != nil {
		return nil, err
	}
	if !ok || current != j.token {
		return nil, ErrStaleCache
	}
	src, err := m.store.Source(j.token.Origin)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, &sourceStopError{reason: "找不到对应书源，已停止缓存"}
	}
	if !src.Enabled {
		return nil, &sourceStopError{reason: "书源已停用，已停止缓存"}
	}
	if why := src.Unsupported(); why != "" {
		return nil, &sourceStopError{reason: why}
	}
	book := cloneBook(j.book)
	if book.TocURL == "" {
		if err := m.engine.Info(ctx, src, book, false); err != nil {
			return nil, err
		}
	}
	chs, err := m.engine.Toc(ctx, src, book, false)
	if err != nil {
		return nil, err
	}
	if len(chs) == 0 {
		return nil, source.ErrNoChapters
	}
	saved, err := m.store.SavePreparedTOC(j.token, book, chs)
	if err != nil {
		return nil, err
	}
	if !saved {
		return nil, ErrStaleCache
	}
	token, ok, err := m.store.CacheToken(book.URL)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrStaleCache
	}
	return &preparedTOC{book: book, chapters: cloneChapters(chs), token: token}, nil
}

func (m *Manager) finishPrepareLocked(t *bookTask, j *job, prep *preparedTOC, err error) {
	if err != nil {
		j.attempts++
		switch {
		case isStale(err):
			if t.loading == 0 {
				m.stopTaskLocked(t, StatusCancelled, err.Error())
			}
		case sourceStop(err) != "":
			m.stopTaskLocked(t, StatusFailed, sourceStop(err))
		case j.attempts < maxAttempts:
			j.notBefore = time.Now().Add(m.retryDelay)
			t.pending = append(t.pending, j)
		case authFailure(err):
			m.stopTaskLocked(t, StatusFailed, "需要登录、验证或证书有问题，已停止缓存："+err.Error())
		default:
			m.stopTaskLocked(t, StatusFailed, "获取目录失败："+err.Error())
		}
		return
	}
	if prep == nil || prep.book == nil || len(prep.chapters) == 0 {
		m.stopTaskLocked(t, StatusFailed, "获取目录失败：目录为空")
		return
	}
	t.epoch++
	t.token = prep.token
	t.book = prep.book
	t.chapters = prep.chapters
	t.pending = nil
	t.failed = map[string]Failure{}
	t.authRetry = ""
	t.err = ""
	t.status = StatusRunning
	m.appendRangeLocked(t, map[string]bool{}, j.start, j.end)
	m.finalizeTaskLocked(t)
}

func (m *Manager) runPrefetch(ctx context.Context, j *job, r *jobRun) {
	defer m.wg.Done()
	defer func() {
		m.mu.Lock()
		m.releaseSlotLocked(r)
		m.mu.Unlock()
		m.wakeUp()
	}()
	if ctx.Err() != nil || j.ctx.Err() != nil || m.engine == nil {
		return
	}
	token, ok, err := m.store.CacheToken(j.book.URL)
	if err != nil || !ok {
		return
	}
	// Reader prefetch is silent and only fills missing chapters.
	if _, ok, err := m.store.Content(j.chapter); err != nil || ok {
		return
	}
	src, err := m.store.Source(j.book.Origin)
	if err != nil || src == nil || !src.Enabled || src.Unsupported() != "" {
		return
	}
	// The reader's context only drops chapters still waiting. One being fetched
	// goes on, as it is likely the chapter the reader just turned to.
	m.fetchShared(ctx, src, j.book, j.chapter, j.nextURL, token, true)
}

func (m *Manager) fetchShared(ctx context.Context, src *model.BookSource, book *model.Book, ch *model.Chapter, nextURL string, token store.CacheToken, skipCached bool) fetchResult {
	if m == nil || m.engine == nil {
		return fetchResult{err: ErrNoEngine}
	}
	if err := ctx.Err(); err != nil {
		return fetchResult{err: err}
	}
	key := fetchKey{bookURL: book.URL, origin: token.Origin, revision: token.Revision, chapter: ch.URL, nextURL: nextURL}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fetchResult{err: context.Canceled}
	}
	if skipCached && m.cached[key] {
		m.mu.Unlock()
		return fetchResult{}
	}
	c := m.inflight[key]
	if c == nil {
		callCtx, cancel := m.callContext(ctx)
		c = &fetchCall{key: key, done: make(chan struct{}), cancel: cancel, silent: host.IsSilent(ctx)}
		m.inflight[key] = c
		bookCopy, chCopy := cloneBook(book), cloneChapter(ch)
		m.wg.Add(1)
		go m.runFetch(callCtx, c, src, bookCopy, chCopy, nextURL, token)
	}
	c.refs++
	m.mu.Unlock()

	select {
	case <-c.done:
		if c.silent && !host.IsSilent(ctx) && c.result.err != nil && ctx.Err() == nil {
			// The background could not ask the user to pass a check; the reader can.
			return m.fetchShared(ctx, src, book, ch, nextURL, token, skipCached)
		}
		return c.result
	case <-ctx.Done():
		m.mu.Lock()
		if !c.finished {
			c.refs--
			if c.refs == 0 {
				if m.inflight[key] == c {
					delete(m.inflight, key)
				}
				c.cancel()
			}
		}
		m.mu.Unlock()
		return fetchResult{err: ctx.Err()}
	}
}

// callContext makes the context of a fetch that others may join, so it must
// outlive the caller that started it. A fetch for the reader keeps the values
// of its context: they let it ask the user and stop the clock meanwhile.
func (m *Manager) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if host.IsSilent(ctx) {
		return context.WithTimeout(m.ctx, fetchTimeout)
	}
	callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(m.ctx, cancel)
	return callCtx, func() { stop(); cancel() }
}

func (m *Manager) runFetch(ctx context.Context, c *fetchCall, src *model.BookSource, book *model.Book, ch *model.Chapter, nextURL string, token store.CacheToken) {
	defer m.wg.Done()
	body, err := m.engine.Content(ctx, src, book, ch, nextURL)
	res := fetchResult{body: body, err: err}
	if err == nil && strings.TrimSpace(body) != "" {
		saved, saveErr := m.store.SaveCachedContent(token, ch, body)
		res.saved, res.saveErr = saved, saveErr
		res.stale = !saved && saveErr == nil
	}
	m.mu.Lock()
	c.result = res
	c.finished = true
	if m.inflight[c.key] == c {
		delete(m.inflight, c.key)
	}
	if res.saved {
		m.cached[c.key] = true
	}
	m.mu.Unlock()
	close(c.done)
	c.cancel()
	if res.saved {
		m.emit(token.BookURL)
	}
}

// StartRange queues the inclusive zero-based chapter range. A negative end
// means the final chapter. Cached chapters and volume headings are skipped.
// The call itself does no database or network work.
func (m *Manager) StartRange(bookURL string, start, end int) {
	if m == nil || m.store == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	t := m.taskLocked(bookURL)
	t.status = StatusRunning
	t.err = ""
	t.failed = map[string]Failure{}
	t.authRetry = ""
	t.loading++
	epoch := t.epoch
	m.wg.Add(1)
	m.mu.Unlock()
	m.emit(bookURL)
	m.wakeUp()
	go m.loadRange(bookURL, epoch, start, end)
}

func (m *Manager) loadRange(bookURL string, epoch uint64, start, end int) {
	defer m.wg.Done()
	book, err := m.store.Book(bookURL)
	if err == nil && book == nil {
		err = ErrBookRemoved
	}
	var chapters []*model.Chapter
	var token store.CacheToken
	var cached map[string]bool
	if err == nil {
		chapters, err = m.store.Chapters(bookURL)
	}
	if err == nil {
		var ok bool
		token, ok, err = m.store.CacheToken(bookURL)
		if err == nil && !ok {
			err = ErrBookRemoved
		}
	}
	if err == nil && len(chapters) > 0 {
		cached, err = m.store.CachedChapterURLs(bookURL)
	}

	m.mu.Lock()
	t := m.tasks[bookURL]
	if t == nil || m.closed {
		m.mu.Unlock()
		return
	}
	if t.loading > 0 {
		t.loading--
	}
	if t.epoch != epoch {
		m.mu.Unlock()
		return
	}
	if err != nil {
		m.stopTaskLocked(t, StatusFailed, err.Error())
		m.mu.Unlock()
		m.emit(bookURL)
		return
	}
	if book.Origin == model.LocalOrigin || book.Type&model.BookLocal != 0 {
		m.stopTaskLocked(t, StatusFailed, "本地书籍不参与离线下载")
		m.mu.Unlock()
		m.emit(bookURL)
		return
	}
	if t.token.BookURL != "" && t.token != token {
		t.epoch++
		m.cancelRunsLocked(t, true)
		t.pending = nil
		t.failed = map[string]Failure{}
	}
	epoch = t.epoch
	t.token = token
	t.book = cloneBook(book)
	t.chapters = cloneChapters(chapters)
	if len(chapters) == 0 {
		if m.engine == nil {
			m.stopTaskLocked(t, StatusFailed, ErrNoEngine.Error())
			m.mu.Unlock()
			m.emit(bookURL)
			return
		}
		found := false
		for _, j := range t.pending {
			if j.kind == jobPrepare {
				j.start, j.end = start, end
				found = true
			}
		}
		for r := range t.runs {
			if r.job.kind == jobPrepare && r.job.epoch == epoch {
				r.job.start, r.job.end = start, end
				found = true
			}
		}
		if !found {
			t.pending = append(t.pending, &job{
				kind: jobPrepare, task: t, epoch: epoch, book: cloneBook(book), token: token, start: start, end: end,
			})
		}
		m.finalizeTaskLocked(t)
		m.mu.Unlock()
		m.emit(bookURL)
		m.wakeUp()
		return
	}
	m.appendRangeLocked(t, cached, start, end)
	m.finalizeTaskLocked(t)
	m.mu.Unlock()
	m.emit(bookURL)
	m.wakeUp()
}

func (m *Manager) appendRangeLocked(t *bookTask, cached map[string]bool, start, end int) {
	chapters := t.chapters
	if len(chapters) == 0 {
		return
	}
	if start < 0 {
		start = 0
	}
	if end < 0 || end >= len(chapters) {
		end = len(chapters) - 1
	}
	activeURLs := map[string]bool{}
	for r := range t.runs {
		if r.job.kind == jobDownload && r.job.epoch == t.epoch && r.job.chapter != nil {
			activeURLs[r.job.chapter.URL] = true
		}
	}
	pendingURLs := map[string]bool{}
	for _, j := range t.pending {
		if j.kind == jobDownload && j.epoch == t.epoch && j.chapter != nil {
			pendingURLs[j.chapter.URL] = true
		}
	}
	for i := start; i <= end && i >= 0 && i < len(chapters); i++ {
		ch := chapters[i]
		if ch == nil || ch.IsVolume || cached[ch.URL] || activeURLs[ch.URL] || pendingURLs[ch.URL] {
			continue
		}
		nextURL := ""
		if i+1 < len(chapters) {
			nextURL = chapters[i+1].URL
		}
		t.pending = append(t.pending, &job{
			kind: jobDownload, task: t, epoch: t.epoch, book: cloneBook(t.book), chapter: cloneChapter(ch), nextURL: nextURL, token: t.token,
		})
		pendingURLs[ch.URL] = true
	}
}

// Pause stops starting new chapters and cancels active requests. Their queue
// entries remain ready for Resume.
func (m *Manager) Pause(bookURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	t := m.tasks[bookURL]
	if t != nil && t.status == StatusRunning {
		t.status = StatusPaused
		m.cancelRunsLocked(t, true)
	}
	m.mu.Unlock()
	m.emit(bookURL)
}

// Resume continues a paused queue.
func (m *Manager) Resume(bookURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	t := m.tasks[bookURL]
	if t != nil && t.status == StatusPaused {
		t.status = StatusRunning
		m.finalizeTaskLocked(t)
	}
	m.mu.Unlock()
	m.emit(bookURL)
	m.wakeUp()
}

// Cancel clears a book's pending and failed work. Already cached chapters stay.
func (m *Manager) Cancel(bookURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	t := m.tasks[bookURL]
	if t != nil {
		t.epoch++
		t.status = StatusCancelled
		t.err = ""
		t.pending = nil
		t.failed = map[string]Failure{}
		t.authRetry = ""
		m.cancelRunsLocked(t, false)
	}
	m.mu.Unlock()
	m.emit(bookURL)
}

// RetryFailed puts every failed chapter back in the queue.
func (m *Manager) RetryFailed(bookURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	t := m.tasks[bookURL]
	if t != nil && len(t.failed) > 0 {
		for _, f := range t.failed {
			idx := chapterIndex(t.chapters, f.URL)
			if idx < 0 {
				continue
			}
			ch := t.chapters[idx]
			nextURL := ""
			if idx+1 < len(t.chapters) {
				nextURL = t.chapters[idx+1].URL
			}
			t.pending = append(t.pending, &job{
				kind: jobDownload, task: t, epoch: t.epoch, book: cloneBook(t.book), chapter: cloneChapter(ch),
				nextURL: nextURL, token: t.token,
			})
		}
		t.failed = map[string]Failure{}
		t.status = StatusRunning
		t.err = ""
	}
	m.mu.Unlock()
	m.emit(bookURL)
	m.wakeUp()
}

func chapterIndex(chs []*model.Chapter, url string) int {
	for i, ch := range chs {
		if ch != nil && ch.URL == url {
			return i
		}
	}
	return -1
}

// Prefetch queues up to count chapters after current. It shares in-flight
// fetches with downloads and is silent.
func (m *Manager) Prefetch(ctx context.Context, book *model.Book, chapters []*model.Chapter, current, count int) {
	if m == nil || ctx == nil || book == nil || count <= 0 {
		return
	}
	var queued []*job
	for i := current + 1; i < len(chapters) && i <= current+count; i++ {
		ch := chapters[i]
		if ch == nil || ch.IsVolume {
			continue
		}
		nextURL := ""
		if i+1 < len(chapters) {
			nextURL = chapters[i+1].URL
		}
		queued = append(queued, &job{
			kind: jobPrefetch, book: cloneBook(book), chapter: cloneChapter(ch), nextURL: nextURL, ctx: ctx,
		})
	}
	if len(queued) == 0 {
		return
	}
	m.mu.Lock()
	if !m.closed {
		m.prefetch = append(m.prefetch, queued...)
	}
	m.mu.Unlock()
	m.wakeUp()
}

// ReaderContent fetches a chapter for the open reader. If a prefetch or
// download for the same chapter is already running, it waits for that work.
func (m *Manager) ReaderContent(ctx context.Context, src *model.BookSource, book *model.Book, ch *model.Chapter, nextURL string) (ContentResult, error) {
	if m == nil || m.store == nil || m.engine == nil {
		return ContentResult{}, ErrNoEngine
	}
	if src == nil {
		var err error
		src, err = m.store.Source(book.Origin)
		if err != nil {
			return ContentResult{}, err
		}
		if src == nil {
			return ContentResult{}, &sourceStopError{reason: "找不到对应书源"}
		}
	}
	token, ok, err := m.store.CacheToken(book.URL)
	if err != nil {
		return ContentResult{}, err
	}
	if !ok {
		// A book opened from search but not yet on the shelf is readable but
		// has no foreign-key parent for offline storage.
		body, err := m.engine.Content(ctx, src, cloneBook(book), cloneChapter(ch), nextURL)
		return ContentResult{Text: body}, err
	}
	res := m.fetchShared(ctx, src, cloneBook(book), cloneChapter(ch), nextURL, token, false)
	if res.err != nil {
		return ContentResult{}, res.err
	}
	return ContentResult{Text: res.body, SaveErr: res.saveErr}, nil
}

func (m *Manager) taskLocked(bookURL string) *bookTask {
	t := m.tasks[bookURL]
	if t == nil {
		t = &bookTask{url: bookURL, failed: map[string]Failure{}, runs: map[*jobRun]struct{}{}, status: StatusRunning}
		m.tasks[bookURL] = t
		m.taskOrder = append(m.taskOrder, bookURL)
	}
	return t
}

func (m *Manager) cancelRunsLocked(t *bookTask, interrupted bool) {
	for r := range t.runs {
		r.interrupted = r.interrupted || interrupted
		r.cancel()
	}
}

func (m *Manager) stopTaskLocked(t *bookTask, status Status, reason string) {
	t.epoch++
	t.status = status
	t.err = reason
	t.pending = nil
	t.authRetry = ""
	m.cancelRunsLocked(t, false)
}

func (m *Manager) finalizeTaskLocked(t *bookTask) {
	if t.status == StatusPaused || t.status == StatusCancelled {
		return
	}
	if t.loading > 0 || len(t.runs) > 0 || len(t.pending) > 0 {
		if t.status != StatusFailed {
			t.status = StatusRunning
		}
		return
	}
	if len(t.failed) > 0 {
		t.status = StatusFailed
	} else {
		t.status = StatusDone
	}
}

func (m *Manager) stateLocked(t *bookTask) BookState {
	st := BookState{
		BookURL: t.url, Status: t.status, Pending: len(t.pending), Active: len(t.runs),
		Failed: len(t.failed), Completed: t.completed, Error: t.err,
	}
	if len(t.failed) > 0 {
		type item struct {
			idx int
			f   Failure
		}
		items := make([]item, 0, len(t.failed))
		for _, f := range t.failed {
			items = append(items, item{f.Index, f})
		}
		// Stable, shortest error order is enough for the visible summary.
		for i := 1; i < len(items); i++ {
			for j := i; j > 0 && (items[j].idx < items[j-1].idx || items[j].idx == items[j-1].idx && items[j].f.URL < items[j-1].f.URL); j-- {
				items[j], items[j-1] = items[j-1], items[j]
			}
		}
		for _, it := range items {
			st.Errors = append(st.Errors, fmt.Sprintf("第 %d 章：%s", it.idx+1, it.f.Reason))
		}
		if st.Error == "" && len(st.Errors) > 0 {
			st.Error = fmt.Sprintf("%d 章缓存失败：%s", len(st.Errors), st.Errors[0])
		}
	}
	return st
}

// State returns a copy of one book's state. ok is false when no queue has been
// created for it in this run.
func (m *Manager) State(bookURL string) (BookState, bool) {
	if m == nil {
		return BookState{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[bookURL]
	if t == nil {
		return BookState{}, false
	}
	return m.stateLocked(t), true
}

// States returns all queues for this app run.
func (m *Manager) States() map[string]BookState {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]BookState, len(m.tasks))
	for url, t := range m.tasks {
		out[url] = m.stateLocked(t)
	}
	return out
}

func (m *Manager) emit(bookURL string) {
	m.mu.Lock()
	t := m.tasks[bookURL]
	var st BookState
	ok := t != nil
	if ok {
		st = m.stateLocked(t)
	}
	cb := m.onChange
	m.mu.Unlock()
	if ok && cb != nil {
		cb(st)
	}
}

// ClearBook cancels work for a book and removes its cached chapters. The
// bookshelf row, progress, logins, and cookies are untouched.
func (m *Manager) ClearBook(bookURL string) error {
	if m == nil || m.store == nil {
		return nil
	}
	m.mu.Lock()
	if t := m.tasks[bookURL]; t != nil {
		t.epoch++
		t.status = StatusCancelled
		t.err = ""
		t.pending = nil
		t.failed = map[string]Failure{}
		t.authRetry = ""
		m.cancelRunsLocked(t, false)
	}
	for key, c := range m.inflight {
		if key.bookURL == bookURL {
			c.cancel()
		}
	}
	for key := range m.cached {
		if key.bookURL == bookURL {
			delete(m.cached, key)
		}
	}
	m.mu.Unlock()
	err := m.store.ClearContents(bookURL)
	m.emit(bookURL)
	return err
}

// ClearAll cancels all work, clears every cached chapter, and compacts the
// database. It is intentionally suitable for a background goroutine.
func (m *Manager) ClearAll() error {
	if m == nil || m.store == nil {
		return nil
	}
	m.mu.Lock()
	for _, t := range m.tasks {
		t.epoch++
		t.status = StatusCancelled
		t.err = ""
		t.pending = nil
		t.failed = map[string]Failure{}
		t.authRetry = ""
		m.cancelRunsLocked(t, false)
	}
	for _, c := range m.inflight {
		c.cancel()
	}
	m.cached = map[fetchKey]bool{}
	m.mu.Unlock()
	if err := m.store.ClearAllContents(); err != nil {
		return err
	}
	if err := m.store.Compact(); err != nil {
		return &CompactError{Err: err}
	}
	m.mu.Lock()
	urls := slices.Clone(m.taskOrder)
	m.mu.Unlock()
	for _, url := range urls {
		m.emit(url)
	}
	return nil
}

// Close cancels every active request and waits for worker goroutines to stop.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.pendingCancelLocked()
		m.cancel()
		m.mu.Unlock()
		m.wg.Wait()
	})
}

func (m *Manager) pendingCancelLocked() {
	for _, t := range m.tasks {
		t.epoch++
		t.pending = nil
		for r := range t.runs {
			r.cancel()
		}
	}
	m.prefetch = nil
}

func isStale(err error) bool { return errors.Is(err, ErrStaleCache) }

func sourceStop(err error) string {
	var stop *sourceStopError
	if errors.As(err, &stop) {
		return stop.reason
	}
	return ""
}

func authFailure(err error) bool {
	if errors.Is(err, host.ErrPromptSilent) || errors.Is(err, corenet.ErrCertificate) ||
		errors.Is(err, source.ErrNotLoggedIn) || errors.Is(err, source.ErrLoginRejected) ||
		errors.Is(err, source.ErrLoginCheck) {
		return true
	}
	var status *source.StatusError
	if errors.As(err, &status) && authStatus(status.Code) {
		return true
	}
	var httpStatus *script.HTTPStatusError
	if errors.As(err, &httpStatus) && authStatus(httpStatus.Code) {
		return true
	}
	return scriptAuthFailureText(err)
}

func authStatus(code int) bool { return code == 401 || code == 403 || code == 422 }

// scriptAuthFailureText matches only text left when a script throws a plain
// string and loses the Go chain: source messages ("需要登录", "登录失效") and
// host.ErrPromptSilent's text, kept when a script rethrows our prompt error as
// String(e) or e.message.
func scriptAuthFailureText(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "需要登录") || strings.Contains(msg, "登录失效") ||
		strings.Contains(msg, host.ErrPromptSilent.Error())
}

// CompactError means the cache was cleared but compacting the database failed.
type CompactError struct{ Err error }

func (e *CompactError) Error() string {
	return "缓存已清理，但整理数据库失败：" + e.Err.Error()
}
func (e *CompactError) Unwrap() error { return e.Err }

func cloneBook(b *model.Book) *model.Book {
	if b == nil {
		return nil
	}
	cp := &model.Book{
		URL: b.URL, TocURL: b.TocURL, Origin: b.Origin, OriginName: b.OriginName,
		Name: b.Name, Author: b.Author, Kind: b.Kind, CustomTag: b.CustomTag,
		CoverURL: b.CoverURL, CustomCoverURL: b.CustomCoverURL, Intro: b.Intro,
		CustomIntro: b.CustomIntro, Charset: b.Charset, Type: b.Type, Group: b.Group,
		LatestChapterTitle: b.LatestChapterTitle, LatestChapterTime: b.LatestChapterTime,
		LastCheckTime: b.LastCheckTime, LastCheckCount: b.LastCheckCount,
		TotalChapterNum: b.TotalChapterNum, DurChapterTitle: b.DurChapterTitle,
		DurChapterIndex: b.DurChapterIndex, DurChapterPos: b.DurChapterPos,
		DurChapterTime: b.DurChapterTime, WordCount: b.WordCount, CanUpdate: b.CanUpdate,
		Order: b.Order, OriginOrder: b.OriginOrder, ReadConfig: b.ReadConfig,
		SyncTime: b.SyncTime, Extra: b.Extra, InfoHTML: b.InfoHTML, TocHTML: b.TocHTML,
		DownloadURLs: append([]string(nil), b.DownloadURLs...),
	}
	cp.SetVariableJSON(b.VariableJSON())
	return cp
}

func cloneChapter(c *model.Chapter) *model.Chapter {
	if c == nil {
		return nil
	}
	cp := &model.Chapter{
		URL: c.URL, Title: c.Title, IsVolume: c.IsVolume, BaseURL: c.BaseURL,
		BookURL: c.BookURL, Index: c.Index, IsVip: c.IsVip, IsPay: c.IsPay,
		ResourceURL: c.ResourceURL, Tag: c.Tag, WordCount: c.WordCount,
		Start: c.Start, End: c.End, StartFragmentID: c.StartFragmentID,
		EndFragmentID: c.EndFragmentID,
	}
	cp.SetVariableJSON(c.VariableJSON())
	return cp
}

func cloneChapters(src []*model.Chapter) []*model.Chapter {
	out := make([]*model.Chapter, len(src))
	for i, ch := range src {
		out[i] = cloneChapter(ch)
	}
	return out
}
