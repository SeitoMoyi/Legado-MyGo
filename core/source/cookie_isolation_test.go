package source

import (
	"context"
	"testing"

	"legado-mygo/core/model"
)

func TestScriptCookieAccessIsLimitedToSourceDomain(t *testing.T) {
	e := New(nil)
	task := e.task(context.Background(), &model.BookSource{URL: "https://books.example.com/source"})
	if !task.cookieURLAllowed("https://cdn.example.com/chapter") {
		t.Fatal("source subdomains should share the registered cookie domain")
	}
	for _, url := range []string{"https://other.example.net/", "https://example.net/", "", "file:///tmp/x"} {
		if task.cookieURLAllowed(url) {
			t.Fatalf("cookie access escaped source domain for %q", url)
		}
	}
}
