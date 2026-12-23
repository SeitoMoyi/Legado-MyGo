package backup

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ErrFileTooLarge is returned when a WebDAV file exceeds the caller's byte limit.
var ErrFileTooLarge = errors.New("WebDAV 文件大小超过限制")

// FileEntry is a file or folder in a WebDAV folder listing or stat result.
type FileEntry struct {
	Name       string
	URL        string
	Size       int64
	LastModify time.Time
	IsDir      bool
}

// NewFileWebDAVClient builds a client for general WebDAV file operations. It
// follows the same redirect, certificate and Authorization rules as backups,
// but permits servers with no username or password.
func NewFileWebDAVClient(cfg WebDAVConfig) (*WebDAVClient, error) {
	raw := strings.TrimSpace(cfg.URL)
	if raw == "" {
		return nil, ErrWebDAVURL
	}
	norm, err := NormalizeWebDAVURL(raw)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(norm)
	if err != nil {
		return nil, ErrWebDAVURL
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	dialer := cfg.Dial
	if dialer == nil {
		d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		dialer = d.DialContext
	}
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         dialer,
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConns:        8,
		IdleConnTimeout:     60 * time.Second,
	}
	hc := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return ErrTooManyRedirects
			}
			if len(via) > 0 && !sameOriginHost(via[0].URL, req.URL) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
	return &WebDAVClient{
		baseURL:    u,
		subDir:     cleanSubDir(cfg.SubDir),
		account:    strings.TrimSpace(cfg.Account),
		password:   cfg.Password,
		deviceName: strings.TrimSpace(cfg.DeviceName),
		httpClient: hc,
		timeout:    timeout,
	}, nil
}

// BaseDirURL returns the configured WebDAV root (base URL plus SubDir).
func (c *WebDAVClient) BaseDirURL() string { return c.backupRootURL() }

// DefaultBooksDirURL returns the books/ folder Android uses on default WebDAV.
func (c *WebDAVClient) DefaultBooksDirURL() string { return c.backupRootURL() + "books/" }

func (c *WebDAVClient) mkcolDir(ctx context.Context, dirURL string) error {
	u, err := url.Parse(dirURL)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	u.RawPath = ""
	return c.mkcol(ctx, u.String())
}

// EnsureDir creates dirURL and any missing parent directories below the server
// root. It succeeds when the directory already exists.
func (c *WebDAVClient) EnsureDir(ctx context.Context, dirURL string) error {
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()
	u, err := url.Parse(dirURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ErrWebDAVURL
	}
	segments := strings.Split(strings.Trim(path.Clean(u.Path), "/"), "/")
	cur := ""
	var lastErr error
	for _, seg := range segments {
		if seg == "" || seg == "." {
			continue
		}
		cur += "/" + seg
		mu := *u
		mu.Path = cur + "/"
		mu.RawPath = ""
		mu.RawQuery = ""
		mu.Fragment = ""
		if err := c.mkcol(ctx, mu.String()); err != nil {
			var se *WebDAVStatusError
			if errors.As(err, &se) && se.Code == http.StatusUnauthorized {
				return err
			}
			lastErr = err
		}
	}
	entry, err := c.statFileNoTimeout(ctx, dirURLString(u))
	if err == nil && entry != nil && entry.IsDir {
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	if err != nil {
		return err
	}
	return statusError(http.StatusNotFound)
}

func dirURLString(u *url.URL) string {
	v := *u
	v.Path = path.Clean(v.Path) + "/"
	v.RawPath = ""
	v.RawQuery = ""
	v.Fragment = ""
	return v.String()
}

// ListDir lists the direct children of dirURL. A folder without trailing slash
// in dirURL is normalized before listing.
func (c *WebDAVClient) ListDir(ctx context.Context, dirURL string) ([]FileEntry, error) {
	u, err := url.Parse(dirURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, ErrWebDAVURL
	}
	dirURL = dirURLString(u)
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()
	items, err := c.propfindRaw(ctx, dirURL, "1")
	if err != nil {
		return nil, err
	}
	out := make([]FileEntry, 0, len(items))
	for _, it := range items {
		fe, ok := childEntry(dirURL, it)
		if ok {
			out = append(out, fe)
		}
	}
	return out, nil
}

// StatFile returns the metadata of fileURL, or (nil, nil) when the server
// answers 404. Directory URLs and file URLs are both accepted.
func (c *WebDAVClient) StatFile(ctx context.Context, fileURL string) (*FileEntry, error) {
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()
	entry, err := c.statFileNoTimeout(ctx, fileURL)
	if err != nil {
		var se *WebDAVStatusError
		if errors.As(err, &se) && se.Code == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	return entry, nil
}

func (c *WebDAVClient) statFileNoTimeout(ctx context.Context, fileURL string) (*FileEntry, error) {
	u, err := url.Parse(fileURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, ErrWebDAVURL
	}
	clean := *u
	clean.RawPath = ""
	clean.Fragment = ""
	clean.RawQuery = ""
	items, err := c.propfindRaw(ctx, clean.String(), "0")
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		name := displayOrBaseName(it.displayName, clean.Path)
		if !SafeBaseName(name) {
			continue
		}
		if it.isDir && !strings.HasSuffix(clean.Path, "/") {
			clean.Path += "/"
		}
		return &FileEntry{Name: name, URL: clean.String(), Size: it.size, LastModify: it.lastModified, IsDir: it.isDir}, nil
	}
	return nil, nil
}

// SafeBaseName reports whether name is a plain file or folder name that cannot
// escape its parent directory.
func SafeBaseName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, "/\\") || strings.ContainsRune(name, 0) {
		return false
	}
	return filepath.Base(name) == name
}

type rawPropItem struct {
	href         string
	displayName  string
	size         int64
	lastModified time.Time
	isDir        bool
}

func (c *WebDAVClient) propfindRaw(ctx context.Context, targetURL, depth string) ([]rawPropItem, error) {
	req, err := c.newRequest(ctx, "PROPFIND", targetURL, strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, statusError(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, friendlyWebDAVError(err)
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []rawPropItem
	var inResp, inProp, inResource bool
	var cur rawPropItem
	var tag string
	var textBuf strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &WebDAVListError{Err: err}
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch strings.ToLower(t.Name.Local) {
			case "response":
				inResp = true
				cur = rawPropItem{}
			case "prop":
				inProp = true
			case "resourcetype":
				if inProp {
					inResource = true
				}
			case "collection":
				if inResource {
					cur.isDir = true
				}
			case "href", "displayname", "getcontentlength", "getlastmodified":
				if inResp {
					tag = strings.ToLower(t.Name.Local)
					textBuf.Reset()
				}
			}
		case xml.CharData:
			if tag != "" {
				textBuf.Write(t)
			}
		case xml.EndElement:
			localName := strings.ToLower(t.Name.Local)
			if localName == tag {
				val := strings.TrimSpace(textBuf.String())
				switch tag {
				case "href":
					cur.href = val
				case "displayname":
					cur.displayName = val
				case "getcontentlength":
					cur.size, _ = strconv.ParseInt(val, 10, 64)
				case "getlastmodified":
					if tm, err := http.ParseTime(val); err == nil {
						cur.lastModified = tm
					} else if tm, err := time.Parse(time.RFC3339, val); err == nil {
						cur.lastModified = tm
					}
				}
				tag = ""
			}
			switch localName {
			case "resourcetype":
				inResource = false
			case "prop":
				inProp = false
			case "response":
				inResp = false
				if cur.href != "" {
					out = append(out, cur)
				}
			}
		}
	}
	return out, nil
}

// rawHrefParts splits scheme/authority from path without splitting on raw
// '#' or '%' that some WebDAV servers emit unencoded.
func rawHrefParts(href string) (hostPart, pathPart string) {
	h := strings.TrimSpace(href)
	if i := strings.Index(h, "://"); i >= 0 {
		rest := h[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			return rest[:j], rest[j:]
		}
		return rest, "/"
	}
	if strings.HasPrefix(h, "//") {
		rest := h[2:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			return rest[:j], rest[j:]
		}
		return rest, "/"
	}
	return "", h
}

func childEntry(dirURL string, it rawPropItem) (FileEntry, bool) {
	baseU, err := url.Parse(dirURL)
	if err != nil {
		return FileEntry{}, false
	}
	baseDir := path.Clean(baseU.Path)
	hrefHost, rawPath := rawHrefParts(it.href)
	if hrefHost != "" && !strings.EqualFold(hrefHost, baseU.Host) {
		return FileEntry{}, false
	}
	decPath := rawPath
	// RFC 4918 servers send percent-encoded hrefs. Servers that emit raw
	// non-ASCII, spaces or '#' in href have not encoded '%' either, so
	// unescaping those would corrupt names such as "100%.txt" or "a%20b.txt".
	if isPureASCIIHref(rawPath) && !strings.ContainsAny(rawPath, " #") {
		if un, uerr := url.PathUnescape(rawPath); uerr == nil {
			decPath = un
		}
	}
	cleanDec := path.Clean(decPath)
	if cleanDec == "/" || path.Dir(cleanDec) != baseDir {
		return FileEntry{}, false
	}
	fallbackName := path.Base(cleanDec)
	name := displayOrBaseName(it.displayName, cleanDec)
	if !SafeBaseName(fallbackName) {
		return FileEntry{}, false
	}
	if !SafeBaseName(name) {
		name = fallbackName
	}
	u := *baseU
	u.Path = cleanDec
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	isDir := it.isDir || strings.HasSuffix(rawPath, "/")
	if isDir {
		u.Path += "/"
	}
	return FileEntry{Name: name, URL: u.String(), Size: it.size, LastModify: it.lastModified, IsDir: isDir}, true
}

func isPureASCIIHref(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func displayOrBaseName(displayName, cleanPath string) string {
	dn := strings.TrimSpace(displayName)
	if dn != "" {
		if strings.Contains(dn, "%") {
			if un, err := url.PathUnescape(dn); err == nil {
				dn = un
			}
		}
		if SafeBaseName(dn) {
			return dn
		}
	}
	return path.Base(cleanPath)
}

// stallContext ends ctx when touch is not called for d. A large book on a slow
// line may take many minutes, so the whole transfer has no limit.
func stallContext(ctx context.Context, d time.Duration) (_ context.Context, touch func(), stop func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	t := time.AfterFunc(d, func() { cancel(ErrWebDAVTimeout) })
	return ctx, func() { t.Reset(d) }, func() { t.Stop(); cancel(nil) }
}

// DownloadFile streams fileURL to destPath atomically through a temporary file
// in the same directory. On error, size overflow or cancellation, no partial
// destination is left behind. Progress may be nil.
func (c *WebDAVClient) DownloadFile(ctx context.Context, fileURL, destPath string, maxBytes int64, progress func(done, total int64)) error {
	ctx, touch, stop := stallContext(ctx, c.timeout)
	defer stop()

	req, err := c.newRequest(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return statusError(resp.StatusCode)
	}
	total := resp.ContentLength
	if maxBytes > 0 && total > maxBytes {
		return ErrFileTooLarge
	}

	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".webdav-dl-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	defer cleanup()

	buf := make([]byte, 32*1024)
	var written int64
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		nr, rerr := resp.Body.Read(buf)
		if nr > 0 {
			touch()
			written += int64(nr)
			if maxBytes > 0 && written > maxBytes {
				return ErrFileTooLarge
			}
			if _, err := tmp.Write(buf[:nr]); err != nil {
				return err
			}
			if progress != nil {
				progress(written, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return friendlyWebDAVError(rerr)
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}
	return nil
}

type progressReader struct {
	r     io.Reader
	total int64
	done  int64
	fn    func(done, total int64)
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 {
		pr.done += int64(n)
		pr.fn(pr.done, pr.total)
	}
	return n, err
}

// UploadFile streams localPath to fileURL with a byte limit and progress.
// Missing parent folders (HTTP 409/404 on PUT) are created once and retried.
func (c *WebDAVClient) UploadFile(ctx context.Context, fileURL, localPath string, maxBytes int64, progress func(done, total int64)) error {
	st, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return ErrUploadNotFile
	}
	if maxBytes > 0 && st.Size() > maxBytes {
		return ErrFileTooLarge
	}
	ctx, touch, stop := stallContext(ctx, c.timeout)
	defer stop()
	report := func(done, total int64) {
		touch()
		if progress != nil {
			progress(done, total)
		}
	}

	u, err := url.Parse(fileURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ErrWebDAVURL
	}
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	target := u.String()

	code, err := c.putFileOnce(ctx, target, localPath, st.Size(), report)
	if err != nil {
		return err
	}
	if code == http.StatusConflict || code == http.StatusNotFound {
		parentURL := *u
		parentURL.Path = path.Dir(u.Path) + "/"
		parentURL.RawPath = ""
		dirURL := parentURL.String()
		if err := c.EnsureDir(ctx, dirURL); err != nil {
			return err
		}
		code, err = c.putFileOnce(ctx, target, localPath, st.Size(), report)
		if err != nil {
			return err
		}
	}
	if code >= 200 && code < 300 {
		return nil
	}
	return statusError(code)
}

// ErrUploadNotFile means a folder was passed where a local file was expected.
var ErrUploadNotFile = errors.New("不能上传文件夹")

func (c *WebDAVClient) putFileOnce(ctx context.Context, target, localPath string, size int64, progress func(done, total int64)) (int, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	body := &progressReader{r: f, total: size, fn: progress}
	req, err := c.newRequest(ctx, http.MethodPut, target, body)
	if err != nil {
		return 0, err
	}
	req.ContentLength = size
	req.GetBody = func() (io.ReadCloser, error) {
		return os.Open(localPath)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, context.Cause(ctx)
		}
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}
