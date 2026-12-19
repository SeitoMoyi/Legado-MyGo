// Package oracle loads the cases and golden answers under testdata/oracle.
package oracle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type Case struct {
	Doc     string   `json:"doc"`
	XML     bool     `json:"xml"`
	Queries []string `json:"queries"`
}

// Root is the repository root.
func Root() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..")
}

// Load returns the cases of a set and, for each, the golden answers.
func Load(t *testing.T, name string) (cases []Case, golden [][]json.RawMessage) {
	t.Helper()
	for dir, v := range map[string]any{"cases": &cases, "golden": &golden} {
		b, err := os.ReadFile(filepath.Join(Root(), "testdata", "oracle", dir, name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(name, err)
		}
	}
	if len(cases) == 0 || len(cases) != len(golden) {
		t.Fatalf("%s: %d cases, %d golden answers", name, len(cases), len(golden))
	}
	return
}

// Failed reports whether the Java library threw.
func Failed(m json.RawMessage) bool {
	var e struct{ Error string }
	return json.Unmarshal(m, &e) == nil && e.Error != ""
}
