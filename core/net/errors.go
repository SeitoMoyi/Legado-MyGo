package net

import "errors"

// URL and proxy errors shown to the user in the app language.
var ErrMissingHost = errors.New("网址缺少主机名")

// SchemeError reports a URL whose scheme is missing or not http(s).
type SchemeError struct {
	URL     string
	Missing bool
}

func (e *SchemeError) Error() string {
	if e.Missing {
		return "网址缺少 http:// 或 https://：" + e.URL
	}
	return "网址必须以 http:// 或 https:// 开头：" + e.URL
}

// InvalidHostError reports a host name that cannot be resolved to ASCII.
type InvalidHostError struct{ Host string }

func (e *InvalidHostError) Error() string { return "主机名无效：" + e.Host }

// InvalidPortError reports a port outside 1..65535.
type InvalidPortError struct{ Port string }

func (e *InvalidPortError) Error() string { return "端口无效：" + e.Port }

// TooManyRedirectsError means the request exceeded the redirect limit.
type TooManyRedirectsError struct{ URL string }

func (e *TooManyRedirectsError) Error() string { return "重定向次数过多：" + e.URL }
