package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"legado-mygo/core/net"
	"legado-mygo/internal/testserver"
)

func client() *net.Client {
	c := net.New(nil)
	c.Dial = testserver.LocalOnlyDialer
	return c
}

func TestLatest(t *testing.T) {
	const notes = "## 更新内容\n\n- 新\n\n---\n\n## Changes\n\n- new\n"
	var latest, body string
	var agents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.UserAgent())
		switch r.URL.Path {
		case "/me/app/releases/latest":
			if latest != "" {
				w.Header().Set("Location", latest)
				w.WriteHeader(http.StatusFound)
			}
		case "/me/new/releases/latest":
			http.Redirect(w, r, "/me/new/releases/tag/v0.3.0", http.StatusFound)
		case "/raw/v0.3.0/docs/releases/v0.3.0.md":
			if body == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := Source{Repo: srv.URL + "/me/app", Raw: srv.URL + "/raw"}
	for _, x := range []struct{ name, latest, body, version, notes, page string }{
		{"with notes", srv.URL + "/me/app/releases/tag/v0.3.0", notes, "0.3.0", "## Changes\n\n- new", "/me/app/releases/tag/v0.3.0"},
		{"without notes", "/me/app/releases/tag/v0.3.0", "", "0.3.0", "", "/me/app/releases/tag/v0.3.0"},
		{"renamed", srv.URL + "/me/new/releases/latest", "", "0.3.0", "", "/me/new/releases/tag/v0.3.0"},
		{"no releases yet", "/me/app/releases", "", "", "", ""},
		{"another site", "https://example.com/releases/tag/v9.0.0", "", "", "", ""},
		{"odd tag", "/me/app/releases/tag/nightly", "", "", "", ""},
		{"no redirect", "", "", "", "", ""},
	} {
		latest, body = x.latest, x.body
		r, err := src.Latest(context.Background(), client())
		if x.version == "" {
			if !errors.Is(err, ErrNoRelease) {
				t.Errorf("%s: got %+v, %v", x.name, r, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", x.name, err)
			continue
		}
		if r.Version != x.version || r.NotesIn(true) != x.notes || r.URL != srv.URL+x.page {
			t.Errorf("%s: got %+v", x.name, r)
		}
	}
	for _, a := range agents {
		if a != "Legado-MyGo" {
			t.Fatalf("asked as %q", a)
		}
	}
}

func TestNotesIn(t *testing.T) {
	r := Release{Notes: "中文\n\n---\n\nEnglish\n"}
	if r.NotesIn(false) != "中文" || r.NotesIn(true) != "English" {
		t.Fatalf("%q, %q", r.NotesIn(false), r.NotesIn(true))
	}
	if r.Notes = "只有中文"; r.NotesIn(true) != "只有中文" {
		t.Fatal("notes in one language are lost")
	}
}

func TestNewer(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{
		{"0.2.1", "0.2.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.99", true},
		{"0.2.1", "0.2.1", false}, {"0.2.0", "0.2.1", false}, {"0.9.9", "0.10.0", false},
		{"", "0.2.1", false}, {"0.3", "0.2.1", false}, {"0.3.x", "0.2.1", false}, {"0.3.0", "dev", false},
	} {
		if Newer(x.a, x.b) != x.want {
			t.Errorf("Newer(%q, %q) is %v", x.a, x.b, !x.want)
		}
	}
	if strings.Contains(GitHub.Repo, "api.") {
		t.Error("the API is limited per address")
	}
}
