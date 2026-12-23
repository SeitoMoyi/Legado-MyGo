package net

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"legado-mygo/core/text"
)

// downloadStall is how long a download may go without a byte. A large file on a
// slow line may take many minutes, so the whole transfer has no limit.
var downloadStall = time.Minute

var errStalled = errors.New("download stalled")

// stalled replaces err by a timeout error when the stall limit caused it.
func stalled(ctx context.Context, err error) error {
	if context.Cause(ctx) == errStalled {
		return fmt.Errorf("下载超时，服务器 %v 没有发送数据：%w", downloadStall, context.DeadlineExceeded)
	}
	return err
}

// Download sends a request and streams its body into w without buffering it in
// memory. Redirects are followed as in Do and non-2xx replies are returned with
// Status set and nothing written to w. When maxBytes is positive, a body that
// grows past it stops early with a *BodyTooLargeError. The caller's ctx cancels
// a download in progress; when q.Timeout is zero no overall deadline is added,
// but a server that sends nothing for downloadStall ends it.
func (c *Client) Download(ctx context.Context, q *Request, w io.Writer, onProgress func(done, total int64)) (*Response, error) {
	t := q.Timeout
	if t > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t)
		defer cancel()
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(downloadStall, func() { cancel(errStalled) })
	defer stall.Stop()
	progress := func(done, total int64) {
		stall.Reset(downloadStall)
		if onProgress != nil {
			onProgress(done, total)
		}
	}
	for i := 0; ; i++ {
		res, body, unpack, err := c.streamOnce(ctx, q)
		if err != nil {
			return nil, stalled(ctx, err)
		}
		if !res.OK() || q.Method == "HEAD" {
			_, _ = io.Copy(io.Discard, io.LimitReader(body, 4096))
			_ = body.Close()
			if !res.OK() && i < q.Retry {
				continue
			}
			return res, nil
		}
		total := int64(0)
		if !unpack {
			if n, perr := strconv.ParseInt(res.Header.Get("Content-Length"), 10, 64); perr == nil && n > 0 {
				total = n
			}
		}
		err = copyStream(ctx, res, body, total, q.MaxBytes, w, progress)
		_ = body.Close()
		if err != nil {
			return res, stalled(ctx, err)
		}
		return res, nil
	}
}

func (c *Client) streamOnce(ctx context.Context, q *Request) (*Response, io.ReadCloser, bool, error) {
	tr, err := c.transport(q.Proxy, q.AllowBadCert)
	if err != nil {
		return nil, nil, false, err
	}
	at, err := parseAddress(q.URL)
	if err != nil {
		return nil, nil, false, err
	}
	method := strings.ToUpper(q.Method)
	if method == "" {
		method = http.MethodGet
	}
	head := c.header(q)
	body := q.Body
	for hop := 0; ; hop++ {
		h := head.Clone()
		host := h.Get("Host")
		h.Del("Host")
		if ua, set := h["User-Agent"]; set && len(ua) == 0 {
			h["User-Agent"] = []string{""}
		}
		useJar := q.UseCookies && cookieDomainAllowed(q.CookieDomain, at.String())
		if useJar {
			if v := MergeCookies(h.Get("Cookie"), c.Cookies.Get(at.String())); v != "" {
				h.Set("Cookie", v)
			}
		}
		unpack := h.Get("Accept-Encoding") == "" && h.Get("Range") == ""
		if unpack {
			h.Set("Accept-Encoding", "gzip, deflate")
		}
		var r io.Reader
		if body != nil || method == http.MethodPost || method == http.MethodPut {
			r = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://x/", r)
		if err != nil {
			return nil, nil, false, err
		}
		req.URL, req.Header = at.url(false), h
		if at.scheme == "http" && tr.Proxy != nil {
			if p, perr := tr.Proxy(req); perr == nil && p != nil && p.Scheme != "socks5" {
				req.URL = at.url(true)
			}
		}
		req.Host = at.host
		if host != "" {
			req.Host = host
		}
		if host := h.Get("Host"); host != "" {
			req.Host = host
		}
		res, err := tr.RoundTrip(req)
		if err != nil {
			return nil, nil, false, explain(err, at, q.Timeout)
		}
		if useJar {
			c.Cookies.receive(at, res.Header)
		}
		loc := res.Header.Get("Location")
		if q.NoRedirect || loc == "" || !isRedirect(res.StatusCode) {
			out := &Response{URL: at.String(), Status: res.StatusCode, Header: res.Header,
				Message: strings.TrimSpace(strings.TrimPrefix(res.Status, fmt.Sprint(res.StatusCode)))}
			if unpack {
				switch strings.ToLower(res.Header.Get("Content-Encoding")) {
				case "gzip", "x-gzip":
					z, zerr := gzip.NewReader(res.Body)
					if zerr != nil {
						_ = res.Body.Close()
						return nil, nil, false, fmt.Errorf("解压响应失败：%w", zerr)
					}
					return out, &compoundReadCloser{Reader: z, closers: []io.Closer{z, res.Body}}, true, nil
				case "deflate":
					var z io.ReadCloser
					z, zerr := zlib.NewReader(res.Body)
					if zerr != nil {
						z = flate.NewReader(res.Body)
					}
					return out, &compoundReadCloser{Reader: z, closers: []io.Closer{z, res.Body}}, true, nil
				}
			}
			return out, res.Body, false, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		_ = res.Body.Close()
		next, rerr := at.resolve(loc)
		if rerr != nil || hop >= maxRedirects {
			if rerr == nil {
				return nil, nil, false, &TooManyRedirectsError{URL: at.String()}
			}
			return nil, nil, false, &TooManyRedirectsError{URL: loc}
		}
		if method != http.MethodGet && method != http.MethodHead && res.StatusCode != 307 && res.StatusCode != 308 {
			method, body = http.MethodGet, nil
			head.Del("Content-Type")
		}
		if next.host != at.host || next.scheme != at.scheme {
			head.Del("Authorization")
		}
		if text.SubDomain(next.String()) != text.SubDomain(at.String()) {
			head.Del("Cookie")
		}
		at = next
	}
}

type compoundReadCloser struct {
	io.Reader
	closers []io.Closer
}

func (c *compoundReadCloser) Close() error {
	for _, cl := range c.closers {
		_ = cl.Close()
	}
	return nil
}

func copyStream(ctx context.Context, res *Response, body io.Reader, total, maxBytes int64, w io.Writer, onProgress func(int64, int64)) error {
	if maxBytes > 0 && total > maxBytes {
		return &BodyTooLargeError{Limit: maxBytes}
	}
	buf := make([]byte, 32<<10)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := body.Read(buf)
		if n > 0 {
			written += int64(n)
			if maxBytes > 0 && written > maxBytes {
				return &BodyTooLargeError{Limit: maxBytes}
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			onProgress(written, total)
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}
