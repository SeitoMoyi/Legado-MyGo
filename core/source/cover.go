package source

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

// coverMaxBytes is the default cap for one downloaded cover.
const coverMaxBytes = 8 << 20

// FetchCover downloads raw cover bytes through the book source. URL options,
// source headers and cookies apply as they do to other requests, but web-view steps are never run. When src is nil the address is fetched
// plainly, so books whose source was removed can still show their cover.
func (e *Engine) FetchCover(ctx context.Context, src *model.BookSource, b *model.Book, raw string, maxBytes int64) ([]byte, error) {
	if e == nil || e.Net == nil {
		return nil, errors.New("网络不可用")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = host.WithSilent(ctx)
	if maxBytes <= 0 || maxBytes > coverMaxBytes {
		maxBytes = coverMaxBytes
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("没有封面地址")
	}
	if isDataURL(raw) {
		return decodeCoverDataURL(raw, maxBytes)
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
		if isDataURL(address) {
			return decodeCoverDataURL(address, maxBytes)
		}
		res, err := e.Net.Do(ctx, &net.Request{URL: address, MaxBytes: maxBytes})
		if err != nil {
			return nil, err
		}
		if !res.OK() {
			return nil, fmt.Errorf("下载封面失败：状态码 %d", res.Status)
		}
		return res.Body, nil
	}

	// As on Android, covers do not count against the source's rate limit: a
	// screen of them would hold back the chapter the reader waits for.
	unlimited := *src
	unlimited.ConcurrentRate = ""
	src = &unlimited
	t := e.task(ctx, src)
	addr, err := t.address(raw, withBase(base), withData(b))
	if err != nil {
		return nil, err
	}
	if isDataURL(addr.plain) {
		return decodeCoverDataURL(addr.plain, maxBytes)
	}
	req, err := addr.request()
	if err != nil {
		return nil, err
	}
	// The address options may ask for a web view. Covers are background work,
	// so only the ordinary request path is used.
	req.MaxBytes = maxBytes
	res, err := t.fetch(req)
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return nil, fmt.Errorf("下载封面失败：状态码 %d", res.Status)
	}
	return res.Body, nil
}

func isDataURL(s string) bool {
	return len(s) >= 5 && strings.EqualFold(s[:5], "data:")
}

func decodeCoverDataURL(raw string, maxBytes int64) ([]byte, error) {
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, errors.New("data: 封面地址格式有误")
	}
	meta, data := raw[5:comma], raw[comma+1:]
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		if int64(len(data)) > maxBytes*4/3+1024 {
			return nil, fmt.Errorf("封面超过 %d MB", maxBytes>>20)
		}
		b, err := text.Base64Decode(data)
		if err != nil {
			return nil, fmt.Errorf("解码 data: 封面失败：%w", err)
		}
		if int64(len(b)) > maxBytes {
			return nil, fmt.Errorf("封面超过 %d MB", maxBytes>>20)
		}
		return b, nil
	}
	if int64(len(data)) > maxBytes*3+1024 {
		return nil, fmt.Errorf("封面超过 %d MB", maxBytes>>20)
	}
	decoded, err := url.PathUnescape(data)
	if err != nil {
		return nil, fmt.Errorf("解码 data: 封面失败：%w", err)
	}
	if int64(len(decoded)) > maxBytes {
		return nil, fmt.Errorf("封面超过 %d MB", maxBytes>>20)
	}
	return []byte(decoded), nil
}
