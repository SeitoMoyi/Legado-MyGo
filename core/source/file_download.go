package source

import (
	"context"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/net"
	"legado-mygo/core/text"
)

// DefaultWebFileMaxBytes caps one downloaded web file (512 MiB).
const DefaultWebFileMaxBytes = 512 << 20

// maxFileNameBytes keeps names below the 255 bytes file systems allow.
const maxFileNameBytes = 180

var fileSuffixPattern = regexp.MustCompile(`(?i)^[a-z\d]{1,5}$`)

// FileSuffix extracts the legal extension without a dot from a URL or file
// name, as Android UrlUtil.getSuffix does. "" means none was found.
func FileSuffix(s string) string {
	if _, ok := text.DataURI(s); ok {
		return ""
	}
	s = strings.SplitN(s, ",", 2)[0]
	s = s[strings.LastIndex(s, "/")+1:]
	s = strings.SplitN(s, "?", 2)[0]
	s = strings.SplitN(s, "#", 2)[0]
	i := strings.LastIndex(s, ".")
	if i < 0 {
		return ""
	}
	suf := s[i+1:]
	if !fileSuffixPattern.MatchString(suf) {
		return ""
	}
	return suf
}

// SanitizeFileName strips directory parts and unsafe characters from a name
// that came from a URL or a server header.
func SanitizeFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == 0 {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if len(name) > maxFileNameBytes {
		ext := filepath.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		cut := maxFileNameBytes - len(ext)
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = strings.TrimRight(name[:cut], " .") + ext
	}
	if name == "." || name == ".." {
		return ""
	}
	return name
}

func fileNameFromURLPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	p := u.Path
	last := p[strings.LastIndex(p, "/")+1:]
	suf := FileSuffix(last)
	if lower := strings.ToLower(suf); lower != "" && lower != "php" && lower != "html" {
		return SanitizeFileName(last)
	}
	return ""
}

func fileNameFromDisposition(cd string) string {
	if strings.TrimSpace(cd) == "" {
		return ""
	}
	if _, params, err := mime.ParseMediaType(cd); err == nil {
		if fn := params["filename"]; fn != "" {
			return SanitizeFileName(fn)
		}
	}
	for _, seg := range strings.Split(cd, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(seg), "=")
		if !ok || !strings.EqualFold(k, "filename*") {
			continue
		}
		v = strings.Trim(v, `"`)
		if _, encoded, ok := strings.Cut(v, "''"); ok {
			if dec, err := url.PathUnescape(encoded); err == nil {
				return SanitizeFileName(dec)
			}
		}
	}
	return ""
}

func fallbackFileBase(b *model.Book) string {
	if b == nil {
		return "download"
	}
	base := b.Name
	if strings.TrimSpace(b.Author) != "" {
		base += " 作者：" + b.Author
	}
	if s := SanitizeFileName(base); s != "" {
		return s
	}
	return "download"
}

// ResolveWebFileName finds the file name for a download URL like Android's
// loadWebFile: URL path first, then a HEAD request's Content-Disposition or
// Location, then a name built from the book. HEAD failures fall back quietly.
func (e *Engine) ResolveWebFileName(ctx context.Context, src *model.BookSource, b *model.Book, rawURL string) (string, error) {
	if err := e.usable(src); err != nil {
		return "", err
	}
	t := e.task(ctx, src)
	a, err := t.address(rawURL, withBase(b.URL), withData(b))
	if err != nil {
		return "", err
	}
	if name := fileNameFromURLPath(a.url); name != "" {
		return name, nil
	}
	if _, ok := text.DataURI(a.plain); ok {
		return fallbackFileBase(b) + ".txt", nil
	}
	suf := strings.ToLower(a.kind)
	if !fileSuffixPattern.MatchString(suf) || suf == "php" || suf == "html" {
		suf = strings.ToLower(FileSuffix(a.url))
	}
	if suf == "" || suf == "php" || suf == "html" {
		suf = "txt"
	}
	fallback := fallbackFileBase(b)
	q, err := a.request()
	if err != nil {
		return fallback + "." + suf, nil
	}
	q.Method = "HEAD"
	q.NoRedirect = true
	q.Retry = 0
	q.Timeout = 20 * time.Second
	q.MaxBytes = 0
	res, err := t.fetch(q)
	if err == nil && res != nil {
		if name := fileNameFromDisposition(res.Header.Get("Content-Disposition")); name != "" {
			return name, nil
		}
		if loc := res.Header.Get("Location"); loc != "" {
			if base, berr := url.Parse(a.url); berr == nil {
				if ref, rerr := url.Parse(loc); rerr == nil {
					if name := fileNameFromURLPath(base.ResolveReference(ref).String()); name != "" {
						return name, nil
					}
				}
			}
		}
	}
	return fallback + "." + suf, nil
}

// DownloadFileResult describes a completed download.
type DownloadFileResult struct {
	Path string
	Size int64
}

// DownloadFile streams rawURL (or a data: URI) through the source's request
// rules into dstPath. Data is written to a temporary .part file beside dstPath
// and only renamed on full success, so an error, cancellation or size limit
// never leaves a half file behind.
func (e *Engine) DownloadFile(ctx context.Context, src *model.BookSource, b *model.Book, rawURL, dstPath string, maxBytes int64, onProgress func(done, total int64)) (*DownloadFileResult, error) {
	if err := e.usable(src); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = DefaultWebFileMaxBytes
	}
	t := e.task(ctx, src)
	a, err := t.address(rawURL, withBase(b.URL), withData(b))
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".download-*.part")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	if s, ok := text.DataURI(a.plain); ok {
		raw, derr := text.Base64Decode(s)
		if derr != nil {
			return nil, derr
		}
		if int64(len(raw)) > maxBytes {
			return nil, &net.BodyTooLargeError{Limit: maxBytes}
		}
		written := 0
		for written < len(raw) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := 32 << 10
			if len(raw)-written < n {
				n = len(raw) - written
			}
			if _, err := tmp.Write(raw[written : written+n]); err != nil {
				return nil, err
			}
			written += n
			if onProgress != nil {
				onProgress(int64(written), int64(len(raw)))
			}
		}
	} else {
		q, rerr := a.request()
		if rerr != nil {
			return nil, rerr
		}
		q.MaxBytes = maxBytes
		q.AllowBadCert = src.AllowBadCert
		if strings.TrimSpace(src.URL) == "" {
			q.UseCookies = false
		} else {
			q.CookieDomain = src.URL
		}
		var res *net.Response
		var derr error
		t.idle(func() {
			resume := host.PauseTimeout(t.ctx)
			release, acqErr := e.Net.Limiter.Acquire(t.ctx, src.URL, src.ConcurrentRate)
			resume()
			if acqErr != nil {
				derr = acqErr
				return
			}
			defer release()
			res, derr = e.Net.Download(t.ctx, q, tmp, onProgress)
		})
		if derr != nil {
			return nil, derr
		}
		if res == nil || !res.OK() {
			status := 0
			if res != nil {
				status = res.Status
			}
			return nil, fmt.Errorf("下载文件失败：HTTP %d", status)
		}
	}
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	st, err := tmp.Stat()
	if err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return nil, err
	}
	return &DownloadFileResult{Path: dstPath, Size: st.Size()}, nil
}
