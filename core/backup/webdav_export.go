package backup

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// UploadBookExport streams an exported book file to <subDir>/books/<fileName>,
// the same destination as Android's AppWebDav.exportWebDav.
func (c *WebDAVClient) UploadBookExport(ctx context.Context, fileName string, r io.Reader, size int64) error {
	if c == nil {
		return ErrWebDAVNotConfigured
	}
	fileName = strings.TrimSpace(fileName)
	if fileName == "" || strings.ContainsAny(fileName, "/\\\x00") {
		return ErrWebDAVURL
	}

	mkCtx, mkCancel := c.withTimeout(ctx, false)
	cur := strings.TrimRight(c.baseURL.String(), "/")
	if c.subDir != "" {
		for _, seg := range strings.Split(c.subDir, "/") {
			cur += "/" + url.PathEscape(seg) + "/"
			if err := c.mkcol(mkCtx, cur); err != nil {
				mkCancel()
				return err
			}
		}
	}
	booksDir := cur + "books/"
	if err := c.mkcol(mkCtx, booksDir); err != nil {
		mkCancel()
		return err
	}
	mkCancel()

	ctx, touch, stop := stallContext(ctx, c.timeout)
	defer stop()
	body := &progressReader{r: r, total: size, fn: func(int64, int64) { touch() }}
	req, err := c.newRequest(ctx, http.MethodPut, booksDir+url.PathEscape(fileName), body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	if strings.HasSuffix(strings.ToLower(fileName), ".epub") {
		req.Header.Set("Content-Type", "application/epub+zip")
	} else {
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	resp, err := c.do(req)
	if err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return statusError(resp.StatusCode)
}
