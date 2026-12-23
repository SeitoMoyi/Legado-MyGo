// Package remote lists, downloads, uploads and updates books on WebDAV servers.
package remote

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"legado-mygo/core/backup"
	"legado-mygo/core/host"
	"legado-mygo/core/store"
)

const (
	// DefaultServerID is Android's DEFAULT_WEBDAV_ID: use the WebDAV backup account.
	DefaultServerID int64 = -1
	// TypeWebDAV is Android's Server.TYPE.WEBDAV name.
	TypeWebDAV = "WEBDAV"

	// SelectedServerSettingKey stores the chosen server ID in SQLite settings.
	SelectedServerSettingKey = "remoteServerId"
	serversSettingKey        = "remote_servers_v1"

	// MaxServerListBytes caps the stored server list JSON.
	maxServerListBytes = 4 << 20
)

var (
	// ErrServerNotFound means a custom server ID is no longer in the list.
	ErrServerNotFound = errors.New("服务器配置不存在或已删除")
	// ErrSecretsUnavailable means there is nowhere safe to store a password.
	ErrSecretsUnavailable = errors.New("当前环境不支持保存密码到凭据库")
	// ErrServerURL means the server's URL is blank or invalid.
	ErrServerURL = errors.New("请填写有效的 WebDAV 服务器地址")

	serverMu sync.Mutex
)

// Server is a configured WebDAV server. Passwords are never fields on this
// struct: they live only in host.Secrets, never in SQLite or JSON.
type Server struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	URL        string `json:"url"`
	Username   string `json:"username"`
	SortNumber int    `json:"sortNumber"`
}

// ServerSecretKey is the host.Secrets key for a custom server's password.
func ServerSecretKey(id int64) string {
	return "webdav_server_" + strconv.FormatInt(id, 10) + "_password"
}

// Servers lists saved custom servers ordered by SortNumber, then ID.
func Servers(db *store.Store) ([]Server, error) {
	if db == nil {
		return nil, nil
	}
	raw, ok, err := db.Setting(serversSettingKey)
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	if len(raw) > maxServerListBytes {
		return nil, ErrServerURL
	}
	var list []Server
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	out := make([]Server, 0, len(list))
	for _, s := range list {
		if s.Type == "" {
			s.Type = TypeWebDAV
		}
		out = append(out, s)
	}
	sortServers(out)
	return out, nil
}

func sortServers(list []Server) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].SortNumber != list[j].SortNumber {
			return list[i].SortNumber < list[j].SortNumber
		}
		return list[i].ID < list[j].ID
	})
}

// FindServer returns the saved server with id, or nil when it is not present.
func FindServer(db *store.Store, id int64) (*Server, error) {
	list, err := Servers(db)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			s := list[i]
			return &s, nil
		}
	}
	return nil, nil
}

// ServerPassword reads a custom server's password from host.Secrets.
func ServerPassword(sec host.Secrets, id int64) string {
	if sec == nil {
		return ""
	}
	pw, _ := sec.Secret(ServerSecretKey(id))
	return pw
}

// SaveServer inserts or updates a server. When password is non-nil its value is
// stored in host.Secrets; when nil any previously saved password is kept. A
// non-nil password is refused if host.Secrets is unavailable.
func SaveServer(db *store.Store, sec host.Secrets, srv Server, password *string) (Server, error) {
	if db == nil {
		return Server{}, backup.ErrDatabaseNotOpen
	}
	srv.URL = strings.TrimSpace(srv.URL)
	if srv.URL == "" {
		return Server{}, ErrServerURL
	}
	norm, err := backup.NormalizeWebDAVURL(srv.URL)
	if err != nil {
		return Server{}, err
	}
	srv.URL = norm
	srv.Type = TypeWebDAV
	srv.Name = strings.TrimSpace(srv.Name)

	serverMu.Lock()
	defer serverMu.Unlock()

	list, err := Servers(db)
	if err != nil {
		return Server{}, err
	}
	existingIdx := -1
	ids := make(map[int64]bool, len(list)+1)
	for i, s := range list {
		ids[s.ID] = true
		if s.ID == srv.ID {
			existingIdx = i
		}
	}
	if srv.ID == 0 || (existingIdx == -1 && ids[srv.ID]) {
		id := time.Now().UnixMilli()
		if id <= 0 || id == DefaultServerID {
			id = 1
		}
		for ids[id] || id == DefaultServerID {
			id++
		}
		srv.ID = id
	} else if srv.ID == DefaultServerID {
		return Server{}, ErrServerURL
	}

	if password != nil {
		if sec == nil {
			return Server{}, ErrSecretsUnavailable
		}
		if err := sec.SetSecret(ServerSecretKey(srv.ID), *password); err != nil {
			return Server{}, err
		}
	}

	if existingIdx >= 0 {
		list[existingIdx] = srv
	} else {
		list = append(list, srv)
	}
	sortServers(list)
	data, err := json.Marshal(list)
	if err != nil {
		return Server{}, err
	}
	if err := db.SetSetting(serversSettingKey, string(data)); err != nil {
		return Server{}, err
	}
	return srv, nil
}

// DeleteServer removes a custom server, deletes its password from host.Secrets,
// and resets the chosen server to default WebDAV if it pointed at this server.
func DeleteServer(db *store.Store, sec host.Secrets, id int64) error {
	if db == nil {
		return backup.ErrDatabaseNotOpen
	}
	serverMu.Lock()
	defer serverMu.Unlock()
	list, err := Servers(db)
	if err != nil {
		return err
	}
	out := list[:0]
	for _, s := range list {
		if s.ID != id {
			out = append(out, s)
		}
	}
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	if err := db.SetSetting(serversSettingKey, string(data)); err != nil {
		return err
	}
	if sec != nil {
		if err := sec.DeleteSecret(ServerSecretKey(id)); err != nil {
			return err
		}
	}
	if SelectedServerID(db) == id {
		return SetSelectedServerID(db, DefaultServerID)
	}
	return nil
}

// SelectedServerID returns the server ID chosen for remote books, default -1.
func SelectedServerID(db *store.Store) int64 {
	if db == nil {
		return DefaultServerID
	}
	v, ok, err := db.Setting(SelectedServerSettingKey)
	if err != nil || !ok {
		return DefaultServerID
	}
	id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return DefaultServerID
	}
	return id
}

// SetSelectedServerID persists the chosen server ID (no credentials involved).
func SetSelectedServerID(db *store.Store, id int64) error {
	if db == nil {
		return backup.ErrDatabaseNotOpen
	}
	return db.SetSetting(SelectedServerSettingKey, strconv.FormatInt(id, 10))
}
