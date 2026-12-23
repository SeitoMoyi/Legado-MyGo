package backup

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// DefaultWebDAVURL is Jianguoyun's default WebDAV endpoint.
	DefaultWebDAVURL = "https://dav.jianguoyun.com/dav/"
	// DefaultWebDAVSubDir is Android Legado's default backup directory.
	DefaultWebDAVSubDir = "legado"

	defaultRequestTimeout  = 30 * time.Second
	defaultTransferTimeout = 180 * time.Second
	maxDownloadBytes       = 128 * 1024 * 1024
)

// WebDAVConfig holds connection parameters for a WebDAV server.
type WebDAVConfig struct {
	URL        string
	Account    string
	Password   string
	SubDir     string
	DeviceName string
	Timeout    time.Duration
	// Dial overrides TCP dialing (used by tests to stay on loopback).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// RemoteFile describes one file returned by PROPFIND.
type RemoteFile struct {
	Name       string
	Path       string
	Size       int64
	LastModify time.Time
	IsDir      bool
}

// WebDAVClient performs WebDAV operations without sharing book-source cookies.
type WebDAVClient struct {
	baseURL    *url.URL
	subDir     string
	account    string
	password   string
	deviceName string
	httpClient *http.Client
	timeout    time.Duration
}

// NormalizeWebDAVURL converts dav/davs schemes and guarantees a trailing slash.
func NormalizeWebDAVURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = DefaultWebDAVURL
	}
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "davs://"):
		s = "https://" + s[len("davs://"):]
	case strings.HasPrefix(lower, "dav://"):
		s = "http://" + s[len("dav://"):]
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", ErrWebDAVURL
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", ErrWebDAVURL
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	return u.String(), nil
}

// BackupFileName builds the backup archive name matching Android Backup.kt.
func BackupFileName(t time.Time, deviceName string, onlyLatest bool) string {
	if onlyLatest {
		return "backup.zip"
	}
	date := t.Format("2006-01-02")
	dev := strings.TrimSpace(normalizeFileName(deviceName))
	if dev == "" {
		return fmt.Sprintf("backup%s.zip", date)
	}
	return fmt.Sprintf("backup%s-%s.zip", date, dev)
}

func cleanSubDir(sub string) string {
	s := strings.Trim(strings.TrimSpace(sub), "/")
	if s == "" || s == "." {
		return ""
	}
	parts := strings.Split(s, "/")
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			continue
		}
		clean = append(clean, p)
	}
	return strings.Join(clean, "/")
}

// NewWebDAVClient validates cfg and returns a reusable client.
func NewWebDAVClient(cfg WebDAVConfig) (*WebDAVClient, error) {
	norm, err := NormalizeWebDAVURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Account) == "" || cfg.Password == "" {
		return nil, ErrWebDAVNotConfigured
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
		// Strip Authorization on cross-host redirects.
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

func sameOriginHost(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (c *WebDAVClient) backupRootURL() string {
	u := *c.baseURL
	if c.subDir != "" {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + c.subDir + "/"
	}
	return u.String()
}

func (c *WebDAVClient) progressDirURL() string {
	return c.backupRootURL() + "bookProgress/"
}

func (c *WebDAVClient) backupFileURL(name string) string {
	return c.backupRootURL() + url.PathEscape(name)
}

func (c *WebDAVClient) progressFileURL(fileName string) string {
	return c.progressDirURL() + progressURLSegment(fileName)
}

func (c *WebDAVClient) withTimeout(ctx context.Context, transfer bool) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	d := c.timeout
	if transfer && d < defaultTransferTimeout && d == defaultRequestTimeout {
		d = defaultTransferTimeout
	}
	return context.WithTimeout(ctx, d)
}

func (c *WebDAVClient) newRequest(ctx context.Context, method, target string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	// Addresses also come from book origins in restored backups: the password
	// only ever goes to the server it was entered for.
	if c.account+c.password != "" && sameOriginHost(c.baseURL, req.URL) {
		req.SetBasicAuth(c.account, c.password)
	}
	return req, nil
}

func (c *WebDAVClient) do(req *http.Request) (*http.Response, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, friendlyWebDAVError(err)
	}
	return resp, nil
}

func friendlyWebDAVError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrWebDAVTimeout
	}
	if errors.Is(err, ErrTooManyRedirects) {
		return ErrTooManyRedirects
	}
	var certErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	if errors.As(err, &certErr) || errors.As(err, &hostErr) || errors.As(err, &invalidErr) ||
		strings.Contains(strings.ToLower(err.Error()), "x509:") ||
		strings.Contains(strings.ToLower(err.Error()), "certificate") {
		return ErrWebDAVCert
	}
	return ErrWebDAVConnect
}

func statusError(code int) error { return &WebDAVStatusError{Code: code} }

// EnsureDirs creates <subDir>/ and <subDir>/bookProgress/ if missing.
func (c *WebDAVClient) EnsureDirs(ctx context.Context) error {
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()

	// Create each segment of subDir if needed.
	if c.subDir != "" {
		cur := strings.TrimRight(c.baseURL.String(), "/")
		for _, seg := range strings.Split(c.subDir, "/") {
			cur = strings.TrimRight(cur, "/") + "/" + url.PathEscape(seg) + "/"
			if err := c.mkcol(ctx, cur); err != nil {
				return err
			}
		}
	}
	return c.mkcol(ctx, c.progressDirURL())
}

func (c *WebDAVClient) mkcol(ctx context.Context, dirURL string) error {
	req, err := c.newRequest(ctx, "MKCOL", dirURL, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent,
		http.StatusMovedPermanently, http.StatusFound, http.StatusMethodNotAllowed:
		return nil
	default:
		return statusError(resp.StatusCode)
	}
}

// ListBackups lists backup* files in the backup root directory, newest first.
func (c *WebDAVClient) ListBackups(ctx context.Context) ([]RemoteFile, error) {
	items, err := c.propfind(ctx, c.backupRootURL())
	if err != nil {
		return nil, err
	}
	out := make([]RemoteFile, 0, len(items))
	for _, it := range items {
		if it.IsDir {
			continue
		}
		if strings.HasPrefix(it.Name, "backup") {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return compareNaturalDesc(out[i].Name, out[j].Name)
	})
	return out, nil
}

// ListProgressFiles lists JSON files in bookProgress/.
func (c *WebDAVClient) ListProgressFiles(ctx context.Context) ([]RemoteFile, error) {
	items, err := c.propfind(ctx, c.progressDirURL())
	if err != nil {
		return nil, err
	}
	out := make([]RemoteFile, 0, len(items))
	for _, it := range items {
		if !it.IsDir && strings.HasSuffix(it.Name, ".json") {
			out = append(out, it)
		}
	}
	return out, nil
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:">
  <d:prop>
    <d:displayname/>
    <d:getcontentlength/>
    <d:getlastmodified/>
    <d:resourcetype/>
  </d:prop>
</d:propfind>`

func (c *WebDAVClient) propfind(ctx context.Context, dirURL string) ([]RemoteFile, error) {
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()

	req, err := c.newRequest(ctx, "PROPFIND", dirURL, strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, friendlyWebDAVError(err)
	}
	return parsePropfindXML(body, dirURL)
}

func parsePropfindXML(data []byte, requestURL string) ([]RemoteFile, error) {
	reqU, _ := url.Parse(requestURL)
	reqPath := ""
	if reqU != nil {
		reqPath = strings.TrimRight(reqU.Path, "/")
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []RemoteFile
	var (
		inResponse   bool
		inProp       bool
		inResource   bool
		cur          RemoteFile
		curTag       string
		textBuf      strings.Builder
		href         string
		displayName  string
		contentLen   string
		lastModified string
	)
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
			local := strings.ToLower(t.Name.Local)
			switch local {
			case "response":
				inResponse = true
				cur = RemoteFile{}
				href, displayName, contentLen, lastModified = "", "", "", ""
			case "prop":
				if inResponse {
					inProp = true
				}
			case "resourcetype":
				if inProp {
					inResource = true
				}
			case "collection":
				if inResource {
					cur.IsDir = true
				}
			case "href", "displayname", "getcontentlength", "getlastmodified":
				if inResponse {
					curTag = local
					textBuf.Reset()
				}
			}
		case xml.CharData:
			if curTag != "" {
				textBuf.Write(t)
			}
		case xml.EndElement:
			local := strings.ToLower(t.Name.Local)
			if local == curTag {
				val := strings.TrimSpace(textBuf.String())
				switch curTag {
				case "href":
					href = val
				case "displayname":
					displayName = val
				case "getcontentlength":
					contentLen = val
				case "getlastmodified":
					lastModified = val
				}
				curTag = ""
			}
			switch local {
			case "resourcetype":
				inResource = false
			case "prop":
				inProp = false
			case "response":
				inResponse = false
				if href == "" {
					continue
				}
				cleanPath := href
				if hu, err := url.Parse(href); err == nil {
					// hu.Path is already percent-decoded once.
					cleanPath = hu.Path
				}
				if strings.HasSuffix(href, "/") {
					cur.IsDir = true
				}
				if strings.TrimRight(cleanPath, "/") == reqPath {
					continue
				}
				cur.Path = cleanPath
				if displayName != "" {
					cur.Name = displayName
				} else {
					cur.Name = path.Base(strings.TrimRight(cleanPath, "/"))
				}
				if contentLen != "" {
					cur.Size, _ = strconv.ParseInt(contentLen, 10, 64)
				}
				if lastModified != "" {
					if tm, err := http.ParseTime(lastModified); err == nil {
						cur.LastModify = tm
					} else if tm, err := time.Parse(time.RFC3339, lastModified); err == nil {
						cur.LastModify = tm
					}
				}
				out = append(out, cur)
			}
		}
	}
	return out, nil
}

// UploadBackup uploads a ZIP archive to the backup root directory.
func (c *WebDAVClient) UploadBackup(ctx context.Context, name string, data []byte) error {
	ctx, cancel := c.withTimeout(ctx, true)
	defer cancel()

	req, err := c.newRequest(ctx, http.MethodPut, c.backupFileURL(name), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/zip")
	req.ContentLength = int64(len(data))

	resp, err := c.do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return statusError(resp.StatusCode)
}

// DownloadBackup fetches a backup archive by file name.
func (c *WebDAVClient) DownloadBackup(ctx context.Context, name string) ([]byte, error) {
	ctx, cancel := c.withTimeout(ctx, true)
	defer cancel()

	req, err := c.newRequest(ctx, http.MethodGet, c.backupFileURL(name), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return nil, friendlyWebDAVError(err)
	}
	if len(data) > maxDownloadBytes {
		return nil, ErrWebDAVFileTooLarge
	}
	return data, nil
}

// UploadProgress writes a BookProgress JSON file to bookProgress/.
func (c *WebDAVClient) UploadProgress(ctx context.Context, p BookProgress) error {
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()

	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	code, err := c.putProgress(ctx, ProgressFileName(p.Name, p.Author), data)
	// The folder may be gone, or never made when the settings were restored.
	if err == nil && (code == http.StatusConflict || code == http.StatusNotFound) {
		if err := c.EnsureDirs(ctx); err != nil {
			return err
		}
		code, err = c.putProgress(ctx, ProgressFileName(p.Name, p.Author), data)
	}
	if err != nil {
		return err
	}
	if code >= 200 && code < 300 {
		return nil
	}
	return statusError(code)
}

func (c *WebDAVClient) putProgress(ctx context.Context, fileName string, data []byte) (int, error) {
	req, err := c.newRequest(ctx, http.MethodPut, c.progressFileURL(fileName), bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.ContentLength = int64(len(data))
	resp, err := c.do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// DownloadProgress fetches a book's remote progress. Returns (nil, nil) if not found.
func (c *WebDAVClient) DownloadProgress(ctx context.Context, name, author string) (*BookProgress, error) {
	fileName := ProgressFileName(name, author)
	return c.DownloadProgressFile(ctx, fileName)
}

// DownloadProgressFile fetches a progress JSON by its encoded file name.
func (c *WebDAVClient) DownloadProgressFile(ctx context.Context, fileName string) (*BookProgress, error) {
	ctx, cancel := c.withTimeout(ctx, false)
	defer cancel()

	req, err := c.newRequest(ctx, http.MethodGet, c.progressFileURL(fileName), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1*1024*1024))
	if err != nil {
		return nil, friendlyWebDAVError(err)
	}
	var p BookProgress
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, ErrProgressFormat
	}
	return &p, nil
}

// compareNaturalDesc orders strings in descending natural order (newer dates first).
func compareNaturalDesc(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := unicode.IsDigit(rune(a[ia]))
		db := unicode.IsDigit(rune(b[ib]))
		if da && db {
			ja := ia
			for ja < len(a) && unicode.IsDigit(rune(a[ja])) {
				ja++
			}
			jb := ib
			for jb < len(b) && unicode.IsDigit(rune(b[jb])) {
				jb++
			}
			na, errA := strconv.ParseInt(a[ia:ja], 10, 64)
			nb, errB := strconv.ParseInt(b[ib:jb], 10, 64)
			if errA == nil && errB == nil && na != nb {
				return na > nb
			}
			if a[ia:ja] != b[ib:jb] {
				return a[ia:ja] > b[ib:jb]
			}
			ia, ib = ja, jb
			continue
		}
		if a[ia] != b[ib] {
			return a[ia] > b[ib]
		}
		ia++
		ib++
	}
	return len(a) > len(b)
}
