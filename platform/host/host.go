// Package host adapts MyGo platform capabilities (Secrets, Toasts, WebView)
// to the UI-independent interfaces defined in core/host.
package host

import (
	"errors"
	"sync"

	"github.com/egoist/mygo"

	corehost "legado-mygo/core/host"
)

// Secrets stores login credentials in the OS credential store via mygo.Secrets.
// When the platform lacks a credential store (e.g. headless/minimal Linux without
// Secret Service), it transparently falls back to in-memory storage and invokes
// OnMemoryFallback once so the UI can warn the user.
type Secrets struct {
	OnMemoryFallback func()

	mu         sync.Mutex
	memoryOnly bool
	warned     bool
	mem        corehost.MemorySecrets
}

// MemoryOnly reports whether secrets fell back to ephemeral in-memory storage.
func (s *Secrets) MemoryOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.memoryOnly
}

func (s *Secrets) markFallback() {
	s.mu.Lock()
	s.memoryOnly = true
	shouldWarn := !s.warned
	s.warned = true
	fn := s.OnMemoryFallback
	s.mu.Unlock()
	if shouldWarn && fn != nil {
		fn()
	}
}

func (s *Secrets) Secret(key string) (string, bool) {
	if s.MemoryOnly() {
		return s.mem.Secret(key)
	}
	b, err := mygo.Secrets.Get(key)
	if err == nil {
		return string(b), true
	}
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", false
	}
	if errors.Is(err, errors.ErrUnsupported) {
		s.markFallback()
		return s.mem.Secret(key)
	}
	return s.mem.Secret(key)
}

func (s *Secrets) SetSecret(key, value string) error {
	if s.MemoryOnly() {
		return s.mem.SetSecret(key, value)
	}
	err := mygo.Secrets.Set(key, []byte(value))
	if err == nil {
		return nil
	}
	if errors.Is(err, errors.ErrUnsupported) {
		s.markFallback()
		return s.mem.SetSecret(key, value)
	}
	// Fallback to memory rather than failing silently or writing plaintext to SQLite.
	s.markFallback()
	return s.mem.SetSecret(key, value)
}

func (s *Secrets) DeleteSecret(key string) error {
	_ = s.mem.DeleteSecret(key)
	if s.MemoryOnly() {
		return nil
	}
	err := mygo.Secrets.Delete(key)
	if err == nil || errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	if errors.Is(err, errors.ErrUnsupported) {
		s.markFallback()
		return nil
	}
	return err
}

// Notifier forwards engine Toast notifications to a UI callback.
type Notifier struct {
	mu sync.RWMutex
	fn func(text string, long bool)
}

func (n *Notifier) SetHandler(fn func(text string, long bool)) {
	n.mu.Lock()
	n.fn = fn
	n.mu.Unlock()
}

func (n *Notifier) Toast(text string, long bool) {
	n.mu.RLock()
	fn := n.fn
	n.mu.RUnlock()
	if fn != nil {
		fn(text, long)
	}
}
