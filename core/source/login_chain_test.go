package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/script"
)

func TestLoginErrorsKeepTypedChainThroughScript(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("<html><body>ok</body></html>"))
	}))
	t.Cleanup(srv.Close)
	e, _ := newTestEngine(t)
	ctx := context.Background()

	// The script catches java.post's HttpStatusException and throws it again.
	src := &model.BookSource{
		URL:     srv.URL,
		Name:    "rethrow",
		LoginUI: formUI,
		LoginURL: `function login() {
			try { java.post(baseUrl + "/auth", "u=1", {}); } catch (e) { throw e; }
		}`,
	}
	err := e.Login(ctx, src, data("账号", "me", "密码", "bad"))
	if !errors.Is(err, ErrLoginRejected) {
		t.Fatalf("rethrown login rejection: want ErrLoginRejected, got %v", err)
	}
	var rejected *LoginRejectedError
	if !errors.As(err, &rejected) || rejected.Code != http.StatusUnauthorized {
		t.Fatalf("rethrown login rejection: want LoginRejectedError code 401, got %v", err)
	}

	// Direct script evaluation keeps the jsoup status error in the chain even
	// after catch/rethrow wraps it as a JS Error.
	addr, err := e.task(ctx, src).address(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = addr.evalJS(`try { java.post(baseUrl + "/auth", "u=1", {}); } catch (e) { throw e; }`, nil)
	var httpStatus *script.HTTPStatusError
	if !errors.As(err, &httpStatus) || httpStatus.Code != http.StatusUnauthorized {
		t.Fatalf("errors.As through script: got %v", err)
	}

	// loginCheckJs failures match ErrLoginCheck and keep the inner HTTP status.
	src.LoginCheckJS = `try { java.post(baseUrl + "/auth", "u=1", {}); } catch (e) { throw e; } result;`
	_, err = addr.open("", "")
	if !errors.Is(err, ErrLoginCheck) {
		t.Fatalf("login check rethrown: want ErrLoginCheck, got %v", err)
	}
	httpStatus = nil
	if !errors.As(err, &httpStatus) || httpStatus.Code != http.StatusUnauthorized {
		t.Fatalf("login check inner status: want HTTPStatusError 401, got %v", err)
	}

	// A loginCheckJs that returns something other than a response also matches.
	src.LoginCheckJS = `true`
	_, err = addr.open("", "")
	var checkErr *LoginCheckError
	if !errors.Is(err, ErrLoginCheck) || !errors.As(err, &checkErr) || checkErr.Err != nil {
		t.Fatalf("login check non-response: got %v", err)
	}
}
