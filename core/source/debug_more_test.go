package source

import (
	"context"
	"slices"
	"strings"
	"testing"

	"legado-mygo/internal/testserver"
)

func TestDebugSourceDirectTOCOMAAndContentPrefixes(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	src := standardHTMLSource(srv.URL)
	var messages []Message
	eng.Debug = func(m Message) { messages = append(messages, m) }

	ctx := context.Background()
	tocURL := srv.URL + "/book/1/toc?page=1"
	res, err := eng.DebugSource(ctx, src, "++"+tocURL)
	if err != nil {
		t.Fatal(err)
	}
	if res.Book == nil || len(res.Chapters) != 5 || !strings.Contains(res.Content, "第一章第一页") {
		t.Fatalf("++ result = %+v", res)
	}
	var states []int
	for _, m := range messages {
		states = append(states, m.State)
	}
	if !slices.Contains(states, StateTocPage) || !slices.Contains(states, StateContentPage) {
		t.Fatalf("++ messages lack page stages: %v", states)
	}
	if slices.Contains(states, StateInfoPage) {
		t.Fatalf("++ unexpectedly fetched the detail page: %v", states)
	}

	messages = nil
	res, err = eng.DebugSource(ctx, src, "--"+srv.URL+"/book/1/ch/1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Book == nil || len(res.Chapters) != 0 || !strings.Contains(res.Content, "第一章第一页") {
		t.Fatalf("-- result = %+v", res)
	}
	foundContentPage := false
	for _, m := range messages {
		if m.State == StateContentPage {
			foundContentPage = true
		}
		if m.State == StateInfoPage || m.State == StateTocPage {
			t.Fatalf("-- fetched another stage: state %d", m.State)
		}
	}
	if !foundContentPage {
		t.Fatal("-- did not emit the content page source")
	}
}

func TestDebugSourceLogsNeverContainCredentialsOrLoginHeaders(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()
	eng, _ := newTestEngine(t)
	src := standardHTMLSource(srv.URL)
	src.Header = `{"Authorization":"Bearer SECRET_TOKEN","Cookie":"session=SECRET_COOKIE","X-Api-Key":"SECRET_KEY"}`
	src.LoginURL = "password=SECRET_PASSWORD"
	var messages []Message
	eng.Debug = func(m Message) { messages = append(messages, m) }
	if _, err := eng.DebugSource(context.Background(), src, "测试小说"); err != nil {
		t.Fatal(err)
	}
	if len(messages) == 0 {
		t.Fatal("debug produced no messages")
	}
	states := map[int]bool{}
	for _, m := range messages {
		states[m.State] = true
		for _, secret := range []string{"SECRET_TOKEN", "SECRET_COOKIE", "SECRET_PASSWORD", "SECRET_KEY", "Bearer ", "session="} {
			if strings.Contains(m.Text, secret) {
				t.Fatalf("debug message leaked %q: %q", secret, m.Text)
			}
		}
	}
	for _, state := range []int{StateSearchPage, StateInfoPage, StateTocPage, StateContentPage} {
		if !states[state] {
			t.Errorf("full debug run did not emit page state %d", state)
		}
	}
}
