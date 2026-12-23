// Package source runs book sources: it searches, reads the page of a book, its
// chapter list and the text of a chapter. Behaviour follows CCSSNE/legado (see
// NOTICE.md); docs/differences.md lists where it does not.
package source

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/store"
	"legado-mygo/core/text"
)

// States of a Message. Pages carry the text that rules were run on.
const (
	StateError       = -1
	StateInfo        = 1
	StateSearchPage  = 10
	StateInfoPage    = 20
	StateTocPage     = 30
	StateContentPage = 40
	StateDone        = 1000
)

// Message is one line of the debug log of a source.
type Message struct {
	Source string
	Text   string
	State  int
}

// Engine is safe for use by several goroutines.
type Engine struct {
	Store *store.Store
	Net   *net.Client
	Host  host.Host
	// CacheDir is the only folder that scripts can reach. "" turns files off.
	CacheDir string
	// Threads is how many pages of one book are loaded at a time.
	Threads int
	// ScriptBudget overrides the JavaScript CPU budget when positive.
	ScriptBudget time.Duration
	// Debug gets the debug log. It is called by one goroutine at a time.
	Debug func(Message)

	debugMu sync.Mutex
	memory  memory
	kindsMu sync.Mutex
	kinds   map[string][]ExploreKind
}

// New makes an engine that keeps its data in db.
func New(db *store.Store) *Engine {
	e := &Engine{Store: db, Net: net.New(db), Threads: 16, kinds: map[string][]ExploreKind{}}
	e.Host.Secrets = &host.MemorySecrets{}
	return e
}

func (e *Engine) message(source, s string, state int) {
	e.debugMu.Lock()
	defer e.debugMu.Unlock()
	if e.Debug == nil {
		return
	}
	e.Debug(Message{source, s, state})
}

// SetDebug replaces the debug callback for one run and returns a function
// that restores the callback that was there before.
func (e *Engine) SetDebug(fn func(Message)) func() {
	e.debugMu.Lock()
	prev := e.Debug
	e.Debug = fn
	e.debugMu.Unlock()
	return func() {
		e.debugMu.Lock()
		e.Debug = prev
		e.debugMu.Unlock()
	}
}

// DeviceID stands for Settings.Secure.ANDROID_ID: random, made once.
func (e *Engine) DeviceID() string {
	const key = model.SettingDeviceID
	if v, ok, _ := e.Store.Setting(key); ok && v != "" {
		return v
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	_ = e.Store.SetSetting(key, id)
	return id
}

// task is one piece of work for one source. It belongs to one goroutine and
// has one JavaScript world, made when first needed.
type task struct {
	e   *Engine
	ctx context.Context
	src *model.BookSource
	rt  *script.Runtime
	// turn is held while pages that were loaded side by side are read, since
	// they share the book. It is given up while waiting for the network.
	turn *sync.Mutex
	// status is that of the last reply, for judging a login. Scripts that load
	// pages side by side do so in forks, so one goroutine writes it.
	status int
}

func (e *Engine) task(ctx context.Context, src *model.BookSource) *task {
	return &task{e: e, ctx: ctx, src: src}
}

func (t *task) fork(ctx context.Context) *task { return &task{e: t.e, ctx: ctx, src: t.src} }

func (t *task) log(format string, a ...any) { t.say(true, format, a...) }

// cookieURLAllowed confines script-visible cookie access to the registered
// domain of the current book source. The HTTP client may still follow a source
// request to a subdomain and manage its own response cookies.
func (t *task) cookieURLAllowed(url string) bool {
	if t == nil || t.src == nil || strings.TrimSpace(url) == "" || strings.TrimSpace(t.src.URL) == "" {
		return false
	}
	return strings.EqualFold(text.SubDomain(url), text.SubDomain(t.src.URL))
}

// say logs a line if show is set.
func (t *task) say(show bool, format string, a ...any) {
	if show && t.e.Debug != nil {
		t.e.message(t.src.URL, fmt.Sprintf(format, a...), StateInfo)
	}
}

func (t *task) page(body string, state int) { t.e.message(t.src.URL, body, state) }

// idle runs f, which waits for something, and lets others have their turn.
func (t *task) idle(f func()) {
	if t.turn != nil {
		t.turn.Unlock()
		defer t.turn.Lock()
	}
	f()
}

// js returns the JavaScript world with the library of the source loaded.
func (t *task) js() (*script.Runtime, error) {
	if t.rt != nil {
		return t.rt, nil
	}
	rt := script.New(t.ctx)
	if t.e.ScriptBudget > 0 {
		rt.SetBudget(t.e.ScriptBudget)
	}
	rt.Log = func(s string) { t.log("%s", s) }
	rt.Fetch = func(_ context.Context, q *net.Request) (*net.Response, error) { return t.fetch(q) }
	for _, lib := range t.library() {
		code, err := lib()
		if err == nil {
			err = rt.Load(code)
		}
		if err != nil {
			return nil, fmt.Errorf("书源的 jsLib 有误：%w", err)
		}
	}
	t.rt = rt
	return rt, nil
}

// library lists the parts of jsLib: the code itself, or the files that a JSON
// object names.
func (t *task) library() (parts []func() (string, error)) {
	lib := t.src.JSLib
	if !text.IsJSONObject(lib) {
		if lib != "" {
			parts = append(parts, func() (string, error) { return lib, nil })
		}
		return
	}
	m, err := model.StringMap(lib)
	if err != nil {
		return []func() (string, error){func() (string, error) { return "", err }}
	}
	for _, k := range m.Keys() {
		if u, _ := m.Get(k); text.IsAbsURL(u) {
			parts = append(parts, func() (string, error) {
				key := "jsLib_" + u
				if s, ok := t.e.Store.CacheGet(key); ok {
					return s, nil
				}
				r, err := t.fetch(&net.Request{URL: u})
				if err != nil {
					return "", err
				}
				if !r.OK() {
					return "", fmt.Errorf("下载 %s 失败：状态码 %d", u, r.Status)
				}
				return r.Text(), t.e.Store.CachePut(key, r.Text(), 0)
			})
		}
	}
	return
}

// fetch is the one way to the network: it waits for the source's turn and
// applies what the user allowed for the source.
func (t *task) fetch(q *net.Request) (res *net.Response, err error) {
	q.AllowBadCert = t.src.AllowBadCert
	if strings.TrimSpace(t.src.URL) == "" {
		q.UseCookies = false
	} else {
		q.CookieDomain = t.src.URL
	}
	t.idle(func() {
		// Waiting for the source's rate slot is not request time; the caller's
		// timeout clock must not run down while we queue.
		resume := host.PauseTimeout(t.ctx)
		release, acqErr := t.e.Net.Limiter.Acquire(t.ctx, t.src.URL, t.src.ConcurrentRate)
		resume()
		if acqErr != nil {
			err = acqErr
			return
		}
		defer release()
		res, err = t.e.Net.Do(t.ctx, q)
	})
	if err == nil && res != nil {
		t.status = res.Status
	}
	if t.ctx.Err() != nil {
		return nil, t.ctx.Err()
	}
	return
}

// eval runs a script.
func (t *task) eval(code string, vars map[string]any) (any, error) {
	rt, err := t.js()
	if err != nil {
		return nil, err
	}
	v, err := rt.Eval(code, vars)
	if err != nil {
		return nil, err
	}
	return rt.Export(v), nil
}

// stopped says whether err means that the work was cancelled, which must not
// be taken for a fault of one rule.
func (t *task) stopped(err error) bool { return t.ctx.Err() != nil || errors.Is(err, context.Canceled) }

// memory is what scripts keep until the program ends.
type memory struct {
	mu   sync.Mutex
	m    map[string]any
	keys []string
	size int
}

const memoryLimit = 50 << 20

func (m *memory) get(k string) any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.m[k]
}

func (m *memory) put(k string, v any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]any{}
	}
	m.drop(k)
	m.m[k] = v
	m.keys = append(m.keys, k)
	m.size += len(script.JavaText(v))
	for m.size > memoryLimit && len(m.keys) > 1 {
		m.drop(m.keys[0])
	}
}

func (m *memory) remove(k string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.drop(k)
}

func (m *memory) drop(k string) {
	v, ok := m.m[k]
	if !ok {
		return
	}
	delete(m.m, k)
	m.size -= len(script.JavaText(v))
	for i, x := range m.keys {
		if x == k {
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			break
		}
	}
}
