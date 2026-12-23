package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func seedReadRecord(t *testing.T, db *store.Store, device, book string, elapsed time.Duration, lastRead time.Time) {
	t.Helper()
	if err := db.AddReadTime(device, book, elapsed.Milliseconds(), lastRead.UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

func openReadRecordsUI(t *testing.T, tt *myui.Tester) {
	t.Helper()
	click(t, tt, "底部:设置")
	clickReadRecords(t, tt)
}

// clickReadRecords opens the records from the settings. It scrolls first: the
// row starts behind the toast of an import.
func clickReadRecords(t *testing.T, tt *myui.Tester) {
	t.Helper()
	tt.Scroll(myui.Point{X: 200, Y: 400}, 0, 200)
	tt.Frame()
	click(t, tt, "打开阅读记录")
}

func recordY(t *testing.T, tt *myui.Tester, label string) float32 {
	t.Helper()
	r, ok := tt.Find("阅读记录:" + label)
	if !ok {
		t.Fatalf("record %q not found: %q", label, tt.Texts())
	}
	return r.Y
}

func TestReadRecordsListSearchSortAndRemember(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "records.db")
	app, db := newTestApp(t, dbPath, nil)
	at := func(day int) time.Time { return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC) }
	seedReadRecord(t, db, "this-device", "A书", 30*time.Minute, at(20))
	seedReadRecord(t, db, "other-device", "A书", 15*time.Minute, at(1))
	seedReadRecord(t, db, "this-device", "B书", 2*time.Hour, at(10))
	seedReadRecord(t, db, "this-device", "C书", time.Hour, at(15))

	tt := myui.NewTester(app.View, 360, 800)
	t.Cleanup(tt.Close)
	openReadRecordsUI(t, tt)
	waitUntil(t, tt, 3*time.Second, "records loaded", func() bool {
		return !app.readRecords.busy.Peek() && tt.HasText("共 3 本")
	})
	if !tt.HasText("总阅读时长：3小时45分钟") {
		t.Fatalf("missing summed total: %q", tt.Texts())
	}
	for _, text := range []string{"A书", "已读 45分钟", "最近阅读：2026-12-20", "B书", "已读 2小时", "C书", "已读 1小时"} {
		if !tt.HasText(text) {
			t.Errorf("missing %q in %q", text, tt.Texts())
		}
	}
	for _, width := range []float32{360, 1000} {
		tt.Resize(width, 800)
		settle(tt)
		for _, label := range []string{"总阅读时长：3小时45分钟", "记录阅读时长", "搜索阅读记录", "按名称", "按时长", "按最近", "清空全部阅读记录"} {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("width %v: missing %q: %q", width, label, tt.Texts())
			}
			if r.X < -0.5 || r.X+r.W > width+0.5 || r.H <= 0 {
				t.Errorf("width %v: %q at %+v", width, label, r)
			}
		}
	}
	tt.Resize(400, 820)
	settle(tt)
	if a, b, c := recordY(t, tt, "A书"), recordY(t, tt, "B书"), recordY(t, tt, "C书"); !(a < b && b < c) {
		t.Fatalf("name order: A=%v B=%v C=%v", a, b, c)
	}

	click(t, tt, "按时长")
	tt.Frame()
	if a, b, c := recordY(t, tt, "A书"), recordY(t, tt, "B书"), recordY(t, tt, "C书"); !(b < c && c < a) {
		t.Fatalf("time order: A=%v B=%v C=%v", a, b, c)
	}
	click(t, tt, "按最近")
	tt.Frame()
	if a, b, c := recordY(t, tt, "A书"), recordY(t, tt, "B书"), recordY(t, tt, "C书"); !(a < c && c < b) {
		t.Fatalf("last-read order: A=%v B=%v C=%v", a, b, c)
	}

	if err := tt.Focus("搜索阅读记录"); err != nil {
		t.Fatal(err)
	}
	tt.Type("B")
	waitUntil(t, tt, 3*time.Second, "filtered records", func() bool {
		return !app.readRecords.busy.Peek() && len(app.readRecords.records.Peek()) == 1
	})
	if got := app.readRecords.records.Peek(); got[0].BookName != "B书" {
		t.Fatalf("search result = %+v", got)
	}
	if tt.HasText("A书") || !tt.HasText("B书") {
		t.Fatalf("search did not filter visible rows: %q", tt.Texts())
	}
	if raw, ok, err := db.Setting(readRecordSortKey); err != nil || !ok || raw != "2" {
		t.Fatalf("remembered sort setting = %q, %v, %v", raw, ok, err)
	}

	// A fresh app and wide layout restore the remembered sort.
	app.SaveOnClose()
	tt.Close()
	app2, _ := newTestApp(t, dbPath, nil)
	tt2 := myui.NewTester(app2.View, 1000, 760)
	t.Cleanup(tt2.Close)
	click(t, tt2, "导航:设置")
	click(t, tt2, "打开阅读记录")
	waitUntil(t, tt2, 3*time.Second, "records reloaded", func() bool { return !app2.readRecords.busy.Peek() && tt2.HasText("共 3 本") })
	if app2.readRecords.sortMode.Peek() != 2 {
		t.Fatalf("sort mode after restart = %d", app2.readRecords.sortMode.Peek())
	}
	if a, b, c := recordY(t, tt2, "A书"), recordY(t, tt2, "B书"), recordY(t, tt2, "C书"); !(a < c && c < b) {
		t.Fatalf("remembered order: A=%v B=%v C=%v", a, b, c)
	}
	assertCleanTester(t, tt)
	assertCleanTester(t, tt2)
}

func TestReadRecordsDeleteAndClearConfirm(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "delete.db"), nil)
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	seedReadRecord(t, db, "this-device", "A书", 30*time.Minute, at)
	seedReadRecord(t, db, "this-device", "B书", time.Hour, at)

	tt := myui.NewTester(app.View, 400, 820)
	t.Cleanup(tt.Close)
	openReadRecordsUI(t, tt)
	waitUntil(t, tt, 3*time.Second, "records loaded", func() bool { return !app.readRecords.busy.Peek() && tt.HasText("共 2 本") })

	click(t, tt, "删除阅读记录:B书")
	if !tt.HasText("确定删除《B书》的阅读记录吗？") {
		t.Fatalf("delete confirmation missing: %q", tt.Texts())
	}
	click(t, tt, "取消")
	if total := recordedTime(t, db, "B书"); total != time.Hour.Milliseconds() {
		t.Fatalf("cancel deleted B书: %d", total)
	}

	click(t, tt, "删除阅读记录:B书")
	click(t, tt, "确认删除阅读记录")
	waitUntil(t, tt, 3*time.Second, "deleted row", func() bool {
		// Not HasText("B书"): the message about the deletion has the name too.
		_, row := tt.Find("删除阅读记录:B书")
		return !app.readRecords.busy.Peek() && len(app.readRecords.records.Peek()) == 1 && !row
	})
	if total := recordedTime(t, db, "B书"); total != 0 {
		t.Fatalf("B书 remains after confirmed delete: %d", total)
	}

	click(t, tt, "清空全部阅读记录")
	if !tt.HasText("确定清空所有设备的全部阅读记录吗？此操作无法撤销。") {
		t.Fatalf("clear confirmation missing: %q", tt.Texts())
	}
	click(t, tt, "取消")
	if total, _ := db.ReadRecordsTotal(); total == 0 {
		t.Fatal("cancel cleared records")
	}
	click(t, tt, "清空全部阅读记录")
	click(t, tt, "确认清空全部阅读记录")
	waitUntil(t, tt, 3*time.Second, "cleared records", func() bool {
		return !app.readRecords.busy.Peek() && tt.HasText("暂无阅读记录")
	})
	if total, err := db.ReadRecordsTotal(); err != nil || total != 0 {
		t.Fatalf("total after clear = %d, %v", total, err)
	}
	if records, err := db.ReadRecords(""); err != nil || len(records) != 0 {
		t.Fatalf("records after clear = %+v, %v", records, err)
	}
	assertCleanTester(t, tt)
}

func TestReadRecordTapOpensShelfOrSearches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "书架书.txt")
	if err := os.WriteFile(path, []byte("第一章 起\n"+strings.Repeat("灯火明灭。", 80)), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "nav.db"), func(string, []string) ([]string, error) {
		return []string{path}, nil
	})
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	seedReadRecord(t, db, "this-device", "书架书", time.Hour, at)
	seedReadRecord(t, db, "other-device", "无书架书", time.Minute, at)

	tt := myui.NewTester(app.View, 400, 820)
	t.Cleanup(tt.Close)
	click(t, tt, "导入本地")
	waitUntil(t, tt, 3*time.Second, "local book imported", func() bool { return len(app.books.Peek()) == 1 })
	openReadRecordsUI(t, tt)
	waitUntil(t, tt, 3*time.Second, "records loaded", func() bool { return !app.readRecords.busy.Peek() && tt.HasText("书架书") })

	click(t, tt, "阅读记录:书架书")
	waitUntil(t, tt, 3*time.Second, "shelf book opened in reader", func() bool {
		return app.screen.Peek() == ScreenReader && app.reader.book.Peek() != nil && app.reader.book.Peek().Name == "书架书"
	})
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "reader closed", func() bool { return app.screen.Peek() == ScreenMain })

	clickReadRecords(t, tt)
	waitUntil(t, tt, 3*time.Second, "records loaded again", func() bool { return !app.readRecords.busy.Peek() && tt.HasText("无书架书") })
	click(t, tt, "阅读记录:无书架书")
	waitUntil(t, tt, 3*time.Second, "search fallback", func() bool {
		return app.screen.Peek() == ScreenMain && app.tab.Peek() == TabSearch && app.searchQuery.Peek() == "无书架书"
	})
	if !tt.HasText("没有可搜索的已启用书源") {
		t.Fatalf("search fallback did not explain the missing source: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestReadRecordSwitchOffStopsCountingAndPersists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "停止记录书.txt")
	if err := os.WriteFile(path, []byte("第一章 起\n"+strings.Repeat("雨落在青石板上。", 120)), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := newTestApp(t, filepath.Join(dir, "switch.db"), func(string, []string) ([]string, error) {
		return []string{path}, nil
	})
	tt := myui.NewTester(app.View, 412, 820)
	t.Cleanup(tt.Close)
	click(t, tt, "导入本地")
	waitUntil(t, tt, 3*time.Second, "local book imported", func() bool { return len(app.books.Peek()) == 1 })

	openReadRecordsUI(t, tt)
	if !app.readRecords.enabled.Peek() {
		t.Fatal("reading-time recording is off by default")
	}
	click(t, tt, "记录阅读时长")
	waitUntil(t, tt, 3*time.Second, "recording disabled", func() bool { return !app.readRecords.enabled.Peek() })
	if raw, ok, err := db.Setting(readRecordEnabledKey); err != nil || !ok || raw != "false" {
		t.Fatalf("disabled setting = %q, %v, %v", raw, ok, err)
	}

	clock := newFakeReadClock()
	app.readTime.now = clock.Now
	click(t, tt, "返回设置")
	click(t, tt, "底部:书架")
	click(t, tt, "打开书籍:停止记录书")
	waitUntil(t, tt, 3*time.Second, "reader opened while recording disabled", func() bool {
		return app.screen.Peek() == ScreenReader && !app.reader.loading.Peek()
	})
	clock.Advance(3 * time.Minute)
	tt.Key(0, myui.KeyRight)
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "reader closed while recording disabled", func() bool { return app.screen.Peek() == ScreenMain })
	if total := recordedTime(t, db, "停止记录书"); total != 0 {
		t.Fatalf("disabled recorder wrote %d ms", total)
	}

	openReadRecordsUI(t, tt)
	click(t, tt, "记录阅读时长")
	waitUntil(t, tt, 3*time.Second, "recording enabled", func() bool { return app.readRecords.enabled.Peek() })
	if raw, ok, err := db.Setting(readRecordEnabledKey); err != nil || !ok || raw != "true" {
		t.Fatalf("enabled setting = %q, %v, %v", raw, ok, err)
	}
	click(t, tt, "返回设置")
	click(t, tt, "底部:书架")
	click(t, tt, "打开书籍:停止记录书")
	waitUntil(t, tt, 3*time.Second, "reader opened while recording enabled", func() bool {
		return app.screen.Peek() == ScreenReader && !app.reader.loading.Peek()
	})
	clock.Advance(2 * time.Minute)
	tt.Key(0, myui.KeyRight)
	tt.Key(0, myui.KeyEscape)
	waitUntil(t, tt, 3*time.Second, "enabled recorder saved", func() bool {
		total, err := db.ReadTimeForBook("停止记录书")
		return err == nil && total == 2*time.Minute.Milliseconds()
	})
	if got := recordedTime(t, db, "停止记录书"); got != 2*time.Minute.Milliseconds() {
		t.Fatalf("enabled recorder total = %d", got)
	}
	assertCleanTester(t, tt)
}

func TestBookDetailShowsReadTime(t *testing.T) {
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "detail.db"), nil)
	book := &model.Book{URL: "https://example.test/detail", Origin: "https://example.test", Name: "详情书"}
	if err := db.SaveBook(book); err != nil {
		t.Fatal(err)
	}
	seedReadRecord(t, db, "this-device", book.Name, 90*time.Second, time.Now())
	app.reloadShelf()

	tt := myui.NewTester(app.View, 400, 820)
	t.Cleanup(tt.Close)
	click(t, tt, "打开书籍:详情书")
	waitUntil(t, tt, 3*time.Second, "detail read time", func() bool {
		return app.screen.Peek() == ScreenDetail && tt.HasText("已读 1分钟30秒")
	})
	assertCleanTester(t, tt)
}
