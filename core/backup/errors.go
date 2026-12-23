package backup

import (
	"errors"
	"fmt"
	"net/http"
)

// Sentinels for errors a user meets when setting up WebDAV or opening a
// backup. Their Error() strings stay Chinese for compatibility; the UI
// formats them in the app language.
var (
	ErrWebDAVURL           = errors.New("WebDAV 服务器地址格式无效，请使用 https:// 或 http://")
	ErrWebDAVNotConfigured = errors.New("尚未配置 WebDAV，请先填写服务器地址、账号和密码")
	ErrWebDAVTimeout       = errors.New("无法连接 WebDAV 服务器，请求超时，请检查网络连接后重试")
	ErrWebDAVCert          = errors.New("WebDAV 服务器 HTTPS 证书校验失败，请检查地址或系统证书")
	ErrWebDAVConnect       = errors.New("无法连接 WebDAV 服务器，请检查网络连接后重试")
	ErrProgressFormat      = errors.New("云端阅读进度文件格式无效")

	ErrInvalidBackup       = errors.New("备份文件损坏或不是有效的 Legado 备份包")
	ErrBackupUnzip         = errors.New("备份文件损坏或无法解压")
	ErrBackupRead          = errors.New("备份文件损坏或无法读取")
	ErrBackupEntryTooLarge = errors.New("备份文件包含超大条目，已拒绝读取")
	ErrBackupTooLarge      = errors.New("备份文件解压后超过 128 MB 上限，已拒绝读取")
	ErrBackupAbsPath       = errors.New("备份文件包含非法绝对路径")
	ErrBackupTraversal     = errors.New("备份文件包含非法路径穿越")
	ErrBackupSymlink       = errors.New("备份文件包含非法符号链接")
	ErrBackupEmpty         = errors.New("备份数据为空")

	// ErrWrongPassword means AES decryption failed its padding check, which
	// happens when the password for encrypted backup fields is wrong.
	ErrWrongPassword = errors.New("解密失败：密码不正确或密文已损坏")
	// ErrCiphertextBase64 and ErrCiphertextLength mean the encrypted backup
	// field is damaged rather than holding another valid value.
	ErrCiphertextBase64   = errors.New("解密失败：密文不是有效的 Base64")
	ErrCiphertextLength   = errors.New("解密失败：密文长度无效")
	ErrWebDAVFileTooLarge = errors.New("备份文件过大，已超过 128 MB 上限")
)

// WebDAVStatusError is an HTTP error status answered by a WebDAV server.
type WebDAVStatusError struct{ Code int }

func (e *WebDAVStatusError) Error() string {
	code := e.Code
	switch code {
	case http.StatusUnauthorized:
		return "WebDAV 认证失败（401），请检查账号或应用专用密码是否正确"
	case http.StatusForbidden:
		return "WebDAV 无权访问该目录（403），请检查账号权限或子目录设置"
	case http.StatusNotFound:
		return "WebDAV 目录或文件不存在（404）"
	case http.StatusConflict:
		return "WebDAV 上级目录不存在（409），请先在网盘中创建父目录"
	case http.StatusLocked, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return fmt.Sprintf("WebDAV 服务器繁忙或请求受限（%d），请稍后重试", code)
	default:
		return fmt.Sprintf("WebDAV 请求失败（HTTP %d）", code)
	}
}

var (
	// ErrTooManyRedirects is returned when a WebDAV request is redirected too often.
	ErrTooManyRedirects = errors.New("重定向次数过多")
	// ErrDatabaseNotOpen means a backup operation had no open store.
	ErrDatabaseNotOpen = errors.New("数据库未打开")
)

// WebDAVListError wraps a failure to parse a WebDAV folder listing.
type WebDAVListError struct{ Err error }

func (e *WebDAVListError) Error() string {
	return "解析 WebDAV 目录列表失败：" + e.Err.Error()
}
func (e *WebDAVListError) Unwrap() error { return e.Err }

// EntryParseError means one file (or one item of it) in a backup could not be parsed.
type EntryParseError struct {
	Entry string
	Index int // 1-based item index; 0 for the entry as a whole
	Err   error
}

func (e *EntryParseError) Error() string {
	if e.Index > 0 {
		return fmt.Sprintf("%s 第 %d 条解析失败：%s", e.Entry, e.Index, e.Err.Error())
	}
	return fmt.Sprintf("%s 解析失败：%s", e.Entry, e.Err.Error())
}
func (e *EntryParseError) Unwrap() error { return e.Err }

// Restore step keys for RestoreStepError.
const (
	RestoreStepSnapshot       = "snapshot"
	RestoreStepRevertSnapshot = "revert_snapshot"
	RestoreStepBooks          = "books"
	RestoreStepSources        = "sources"
	RestoreStepReplaceRules   = "replace_rules"
	RestoreStepBookmarks      = "bookmarks"
	RestoreStepRecords        = "records"
	RestoreStepHistory        = "history"
	RestoreStepDictRules      = "dict_rules"
	RestoreStepTxtTocRules    = "txt_toc_rules"
	RestoreStepRuleSubs       = "rule_subs"
	RestoreStepGroups         = "groups"
	RestoreStepPassthrough    = "passthrough"
	RestoreStepConfig         = "config"
	RestoreStepPassword       = "password"
)

// RestoreStepError wraps a failure at one named step of a restore. Name is the
// file name for RestoreStepPassthrough.
type RestoreStepError struct {
	Step string
	Name string
	Err  error
}

func (e *RestoreStepError) labelCN() string {
	switch e.Step {
	case RestoreStepSnapshot:
		return "创建恢复前本机快照失败"
	case RestoreStepRevertSnapshot:
		return "还原快照失败"
	case RestoreStepBooks:
		return "恢复书架失败"
	case RestoreStepSources:
		return "恢复书源失败"
	case RestoreStepReplaceRules:
		return "恢复替换规则失败"
	case RestoreStepBookmarks:
		return "恢复书签失败"
	case RestoreStepRecords:
		return "恢复阅读记录失败"
	case RestoreStepHistory:
		return "恢复搜索历史失败"
	case RestoreStepDictRules:
		return "恢复字典规则失败"
	case RestoreStepTxtTocRules:
		return "恢复TXT目录规则失败"
	case RestoreStepRuleSubs:
		return "恢复规则订阅失败"
	case RestoreStepGroups:
		return "恢复书籍分组失败"
	case RestoreStepPassthrough:
		return "保存透传文件 " + e.Name + " 失败"
	case RestoreStepConfig:
		return "恢复配置失败"
	case RestoreStepPassword:
		return "保存 WebDAV 密码到凭据库失败"
	default:
		return e.Step + "失败"
	}
}

func (e *RestoreStepError) Error() string { return e.labelCN() + "：" + e.Err.Error() }
func (e *RestoreStepError) Unwrap() error { return e.Err }
