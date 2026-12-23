package backup_test

import (
	"bytes"
	"testing"

	"legado-mygo/core/backup"
	"legado-mygo/core/model"
)

func TestCoverRulePassthroughBackupCycle(t *testing.T) {
	raw := []byte(`{"enable":true,"searchUrl":"https://c.example/s","coverRule":".c@src","future":{"x":1}}`)
	s1, _ := openTestStore(t)
	b, err := backup.Parse(makeZip(t, map[string][]byte{"coverRule.json": raw}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(s1, b, backup.RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s1.Passthrough("coverRule.json")
	if err != nil || !ok || !bytes.Equal(got, raw) {
		t.Fatalf("restored passthrough = %q, ok=%v, err=%v", got, ok, err)
	}

	// Edit the active rule and build a new backup.
	r, err := model.ParseCoverRule(string(got))
	if err != nil {
		t.Fatal(err)
	}
	r.SearchURL = "https://other.example/s?q={{key}}"
	if err := s1.SetPassthrough("coverRule.json", []byte(r.JSON())); err != nil {
		t.Fatal(err)
	}
	built, err := backup.Build(s1, backup.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := backup.Parse(built)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(parsed.Passthrough["coverRule.json"], []byte("https://other.example/s?q={{key}}")) ||
		!bytes.Contains(parsed.Passthrough["coverRule.json"], []byte(`"future"`)) {
		t.Fatalf("built coverRule.json = %s", parsed.Passthrough["coverRule.json"])
	}

	// Ignore.CoverConfig skips coverRule.json on restore.
	s2, _ := openTestStore(t)
	if _, err := backup.Restore(s2, b, backup.RestoreOptions{Ignore: backup.IgnoreOptions{CoverConfig: true}}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s2.Passthrough("coverRule.json"); ok {
		t.Fatal("Ignore.CoverConfig must skip coverRule.json")
	}

	// Reset to default removes the row so new backups omit it, and an exact
	// snapshot restore brings back what was saved.
	if err := s1.DeletePassthrough("coverRule.json"); err != nil {
		t.Fatal(err)
	}
	built, err = backup.Build(s1, backup.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err = backup.Parse(built)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := parsed.Passthrough["coverRule.json"]; has {
		t.Fatal("coverRule.json should be omitted when no custom rule is saved")
	}
}
