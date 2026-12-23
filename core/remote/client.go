package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

// DefaultMaxBookBytes is the default per-file download/upload size limit (256 MB).
const DefaultMaxBookBytes int64 = 256 << 20

var (
	// ErrBadFileName means a server-supplied name is not a plain file name.
	ErrBadFileName = errors.New("文件名不合法，已拒绝保存")
	// ErrNotLocalBook means upload was asked for a book that is not local.
	ErrNotLocalBook = errors.New("只能上传本地书籍")
	// ErrNotConfigured means default WebDAV lacks account or password.
	ErrNotConfigured = backup.ErrWebDAVNotConfigured
	// ErrNoBookDir means no local book directory was configured for downloads.
	ErrNoBookDir = errors.New("没有设置书籍保存位置")
)

// Client talks to one WebDAV book folder using core/backup's WebDAV transport
// rules (Authorization, cross-host redirect stripping, certificate checks).
type Client struct {
	dav     *backup.WebDAVClient
	RootURL string
	// ServerID is DefaultServerID for the default WebDAV backup account (so
	// origins omit serverID like Android) or a custom Server.ID.
	ServerID int64
	MaxBytes int64
}

// NewClient creates a client rooted at rootURL. When rootURL is blank, Android's
// default books folder (<base><subDir>books/) is used.
func NewClient(cfg backup.WebDAVConfig, rootURL string, serverID int64) (*Client, error) {
	dav, err := backup.NewFileWebDAVClient(cfg)
	if err != nil {
		return nil, err
	}
	root := strings.TrimSpace(rootURL)
	if root == "" {
		root = dav.DefaultBooksDirURL()
	} else {
		root, err = backup.NormalizeWebDAVURL(root)
		if err != nil {
			return nil, err
		}
	}
	return &Client{dav: dav, RootURL: root, ServerID: serverID, MaxBytes: DefaultMaxBookBytes}, nil
}

// NewDefaultClient creates a client for the default WebDAV account's books/ folder.
func NewDefaultClient(cfg backup.WebDAVConfig) (*Client, error) {
	return NewClient(cfg, "", DefaultServerID)
}

// DefaultWebDAVConfig reads the default WebDAV connection settings saved by the
// backup screen. Password is read from host.Secrets.
func DefaultWebDAVConfig(db *store.Store, sec host.Secrets) (backup.WebDAVConfig, error) {
	if db == nil {
		return backup.WebDAVConfig{}, backup.ErrDatabaseNotOpen
	}
	rawURL, _, err := db.Setting(model.SettingWebDAVURL)
	if err != nil {
		return backup.WebDAVConfig{}, err
	}
	if strings.TrimSpace(rawURL) == "" {
		rawURL = backup.DefaultWebDAVURL
	}
	acct, _, err := db.Setting(model.SettingWebDAVAccount)
	if err != nil {
		return backup.WebDAVConfig{}, err
	}
	subDir, ok, err := db.Setting(model.SettingWebDAVDir)
	if err != nil {
		return backup.WebDAVConfig{}, err
	}
	if !ok {
		subDir = backup.DefaultWebDAVSubDir
	}
	dev, _, _ := db.Setting(model.SettingWebDAVDeviceName)
	pw := ""
	if sec != nil {
		pw, _ = sec.Secret(backup.WebDAVPasswordSecretKey)
	}
	return backup.WebDAVConfig{
		URL:        rawURL,
		Account:    acct,
		Password:   pw,
		SubDir:     subDir,
		DeviceName: dev,
	}, nil
}

// ClientForServer builds a Client for serverID: DefaultServerID uses the saved
// WebDAV backup settings, anything else loads a saved custom Server. Passwords
// come only from host.Secrets.
func ClientForServer(db *store.Store, sec host.Secrets, serverID int64, dial func(context.Context, string, string) (net.Conn, error), timeout time.Duration) (*Client, error) {
	var cfg backup.WebDAVConfig
	var root string
	if serverID == DefaultServerID {
		var err error
		cfg, err = DefaultWebDAVConfig(db, sec)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(cfg.Account) == "" || cfg.Password == "" {
			return nil, ErrNotConfigured
		}
	} else {
		srv, err := FindServer(db, serverID)
		if err != nil {
			return nil, err
		}
		if srv == nil {
			return nil, ErrServerNotFound
		}
		cfg = backup.WebDAVConfig{URL: srv.URL, Account: srv.Username, Password: ServerPassword(sec, serverID)}
		root = srv.URL
	}
	cfg.Dial = dial
	cfg.Timeout = timeout
	return NewClient(cfg, root, serverID)
}

// ClientForRemoteURL builds a client able to fetch a webDav:: URL (or bare URL
// with CustomUrl serverID attribute). When the origin names a saved custom
// server, its credentials are used; otherwise the default WebDAV client is used
// (Android's WebDav.fromPath fallback).
func ClientForRemoteURL(db *store.Store, sec host.Secrets, rawOrOrigin string, dial func(context.Context, string, string) (net.Conn, error), timeout time.Duration) (*Client, error) {
	s := strings.TrimSpace(rawOrOrigin)
	if strings.HasPrefix(s, WebDavTag) {
		_, id, _ := ParseOrigin(s)
		if id != DefaultServerID && id != 0 {
			srv, err := FindServer(db, id)
			if err == nil && srv != nil {
				return ClientForServer(db, sec, id, dial, timeout)
			}
		}
	}
	return ClientForServer(db, sec, DefaultServerID, dial, timeout)
}

func (c *Client) maxBytes() int64 {
	if c.MaxBytes > 0 {
		return c.MaxBytes
	}
	return DefaultMaxBookBytes
}

// List lists the supported books and folders directly inside folderURL. An
// empty folderURL lists RootURL. A missing folder is created (or reported as an
// empty list if creation fails but the folder stays absent), never an opaque
// error. Non-book files are filtered through local.IsSupportedFile.
func (c *Client) List(ctx context.Context, folderURL string) ([]*Book, error) {
	target := strings.TrimSpace(folderURL)
	if target == "" {
		target = c.RootURL
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, backup.ErrWebDAVURL
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
		u.RawPath = ""
	}
	dirURL := u.String()

	entries, err := c.dav.ListDir(ctx, dirURL)
	if err != nil {
		if !isStatus(err, http.StatusNotFound) {
			return nil, err
		}
		// A missing folder (typically books/) is created or shown as empty.
		if mkErr := c.dav.EnsureDir(ctx, dirURL); mkErr != nil {
			entries, err = c.dav.ListDir(ctx, dirURL)
			if err != nil {
				if isStatus(err, http.StatusNotFound) {
					return []*Book{}, nil
				}
				return nil, err
			}
		} else {
			entries, err = c.dav.ListDir(ctx, dirURL)
			if err != nil {
				if isStatus(err, http.StatusNotFound) {
					return []*Book{}, nil
				}
				return nil, err
			}
		}
	}

	out := make([]*Book, 0, len(entries))
	for _, e := range entries {
		if e.IsDir {
			p := e.URL
			if !strings.HasSuffix(p, "/") {
				p += "/"
			}
			out = append(out, &Book{
				Filename:    e.Name,
				Path:        p,
				Size:        e.Size,
				LastModify:  e.LastModify.UnixMilli(),
				ContentType: "folder",
				IsDir:       true,
			})
			continue
		}
		if !local.IsSupportedFile(e.Name) {
			continue
		}
		out = append(out, &Book{
			Filename:    e.Name,
			Path:        e.URL,
			Size:        e.Size,
			LastModify:  e.LastModify.UnixMilli(),
			ContentType: FileExt(e.Name),
		})
	}
	return out, nil
}

func isStatus(err error, code int) bool {
	var se *backup.WebDAVStatusError
	return errors.As(err, &se) && se.Code == code
}

// Get returns metadata for one remote file URL (or webDav:: origin). Returns
// (nil, nil) when the remote file does not exist (404).
func (c *Client) Get(ctx context.Context, rawOrOrigin string) (*Book, error) {
	u := CleanRemoteURL(rawOrOrigin)
	e, err := c.dav.StatFile(ctx, u)
	if err != nil || e == nil {
		return nil, err
	}
	return &Book{
		Filename:    e.Name,
		Path:        e.URL,
		Size:        e.Size,
		LastModify:  e.LastModify.UnixMilli(),
		ContentType: FileExt(e.Name),
		IsDir:       e.IsDir,
	}, nil
}

// Download streams a remote file into destDir using its server name. The name
// is verified to stay directly inside destDir. Partial files are never left
// behind by DownloadFile.
func (c *Client) Download(ctx context.Context, b *Book, destDir string, progress func(done, total int64)) (string, error) {
	if b == nil || b.IsDir || !backup.SafeBaseName(b.Filename) {
		return "", ErrBadFileName
	}
	absDir, err := filepath.Abs(destDir)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(absDir, b.Filename)
	if filepath.Dir(dest) != absDir {
		return "", ErrBadFileName
	}
	if err := c.dav.DownloadFile(ctx, b.Path, dest, c.maxBytes(), progress); err != nil {
		return "", err
	}
	return dest, nil
}

// replaceBookFile downloads fileURL and puts it at target only when it can be
// read as a book: a broken upload must not replace a good copy.
func (c *Client) replaceBookFile(ctx context.Context, fileURL, target string, progress func(done, total int64)) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(dir, ".remote-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
		_ = os.Remove(dir) // does nothing unless it is empty
	}()
	tmp := filepath.Join(tmpDir, filepath.Base(target))
	if err := c.dav.DownloadFile(ctx, fileURL, tmp, c.maxBytes(), progress); err != nil {
		return err
	}
	if _, _, err := local.Import(tmp); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// DownloadAndImport downloads a remote book and imports it into db as a local
// book with Android's webDav:: origin. Existing books matching the remote
// origin or file name are updated in place (keeping reading progress and
// settings), and their current file is only replaced after a complete download.
func (c *Client) DownloadAndImport(ctx context.Context, db *store.Store, rb *Book, userDataDir string, progress func(done, total int64)) (*model.Book, error) {
	if db == nil {
		return nil, backup.ErrDatabaseNotOpen
	}
	if rb == nil || rb.IsDir || !backup.SafeBaseName(rb.Filename) {
		return nil, ErrBadFileName
	}
	if !local.IsSupportedFile(rb.Filename) {
		return nil, &local.UnsupportedFormatError{Ext: filepath.Ext(rb.Filename)}
	}
	books, err := db.Books()
	if err != nil {
		return nil, err
	}
	var existing *model.Book
	for _, b := range books {
		if b == nil || !local.IsLocal(b) {
			continue
		}
		if u := RemoteOriginOf(b); u != "" && u == rb.Path {
			existing = b
			break
		}
		if existing == nil && b.OriginName == rb.Filename {
			existing = b
		}
	}

	var targetPath string
	if existing != nil {
		targetPath = existing.URL
	} else {
		root := strings.TrimSpace(userDataDir)
		if root == "" {
			return nil, ErrNoBookDir
		}
		sum := sha256.Sum256([]byte(rb.Path))
		targetPath = filepath.Join(root, "books", hex.EncodeToString(sum[:6]), rb.Filename)
	}
	if err := c.replaceBookFile(ctx, rb.Path, targetPath, progress); err != nil {
		return nil, err
	}

	book, _, err := local.ImportToStore(db, targetPath)
	if err != nil {
		return nil, err
	}
	book.Origin = OriginURL(rb.Path, c.ServerID)
	book.OriginName = rb.Filename
	book.LastCheckTime = rb.LastModify
	book.Type |= model.BookLocal
	book.CanUpdate = false
	if err := db.SaveBook(book); err != nil {
		return nil, err
	}
	return book, nil
}

// UploadBook uploads a local book's file into RootURL (using OriginName as the
// remote file name like Android) and records its webDav:: origin on the book
// and in SQLite when the book is on the shelf.
func (c *Client) UploadBook(ctx context.Context, db *store.Store, b *model.Book, progress func(done, total int64)) (string, error) {
	if b == nil || !local.IsLocal(b) {
		return "", ErrNotLocalBook
	}
	name := b.OriginName
	if !backup.SafeBaseName(name) {
		name = filepath.Base(b.URL)
	}
	if !backup.SafeBaseName(name) {
		return "", ErrBadFileName
	}
	u, err := url.Parse(c.RootURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", backup.ErrWebDAVURL
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + name
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	putURL := u.String()

	if err := c.dav.UploadFile(ctx, putURL, b.URL, c.maxBytes(), progress); err != nil {
		return "", err
	}
	b.Origin = OriginURL(putURL, c.ServerID)
	b.OriginName = name
	b.LastCheckTime = time.Now().UnixMilli()
	b.Type |= model.BookLocal
	if db != nil {
		saved, err := db.Book(b.URL)
		if err != nil {
			return "", err
		}
		if saved != nil {
			saved.Origin = b.Origin
			saved.OriginName = b.OriginName
			saved.LastCheckTime = b.LastCheckTime
			saved.Type |= model.BookLocal
			if err := db.SaveBook(saved); err != nil {
				return "", err
			}
		}
	}
	return putURL, nil
}

// UpdateStatus reports whether the remote counterpart of a local book exists
// and is newer than its last check time.
type UpdateStatus struct {
	Found  bool
	Newer  bool
	Remote *Book
}

// CheckUpdate compares the remote file's LastModify against book.LastCheckTime,
// as Android's BookInfoViewModel.refreshBook does for webDav:: books.
func (c *Client) CheckUpdate(ctx context.Context, b *model.Book) (*UpdateStatus, error) {
	raw := RemoteOriginOf(b)
	if raw == "" {
		return nil, ErrNotRemoteBook
	}
	rb, err := c.Get(ctx, raw)
	if err != nil {
		return nil, err
	}
	if rb == nil {
		return &UpdateStatus{Found: false}, nil
	}
	return &UpdateStatus{Found: true, Newer: rb.LastModify > b.LastCheckTime, Remote: rb}, nil
}

// UpdateFromRemote downloads the newer remote version over the book's local
// file atomically, refreshes chapters while keeping reading progress/settings,
// and advances LastCheckTime. Returns false when nothing was newer.
func (c *Client) UpdateFromRemote(ctx context.Context, db *store.Store, b *model.Book, progress func(done, total int64)) (bool, error) {
	st, err := c.CheckUpdate(ctx, b)
	if err != nil || st == nil || !st.Found {
		return false, err
	}
	if !st.Newer {
		return false, nil
	}
	abs, err := filepath.Abs(b.URL)
	if err != nil {
		return false, err
	}
	if err := c.replaceBookFile(ctx, st.Remote.Path, abs, progress); err != nil {
		return false, err
	}
	updated, _, err := local.ImportToStore(db, abs)
	if err != nil {
		return false, err
	}
	updated.Origin = b.Origin
	updated.OriginName = b.OriginName
	if updated.OriginName == "" {
		updated.OriginName = st.Remote.Filename
	}
	updated.LastCheckTime = st.Remote.LastModify
	updated.Type |= model.BookLocal
	updated.CanUpdate = false
	if err := db.SaveBook(updated); err != nil {
		return false, err
	}
	b.LastCheckTime = updated.LastCheckTime
	return true, nil
}
