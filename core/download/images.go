package download

import (
	"context"
	"strings"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/text"
)

// ImageStore returns the chapter illustration store shared with the reader.
func (m *Manager) ImageStore() *source.ImageStore {
	if m == nil {
		return nil
	}
	return m.images
}

// ensureChapterImages saves a chapter's <img> pictures on a best-effort basis:
// a dead or non-image link never fails the chapter download itself.
func (m *Manager) ensureChapterImages(ctx context.Context, src *model.BookSource, book *model.Book, body string) {
	if m == nil || m.images == nil || src == nil || book == nil || body == "" {
		return
	}
	srcs := text.ImageSrcs(body)
	for _, raw := range srcs {
		if ctx.Err() != nil {
			return
		}
		low := strings.ToLower(strings.TrimSpace(raw))
		if strings.HasPrefix(low, "epub://") || strings.HasPrefix(low, "file://") {
			continue
		}
		_, _ = m.images.Get(ctx, src, book, raw)
	}
}

// ensureCachedRangeImages downloads missing pictures for chapters whose text
// was already cached (for example after reading them online before caching).
// It runs in loadRange before t.loading is decremented, so a task only reaches
// StatusDone once those pictures are on disk.
func (m *Manager) ensureCachedRangeImages(bookURL string, epoch uint64, chapters []*model.Chapter, cached map[string]bool, start, end int) {
	if m == nil || m.images == nil || len(cached) == 0 || len(chapters) == 0 {
		return
	}
	if start < 0 {
		start = 0
	}
	if end < 0 || end >= len(chapters) {
		end = len(chapters) - 1
	}
	if start > end {
		return
	}
	book, err := m.store.Book(bookURL)
	if err != nil || book == nil || book.Origin == model.LocalOrigin || book.Type&model.BookLocal != 0 {
		return
	}
	token, ok, err := m.store.CacheToken(bookURL)
	if err != nil || !ok {
		return
	}
	src, err := m.store.Source(token.Origin)
	if err != nil || src == nil || src.Unsupported() != "" {
		return
	}
	ctx := host.WithSilent(m.ctx)
	for i := start; i <= end; i++ {
		if ctx.Err() != nil || !m.rangeEpochCurrent(bookURL, epoch) {
			return
		}
		ch := chapters[i]
		if ch == nil || ch.IsVolume || !cached[ch.URL] {
			continue
		}
		body, found, err := m.store.Content(ch)
		if err != nil || !found || !strings.Contains(body, "<img") {
			continue
		}
		m.ensureChapterImages(ctx, src, book, body)
	}
}

func (m *Manager) rangeEpochCurrent(bookURL string, epoch uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[bookURL]
	return !m.closed && t != nil && t.epoch == epoch && t.status != StatusCancelled
}
