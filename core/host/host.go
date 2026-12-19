// Package host names what the engine needs from the program around it: a web
// view, a browser for logging in, safe storage. The engine runs without any of
// them and then says clearly what is missing.
package host

import (
	"context"
	"errors"
	"sync"

	"legado-mygo/core/model"
)

// ErrUnavailable is wrapped by calls that this platform cannot serve.
var ErrUnavailable = errors.New("当前环境不支持")

// WebPage asks a web view to load a page and run a script in it.
type WebPage struct {
	URL    string
	HTML   string // loaded instead of URL when set, with URL as its address
	JS     string // its result is the answer; "" asks for the page itself
	Header *model.Strings
	// SourceRegex waits for a resource whose address matches and returns that
	// address. OverrideURLRegex does the same for a page change.
	SourceRegex      string
	OverrideURLRegex string
	DelayMS          int64
	// SourceKey is the source the page belongs to; its cookies are shared.
	SourceKey string
	// AllowBadCert permits untrusted TLS certificates when the user opted in for this source.
	AllowBadCert bool
}

// WebView loads pages that need a real browser.
type WebView interface {
	Load(ctx context.Context, p *WebPage) (url, body string, err error)
	UserAgent() string
}

// Browser shows pages to the user.
type Browser interface {
	// Open shows a page and returns at once.
	Open(ctx context.Context, sourceKey, url, title string) error
	// OpenAwait returns when the user is done, with the page as it then is.
	// With refetch set the caller fetches the page again instead.
	OpenAwait(ctx context.Context, sourceKey, url, title string, refetch bool) (body string, err error)
	// Code shows an image and returns what the user typed.
	Code(ctx context.Context, sourceKey, imageURL string) (string, error)
	// External hands an address to another program, after asking the user.
	External(ctx context.Context, sourceKey, url, mime string) error
}

// Notifier shows a short message.
type Notifier interface {
	Toast(text string, long bool)
}

// Secrets keeps logins. A platform should use its key store; the engine falls
// back to memory, never to a file.
type Secrets interface {
	Secret(key string) (string, bool)
	SetSecret(key, value string) error
	DeleteSecret(key string) error
}

// Host bundles them; any may be nil.
type Host struct {
	WebView  WebView
	Browser  Browser
	Notifier Notifier
	Secrets  Secrets
}

// MemorySecrets forgets everything when the program ends.
type MemorySecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *MemorySecrets) Secret(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	return v, ok
}

func (s *MemorySecrets) SetSecret(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[key] = value
	return nil
}

func (s *MemorySecrets) DeleteSecret(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}
