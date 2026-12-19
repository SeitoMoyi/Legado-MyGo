package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"legado-mygo/internal/testserver"
)

func TestCLIImportExportAndDebugOffline(t *testing.T) {
	srv := testserver.Start()
	defer srv.Close()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cli.db")
	srcPath := filepath.Join(dir, "sources.json")

	srcJSON := `[
		{
			"bookSourceUrl": "` + srv.URL + `",
			"bookSourceName": "CLI测试源",
			"bookSourceType": 0,
			"enabled": true,
			"searchUrl": "/search?q={{key}}&page={{page}}",
			"futureKeep": "preserved",
			"ruleSearch": {"bookList": "div.results div.item", "name": "h3.title a@text", "author": "span.author@text", "bookUrl": "h3.title a@href"},
			"ruleBookInfo": {"name": "#name@text", "author": "#author@text", "tocUrl": "#toc-link@href"},
			"ruleToc": {"chapterList": "#chapters li", "chapterName": "a@text||span@text", "chapterUrl": "a@href", "isVolume": "span@text"},
			"ruleContent": {"content": "#content@html"}
		},
		{
			"bookSourceUrl": "https://audio.invalid",
			"bookSourceName": "音频测试源",
			"bookSourceType": 1,
			"searchUrl": "/s"
		}
	]`
	if err := os.WriteFile(srcPath, []byte(srcJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := func(args ...string) (string, string, error) {
		var out, errBuf bytes.Buffer
		err := run(args, &out, &errBuf)
		return out.String(), errBuf.String(), err
	}

	// 1. Import into SQLite.
	out, errOut, err := exec("-db", dbPath, "import", srcPath)
	if err != nil {
		t.Fatalf("import failed: %v (%s)", err, errOut)
	}
	if !strings.Contains(out, "已导入 2 个书源（其中 1 个不支持）") {
		t.Errorf("import out = %q", out)
	}

	// 2. List sources.
	out, _, err = exec("-db", dbPath, "sources")
	if err != nil || !strings.Contains(out, "CLI测试源") || !strings.Contains(out, "不支持:音频书源不支持") {
		t.Fatalf("sources = %q, %v", out, err)
	}

	// 3. Export preserves unknown fields.
	out, _, err = exec("-db", dbPath, "export", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var exported map[string]any
	if err := json.Unmarshal([]byte(out), &exported); err != nil || exported["futureKeep"] != "preserved" {
		t.Fatalf("export lost futureKeep: %s", out)
	}

	// 4. Search + Debug using DB source URL.
	out, _, err = exec("-db", dbPath, "search", "-source", srv.URL, "测试")
	if err != nil || !strings.Contains(out, "测试：第一部") {
		t.Fatalf("search = %q, %v", out, err)
	}
	out, errOut, err = exec("-db", dbPath, "debug", "-source", srv.URL, "测试")
	if err != nil {
		t.Fatalf("debug failed: %v\n%s", err, errOut)
	}
	if !strings.Contains(out, "测试：第一部") || !strings.Contains(errOut, "调试完成") {
		t.Errorf("debug out=%q err=%q", out, errOut)
	}
}
