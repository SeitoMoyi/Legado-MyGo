package ui

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"sync"

	myui "github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/locales"
)

const (
	readerImageMaxSide   = 1600
	readerImageMaxPixels = 64 << 20
	readerImageMemoryCap = 32 << 20
)

type readerImageState int

const (
	readerImageLoading readerImageState = iota
	readerImageReady
	readerImageFailed
)

type readerImageKey struct {
	bookURL string
	src     string
}

type readerImageDim struct {
	w, h int
}

type readerImageMemItem struct {
	key   readerImageKey
	bm    *myui.Bitmap
	bytes int64
}

// readerImageCache decodes EPUB illustrations off the UI goroutine and keeps
// a bounded LRU of decoded bitmaps plus natural image dimensions for layout.
type readerImageCache struct {
	app     *App
	ver     *myui.Signal[int]
	dimsVer *myui.Signal[int]

	mu       sync.Mutex
	gen      uint64
	mem      map[readerImageKey]*list.Element
	order    *list.List
	memBytes int64
	memLimit int64
	dims     map[readerImageKey]readerImageDim
	failed   map[readerImageKey]string
	inflight map[readerImageKey]context.CancelFunc
	styles   map[string]string

	fallbackStore *source.ImageStore
}

func newReaderImageCache(app *App) *readerImageCache {
	return &readerImageCache{
		app:      app,
		ver:      myui.NewSignal(0),
		dimsVer:  myui.NewSignal(0),
		mem:      map[readerImageKey]*list.Element{},
		order:    list.New(),
		memLimit: readerImageMemoryCap,
		dims:     map[readerImageKey]readerImageDim{},
		failed:   map[readerImageKey]string{},
		inflight: map[readerImageKey]context.CancelFunc{},
		styles:   map[string]string{},
	}
}

// Reset cancels pending decodes and clears cached images. Call on the UI goroutine.
func (c *readerImageCache) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	for _, cancel := range c.inflight {
		cancel()
	}
	c.inflight = map[readerImageKey]context.CancelFunc{}
	c.mem = map[readerImageKey]*list.Element{}
	c.order = list.New()
	c.memBytes = 0
	c.dims = map[readerImageKey]readerImageDim{}
	c.failed = map[readerImageKey]string{}
	c.styles = map[string]string{}
	c.mu.Unlock()
	c.ver.Update(func(v int) int { return v + 1 })
	c.dimsVer.Update(func(v int) int { return v + 1 })
}

// ImageSize returns cached natural pixel dimensions, starting a background
// decode when they are not known yet.
func (c *readerImageCache) ImageSize(bookURL, src string) (w, h int, ok bool) {
	if c == nil || bookURL == "" || src == "" {
		return 0, 0, false
	}
	key := readerImageKey{bookURL: bookURL, src: src}
	c.mu.Lock()
	if dim, found := c.dims[key]; found {
		c.mu.Unlock()
		return dim.w, dim.h, true
	}
	_, failed := c.failed[key]
	c.mu.Unlock()
	if failed {
		return 0, 0, false
	}
	c.request(bookURL, src)
	return 0, 0, false
}

func (c *readerImageCache) cachedDims(bookURL, src string) (int, int, bool) {
	if c == nil {
		return 0, 0, false
	}
	key := readerImageKey{bookURL: bookURL, src: src}
	c.mu.Lock()
	dim, ok := c.dims[key]
	c.mu.Unlock()
	if !ok {
		return 0, 0, false
	}
	return dim.w, dim.h, true
}

func (c *readerImageCache) request(bookURL, src string) {
	if c == nil || bookURL == "" || src == "" {
		return
	}
	key := readerImageKey{bookURL: bookURL, src: src}
	c.mu.Lock()
	if _, ok := c.mem[key]; ok {
		c.mu.Unlock()
		return
	}
	if _, ok := c.failed[key]; ok {
		c.mu.Unlock()
		return
	}
	if _, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	gen := c.gen
	c.inflight[key] = cancel
	_, inEPUB := local.ParseEPUBImageSrc(src)
	_, inMOBI := local.ParseMOBIImageSrc(src)
	c.mu.Unlock()
	if inEPUB || inMOBI {
		go c.load(ctx, gen, key)
	} else {
		var book *model.Book
		if rs := c.app.reader; rs != nil {
			if b := rs.book.Peek(); b != nil && b.URL == bookURL {
				book = b.Clone() // a book read from its details is not in the store
			}
		}
		go c.loadOnline(ctx, gen, key, book)
	}
}

func (c *readerImageCache) retry(bookURL, src string) {
	if c == nil || bookURL == "" || src == "" {
		return
	}
	key := readerImageKey{bookURL: bookURL, src: src}
	c.mu.Lock()
	if _, loading := c.inflight[key]; loading {
		c.mu.Unlock()
		return
	}
	delete(c.failed, key)
	c.mu.Unlock()
	c.ver.Update(func(v int) int { return v + 1 })
	c.request(bookURL, src)
}

func (c *readerImageCache) failedMessage(bookURL, src string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	msg, ok := c.failed[readerImageKey{bookURL: bookURL, src: src}]
	return msg, ok
}

// imageStore shares the offline downloader's picture store so online reading
// and chapter caching hit the same disk cache and rate-limited fetcher.
func (c *readerImageCache) imageStore() *source.ImageStore {
	if c.app.download != nil {
		return c.app.download.ImageStore()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fallbackStore == nil {
		c.fallbackStore = source.NewImageStore(c.app.cfg.Engine, c.app.cfg.Engine.DecodeImage)
	}
	return c.fallbackStore
}

// imageStyle returns the book's effective imageStyle without querying SQLite
// on the UI goroutine. Source rules fill it once their background load lands.
func (c *readerImageCache) imageStyle(book *model.Book) string {
	if book == nil {
		return ""
	}
	if book.ReadConfig != nil && strings.TrimSpace(book.ReadConfig.ImageStyle) != "" {
		return book.ReadConfig.ImageStyle
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.styles[book.URL]
}

func (c *readerImageCache) loadOnline(ctx context.Context, gen uint64, key readerImageKey, book *model.Book) {
	if c.app.cfg.Store == nil {
		c.finish(ctx, gen, key, 0, 0, nil, errors.New(locales.ReaderInvalidImageURL()), false)
		return
	}
	var err error
	if book == nil {
		book, err = c.app.cfg.Store.Book(key.bookURL)
	}
	if err != nil || book == nil || local.IsLocal(book) || book.Type&model.BookImage != 0 {
		if err == nil {
			err = errors.New(locales.ReaderInvalidImageURL())
		}
		c.finish(ctx, gen, key, 0, 0, nil, err, false)
		return
	}
	src, _ := c.app.cfg.Store.Source(book.Origin)
	if src != nil && src.Content != nil {
		c.mu.Lock()
		old := c.styles[key.bookURL]
		style := src.ContentRule().ImageStyle
		if style != "" && old != style {
			c.styles[key.bookURL] = style
		}
		styleChanged := style != "" && old != style
		c.mu.Unlock()
		if styleChanged {
			c.app.post(func() {
				c.mu.Lock()
				same := c.gen == gen
				c.mu.Unlock()
				if same {
					c.dimsVer.Update(func(v int) int { return v + 1 })
				}
			})
		}
	}
	data, err := c.imageStore().Get(ctx, src, book, key.src)
	if err != nil {
		c.finish(ctx, gen, key, 0, 0, nil, err, false)
		return
	}
	w, h, bm, err := decodeReaderImageBytes(data)
	c.finish(ctx, gen, key, w, h, bm, err, true)
}

func (c *readerImageCache) load(ctx context.Context, gen uint64, key readerImageKey) {
	w, h, bm, err := decodeReaderLocalImage(key.bookURL, key.src)
	c.finish(ctx, gen, key, w, h, bm, err, false)
}

func (c *readerImageCache) finish(ctx context.Context, gen uint64, key readerImageKey, w, h int, bm *myui.Bitmap, err error, bumpDims bool) {
	c.mu.Lock()
	if c.gen != gen || ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	delete(c.inflight, key)
	dimsChanged := false
	if w > 0 && h > 0 {
		if old, exists := c.dims[key]; !exists || old.w != w || old.h != h {
			c.dims[key] = readerImageDim{w: w, h: h}
			dimsChanged = true
		}
	}
	if err != nil {
		c.failed[key] = formatError(err)
	} else if bm != nil {
		if !c.memPutLocked(key, bm) {
			c.failed[key] = locales.ReaderImageTooLargeMemory()
		}
	} else {
		c.failed[key] = locales.ReaderImageDecodeFailed()
	}
	c.mu.Unlock()

	c.app.post(func() {
		c.mu.Lock()
		same := c.gen == gen
		c.mu.Unlock()
		if !same {
			return
		}
		if dimsChanged || bumpDims {
			c.dimsVer.Update(func(v int) int { return v + 1 })
		}
		c.ver.Update(func(v int) int { return v + 1 })
	})
}

func (c *readerImageCache) memPutLocked(key readerImageKey, bm *myui.Bitmap) bool {
	if bm == nil {
		return false
	}
	w, h := bm.Size()
	bytes := int64(w) * int64(h) * 6
	if bytes <= 0 || bytes > c.memLimit {
		return false
	}
	if old := c.mem[key]; old != nil {
		c.removeMemLocked(old)
	}
	for c.memBytes+bytes > c.memLimit {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.removeMemLocked(back)
	}
	item := &readerImageMemItem{key: key, bm: bm, bytes: bytes}
	c.mem[key] = c.order.PushFront(item)
	c.memBytes += bytes
	return true
}

func (c *readerImageCache) removeMemLocked(el *list.Element) {
	item := el.Value.(*readerImageMemItem)
	delete(c.mem, item.key)
	c.memBytes -= item.bytes
	c.order.Remove(el)
}

func (c *readerImageCache) lookup(bookURL, src string) (*myui.Bitmap, readerImageState, string) {
	if c == nil || bookURL == "" || src == "" {
		return nil, readerImageFailed, locales.ReaderInvalidImage()
	}
	c.request(bookURL, src)
	key := readerImageKey{bookURL: bookURL, src: src}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.mem[key]; el != nil {
		c.order.MoveToFront(el)
		return el.Value.(*readerImageMemItem).bm, readerImageReady, ""
	}
	if msg, ok := c.failed[key]; ok {
		return nil, readerImageFailed, msg
	}
	return nil, readerImageLoading, ""
}

func decodeReaderLocalImage(bookURL, src string) (w, h int, bm *myui.Bitmap, err error) {
	var data []byte
	if zipPath, ok := local.ParseEPUBImageSrc(src); ok {
		data, err = local.ReadEPUBImage(&model.Book{URL: bookURL}, zipPath)
	} else if relIdx, ok := local.ParseMOBIImageSrc(src); ok {
		data, err = local.ReadMOBIImage(&model.Book{URL: bookURL}, relIdx)
	} else {
		return 0, 0, nil, errors.New(locales.ReaderInvalidImageURL())
	}
	if err != nil {
		return 0, 0, nil, err
	}
	return decodeReaderImageBytes(data)
}

func decodeReaderImageBytes(data []byte) (w, h int, bm *myui.Bitmap, err error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, nil, fmt.Errorf("%s%w", locales.ReaderImageParseFailedPrefix(), err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, nil, errors.New(locales.ReaderInvalidImageSize())
	}
	if int64(cfg.Width)*int64(cfg.Height) > readerImageMaxPixels {
		return 0, 0, nil, errors.New(locales.ReaderImageSizeTooLarge())
	}
	w, h = cfg.Width, cfg.Height
	bm, err = decodeReaderBitmap(data)
	if err != nil {
		return w, h, nil, err
	}
	return w, h, bm, nil
}

func decodeReaderBitmap(data []byte) (bm *myui.Bitmap, err error) {
	defer func() {
		if r := recover(); r != nil {
			bm = nil
			err = errors.New(locales.ReaderImageDecodeFailed())
		}
	}()
	return myui.DecodeBitmapScaled(data, readerImageMaxSide)
}

func fallbackImageLabel(alt string) string {
	if alt != "" {
		return locales.ReaderImageAltLabel(alt)
	}
	return locales.ReaderImageLabel()
}
