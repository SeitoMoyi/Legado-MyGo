package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

const (
	bookImageMaxBytes    = 20 << 20
	bookImageMaxPixels   = 64 << 20
	bookImageParallel    = 4
	bookImageTimeout     = 2 * time.Minute
	bookImageCacheFolder = "book_images"
)

// ImageDecodeFunc runs a source's imageDecode rule (or custom decryptor) on
// downloaded image bytes. isCover is false for chapter illustrations.
type ImageDecodeFunc func(ctx context.Context, src *model.BookSource, book *model.Book, isCover bool, imageURL string, data []byte) ([]byte, error)

type imageCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	refs    int
	bookURL string
	data    []byte
	err     error
}

// ImageStore downloads chapter images through their book source (headers,
// cookies, options and rate limit, silently), runs optional decoding, and
// keeps validated bytes on disk so cached books can show them offline.
type ImageStore struct {
	eng *Engine
	sem chan struct{}

	mu       sync.Mutex
	root     string
	decode   ImageDecodeFunc
	inflight map[string]*imageCall
}

func NewImageStore(eng *Engine, decode ImageDecodeFunc) *ImageStore {
	root := ""
	if eng != nil && strings.TrimSpace(eng.CacheDir) != "" {
		root = filepath.Join(eng.CacheDir, bookImageCacheFolder)
	}
	return &ImageStore{
		eng:      eng,
		root:     root,
		sem:      make(chan struct{}, bookImageParallel),
		decode:   decode,
		inflight: map[string]*imageCall{},
	}
}

// SetDecode replaces the decoder hook (used by tests and after merging rules).
func (s *ImageStore) SetDecode(fn ImageDecodeFunc) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.decode = fn
	s.mu.Unlock()
}

func (s *ImageStore) CacheRoot() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cacheRootLocked()
}

func (s *ImageStore) cacheRootLocked() string {
	if s.root != "" {
		return s.root
	}
	if s.eng != nil && strings.TrimSpace(s.eng.CacheDir) != "" {
		return filepath.Join(s.eng.CacheDir, bookImageCacheFolder)
	}
	return ""
}

func (s *ImageStore) BookDir(bookURL string) string {
	root := s.CacheRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(root, hashName(bookURL, 16))
}

func (s *ImageStore) pathFor(bookURL, imageURL string) string {
	dir := s.BookDir(bookURL)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, hashName(imageURL, 64)+".img")
}

// Path returns the disk cache file of one image ("" when disk cache is off).
func (s *ImageStore) Path(bookURL, imageURL string) string {
	if s == nil {
		return ""
	}
	return s.pathFor(bookURL, imageURL)
}

// Exists reports whether a non-empty cached file is on disk.
func (s *ImageStore) Exists(bookURL, imageURL string) bool {
	p := s.Path(bookURL, imageURL)
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

func hashName(s string, hexLen int) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:hexLen]
}

func validBookImage(data []byte) bool {
	if len(data) == 0 || len(data) > bookImageMaxBytes {
		return false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return false
	}
	return int64(cfg.Width)*int64(cfg.Height) <= bookImageMaxPixels
}

func (s *ImageStore) releaseCall(key string, call *imageCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	call.refs--
	if call.refs <= 0 && s.inflight[key] == call {
		call.cancel()
	}
}

func (s *ImageStore) finishCall(key string, call *imageCall, data []byte, err error) {
	s.mu.Lock()
	if s.inflight[key] == call {
		delete(s.inflight, key)
	}
	call.data, call.err = data, err
	close(call.done)
	s.mu.Unlock()
	call.cancel()
}

// Get returns validated (and decoded, when a decoder is set) image bytes,
// reading from disk cache first and downloading missing images once.
func (s *ImageStore) Get(ctx context.Context, src *model.BookSource, book *model.Book, imageURL string) ([]byte, error) {
	if s == nil || s.eng == nil || s.eng.Net == nil {
		return nil, errors.New("网络不可用")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if src != nil && src.Unsupported() != "" {
		return nil, fmt.Errorf("%w：%s", ErrUnsupported, src.Unsupported())
	}
	if book != nil && book.Type&model.BookImage != 0 {
		return nil, fmt.Errorf("%w：漫画书", ErrUnsupported)
	}
	bookURL := ""
	if book != nil {
		bookURL = book.URL
	}
	imageURL = strings.TrimSpace(imageURL)
	if imageURL == "" {
		return nil, errors.New("没有图片地址")
	}
	if link, _ := text.SplitOption(imageURL); !isDataURL(imageURL) {
		base := bookURL
		if !text.IsAbsURL(base) && src != nil {
			base = src.URL
		}
		addr := text.AbsURL(base, link)
		u, err := url.Parse(addr)
		if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
			return nil, fmt.Errorf("不支持的图片地址：%s", imageURL)
		}
	}

	key := bookURL + "\x00" + imageURL
	path := s.pathFor(bookURL, imageURL)
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if validBookImage(data) {
				return data, nil
			}
			_ = os.Remove(path)
		}
	}

	s.mu.Lock()
	if call, ok := s.inflight[key]; ok {
		call.refs++
		s.mu.Unlock()
		select {
		case <-call.done:
			return call.data, call.err
		case <-ctx.Done():
			s.releaseCall(key, call)
			return nil, ctx.Err()
		}
	}
	// The load is shared: it goes on while anyone still waits for it, also when
	// the first caller, such as a closed reader, gives up.
	fetchCtx, cancel := host.WithTimeout(host.WithSilent(context.WithoutCancel(ctx)), bookImageTimeout)
	call := &imageCall{done: make(chan struct{}), cancel: cancel, refs: 1, bookURL: bookURL}
	s.inflight[key] = call
	s.mu.Unlock()
	go func() {
		data, err := s.load(fetchCtx, src, book, imageURL, path)
		s.finishCall(key, call, data, err)
	}()
	select {
	case <-call.done:
		return call.data, call.err
	case <-ctx.Done():
		s.releaseCall(key, call)
		return nil, ctx.Err()
	}
}

func (s *ImageStore) load(ctx context.Context, src *model.BookSource, book *model.Book, imageURL, path string) ([]byte, error) {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, err := s.loadBytes(ctx, src, book, imageURL)
	if err != nil {
		return nil, err
	}
	if dec := s.getDecode(); dec != nil {
		if data, err = dec(ctx, src, book, false, imageURL, data); err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errors.New("图片解密结果为空")
		}
	}
	if !validBookImage(data) {
		return nil, errors.New("图片内容无效或尺寸超限")
	}
	if path != "" && ctx.Err() == nil {
		if err := writeImageAtomic(path, data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func (s *ImageStore) getDecode() ImageDecodeFunc {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.decode
}

func (s *ImageStore) loadBytes(ctx context.Context, src *model.BookSource, b *model.Book, raw string) ([]byte, error) {
	ctx = host.WithSilent(ctx)
	if isDataURL(raw) {
		return decodeCoverDataURL(raw, bookImageMaxBytes)
	}
	base := ""
	if b != nil && text.IsAbsURL(b.URL) {
		base = b.URL
	} else if src != nil && text.IsAbsURL(src.URL) {
		base = src.URL
	}
	if src == nil {
		link, _ := text.SplitOption(raw)
		address := text.AbsURL(base, link)
		res, err := s.eng.Net.Do(ctx, &net.Request{URL: address, MaxBytes: bookImageMaxBytes})
		if err != nil {
			return nil, err
		}
		if !res.OK() {
			return nil, fmt.Errorf("下载图片失败：状态码 %d", res.Status)
		}
		return res.Body, nil
	}
	// Unlike covers, chapter images keep the source's concurrentRate limit.
	t := s.eng.task(ctx, src)
	addr, err := t.address(raw, withBase(base), withData(b))
	if err != nil {
		return nil, err
	}
	if isDataURL(addr.plain) {
		return decodeCoverDataURL(addr.plain, bookImageMaxBytes)
	}
	req, err := addr.request()
	if err != nil {
		return nil, err
	}
	// Background image work never opens a web-view page even if options ask for it.
	req.MaxBytes = bookImageMaxBytes
	res, err := t.fetch(req)
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return nil, fmt.Errorf("下载图片失败：状态码 %d", res.Status)
	}
	return res.Body, nil
}

func writeImageAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "img-*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Remove deletes one image's cached file so the next load downloads it again.
func (s *ImageStore) Remove(bookURL, imageURL string) {
	p := s.pathFor(bookURL, imageURL)
	if p != "" {
		_ = os.Remove(p)
	}
}

// ClearBook cancels pending image loads of a book and removes its image folder.
func (s *ImageStore) ClearBook(bookURL string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	var cancels []context.CancelFunc
	for _, c := range s.inflight {
		if c.bookURL == bookURL {
			cancels = append(cancels, c.cancel)
		}
	}
	root := s.cacheRootLocked()
	dir := ""
	if root != "" {
		dir = filepath.Join(root, hashName(bookURL, 16))
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if dir == "" {
		return nil
	}
	return os.RemoveAll(dir)
}

// ClearAll cancels all pending image loads and removes the image cache folder.
func (s *ImageStore) ClearAll() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.inflight))
	for _, c := range s.inflight {
		cancels = append(cancels, c.cancel)
	}
	dir := s.cacheRootLocked()
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if dir == "" {
		return nil
	}
	return os.RemoveAll(dir)
}
