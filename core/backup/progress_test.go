package backup_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"legado-mygo/core/backup"
	"legado-mygo/internal/testserver"
)

func TestProgressFileNameMatchesAndroid(t *testing.T) {
	// Android normalizeFileName replaces [\\/:*?"<>|] with _, then
	// UrlUtil.replaceReservedChar percent-encodes % space " # & ( ) + , / : ; < = > ? @ \ |
	got := backup.ProgressFileName("江南夜雨录", "青灯客")
	want := "江南夜雨录_青灯客.json"
	if got != want {
		t.Fatalf("simple ProgressFileName = %q, want %q", got, want)
	}

	gotSpecial := backup.ProgressFileName("A B:C?D#E&F", "X(1)+Y,Z")
	wantSpecial := "A%20B_C_D%23E%26F_X%281%29%2BY%2CZ.json"
	if gotSpecial != wantSpecial {
		t.Fatalf("special ProgressFileName = %q, want %q", gotSpecial, wantSpecial)
	}
}

func TestCompareProgressIgnoresClock(t *testing.T) {
	earlier := backup.BookProgress{DurChapterIndex: 5, DurChapterPos: 100, DurChapterTime: 9999999999999}
	later := backup.BookProgress{DurChapterIndex: 5, DurChapterPos: 200, DurChapterTime: 1000}
	nextCh := backup.BookProgress{DurChapterIndex: 6, DurChapterPos: 0, DurChapterTime: 1000}

	if backup.CompareProgress(later, earlier) <= 0 {
		t.Fatal("expected higher DurChapterPos to win regardless of clock")
	}
	if backup.CompareProgress(nextCh, later) <= 0 {
		t.Fatal("expected higher DurChapterIndex to win")
	}
	if backup.CompareProgress(earlier, earlier) != 0 {
		t.Fatal("expected identical index/pos to compare equal")
	}
}

func TestDecideProgressSyncConflicts(t *testing.T) {
	base := backup.BookProgress{Name: "书", Author: "作者", DurChapterIndex: 5, DurChapterPos: 100}
	ahead := backup.BookProgress{Name: "书", Author: "作者", DurChapterIndex: 6, DurChapterPos: 10}
	behind := backup.BookProgress{Name: "书", Author: "作者", DurChapterIndex: 4, DurChapterPos: 10}
	oob := backup.BookProgress{Name: "书", Author: "作者", DurChapterIndex: 10, DurChapterPos: 0}

	cases := []struct {
		name   string
		local  backup.BookProgress
		remote *backup.BookProgress
		total  int
		plus   bool
		manual bool
		want   backup.SyncAction
	}{
		{"normal open remote ahead", base, &ahead, 10, false, false, backup.SyncJump},
		{"normal open remote behind", base, &behind, 10, false, false, backup.SyncNone},
		{"normal open remote equal", base, &base, 10, false, false, backup.SyncNone},
		{"normal open remote missing", base, nil, 10, false, false, backup.SyncNone},
		{"normal open out of bounds", base, &oob, 10, false, false, backup.SyncOutOfBounds},

		{"plus open remote ahead", base, &ahead, 10, true, false, backup.SyncConfirmJump},
		{"plus open local ahead", base, &behind, 10, true, false, backup.SyncUpload},
		{"plus open remote missing", base, nil, 10, true, false, backup.SyncUpload},
		{"plus open remote equal", base, &base, 10, true, false, backup.SyncNone},

		{"manual pull remote ahead", base, &ahead, 10, false, true, backup.SyncJump},
		{"manual pull local ahead", base, &behind, 10, false, true, backup.SyncConfirmRollback},
		{"manual pull remote equal", base, &base, 10, false, true, backup.SyncNone},
		{"manual pull remote missing", base, nil, 10, false, true, backup.SyncNone},
		{"manual pull out of bounds", base, &oob, 10, false, true, backup.SyncOutOfBounds},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := backup.DecideProgressSync(tc.local, tc.remote, tc.total, tc.plus, tc.manual)
			if got != tc.want {
				t.Fatalf("DecideProgressSync = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWebDAVProgressRoundTripAndServerError(t *testing.T) {
	srv := testserver.StartWebDAV("alice", "s3cr3t")
	defer srv.Close()
	srv.SetDir("/dav")

	c := newTestDAVClient(t, srv.URL+"/dav/", "alice", "s3cr3t", "legado", 5*time.Second)
	ctx := context.Background()
	if err := c.EnsureDirs(ctx); err != nil {
		t.Fatal(err)
	}

	want := backup.BookProgress{
		Name:            "江南夜雨录",
		Author:          "青灯客",
		DurChapterIndex: 12,
		DurChapterPos:   345,
		DurChapterTime:  1700000000000,
		DurChapterTitle: "第十三章 雾散",
	}
	if err := c.UploadProgress(ctx, want); err != nil {
		t.Fatalf("UploadProgress failed: %v", err)
	}

	// Verify raw JSON field names match Android BookProgress.kt.
	raw, ok := srv.File("/dav/legado/bookProgress/" + backup.ProgressFileName(want.Name, want.Author))
	if !ok {
		t.Fatalf("progress file not found on server; files=%v", srv.ListFiles())
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("invalid progress JSON: %v", err)
	}
	for _, field := range []string{"name", "author", "durChapterIndex", "durChapterPos", "durChapterTime", "durChapterTitle"} {
		if _, exists := m[field]; !exists {
			t.Errorf("progress JSON missing Android field %q: %s", field, raw)
		}
	}

	got, err := c.DownloadProgress(ctx, want.Name, want.Author)
	if err != nil {
		t.Fatalf("DownloadProgress failed: %v", err)
	}
	if got == nil || *got != want {
		t.Fatalf("DownloadProgress = %+v, want %+v", got, want)
	}

	// Missing remote progress returns (nil, nil).
	missing, err := c.DownloadProgress(ctx, "不存在的书", "未知")
	if err != nil || missing != nil {
		t.Fatalf("expected (nil, nil) for missing progress, got (%+v, %v)", missing, err)
	}

	// HTTP 500 returns error cleanly.
	srv.ForceStatus = 500
	if _, err := c.DownloadProgress(ctx, want.Name, want.Author); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
}
