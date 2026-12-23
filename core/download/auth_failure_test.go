package download

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	corenet "legado-mygo/core/net"
	"legado-mygo/core/script"
	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/internal/testserver"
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
		{"prompt silent text without chain", errors.New(host.ErrPromptSilent.Error())},
		{"prompt silent inside JS error text", fmt.Errorf("JS 执行出错：%s", host.ErrPromptSilent.Error())},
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

type silentScriptBrowser struct {
	host.Browser
}

func (b *silentScriptBrowser) OpenAwait(ctx context.Context, _, _, _ string, _ bool) (string, error) {
	return "", host.ErrPromptSilent
}

// A script that catches the prompt error and throws only its string still stops
// the download, even though the Go error chain is gone.
func TestAuthFailureThroughScriptRethrownAsString(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	eng.Host.Browser = &silentScriptBrowser{}

	for _, rethrow := range []string{`throw e.message;`, `throw String(e);`} {
		src := &model.BookSource{
			URL:      "https://a.test",
			Name:     "silent",
			LoginURL: "function login() { try { java.startBrowserAwait('https://a.test/check', '验证', false); } catch (e) { " + rethrow + " } }",
		}
		err := eng.Login(context.Background(), src, nil)
		if err == nil {
			t.Fatalf("script %s: expected an error", rethrow)
		}
		if errors.Is(err, host.ErrPromptSilent) {
			t.Fatalf("script %s: Go chain unexpectedly survived: %v", rethrow, err)
		}
		if !authFailure(err) {
			t.Fatalf("script %s: authFailure(%v) = false, want true", rethrow, err)
		}
	}
}
