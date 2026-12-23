package ui

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	myui "github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"legado-mygo/core/download"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

const (
	coverListMaxSide   = 256
	coverDetailMaxSide = 512
	coverMaxBytes      = 8 << 20
	coverMaxPixels     = 8 << 20
	coverMemoryLimit   = 32 << 20
	coverDiskLimit     = 64 << 20
	coverFetchWorkers  = 4
	coverDecodeWorkers = 1
	coverFailureTTL    = time.Minute
	coverTimeout       = 25 * time.Second
)

// coverRef identifies the bytes for one displayed cover. Address is empty for
// an online book without a cover.
type coverRef struct {
	source  string
	address string
	bookURL string
	local   bool
	file    bool // an image file imported for a custom cover
}

type coverKey struct {
	source  string
	address string
}

type coverMemKey struct {
	coverKey
	maxSide int
}

type coverMemItem struct {
	key   coverMemKey
	bm    *myui.Bitmap
	bytes int64
}

type coverFailure struct {
	at  time.Time
	err error
}

type coverRawJob struct {
	key       coverKey
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	refs      int
	finished  bool
	abandoned bool
	raw       []byte
	err       error
}

// coverLoader owns the bounded in-memory bitmap cache, bounded disk cache and
// shared raw downloads. Network and disk work never touches UI signals.
type coverLoader struct {
	app *App

	mu       sync.Mutex
	mem      map[coverMemKey]*list.Element
	memOrder *list.List
	memBytes int64
	memLimit int64
	rawJobs  map[coverKey]*coverRawJob
	failures map[coverKey]coverFailure
	retries  map[coverKey]map[chan struct{}]struct{}

	diskMu     sync.Mutex
	diskLimit  int64
	prunedDirs map[string]bool

	failureTTL  time.Duration
	loadSlots   chan struct{}
	fetchSlots  chan struct{}
	decodeSlots chan struct{}
	now         func() time.Time
}

func newCoverLoader(app *App) *coverLoader {
	return &coverLoader{
		app:         app,
		mem:         map[coverMemKey]*list.Element{},
		memOrder:    list.New(),
		memLimit:    coverMemoryLimit,
		rawJobs:     map[coverKey]*coverRawJob{},
		failures:    map[coverKey]coverFailure{},
		retries:     map[coverKey]map[chan struct{}]struct{}{},
		diskLimit:   coverDiskLimit,
		prunedDirs:  map[string]bool{},
		failureTTL:  coverFailureTTL,
		loadSlots:   make(chan struct{}, coverFetchWorkers),
		fetchSlots:  make(chan struct{}, coverFetchWorkers),
		decodeSlots: make(chan struct{}, coverDecodeWorkers),
		now:         time.Now,
	}
}

// plainCover is the custom cover of a book whose reader chose the drawn cover
// over the source's picture; Android writes the same.
const plainCover = "use_default_cover"

func coverRefForBook(b *model.Book) coverRef {
	if b == nil || strings.TrimSpace(b.CustomCoverURL) == plainCover {
		return coverRef{}
	}
	// A backup from Android may name a picture file on the other phone, which
	// is no address here and must not hide a cover that can be shown.
	address := strings.TrimSpace(b.CustomCoverURL)
	if !remoteCover(address) {
		if localCoverFile(address) {
			return coverRef{source: "cover-file", address: address, bookURL: b.URL, file: true}
		}
		address = strings.TrimSpace(b.CoverURL)
	}
	if local.IsLocal(b) && !remoteCover(address) {
		return coverRef{source: model.LocalOrigin, address: b.URL, bookURL: b.URL, local: true}
	}
	return coverRef{source: b.Origin, address: address, bookURL: b.URL}
}

// localCoverFile tells a picture file on this device from a path saved on
// another phone (a backup's customCoverUrl that does not exist here).
func localCoverFile(address string) bool {
	if address == "" || !filepath.IsAbs(address) {
		return false
	}
	info, err := os.Stat(address)
	return err == nil && info.Mode().IsRegular()
}

func readLocalCoverFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, coverMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if err := validateCoverData(data); err != nil {
		return nil, err
	}
	return data, nil
}

// remoteCover tells an http or data: address from a file path or nothing.
func remoteCover(address string) bool {
	low := strings.ToLower(address)
	for _, scheme := range []string{"http://", "https://", "data:"} {
		if strings.HasPrefix(low, scheme) {
			return true
		}
	}
	return false
}

func (r coverRef) key() coverKey { return coverKey{source: r.source, address: r.address} }

func (r coverRef) loadable() bool { return r.local || strings.TrimSpace(r.address) != "" }

func (c *coverLoader) memKey(ref coverRef, maxSide int) coverMemKey {
	if maxSide <= 0 {
		maxSide = coverListMaxSide
	}
	return coverMemKey{coverKey: ref.key(), maxSide: maxSide}
}

func (c *coverLoader) cached(ref coverRef, maxSide int) (*myui.Bitmap, bool) {
	if c == nil {
		return nil, false
	}
	return c.memGet(c.memKey(ref, maxSide))
}

func (c *coverLoader) memGet(key coverMemKey) (*myui.Bitmap, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.mem[key]
	if el == nil {
		return nil, false
	}
	c.memOrder.MoveToFront(el)
	return el.Value.(*coverMemItem).bm, true
}

func (c *coverLoader) memPut(item *coverMemItem) {
	if item == nil || item.bm == nil || item.bytes <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if item.bytes > c.memLimit {
		return
	}
	if old := c.mem[item.key]; old != nil {
		c.removeMemLocked(old)
	}
	for c.memBytes+item.bytes > c.memLimit {
		back := c.memOrder.Back()
		if back == nil {
			break
		}
		c.removeMemLocked(back)
	}
	c.mem[item.key] = c.memOrder.PushFront(item)
	c.memBytes += item.bytes
}

func (c *coverLoader) removeMemLocked(el *list.Element) {
	item := el.Value.(*coverMemItem)
	delete(c.mem, item.key)
	c.memBytes -= item.bytes
	c.memOrder.Remove(el)
}

// watch starts loading a cover for a mounted view. The returned func cancels
// queued and in-flight work when that view is unmounted or replaced.
func (c *coverLoader) watch(parent context.Context, ref coverRef, maxSide int, deliver func(*myui.Bitmap)) func() {
	if c == nil || !ref.loadable() || deliver == nil {
		return func() {}
	}
	key := c.memKey(ref, maxSide)
	if bm, ok := c.memGet(key); ok {
		deliver(bm)
		return func() {}
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	wake := make(chan struct{}, 1)
	c.addRetry(key.coverKey, wake)
	go func() {
		defer c.removeRetry(key.coverKey, wake)
		for {
			if ctx.Err() != nil {
				return
			}
			drainCoverWake(wake)
			bm, err := c.load(ctx, ref, maxSide)
			if err == nil {
				if ctx.Err() != nil {
					return
				}
				c.app.post(func() {
					if ctx.Err() == nil {
						deliver(bm)
					}
				})
				return
			}
			if ctx.Err() != nil {
				return
			}
			// A failed cover is asked for again only on a refresh, or when it
			// is shown anew: not over and over while it is on the screen.
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
		}
	}()
	stop := func() {
		cancel()
		c.removeRetry(key.coverKey, wake)
	}
	return stop
}

func drainCoverWake(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func (c *coverLoader) addRetry(key coverKey, ch chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	set := c.retries[key]
	if set == nil {
		set = map[chan struct{}]struct{}{}
		c.retries[key] = set
	}
	set[ch] = struct{}{}
}

func (c *coverLoader) removeRetry(key coverKey, ch chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if set := c.retries[key]; set != nil {
		delete(set, ch)
		if len(set) == 0 {
			delete(c.retries, key)
		}
	}
}

func (c *coverLoader) retryKey(key coverKey) {
	c.mu.Lock()
	delete(c.failures, key)
	var waiting []chan struct{}
	for ch := range c.retries[key] {
		waiting = append(waiting, ch)
	}
	c.mu.Unlock()
	for _, ch := range waiting {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// retryBook lets an explicit detail refresh try a failed cover again now.
func (c *coverLoader) retryBook(b *model.Book) {
	if c == nil || b == nil {
		return
	}
	ref := coverRefForBook(b)
	if ref.loadable() {
		c.retryKey(ref.key())
	}
}

// retryAll forgets recent failures; refresh and new searches call it.
func (c *coverLoader) retryAll() {
	if c == nil {
		return
	}
	c.mu.Lock()
	all := make(map[coverKey]struct{}, len(c.failures)+len(c.retries))
	for key := range c.failures {
		all[key] = struct{}{}
	}
	for key := range c.retries {
		all[key] = struct{}{}
	}
	c.failures = map[coverKey]coverFailure{}
	var waiting []chan struct{}
	for key := range all {
		for ch := range c.retries[key] {
			waiting = append(waiting, ch)
		}
	}
	c.mu.Unlock()
	for _, ch := range waiting {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (c *coverLoader) failure(key coverKey) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	failure, ok := c.failures[key]
	if !ok {
		return nil
	}
	ttl := c.failureTTL
	if ttl <= 0 {
		ttl = coverFailureTTL
	}
	if c.now().Sub(failure.at) >= ttl {
		delete(c.failures, key)
		return nil
	}
	if failure.err != nil {
		return failure.err
	}
	return errors.New(locales.CoverLoadFailed())
}

func (c *coverLoader) markFailure(key coverKey, err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	c.failures[key] = coverFailure{at: c.now(), err: err}
	c.mu.Unlock()
}

func (c *coverLoader) load(ctx context.Context, ref coverRef, maxSide int) (*myui.Bitmap, error) {
	key := c.memKey(ref, maxSide)
	if bm, ok := c.memGet(key); ok {
		return bm, nil
	}
	// Bound the raw bytes waiting for decoding as well as network requests.
	// Keeping the slot through decode prevents a burst of finished downloads
	// from retaining many pictures in memory at once.
	select {
	case c.loadSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.loadSlots }()
	if bm, ok := c.memGet(key); ok {
		return bm, nil
	}
	raw, err := c.getRaw(ctx, ref)
	if err != nil {
		return nil, err
	}
	if bm, ok := c.memGet(key); ok {
		return bm, nil
	}
	select {
	case c.decodeSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.decodeSlots }()
	if bm, ok := c.memGet(key); ok {
		return bm, nil
	}
	bm, err := decodeCoverBitmap(raw, maxSide)
	if err != nil {
		c.removeDisk(key.coverKey)
		c.markFailure(key.coverKey, err)
		return nil, err
	}
	w, h := bm.Size()
	// Count the base bitmap and the smaller levels MyGo makes for a scaled
	// view, so the cache limit bounds what the bitmaps can keep alive.
	c.memPut(&coverMemItem{key: key, bm: bm, bytes: int64(w) * int64(h) * 6})
	return bm, nil
}

func (c *coverLoader) getRaw(ctx context.Context, ref coverRef) ([]byte, error) {
	key := ref.key()
	if err := c.failure(key); err != nil {
		return nil, err
	}
	c.mu.Lock()
	job := c.rawJobs[key]
	if job == nil {
		jobCtx, cancel := context.WithTimeout(context.Background(), coverTimeout)
		job = &coverRawJob{key: key, ctx: jobCtx, cancel: cancel, done: make(chan struct{})}
		c.rawJobs[key] = job
		go c.runRaw(job, ref)
	}
	job.refs++
	c.mu.Unlock()

	select {
	case <-job.done:
		c.releaseRaw(job)
		if job.err != nil {
			return nil, job.err
		}
		return job.raw, nil
	case <-ctx.Done():
		c.releaseRaw(job)
		return nil, ctx.Err()
	}
}

func (c *coverLoader) releaseRaw(job *coverRawJob) {
	c.mu.Lock()
	defer c.mu.Unlock()
	job.refs--
	if job.refs > 0 {
		return
	}
	if c.rawJobs[job.key] == job {
		delete(c.rawJobs, job.key)
	}
	if !job.finished {
		job.abandoned = true
		job.cancel()
	}
}

func (c *coverLoader) runRaw(job *coverRawJob, ref coverRef) {
	raw, err := c.readRaw(job.ctx, ref)
	c.mu.Lock()
	job.raw, job.err, job.finished = raw, err, true
	abandoned := job.abandoned
	if err != nil && !abandoned && !errors.Is(err, context.Canceled) {
		c.failures[job.key] = coverFailure{at: c.now(), err: err}
	}
	c.mu.Unlock()
	job.cancel()
	close(job.done)
}

func (c *coverLoader) readRaw(ctx context.Context, ref coverRef) ([]byte, error) {
	if ref.local {
		data, err := local.Cover(ref.address, coverMaxBytes)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errors.New(locales.CoverLocalNoCover())
		}
		if err := validateCoverData(data); err != nil {
			return nil, err
		}
		return data, nil
	}
	if ref.file {
		return readLocalCoverFile(ref.address)
	}
	eng := c.app.cfg.Engine
	if eng == nil {
		return nil, errors.New(locales.CoverNetworkUnavailable())
	}
	var src *model.BookSource
	if c.app.cfg.Store != nil && strings.TrimSpace(ref.source) != "" {
		src, _ = c.app.cfg.Store.Source(ref.source)
	}
	// Decoded bytes depend on coverDecodeJs too, so the disk entry is keyed by it.
	dk := ref.key()
	if src != nil && strings.TrimSpace(src.CoverDecodeJS) != "" {
		sum := sha256.Sum256([]byte(src.CoverDecodeJS))
		dk.address += "\x00js:" + hex.EncodeToString(sum[:8])
	}
	if data, ok := c.readDisk(dk); ok {
		if validateCoverData(data) == nil {
			return data, nil
		}
		c.removeDisk(dk)
	}
	bookForCover := &model.Book{URL: ref.bookURL, Origin: ref.source, CoverURL: ref.address}
	select {
	case c.fetchSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, err := eng.FetchCover(ctx, src, bookForCover, ref.address, coverMaxBytes)
	<-c.fetchSlots
	if err != nil {
		return nil, err
	}
	if len(data) > coverMaxBytes {
		return nil, errors.New(locales.CoverBytesLimit(strconv.Itoa(coverMaxBytes >> 20)))
	}
	if eng != nil {
		data, err = eng.DecodeImage(ctx, src, bookForCover, true, ref.address, data)
		if err != nil {
			return nil, err
		}
	}
	if err := validateCoverData(data); err != nil {
		return nil, err
	}
	c.writeDisk(ctx, dk, data)
	return data, nil
}

func decodeCoverBitmap(data []byte, maxSide int) (bm *myui.Bitmap, err error) {
	defer func() {
		if r := recover(); r != nil {
			bm, err = nil, fmt.Errorf("%s%v", locales.CoverDecodeFailedPrefix(), r)
		}
	}()
	if err := validateCoverData(data); err != nil {
		return nil, err
	}
	if maxSide <= 0 {
		maxSide = coverListMaxSide
	}
	bm, err = myui.DecodeBitmapScaled(data, maxSide)
	if err != nil {
		return nil, fmt.Errorf("%s%w", locales.CoverDecodeFailedPrefix(), err)
	}
	return bm, nil
}

func validateCoverData(data []byte) (err error) {
	if len(data) == 0 {
		return errors.New(locales.CoverContentEmpty())
	}
	if len(data) > coverMaxBytes {
		return errors.New(locales.CoverBytesLimit(strconv.Itoa(coverMaxBytes >> 20)))
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s%v", locales.CoverInvalidFormatPrefix(), r)
		}
	}()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s%w", locales.CoverNotRecognizedPrefix(), err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > coverMaxPixels {
		return errors.New(locales.CoverSizeTooLarge(cfg.Width, cfg.Height))
	}
	return nil
}

func (c *coverLoader) cacheRoot() string {
	if c == nil || c.app == nil || c.app.cfg.Engine == nil {
		return ""
	}
	return strings.TrimSpace(c.app.cfg.Engine.CacheDir)
}

func (c *coverLoader) coverDir() string {
	root := c.cacheRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(root, "covers")
}

func (c *coverLoader) diskPath(key coverKey) string {
	dir := c.coverDir()
	if dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("cover-v1\x00" + key.source + "\x00" + key.address))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".img")
}

func (c *coverLoader) readDisk(key coverKey) ([]byte, bool) {
	path := c.diskPath(key)
	if path == "" {
		return nil, false
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	dir := filepath.Dir(path)
	c.pruneDiskLocked(dir, false)
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > coverMaxBytes {
		_ = os.Remove(path)
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, coverMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > coverMaxBytes {
		_ = os.Remove(path)
		return nil, false
	}
	now := c.now()
	_ = os.Chtimes(path, now, now)
	return data, true
}

func (c *coverLoader) writeDisk(ctx context.Context, key coverKey, data []byte) {
	path := c.diskPath(key)
	if path == "" || len(data) == 0 || len(data) > coverMaxBytes {
		return
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".cover-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err = tmp.Close(); err != nil {
		return
	}
	if err = os.Rename(tmpName, path); err != nil {
		return
	}
	ok = true
	c.pruneDiskLocked(dir, true)
}

func (c *coverLoader) removeDisk(key coverKey) {
	path := c.diskPath(key)
	if path == "" {
		return
	}
	c.diskMu.Lock()
	_ = os.Remove(path)
	c.diskMu.Unlock()
}

// pruneDiskLocked keeps the cache directory under diskLimit, dropping the
// files shown longest ago. When force is false it does nothing after the first
// scan of a directory.
func (c *coverLoader) pruneDiskLocked(dir string, force bool) {
	if !force && c.prunedDirs[dir] {
		return
	}
	c.prunedDirs[dir] = true
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type diskItem struct {
		path string
		size int64
		mod  time.Time
	}
	var items []diskItem
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".img") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		items = append(items, diskItem{path: filepath.Join(dir, entry.Name()), size: info.Size(), mod: info.ModTime()})
		total += info.Size()
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].mod.Equal(items[j].mod) {
			return items[i].path < items[j].path
		}
		return items[i].mod.Before(items[j].mod)
	})
	for _, item := range items {
		if total <= c.diskLimit {
			break
		}
		if os.Remove(item.path) == nil {
			total -= item.size
		}
	}
}

// diskSize is what the cover cache occupies, kept out of the offline chapter
// cache total shown on the cache screen.
func (c *coverLoader) diskSize() (int64, error) {
	if c == nil {
		return 0, nil
	}
	return download.DirSize(c.coverDir())
}

// Clear drops memory, disk and recent failures, and abandons downloads in
// progress. The next mounted cover asks again.
func (c *coverLoader) Clear() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	for key, job := range c.rawJobs {
		job.abandoned = true
		job.cancel()
		delete(c.rawJobs, key)
	}
	c.mem = map[coverMemKey]*list.Element{}
	c.memOrder.Init()
	c.memBytes = 0
	c.failures = map[coverKey]coverFailure{}
	c.mu.Unlock()
	// What is on the screen loads again once the files are gone.
	defer c.retryAll()
	dir := c.coverDir()
	if dir == "" {
		return nil
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	delete(c.prunedDirs, dir)
	return os.RemoveAll(dir)
}
