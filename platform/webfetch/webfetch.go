// Package webfetch implements core/host.WebView on Desktop (MyGo hidden window)
// and Android (custom Kotlin WebFetchPlugin), with bidirectional cookie sync.
package webfetch

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

var jobSeq atomic.Uint64

func nextJobID() string {
	return fmt.Sprintf("wf-%d", jobSeq.Add(1))
}

// settle is how long a page may go on after it loaded before it is read, as on
// Android: many pages build their content with a script.
const settle = time.Second

// Fetcher implements host.WebView using the platform's hidden web view.
type Fetcher struct {
	Client *net.Client
}

// New returns a platform WebView backed by client's cookie store and HTTP client.
func New(client *net.Client) host.WebView {
	return &Fetcher{Client: client}
}

func headerMap(h *model.Strings) (ua string, headers map[string]string, hasCustom bool) {
	if h == nil || h.Len() == 0 {
		return "", nil, false
	}
	headers = make(map[string]string, h.Len())
	for _, k := range h.Keys() {
		v, _ := h.Get(k)
		headers[k] = v
		if strings.EqualFold(k, "User-Agent") {
			ua = v
		} else if !strings.EqualFold(k, "Cookie") {
			hasCustom = true
		}
	}
	return ua, headers, hasCustom
}

func sameCookieDomain(sourceKey, rawURL string) bool {
	if strings.TrimSpace(sourceKey) == "" {
		return true
	}
	if strings.TrimSpace(rawURL) == "" {
		return false
	}
	return strings.EqualFold(text.SubDomain(rawURL), text.SubDomain(sourceKey))
}
