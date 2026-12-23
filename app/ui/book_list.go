package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

// BookListEntry is one book row of a Legado book list export.
type BookListEntry struct {
	Name   string
	Author string
	Intro  string
}

// BookListMiss is a book that could not be found on any enabled source.
type BookListMiss struct {
	Name   string
	Author string
}

type bookListExportItem struct {
	Name   string `json:"name"`
	Author string `json:"author"`
	Intro  string `json:"intro"`
}

// encodeBookListJSON writes the three-field Android bookshelf export JSON.
func encodeBookListJSON(books []*model.Book) ([]byte, error) {
	items := make([]bookListExportItem, 0, len(books))
	for _, b := range books {
		if b == nil {
			continue
		}
		intro := b.Intro
		if strings.TrimSpace(b.CustomIntro) != "" {
			intro = b.CustomIntro
		}
		items = append(items, bookListExportItem{Name: b.Name, Author: b.Author, Intro: intro})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(items); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// parseBookListJSON parses Android's 3-field array. Items without a name are
// skipped and counted, matching Android's importBookshelfAlert.
func parseBookListJSON(raw string) (entries []BookListEntry, skipped int, err error) {
	text := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if text == "" {
		return nil, 0, errors.New(locales.BookListEmpty())
	}
	v, jerr := jre.ParseJSON(text)
	if jerr != nil {
		return nil, 0, errors.New(locales.BookListBadFormat())
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, 0, errors.New(locales.BookListBadFormat())
	}
	entries = make([]BookListEntry, 0, len(arr))
	for _, item := range arr {
		o, ok := item.(*jre.Object)
		if !ok {
			skipped++
			continue
		}
		name := jsonStringField(o, "name")
		if strings.TrimSpace(name) == "" {
			skipped++
			continue
		}
		entries = append(entries, BookListEntry{
			Name:   name,
			Author: jsonStringField(o, "author"),
			Intro:  jsonStringField(o, "intro"),
		})
	}
	return entries, skipped, nil
}

func jsonStringField(o *jre.Object, key string) string {
	v, ok := o.Get(key)
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return jre.ToString(v)
}

// loadBookListInput accepts pasted JSON or an http(s) address.
func loadBookListInput(ctx context.Context, raw string) ([]BookListEntry, int, error) {
	text := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if text == "" {
		return nil, 0, errors.New(locales.BookListEmpty())
	}
	if isHTTPImportURL(stripImportNoUASuffix(text)) {
		body, err := fetchImportURL(ctx, text)
		if err != nil {
			return nil, 0, err
		}
		return parseBookListJSON(body)
	}
	return parseBookListJSON(text)
}

type bookListProgress struct {
	Total     int
	Done      int
	Added     int
	Skipped   int
	Missed    int
	Failed    int
	LastName  string
	Cancelled bool
	Finished  bool
	LoadErr   string
	Misses    []BookListMiss
}

const bookListSourceTimeout = 20 * time.Second

// runBookListImport searches enabled sources concurrently for entries and saves
// matches into group. It runs synchronously (call it in a goroutine) and calls
// emit serially from that goroutine. Silent context suppresses login/verify UI.
func runBookListImport(ctx context.Context, st *store.Store, eng *source.Engine, entries []BookListEntry, group int64, threads int, sourceTimeout time.Duration, emit func(bookListProgress)) bookListProgress {
	if threads < model.MinThreads {
		threads = model.MinThreads
	}
	if threads > model.MaxThreads {
		threads = model.MaxThreads
	}
	if sourceTimeout <= 0 {
		sourceTimeout = bookListSourceTimeout
	}
	if emit == nil {
		emit = func(bookListProgress) {}
	}

	var mu sync.Mutex
	prog := bookListProgress{Total: len(entries)}
	sources, loadErr := st.SearchableSources()
	if loadErr != nil || len(sources) == 0 || eng == nil {
		prog.LoadErr = loadErrString(loadErr)
		if prog.LoadErr == "" {
			prog.LoadErr = locales.BookListNoSources()
		}
		prog.Finished = true
		prog.Cancelled = ctx.Err() != nil
		for _, e := range entries {
			prog.Misses = append(prog.Misses, BookListMiss{Name: e.Name, Author: e.Author})
		}
		prog.Missed = len(prog.Misses)
		emit(prog)
		return prog
	}

	silentCtx := host.WithSilent(ctx)
	seen := make(map[string]bool, len(entries))
	jobs := make(chan BookListEntry)
	events := make(chan struct{}, 1)

	notify := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	snapshot := func() bookListProgress {
		mu.Lock()
		defer mu.Unlock()
		cp := prog
		cp.Misses = append([]BookListMiss(nil), prog.Misses...)
		cp.Cancelled = ctx.Err() != nil
		return cp
	}

	var wg sync.WaitGroup
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for e := range jobs {
				if silentCtx.Err() != nil {
					mu.Lock()
					prog.Done++
					mu.Unlock()
					notify()
					continue
				}
				key := e.Name + "\x00" + e.Author
				mu.Lock()
				dup := seen[key]
				seen[key] = true
				mu.Unlock()

				if dup {
					mu.Lock()
					prog.Skipped++
					prog.Done++
					mu.Unlock()
					notify()
					continue
				}

				if existing, err := st.BookByName(e.Name, e.Author); err == nil && existing != nil {
					mu.Lock()
					prog.Skipped++
					prog.Done++
					mu.Unlock()
					notify()
					continue
				}

				found := false
				for _, src := range sources {
					if silentCtx.Err() != nil {
						break
					}
					sctx, scancel := host.WithTimeout(silentCtx, sourceTimeout)
					sb, err := eng.Find(sctx, src, e.Name, e.Author)
					scancel()
					if err != nil || sb == nil {
						continue
					}
					b := sb.Book()
					if b == nil {
						continue
					}
					b.Group = group
					err = st.SaveBook(b)
					mu.Lock()
					switch {
					case err == nil:
						prog.Added++
					case errors.Is(err, store.ErrDuplicateBook):
						prog.Skipped++
					default:
						prog.Failed++
					}
					mu.Unlock()
					found = true
					break
				}

				mu.Lock()
				if !found {
					if silentCtx.Err() != nil {
						// Interrupted mid-search: not a genuine not-found result.
						prog.Done++
					} else {
						prog.Missed++
						prog.Misses = append(prog.Misses, BookListMiss{Name: e.Name, Author: e.Author})
						prog.Done++
					}
					prog.LastName = e.Name
				} else {
					prog.LastName = e.Name
					prog.Done++
				}
				mu.Unlock()
				notify()
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, e := range entries {
			select {
			case jobs <- e:
			case <-silentCtx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(events)
	}()

	final := snapshot()
	for {
		_, ok := <-events
		if !ok {
			final = snapshot()
			final.Finished = true
			emit(final)
			return final
		}
		final = snapshot()
		emit(final)
	}
}

func loadErrString(err error) string {
	if err == nil {
		return ""
	}
	return locales.BookListLoadError(formatError(err))
}
