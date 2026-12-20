package testserver

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// WebDAVEntry represents a stored file or directory in FakeWebDAV.
type WebDAVEntry struct {
	Data    []byte
	IsDir   bool
	ModTime time.Time
}

// WebDAVRequest records one HTTP request handled by FakeWebDAV.
type WebDAVRequest struct {
	Method string
	Path   string
	Auth   string
}

// FakeWebDAV is an in-memory local WebDAV server for offline tests.
type FakeWebDAV struct {
	*httptest.Server

	mu            sync.Mutex
	User          string
	Pass          string
	XMLNamespace  string // "D:", "d:", "DAV:", or "" (default xmlns)
	ForceStatus   int    // when non-zero, every request responds with this status
	Delay         time.Duration
	RedirectTo    string // when non-empty, responds 302 to this URL
	entries       map[string]*WebDAVEntry
	requests      []WebDAVRequest
	RequireParent bool // when true, MKCOL/PUT returns 409 if parent dir does not exist
}

// StartWebDAV starts an HTTP FakeWebDAV server requiring user/pass Basic Auth.
func StartWebDAV(user, pass string) *FakeWebDAV {
	return startWebDAV(user, pass, false)
}

// StartWebDAVTLS starts a self-signed HTTPS FakeWebDAV server.
func StartWebDAVTLS(user, pass string) *FakeWebDAV {
	return startWebDAV(user, pass, true)
}

func startWebDAV(user, pass string, tls bool) *FakeWebDAV {
	d := &FakeWebDAV{
		User:          user,
		Pass:          pass,
		XMLNamespace:  "D:",
		RequireParent: true,
		entries: map[string]*WebDAVEntry{
			"/": {IsDir: true, ModTime: time.Now().UTC()},
		},
	}
	if tls {
		d.Server = httptest.NewTLSServer(d)
	} else {
		d.Server = httptest.NewServer(d)
	}
	return d
}

// SetDir ensures a directory exists in the fake server.
func (d *FakeWebDAV) SetDir(p string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p = cleanDAVPath(p)
	d.entries[p] = &WebDAVEntry{IsDir: true, ModTime: time.Now().UTC()}
}

// SetDelay safely updates the artificial response delay.
func (d *FakeWebDAV) SetDelay(delay time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Delay = delay
}

// SetForceStatus safely updates the forced HTTP status code (0 disables).
func (d *FakeWebDAV) SetForceStatus(status int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ForceStatus = status
}

// SetXMLNamespace safely updates the DAV XML namespace prefix.
func (d *FakeWebDAV) SetXMLNamespace(ns string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.XMLNamespace = ns
}

// SetRedirectTo safely updates the redirect target URL.
func (d *FakeWebDAV) SetRedirectTo(target string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.RedirectTo = target
}

// SetFile writes a file directly into the fake server, creating parent dirs.
func (d *FakeWebDAV) SetFile(p string, data []byte, modTime time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p = cleanDAVPath(p)
	d.mkdirAllLocked(path.Dir(p))
	cp := make([]byte, len(data))
	copy(cp, data)
	if modTime.IsZero() {
		modTime = time.Now().UTC()
	}
	d.entries[p] = &WebDAVEntry{Data: cp, IsDir: false, ModTime: modTime.UTC()}
}

// File returns a copy of a stored file if present.
func (d *FakeWebDAV) File(p string) ([]byte, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.entries[cleanDAVPath(p)]
	if !ok || e.IsDir {
		return nil, false
	}
	cp := make([]byte, len(e.Data))
	copy(cp, e.Data)
	return cp, true
}

// HasDir reports whether a directory exists.
func (d *FakeWebDAV) HasDir(p string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.entries[cleanDAVPath(p)]
	return ok && e.IsDir
}

// Requests returns a snapshot of recorded requests.
func (d *FakeWebDAV) Requests() []WebDAVRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]WebDAVRequest, len(d.requests))
	copy(out, d.requests)
	return out
}

// ResetRequests clears the recorded request list.
func (d *FakeWebDAV) ResetRequests() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = nil
}

// ListFiles returns sorted file paths currently stored.
func (d *FakeWebDAV) ListFiles() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for k, e := range d.entries {
		if !e.IsDir {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (d *FakeWebDAV) mkdirAllLocked(dir string) {
	dir = cleanDAVPath(dir)
	if dir == "/" {
		return
	}
	parts := strings.Split(strings.TrimPrefix(dir, "/"), "/")
	cur := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		cur += "/" + part
		if _, ok := d.entries[cur]; !ok {
			d.entries[cur] = &WebDAVEntry{IsDir: true, ModTime: time.Now().UTC()}
		}
	}
}

func cleanDAVPath(p string) string {
	p = path.Clean("/" + strings.TrimSpace(p))
	if p == "" {
		return "/"
	}
	return p
}

func (d *FakeWebDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.requests = append(d.requests, WebDAVRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Auth:   r.Header.Get("Authorization"),
	})
	delay := d.Delay
	forceStatus := d.ForceStatus
	redirectTo := d.RedirectTo
	user, pass := d.User, d.Pass
	d.mu.Unlock()

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	if redirectTo != "" {
		http.Redirect(w, r, redirectTo, http.StatusFound)
		return
	}
	if forceStatus != 0 {
		http.Error(w, http.StatusText(forceStatus), forceStatus)
		return
	}
	if user != "" || pass != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="FakeWebDAV"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
	}

	reqPath := cleanDAVPath(r.URL.Path)
	switch r.Method {
	case "PROPFIND":
		d.handlePropfind(w, r, reqPath)
	case "MKCOL":
		d.handleMkcol(w, reqPath)
	case "PUT":
		d.handlePut(w, r, reqPath)
	case http.MethodGet, http.MethodHead:
		d.handleGet(w, r, reqPath)
	case http.MethodDelete:
		d.handleDelete(w, reqPath)
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

func (d *FakeWebDAV) handlePropfind(w http.ResponseWriter, r *http.Request, reqPath string) {
	d.mu.Lock()
	entry, ok := d.entries[reqPath]
	if !ok {
		d.mu.Unlock()
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	ns := d.XMLNamespace
	depth := r.Header.Get("Depth")
	type item struct {
		href    string
		isDir   bool
		size    int
		modTime time.Time
	}
	items := []item{{
		href:    formatHref(reqPath, entry.IsDir),
		isDir:   entry.IsDir,
		size:    len(entry.Data),
		modTime: entry.ModTime,
	}}
	if entry.IsDir && depth != "0" {
		prefix := reqPath
		if prefix != "/" {
			prefix += "/"
		}
		for p, e := range d.entries {
			if p == reqPath || !strings.HasPrefix(p, prefix) {
				continue
			}
			rest := strings.TrimPrefix(p, prefix)
			if strings.Contains(rest, "/") {
				continue
			}
			items = append(items, item{
				href:    formatHref(p, e.IsDir),
				isDir:   e.IsDir,
				size:    len(e.Data),
				modTime: e.ModTime,
			})
		}
	}
	d.mu.Unlock()

	xmlnsAttr := `xmlns:D="DAV:"`
	tag := func(name string) string { return "D:" + name }
	switch ns {
	case "d:":
		xmlnsAttr = `xmlns:d="DAV:"`
		tag = func(name string) string { return "d:" + name }
	case "DAV:":
		xmlnsAttr = `xmlns:DAV="DAV:"`
		tag = func(name string) string { return "DAV:" + name }
	case "":
		xmlnsAttr = `xmlns="DAV:"`
		tag = func(name string) string { return name }
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	fmt.Fprintf(&b, `<%s %s>`, tag("multistatus"), xmlnsAttr)
	for _, it := range items {
		resType := ""
		if it.isDir {
			resType = fmt.Sprintf("<%s/>", tag("collection"))
		}
		fmt.Fprintf(&b, `<%s><%s>%s</%s><%s><%s><%s>%s</%s><%s>%s</%s><%s>%d</%s></%s><%s>HTTP/1.1 200 OK</%s></%s></%s>`,
			tag("response"),
			tag("href"), xmlEscapeDAV(it.href), tag("href"),
			tag("propstat"),
			tag("prop"),
			tag("resourcetype"), resType, tag("resourcetype"),
			tag("getlastmodified"), it.modTime.UTC().Format(http.TimeFormat), tag("getlastmodified"),
			tag("getcontentlength"), it.size, tag("getcontentlength"),
			tag("prop"),
			tag("status"), tag("status"),
			tag("propstat"),
			tag("response"),
		)
	}
	fmt.Fprintf(&b, `</%s>`, tag("multistatus"))

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, b.String())
}

func (d *FakeWebDAV) handleMkcol(w http.ResponseWriter, reqPath string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.entries[reqPath]; exists {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	parent := path.Dir(reqPath)
	if d.RequireParent {
		pe, ok := d.entries[parent]
		if !ok || !pe.IsDir {
			http.Error(w, "Conflict", http.StatusConflict)
			return
		}
	} else {
		d.mkdirAllLocked(parent)
	}
	d.entries[reqPath] = &WebDAVEntry{IsDir: true, ModTime: time.Now().UTC()}
	w.WriteHeader(http.StatusCreated)
}

func (d *FakeWebDAV) handlePut(w http.ResponseWriter, r *http.Request, reqPath string) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	parent := path.Dir(reqPath)
	if d.RequireParent {
		pe, ok := d.entries[parent]
		if !ok || !pe.IsDir {
			http.Error(w, "Conflict", http.StatusConflict)
			return
		}
	} else {
		d.mkdirAllLocked(parent)
	}
	_, existed := d.entries[reqPath]
	d.entries[reqPath] = &WebDAVEntry{Data: data, IsDir: false, ModTime: time.Now().UTC()}
	if existed {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (d *FakeWebDAV) handleGet(w http.ResponseWriter, r *http.Request, reqPath string) {
	d.mu.Lock()
	entry, ok := d.entries[reqPath]
	if !ok || entry.IsDir {
		d.mu.Unlock()
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	data := make([]byte, len(entry.Data))
	copy(data, entry.Data)
	mod := entry.ModTime
	d.mu.Unlock()

	w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Type", "application/octet-stream")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (d *FakeWebDAV) handleDelete(w http.ResponseWriter, reqPath string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.entries[reqPath]; !ok {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	delete(d.entries, reqPath)
	w.WriteHeader(http.StatusNoContent)
}

func formatHref(p string, isDir bool) string {
	if isDir && p != "/" {
		return p + "/"
	}
	return p
}

func xmlEscapeDAV(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
