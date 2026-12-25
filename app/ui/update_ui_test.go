package ui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/source"
	"legado-mygo/core/store"
	"legado-mygo/core/update"
	"legado-mygo/internal/testserver"
)

// fakeReleases is GitHub with one release.
type fakeReleases struct {
	version atomic.Value // string; "" answers 503
	asked   atomic.Int32
	src     update.Source
}

func newFakeReleases(t *testing.T, version string) *fakeReleases {
	f := &fakeReleases{}
	f.version.Store(version)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := f.version.Load().(string)
		switch {
		case r.URL.Path == "/releases/latest":
			f.asked.Add(1)
			if v == "" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			http.Redirect(w, r, "/releases/tag/v"+v, http.StatusFound)
		case r.URL.Path == "/raw/v"+v+"/docs/releases/v"+v+".md":
			_, _ = w.Write([]byte("## 更新内容\n\n- 修了一处错误\n\n---\n\n## Changes\n\n- fixed a bug\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	f.src = update.Source{Repo: srv.URL, Raw: srv.URL + "/raw"}
	return f
}

func updateApp(t *testing.T, path string, f *fakeReleases, set map[string]string) (*App, *store.Store, *myui.Tester, *[]string) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for k, v := range set {
		if err := db.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	eng := source.New(db)
	eng.Net.Dial = testserver.LocalOnlyDialer
	opened := &[]string{}
	app := New(Config{Store: db, Engine: eng, DBPath: path, Updates: &f.src,
		OpenURL: func(u string) error { *opened = append(*opened, u); return nil }})
	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	return app, db, tt, opened
}

func openAbout(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	click(t, tt, "底部:设置")
	waitUntil(t, tt, 2*time.Second, "settings", func() bool { return settingsHomeReady(tt) })
	clickSettingsLabel(t, tt, "打开关于与数据安全")
	waitUntil(t, tt, 2*time.Second, "about page", func() bool { return tt.HasText("自动检查更新") })
}

func TestUpdateToldOnceThenMarked(t *testing.T) {
	f := newFakeReleases(t, "9.0.0")
	path := filepath.Join(t.TempDir(), "u.db")
	app, db, tt, opened := updateApp(t, path, f, nil)
	waitUntil(t, tt, 5*time.Second, "message", func() bool { return tt.HasText("有新版本 9.0.0") })
	click(t, tt, "查看")
	waitUntil(t, tt, 2*time.Second, "dialog", func() bool { return hasTextContaining(tt, "修了一处错误") })
	if hasTextContaining(tt, "fixed a bug") {
		t.Error("the notes show both languages")
	}
	assertFitsWidth(t, tt, 360, "以后再说", "打开下载页")
	click(t, tt, "打开下载页")
	settle(tt)
	if len(*opened) != 1 || (*opened)[0] != f.src.Repo+"/releases/tag/v9.0.0" {
		t.Fatalf("opened %q", *opened)
	}

	// Asked today already: coming back to the app asks no more.
	app.update.checkIfDue()
	settle(tt)
	if n := f.asked.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	// A restart on the same day asks nothing, and the mark is still there.
	app2, _, tt2, _ := updateApp(t, path, f, nil)
	settle(tt2)
	if n := f.asked.Load(); n != 1 {
		t.Fatalf("asked %d times after a restart", n)
	}
	if app2.update.found.Peek() != "9.0.0" {
		t.Error("the mark is gone after a restart")
	}
	// A day later it asks again, but does not repeat the message.
	if err := db.SetSetting(settingUpdateChecked, strconv.FormatInt(time.Now().Add(-25*time.Hour).UnixMilli(), 10)); err != nil {
		t.Fatal(err)
	}
	app2.update.checkIfDue()
	waitUntil(t, tt2, 5*time.Second, "second check", func() bool { return f.asked.Load() == 2 && !app2.update.busy.Peek() })
	settle(tt2)
	if _, ok := tt2.Find("查看"); ok {
		t.Error("the message came twice for one version")
	}
	openAbout(t, app2, tt2)
	if !tt2.HasText("查看新版本") || !tt2.HasText("有新版本 9.0.0") {
		t.Errorf("about page: %q", tt2.Texts())
	}
}

func TestUpdateWaitsForReaderToClose(t *testing.T) {
	f := newFakeReleases(t, "9.0.0")
	app, _, tt, _ := updateApp(t, filepath.Join(t.TempDir(), "u.db"), f, map[string]string{settingUpdateOff: "1"})
	app.screen.Set(ScreenReader)
	settle(tt)
	app.update.auto.Set(true)
	app.update.checkIfDue()
	waitUntil(t, tt, 5*time.Second, "check", func() bool { return app.update.found.Peek() != "" })
	settle(tt)
	if tt.HasText("有新版本 9.0.0") {
		t.Fatal("the message covers the book")
	}
	app.screen.Set(ScreenMain)
	waitUntil(t, tt, 2*time.Second, "message after reading", func() bool { return tt.HasText("有新版本 9.0.0") })
}

func TestUpdateSwitchAndButton(t *testing.T) {
	f := newFakeReleases(t, "")
	app, db, tt, _ := updateApp(t, filepath.Join(t.TempDir(), "u.db"), f, nil)
	waitUntil(t, tt, 5*time.Second, "failed check", func() bool { return f.asked.Load() == 1 && !app.update.busy.Peek() })
	settle(tt)
	if app.update.status.Peek() != "" || hasTextContaining(tt, "GitHub") {
		t.Error("a failed automatic check says so")
	}
	if v, _, _ := db.Setting(settingUpdateChecked); v != "" {
		t.Error("a failed check counts as today's")
	}
	openAbout(t, app, tt)
	assertFitsWidth(t, tt, 360, "自动检查更新")
	click(t, tt, "自动检查更新")
	settle(tt)
	if v, _, _ := db.Setting(settingUpdateOff); v != "1" {
		t.Fatalf("switched off, saved %q", v)
	}
	app.update.checkIfDue()
	settle(tt)
	if n := f.asked.Load(); n != 1 {
		t.Fatalf("switched off, yet asked %d times", n)
	}

	button := func(want string) {
		t.Helper()
		click(t, tt, "检查更新")
		waitUntil(t, tt, 5*time.Second, want, func() bool { return hasTextContaining(tt, want) })
	}
	button("没有连上 GitHub")
	f.version.Store(appVersion)
	button("已是最新版本")
	f.version.Store("0.0.1")
	button("已是最新版本")
	f.version.Store("9.0.0")
	button("修了一处错误")
}
