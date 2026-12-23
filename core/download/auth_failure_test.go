package download

import (
	"errors"
	"fmt"
	"testing"

	"legado-mygo/core/host"
	corenet "legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/source"
)

func TestAuthFailureUsesErrorChainNotText(t *testing.T) {
	authCases := []struct {
		name string
		err  error
	}{
		{"prompt silent wrapped", fmt.Errorf("job: %w", host.ErrPromptSilent)},
		{"certificate wrapped", fmt.Errorf("job: %w", corenet.ErrCertificate)},
		{"not logged in wrapped", fmt.Errorf("job: %w", source.ErrNotLoggedIn)},
		{"login rejected sentinel wrapped", fmt.Errorf("job: %w", source.ErrLoginRejected)},
		{"login rejected status", fmt.Errorf("job: %w", &source.LoginRejectedError{Code: 401})},
		{"login check eval", fmt.Errorf("job: %w", &source.LoginCheckError{Err: errors.New("bad js")})},
		{"login check non-response", &source.LoginCheckError{}},
		{"status 401", &source.StatusError{Code: 401}},
		{"status 403 wrapped", fmt.Errorf("job: %w", &source.StatusError{Code: 403})},
		{"status 422", &source.StatusError{Code: 422}},
		{"http status 401 wrapped", fmt.Errorf("job: %w", &script.HTTPStatusError{Code: 401, URL: "https://a.test"})},
		{"jsoup http status 403", &script.Error{Msg: "HTTP error fetching URL", Cause: script.Named("org.jsoup.HttpStatusException", &script.HTTPStatusError{Code: 403, URL: "https://a.test"})}},
	}
	for _, tc := range authCases {
		t.Run(tc.name, func(t *testing.T) {
			if !authFailure(tc.err) {
				t.Fatalf("authFailure(%v) = false, want true", tc.err)
			}
		})
	}

	notAuth := []struct {
		name string
		err  error
	}{
		{"nil", nil},
		{"plain 401 text", errors.New("HTTP 401 Unauthorized")},
		{"old login check text only", errors.New("登录检查出错：网络不好")},
		{"old prompt silent text only", errors.New("后台任务不能弹出人机验证")},
		{"login rejected phrase without sentinel", errors.New("网站拒绝了登录请求")},
		{"status 500", &source.StatusError{Code: 500}},
		{"http status 404", &script.HTTPStatusError{Code: 404, URL: "https://a.test"}},
	}
	for _, tc := range notAuth {
		t.Run(tc.name, func(t *testing.T) {
			if authFailure(tc.err) {
				t.Fatalf("authFailure(%v) = true, want false", tc.err)
			}
		})
	}
}
