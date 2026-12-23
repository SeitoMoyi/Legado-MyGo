package backup

import (
	"archive/zip"
	"bytes"
	"os"
	"testing"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
)

func zipWithFiles(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRuleSubBackupRestoreAndExactSnapshot(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir + "/main.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Pre-existing passthrough from an older version must be replaced and removed.
	if err := s.ApplyBackup(func(tx *store.BackupTx) error {
		return tx.SetPassthrough("sourceSub.json", []byte(`[{"id":1,"name":"stale","url":"u"}]`))
	}); err != nil {
		t.Fatal(err)
	}

	data := zipWithFiles(t, map[string]string{
		"sourceSub.json": `[{"id":101,"name":"书源订阅","url":"https://a.test/sub.json","type":0,"customOrder":1,"autoUpdate":false,"update":123,"custom":"k"},` +
			`{"id":102,"name":"RSS订阅","url":"https://a.test/rss.json","type":1,"customOrder":2,"autoUpdate":true,"update":0}]`,
	})
	b, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.RuleSubs) != 2 || b.Summary().RuleSubs != 2 {
		t.Fatalf("parsed rule subs = %+v", b.RuleSubs)
	}
	if _, err := Restore(s, b, RestoreOptions{DeviceID: "dev1"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Passthrough("sourceSub.json"); ok {
		t.Fatal("sourceSub.json left in passthrough after restore")
	}
	subs, err := s.RuleSubs()
	if err != nil || len(subs) != 2 || subs[1].Type != model.RuleSubTypeRSS || subs[1].URL != "https://a.test/rss.json" {
		t.Fatalf("stored rule subs = %+v, %v", subs, err)
	}
	if v, _ := subs[0].Object().Get("custom"); v != "k" {
		t.Fatalf("extra field lost after restore: %v", subs[0].Object())
	}

	// A backup without sourceSub.json leaves existing subscriptions alone.
	other := zipWithFiles(t, map[string]string{
		"replaceRule.json": `[{"id":1,"name":"r","pattern":"a","replacement":"b"}]`,
	})
	bOther, err := Parse(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(s, bOther, RestoreOptions{DeviceID: "dev1"}); err != nil {
		t.Fatal(err)
	}
	if subs, _ := s.RuleSubs(); len(subs) != 2 {
		t.Fatalf("subscriptions removed on backup without sourceSub.json: %d", len(subs))
	}

	// Exact snapshot restore removes subscriptions missing from the snapshot.
	snapDir := dir + "/snaps"
	snapPath, err := CreateSnapshot(s, snapDir, "dev1", 5)
	if err != nil {
		t.Fatal(err)
	}
	snapData, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	snapB, err := Parse(snapData)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRuleSubs(101); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(s, snapB, RestoreOptions{DeviceID: "dev1", Exact: true}); err != nil {
		t.Fatal(err)
	}
	subs, err = s.RuleSubs()
	if err != nil || len(subs) != 2 || subs[1].Type != model.RuleSubTypeRSS {
		t.Fatalf("exact restore did not bring subscriptions back: %+v, %v", subs, err)
	}
}
