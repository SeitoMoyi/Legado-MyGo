package host

import (
	"context"
	"errors"
	"strings"
	"sync"
)

var (
	// ErrPromptCanceled means the user closed or canceled a verification prompt.
	ErrPromptCanceled = errors.New("验证已取消")
	// ErrPromptTimeout means the user did not finish a prompt within the wait limit.
	ErrPromptTimeout = errors.New("等待用户验证超时")
	// ErrPromptSuppressed means the user canceled this source once in the current search.
	ErrPromptSuppressed = errors.New("已取消该书源的验证，本次搜索不再询问")
	// ErrPromptSilent means a background task tried to show a verification prompt.
	ErrPromptSilent = errors.New("后台任务不能弹出人机验证")
)

type silentKey struct{}

// WithSilent marks work that must never interrupt the user with a prompt.
func WithSilent(parent context.Context) context.Context {
	return context.WithValue(parent, silentKey{}, true)
}

// IsSilent reports whether ctx belongs to silent background work.
func IsSilent(ctx context.Context) bool {
	v, _ := ctx.Value(silentKey{}).(bool)
	return v
}

type promptScopeKey struct{}

// PromptScope records sources whose prompts the user canceled in one search.
type PromptScope struct {
	mu      sync.Mutex
	blocked map[string]bool
}

// NewPromptScope makes a scope in which no prompt was canceled yet.
func NewPromptScope() *PromptScope { return &PromptScope{blocked: map[string]bool{}} }

// WithPromptScope makes ctx part of one search or source switch.
func WithPromptScope(parent context.Context, scope *PromptScope) context.Context {
	return context.WithValue(parent, promptScopeKey{}, scope)
}

// SuppressPrompts stops further prompts for sourceKey in ctx's scope.
func SuppressPrompts(ctx context.Context, sourceKey string) {
	scope, _ := ctx.Value(promptScopeKey{}).(*PromptScope)
	if scope == nil {
		return
	}
	key := strings.TrimSpace(sourceKey)
	scope.mu.Lock()
	scope.blocked[key] = true
	scope.mu.Unlock()
}

// PromptsSuppressed reports whether the user canceled sourceKey in ctx's scope.
func PromptsSuppressed(ctx context.Context, sourceKey string) bool {
	scope, _ := ctx.Value(promptScopeKey{}).(*PromptScope)
	if scope == nil {
		return false
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	return scope.blocked[strings.TrimSpace(sourceKey)]
}
