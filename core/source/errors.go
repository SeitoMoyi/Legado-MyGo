package source

import (
	"errors"
	"fmt"
)

// User-visible login and explore errors. Their Error() text stays Chinese;
// the UI maps them to the app language.
var (
	ErrLoginDomainMismatch    = errors.New("登录地址与书源主域名不同，无法自动确认登录状态")
	ErrLoginHumanVerification = errors.New("网站启用了人机验证，无法自动确认登录状态")
	ErrNoCookiesKept          = errors.New("网页没有留下 Cookie，未保存")
	ErrSourceEmpty            = errors.New("书源为空")
	ErrExploreNotArray        = errors.New("发现规则应是 JSON 数组")
)

// InvalidLoginAddressError means src.loginUrl is not a valid page address.
type InvalidLoginAddressError struct{ URL string }

func (e *InvalidLoginAddressError) Error() string { return "书源的登录地址无效：" + e.URL }

// SaveLoginDataError wraps a failure to store login form values in the key store.
type SaveLoginDataError struct{ Err error }

func (e *SaveLoginDataError) Error() string { return "保存登录信息失败：" + e.Err.Error() }
func (e *SaveLoginDataError) Unwrap() error { return e.Err }

// ExploreScriptError wraps a failure running the exploreUrl script.
type ExploreScriptError struct{ Err error }

func (e *ExploreScriptError) Error() string { return "发现规则脚本出错：" + e.Err.Error() }
func (e *ExploreScriptError) Unwrap() error { return e.Err }

// BookNotFoundError means a search for an exact book found nothing.
type BookNotFoundError struct{ Name, Author string }

func (e *BookNotFoundError) Error() string {
	return fmt.Sprintf("未搜索到 %s(%s) 书籍", e.Name, e.Author)
}
