// Package update asks GitHub whether a newer version of the app is out.
package update

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"legado-mygo/core/model"
	"legado-mygo/core/net"
)

// Source says where the releases are.
type Source struct {
	Repo string // the repository's page
	Raw  string // where its files are, without the page around them
}

// GitHub is where this app is published.
var GitHub = Source{
	Repo: "https://github.com/SeitoMoyi/Legado-MyGo",
	Raw:  "https://raw.githubusercontent.com/SeitoMoyi/Legado-MyGo",
}

// Release is one published version.
type Release struct {
	Version string // without the v, such as 0.2.1
	Notes   string // Markdown in Chinese and English, "" when it did not come
	URL     string // the page to download it from
}

// ErrNoRelease is returned when the reply names no release.
var ErrNoRelease = errors.New("update: no release in the reply")

const (
	timeout  = 15 * time.Second
	maxNotes = 64 << 10
	maxHops  = 3 // a renamed repository sends us on
)

var tagPattern = regexp.MustCompile(`^v(\d{1,6}\.\d{1,6}\.\d{1,6})$`)

// Latest finds the newest release that is not a preview. It reads where the
// releases/latest page leads and not GitHub's API, which allows 60 requests an
// hour from one address: people behind one proxy use them up together.
func (src Source) Latest(ctx context.Context, c *net.Client) (*Release, error) {
	home, err := url.Parse(src.Repo)
	if err != nil {
		return nil, err
	}
	at := home.JoinPath("releases", "latest")
	for range maxHops {
		res, err := c.Do(ctx, request(at.String()))
		if err != nil {
			return nil, err
		}
		loc := res.Header.Get("Location")
		if loc == "" || res.Status < 300 || res.Status > 399 {
			return nil, ErrNoRelease
		}
		next, err := at.Parse(loc)
		if err != nil || next.Host != home.Host || next.Scheme != home.Scheme {
			return nil, ErrNoRelease
		}
		if _, tag, ok := strings.Cut(next.Path, "/releases/tag/"); ok {
			m := tagPattern.FindStringSubmatch(tag)
			if m == nil {
				return nil, ErrNoRelease
			}
			return &Release{Version: m[1], URL: next.String(), Notes: src.notes(ctx, c, tag)}, nil
		}
		at = next
	}
	return nil, ErrNoRelease
}

// notes reads what a release changes. The app can do without it, and in some
// places the address is blocked.
func (src Source) notes(ctx context.Context, c *net.Client, tag string) string {
	q := request(src.Raw + "/" + tag + "/docs/releases/" + tag + ".md")
	q.MaxBytes = maxNotes
	res, err := c.Do(ctx, q)
	if err != nil || res.Status != http.StatusOK {
		return ""
	}
	return strings.ReplaceAll(string(res.Body), "\r\n", "\n")
}

func request(addr string) *net.Request {
	h := &model.Strings{}
	h.Set("User-Agent", "Legado-MyGo")
	return &net.Request{URL: addr, Header: h, NoRedirect: true, Timeout: timeout}
}

// NotesIn returns the half of the notes in the language shown: Chinese comes
// first, and English after a line across.
func (r *Release) NotesIn(english bool) string {
	zh, en, ok := strings.Cut(r.Notes, "\n---\n")
	if ok && english {
		zh = en
	}
	return strings.TrimSpace(zh)
}

// Newer says whether version a comes after b. Neither does when one of them is
// not three numbers.
func Newer(a, b string) bool {
	x, okA := numbers(a)
	y, okB := numbers(b)
	if !okA || !okB {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func numbers(v string) (n [3]int, ok bool) {
	parts := strings.Split(v, ".")
	if len(parts) != len(n) {
		return n, false
	}
	for i, p := range parts {
		var err error
		if n[i], err = strconv.Atoi(p); err != nil {
			return n, false
		}
	}
	return n, true
}
