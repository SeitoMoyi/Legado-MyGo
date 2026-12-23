package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/core/text"
	"legado-mygo/locales"
)

const coverRuleFileName = "coverRule.json"

type coverCandidate struct {
	id        string
	label     string
	origin    string
	bookURL   string
	coverURL  string // preview address
	custom    string // CustomCoverURL written when chosen
	isDefault bool
}

func (c coverCandidate) book(name string) *model.Book {
	return &model.Book{URL: c.bookURL, Origin: c.origin, CoverURL: c.coverURL, Name: name}
}

type changeCoverState struct {
	open     *myui.Signal[bool]
	busy     *myui.Signal[bool] // a search is running
	applying *myui.Signal[bool]
	picking  *myui.Signal[bool]
	items    *myui.Signal[[]coverCandidate]
	err      *myui.Signal[string]
	run      uint64
	cancel   context.CancelFunc
	book     *model.Book
	coverRun uint64
}

func newChangeCoverState() *changeCoverState {
	return &changeCoverState{
		open:     myui.NewSignal(false),
		busy:     myui.NewSignal(false),
		applying: myui.NewSignal(false),
		picking:  myui.NewSignal(false),
		items:    myui.NewSignalFunc([]coverCandidate(nil), nil),
		err:      myui.NewSignal(""),
	}
}

func (a *App) initCoverFeatures() {
	a.coverVersion = myui.NewSignal(0)
	a.changeCover = newChangeCoverState()
	a.initCoverRuleEdit()
}

func loadCoverRule(db *store.Store) *model.CoverRule {
	if db == nil {
		return model.DefaultCoverRule()
	}
	raw, ok, err := db.Passthrough(coverRuleFileName)
	if err != nil || !ok || len(raw) == 0 {
		return model.DefaultCoverRule()
	}
	r, err := model.ParseCoverRule(string(raw))
	if err != nil {
		return model.DefaultCoverRule()
	}
	return r
}

func defaultCoverCandidate() coverCandidate {
	return coverCandidate{id: "default", label: locales.ChangeCoverDefaultTile(), custom: plainCover, isDefault: true}
}

func (a *App) openChangeCover() {
	st := a.changeCover
	if st == nil {
		return
	}
	b := a.detailBook.Peek()
	if b == nil {
		return
	}
	if st.cancel != nil {
		st.cancel()
	}
	st.run++
	st.book = b.Clone()
	st.err.Set("")
	st.open.Set(true)
	a.startCoverSearch()
}

func (a *App) closeChangeCover() {
	st := a.changeCover
	if st == nil {
		return
	}
	a.stopCoverSearch()
	st.open.Set(false)
}

func (a *App) stopCoverSearch() {
	st := a.changeCover
	if st == nil {
		return
	}
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.run++
	st.busy.Set(false)
}

// startCoverSearch starts (or restarts) looking for covers on enabled sources
// and through the cover rule. UI goroutine only.
func (a *App) startCoverSearch() {
	st := a.changeCover
	if st == nil || st.book == nil {
		return
	}
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	st.run++
	run := st.run
	b := st.book.Clone()
	st.items.Set([]coverCandidate{defaultCoverCandidate()})
	st.err.Set("")
	st.busy.Set(true)
	if a.covers != nil {
		a.covers.retryAll()
	}
	go a.searchCoversTask(ctx, run, b)
}

func (a *App) addCoverCandidate(run uint64, c coverCandidate) {
	st := a.changeCover
	if st == nil {
		return
	}
	if st.run != run || !st.open.Peek() {
		return
	}
	cur := st.items.Peek()
	if c.origin != "" {
		for _, item := range cur {
			if item.origin == c.origin {
				return
			}
		}
	}
	next := append(append([]coverCandidate(nil), cur...), c)
	st.items.Set(next)
}

func (a *App) searchCoversTask(ctx context.Context, run uint64, book *model.Book) {
	db := a.cfg.Store
	eng := a.cfg.Engine
	name := strings.TrimSpace(book.Name)
	if name == "" {
		name = book.Name
	}
	author := text.BookAuthor(book.Author)

	var sources []*model.BookSource
	if db != nil {
		all, err := db.SearchableSources()
		if err == nil {
			for _, src := range all {
				if src.Search != nil && strings.TrimSpace(src.Search.CoverURL) != "" {
					sources = append(sources, src)
				}
			}
		}
	}
	allowedOrigin := make(map[string]bool, len(sources))
	sourceNames := make(map[string]string, len(sources))
	for _, src := range sources {
		allowedOrigin[src.URL] = true
		sourceNames[src.URL] = src.Name
	}

	seen := map[string]bool{}
	var seenMu sync.Mutex
	var wg sync.WaitGroup
	postCandidate := func(c coverCandidate) {
		seenMu.Lock()
		if seen[c.id] {
			seenMu.Unlock()
			return
		}
		seen[c.id] = true
		seenMu.Unlock()
		if ctx.Err() != nil {
			return
		}
		a.post(func() { a.addCoverCandidate(run, c) })
	}

	// Cached results from earlier searches show first, as on Android.
	if db != nil {
		cached, err := db.SearchBooks(book.Name, author)
		if err == nil {
			for _, sb := range cached {
				if sb == nil || !allowedOrigin[sb.Origin] || sb.Name != book.Name ||
					text.BookAuthor(sb.Author) != author || strings.TrimSpace(sb.CoverURL) == "" {
					continue
				}
				label := sourceNames[sb.Origin]
				if label == "" {
					label = sb.OriginName
				}
				postCandidate(coverCandidate{
					id:    "cand:" + sb.Origin + "\n" + sb.URL + "\n" + sb.CoverURL,
					label: label, origin: sb.Origin, bookURL: sb.URL,
					coverURL: sb.CoverURL, custom: sb.CoverURL,
				})
			}
		}
	}

	// Cover search rule candidate.
	if eng != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rule := loadCoverRule(db)
			if !rule.Active() {
				return
			}
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			u, err := eng.SearchCoverRule(rctx, rule, book)
			cancel()
			if err != nil || u == "" || ctx.Err() != nil {
				return
			}
			postCandidate(coverCandidate{
				id: "rule:" + u, label: locales.ChangeCoverRuleSource(),
				bookURL: book.URL, coverURL: u, custom: u,
			})
		}()
	}

	// Enabled sources with a coverUrl rule, a few in parallel.
	if eng != nil && len(sources) > 0 {
		const workers = 4
		jobs := make(chan *model.BookSource)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for src := range jobs {
					if ctx.Err() != nil {
						return
					}
					sctx, cancel := context.WithTimeout(ctx, 60*time.Second)
					sb, err := eng.Find(sctx, src, name, author)
					cancel()
					if err != nil || sb == nil || ctx.Err() != nil {
						continue
					}
					if sb.Name != book.Name || text.BookAuthor(sb.Author) != author || strings.TrimSpace(sb.CoverURL) == "" {
						continue
					}
					if db != nil {
						_ = db.SaveSearchBooks(sb)
					}
					originName := src.Name
					if originName == "" {
						originName = sb.OriginName
					}
					postCandidate(coverCandidate{
						id:    "cand:" + sb.Origin + "\n" + sb.URL + "\n" + sb.CoverURL,
						label: originName, origin: sb.Origin, bookURL: sb.URL,
						coverURL: sb.CoverURL, custom: sb.CoverURL,
					})
				}
			}()
		}
		for _, src := range sources {
			select {
			case jobs <- src:
			case <-ctx.Done():
				break
			}
			if ctx.Err() != nil {
				break
			}
		}
		close(jobs)
	}
	wg.Wait()

	a.post(func() {
		st := a.changeCover
		if st != nil && st.run == run {
			st.busy.Set(false)
		}
	})
}

// setCustomCover updates every cover on screen at once, then saves it for a
// shelf book in the background and removes a replaced local copy. UI only.
func (a *App) setCustomCover(custom string) {
	st := a.changeCover
	b := a.detailBook.Peek()
	if b == nil {
		return
	}
	custom = strings.TrimSpace(custom)
	if strings.HasPrefix(strings.ToLower(custom), "file://") {
		custom = custom[len("file://"):]
	}
	oldCustom := b.CustomCoverURL
	nb := b.Clone()
	nb.CustomCoverURL = custom
	a.detailBook.Set(nb)

	cur := a.books.Peek()
	next := make([]*model.Book, len(cur))
	changed := false
	for i, x := range cur {
		if x != nil && x.URL == nb.URL {
			next[i] = nb.Clone()
			changed = true
		} else {
			next[i] = x
		}
	}
	if changed {
		a.books.Set(next)
	}
	if a.coverVersion != nil {
		a.coverVersion.Set(a.coverVersion.Peek() + 1)
	}
	if a.covers != nil {
		a.covers.retryBook(nb)
	}
	if st != nil {
		st.coverRun++
		st.applying.Set(true)
	}
	crun := uint64(0)
	if st != nil {
		crun = st.coverRun
	}
	a.closeChangeCover()

	go func() {
		var dbErr error
		if a.cfg.Store != nil {
			_, dbErr = a.cfg.Store.SetBookCustomCover(nb.URL, custom)
			if oldCustom != custom {
				a.removeUnusedCover(oldCustom)
			}
		}
		a.post(func() {
			if st == nil {
				return
			}
			if st.coverRun != crun {
				return
			}
			st.applying.Set(false)
			switch {
			case dbErr != nil:
				a.Toast(locales.ChangeCoverSaveFailed(formatError(dbErr)), true)
			case custom == "":
				a.Toast(locales.ChangeCoverResetDone(), false)
			default:
				a.Toast(locales.ChangeCoverApplied(), false)
			}
		})
	}()
}

// removeUnusedCover deletes an imported picture that no shelf book shows.
func (a *App) removeUnusedCover(path string) {
	if a.cfg.Store == nil || !isManagedCoverPath(a.managedCoverDir(), path) {
		return
	}
	if inUse, err := a.cfg.Store.CustomCoverInUse(path); err == nil && !inUse {
		_ = os.Remove(path)
	}
}

func (a *App) managedCoverDir() string {
	base := strings.TrimSpace(a.cfg.UserDataDir)
	if base == "" && a.cfg.DBPath != "" && a.cfg.DBPath != ":memory:" {
		base = filepath.Join(filepath.Dir(a.cfg.DBPath), "user-data")
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "covers")
}

func isManagedCoverPath(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	return filepath.Dir(path) == filepath.Clean(dir)
}

// pickLocalCover asks for an image off the UI thread, checks and copies it into
// the data directory and makes it the custom cover.
func (a *App) pickLocalCover() {
	st := a.changeCover
	if st == nil || st.picking.Peek() {
		return
	}
	dir := a.managedCoverDir()
	if dir == "" {
		a.Toast(locales.ChangeCoverNoDataDir(), true)
		return
	}
	b := a.detailBook.Peek()
	if b == nil {
		return
	}
	bookURL := b.URL
	st.picking.Set(true)
	go func() {
		paths, err := a.cfg.PickFiles(locales.ChangeCoverPickImage(), []string{"png", "jpg", "jpeg", "webp", "gif"})
		if err != nil || len(paths) == 0 {
			a.post(func() {
				st.picking.Set(false)
				if err != nil && !isPickerCancel(err) {
					a.Toast(locales.ChangeCoverImportFailed(formatError(err)), true)
				}
			})
			return
		}
		dest, err := importLocalCover(paths[0], dir)
		a.post(func() {
			st.picking.Set(false)
			if err != nil {
				a.Toast(locales.ChangeCoverImportFailed(formatError(err)), true)
				return
			}
			// The user may have gone to another book while the picker was open.
			if cur := a.detailBook.Peek(); cur == nil || cur.URL != bookURL || a.screen.Peek() != ScreenDetail {
				go a.removeUnusedCover(dest)
				return
			}
			a.setCustomCover(dest)
		})
	}()
}

func importLocalCover(srcPath, dir string) (string, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, coverMaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > coverMaxBytes {
		return "", errors.New(locales.CoverBytesLimit(strconv.Itoa(coverMaxBytes >> 20)))
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > coverMaxPixels {
		if err != nil {
			return "", err
		}
		return "", errors.New(locales.CoverSizeTooLarge(cfg.Width, cfg.Height))
	}
	if err := validateCoverData(data); err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(srcPath))
	switch format {
	case "jpeg":
		ext = ".jpg"
	case "png":
		ext = ".png"
	case "gif":
		ext = ".gif"
	case "webp":
		ext = ".webp"
	default:
		if ext == "" {
			ext = ".img"
		}
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:]) + ext
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, ".import-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return "", err
	}
	ok = true
	return dest, nil
}
