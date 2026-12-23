package source

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"legado-mygo/core/model"
	"legado-mygo/internal/rartest"
)

func buildTestZipBytes(t *testing.T, entries []struct {
	name string
	body []byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, NonUTF8: true, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(e.body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// makeTinyFont builds a format-6 cmap TTF mapping consecutive code points
// starting at firstCode to the given glyph ids, with 1-contour simple glyphs.
func makeTinyFont(firstCode int, glyphIDs []int, simpleBodies []string) []byte {
	p16 := func(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
	p32 := func(v uint32) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }
	sub := cat(p16(6), p16(10+2*len(glyphIDs)), p16(0), p16(firstCode), p16(len(glyphIDs)))
	for _, g := range glyphIDs {
		sub = append(sub, p16(g)...)
	}
	cmap := cat(p16(0), p16(1), p16(3), p16(1), p32(12), sub)

	maxGlyph := 0
	for _, g := range glyphIDs {
		if g > maxGlyph {
			maxGlyph = g
		}
	}
	var glyf, loca []byte
	for i := 0; i <= maxGlyph; i++ {
		loca = append(loca, p16(len(glyf)/2)...)
		if i >= len(simpleBodies) || simpleBodies[i] == "" {
			continue
		}
		pts := strings.Split(simpleBodies[i], "|")
		gb := cat(p16(1), p16(0), p16(0), p16(100), p16(100), p16(len(pts)-1), p16(0))
		for range pts {
			gb = append(gb, byte(0x00))
		}
		for _, xy := range pts {
			var x, y int
			_, _ = fmt.Sscanf(xy, "%d,%d", &x, &y)
			gb = append(gb, p16(x&0xFFFF)...)
		}
		for _, xy := range pts {
			var x, y int
			_, _ = fmt.Sscanf(xy, "%d,%d", &x, &y)
			gb = append(gb, p16(y&0xFFFF)...)
		}
		glyf = append(glyf, gb...)
		for len(glyf)%2 != 0 {
			glyf = append(glyf, 0)
		}
	}
	loca = append(loca, p16(len(glyf)/2)...)

	head := make([]byte, 54)
	maxp := make([]byte, 32)
	maxp[4], maxp[5] = byte((maxGlyph+1)>>8), byte(maxGlyph+1)
	maxp[8], maxp[9] = 0, 2
	name := make([]byte, 6)
	tables := []struct {
		tag  string
		data []byte
	}{{"cmap", cmap}, {"glyf", glyf}, {"head", head}, {"loca", loca}, {"maxp", maxp}, {"name", name}}
	out := cat(p32(0x00010000), p16(len(tables)), p16(0), p16(0), p16(0))
	off := 12 + 16*len(tables)
	for _, tb := range tables {
		out = append(out, []byte(tb.tag)...)
		out = append(out, cat(p32(0), p32(uint32(off)), p32(uint32(len(tb.data))))...)
		off += (len(tb.data) + 3) &^ 3
	}
	for _, tb := range tables {
		out = append(out, tb.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func evalSourceJS(t *testing.T, eng *Engine, srvURL, code string) (string, error) {
	t.Helper()
	src := &model.BookSource{URL: srvURL, Name: "测试源", Enabled: true}
	b := &model.Book{URL: srvURL + "/b"}
	s := *src
	s.Info = &model.InfoRule{Name: "<js>\n" + code + "\n</js>"}
	if err := eng.Info(context.Background(), &s, b, true); err != nil {
		return "", err
	}
	return b.Name, nil
}

func TestJSArchiveMethods(t *testing.T) {
	gbkName, _ := simplifiedchinese.GBK.NewEncoder().String("目录/第一章.txt")
	gbkBody, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("古文第一段：昔有佳人公孙氏，一舞剑器动四方，观者如山色沮丧，天地为之久低昂。霍如羿射九日落，矫如群帝骖龙翔。"))
	utf8BomBody := append([]byte{0xef, 0xbb, 0xbf}, []byte("现代第二段")...)
	zipData := buildTestZipBytes(t, []struct {
		name string
		body []byte
	}{
		{gbkName, gbkBody},
		{"目录/b.txt", utf8BomBody},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pack.zip" {
			_, _ = w.Write(zipData)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	eng, _ := newTestEngine(t)
	cacheDir := t.TempDir()
	eng.CacheDir = cacheDir
	if err := os.MkdirAll(filepath.Join(cacheDir, "pack"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "pack", "books.zip"), zipData, 0o600); err != nil {
		t.Fatal(err)
	}
	rarData := rartest.Build(rartest.File{Name: "a.txt", Body: gbkBody})
	if err := os.WriteFile(filepath.Join(cacheDir, "pack", "archive.rar"), rarData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "pack", "archive.7z"), []byte("7z\xbc\xaf\x27\x1c"), 0o600); err != nil {
		t.Fatal(err)
	}

	eval := func(code string) (string, error) { return evalSourceJS(t, eng, srv.URL, code) }

	// unzipFile -> relative ArchiveTemp path -> getTxtInFolder deletes folder
	got, err := eval(`
		var rel = java.unzipFile('pack/books.zip');
		var f = java.getFile(rel + '/目录/第一章.txt');
		var before = [f.exists(), f.isFile(), f.length(), f.getName()].join(',');
		var txt = java.getTxtInFolder(rel + '/目录');
		var after = java.getFile(rel + '/目录').exists();
		[rel.split('/')[0], before, txt.replace(/\n/g, '~'), after].join('|');
	`)
	if err != nil {
		t.Fatalf("unzip/getTxtInFolder error: %v", err)
	}
	wantGBKDecoded, _ := decodeWithCharset(gbkBody, "", false)
	wantUTF8, _ := decodeWithCharset(utf8BomBody, "", false)
	wantFolder := fmt.Sprintf("ArchiveTemp|true,true,%d,第一章.txt|", len(gbkBody)) + wantUTF8 + "~" + wantGBKDecoded + "|false"
	if got != wantFolder {
		t.Fatalf("getTxtInFolder shape = %q, want %q", got, wantFolder)
	}

	// getZipByteArrayContent & getZipStringContent via hex and URL and overloads
	hexStr := hex.EncodeToString(zipData)
	got, err = eval(`
		var hexZip = '` + hexStr + `';
		var b = java.getZipByteArrayContent(hexZip, '目录/第一章.txt');
		var s1 = java.getZipStringContent('` + srv.URL + `/pack.zip', '目录/第一章.txt');
		var s2 = java.getZipStringContent(hexZip, '目录/b.txt');
		var s3 = java.getZipStringContent(hexZip, '目录/第一章.txt', 'GBK');
		var missB = java.getZipByteArrayContent(hexZip, 'missing.txt') === null;
		var missS = String(java.getZipStringContent(hexZip, 'missing.txt')) === '';
		[java.bytesToStr(b, 'GBK'), s1, s2, s3, missB, missS].join('|');
	`)
	if err != nil {
		t.Fatalf("getZip* error: %v", err)
	}
	want := strings.Join([]string{wantGBKDecoded, wantGBKDecoded, wantUTF8, wantGBKDecoded, "true", "true"}, "|")
	if got != want {
		t.Fatalf("getZip* = %q, want %q", got, want)
	}

	got, err = eval(`
		var hexRar = '` + hex.EncodeToString(rarData) + `';
		[java.getTxtInFolder(java.unrarFile('pack/archive.rar')),
			java.getTxtInFolder(java.unArchiveFile('pack/archive.rar')),
			java.getRarStringContent(hexRar, 'a.txt', 'GBK'),
			java.bytesToStr(java.getRarByteArrayContent(hexRar, 'a.txt'), 'GBK'),
			java.getRarByteArrayContent(hexRar, 'missing.txt') === null].join('|');
	`)
	if err != nil || got != strings.Repeat(wantGBKDecoded+"|", 4)+"true" {
		t.Fatalf("RAR methods = %q, %v", got, err)
	}

	// Bad RAR data and 7z return clear errors naming the format.
	for _, tc := range []struct{ code, want string }{
		{`java.un7zFile('pack/archive.7z')`, "7z"},
		{`java.getRarByteArrayContent('504b0506', 'a.txt')`, "RAR"},
		{`java.get7zByteArrayContent('504b0506', 'a.txt')`, "7z"},
		{`java.getRarStringContent('504b0506', 'a.txt', 'GBK')`, "RAR"},
		{`java.get7zStringContent('504b0506', 'a.txt')`, "7z"},
	} {
		_, err := eval(tc.code)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) || strings.Contains(err.Error(), "暂不支持") {
			t.Errorf("%s err = %v, want clear %s backend error", tc.code, err, tc.want)
		}
	}

	// Empty paths, path traversal in archive and into CacheDir, and stale symlink protection
	if got, err := eval(`java.unzipFile('') + '|' + java.getTxtInFolder('')`); err != nil || got != "|" {
		t.Errorf("empty args = %q, %v", got, err)
	}
	_, err = eval(`java.unzipFile('../outside.zip')`)
	if err == nil {
		t.Error("expected traversal zipPath to fail")
	}
	// Malicious archive with ../escape.txt
	evilZip := buildTestZipBytes(t, []struct {
		name string
		body []byte
	}{{"../escape-from-zip.txt", []byte("pwned")}})
	_ = os.WriteFile(filepath.Join(cacheDir, "evil.zip"), evilZip, 0o600)
	_, err = eval(`java.unzipFile('evil.zip')`)
	if err == nil || !strings.Contains(err.Error(), "SecurityException") {
		t.Errorf("evil zip err = %v, want SecurityException", err)
	}
	if _, serr := os.Stat(filepath.Join(filepath.Dir(cacheDir), "escape-from-zip.txt")); !os.IsNotExist(serr) {
		t.Fatal("evil zip wrote outside CacheDir")
	}

	// fileClass list/listFiles/isDirectory/getPath/getAbsolutePath/getParent
	os.MkdirAll(filepath.Join(cacheDir, "fdir"), 0o700)
	os.WriteFile(filepath.Join(cacheDir, "fdir", "x.txt"), []byte("12345"), 0o600)
	got, err = eval(`
		var d = java.getFile('fdir');
		var fs = d.listFiles();
		var names = d.list();
		[d.isDirectory(), d.isFile(), names.length, fs.length, fs[0].getName(), fs[0].isFile(), fs[0].length(), java.getFile('fdir/x.txt').getParent(), fs[0].getPath()].join('|');
	`)
	if err != nil || got != "true|false|1|1|x.txt|true|5|fdir|fdir/x.txt" {
		t.Errorf("file methods = %q, %v", got, err)
	}
}

func TestJSQueryTTFAndReplaceFont(t *testing.T) {
	// err font: 'A'->g1("10,20"), 'B'->g2("30,120"), 'C'->g3("50,60")
	errFont := makeTinyFont(0x41, []int{1, 2, 3}, []string{"", "10,20", "30,120", "50,60"})
	// corr font: 'O'(0x4F)->g1("10,20"), 'P'(0x50)->g3("50,60")
	corrFont := makeTinyFont(0x4F, []int{1, 3}, []string{"", "10,20", "", "50,60"})

	var fontHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/err.ttf":
			fontHits.Add(1)
			_, _ = w.Write(errFont)
		case "/corr.ttf":
			_, _ = w.Write(corrFont)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	eng, _ := newTestEngine(t)
	eng.CacheDir = t.TempDir()
	_ = os.WriteFile(filepath.Join(eng.CacheDir, "local.ttf"), errFont, 0o600)
	errB64 := base64.StdEncoding.EncodeToString(errFont)
	corrB64 := base64.StdEncoding.EncodeToString(corrFont)

	eval := func(code string) (string, error) { return evalSourceJS(t, eng, srv.URL, code) }

	// replaceFont both overloads, filter flag, blank chars, null font passthrough
	got, err := eval(`
		var eq = java.queryTTF('` + errB64 + `');
		var cq = java.queryBase64TTF('` + corrB64 + `');
		var a = java.replaceFont('ABC D　', eq, cq);
		var b = java.replaceFont('ABC D　', eq, cq, true);
		var c = java.replaceFont('ABC', eq, null);
		[a, b, c].join('|');
	`)
	if err != nil {
		t.Fatalf("replaceFont error: %v", err)
	}
	// 'A' -> 'O', 'B' unmapped in corr -> 'B' (kept in both), 'C' -> 'P', unmapped 'D'/U+3000 dropped only with filter
	if got != "OBP D　|OBP |ABC" {
		t.Fatalf("replaceFont = %q", got)
	}

	// Methods and map fields on QueryTTF
	got, err = eval(`
		var q = java.queryTTF('` + errB64 + `');
		var g = q.getGlyfByUnicode(0x41);
		[q.getGlyfIdByUnicode(0x41), g, q.getGlyfById(1) === g, q.getUnicodeByGlyf(g), q.getGlyfIdByUnicode(0x99), q.getGlyfByUnicode(0x99) === null, q.isBlankUnicode(0x20), q.isBlankUnicode(0x41), q.unicodeToGlyph.get('65'), q.unicodeToGlyphId.get('65'), q.glyphToUnicode.get(g)].join('|');
	`)
	if err != nil {
		t.Fatalf("QueryTTF methods error: %v", err)
	}

	parts := strings.Split(got, "|")
	if len(parts) != 11 || parts[0] != "1" || parts[1] != "10,20" || parts[3] != "65" || parts[4] != "0" || parts[5] != "true" || parts[6] != "true" || parts[7] != "false" || parts[8] != "10,20" || parts[9] != "1" || parts[10] != "65" {
		t.Fatalf("QueryTTF method values wrong: %v", parts)
	}

	// Local CacheDir file input
	if got, err := eval(`java.queryTTF('local.ttf').getGlyfByUnicode(0x41) + '|' + java.queryTTF('/local.ttf', false).getGlyfIdByUnicode(0x43)`); err != nil || got != "10,20|3" {
		t.Fatalf("local file queryTTF = %q, %v", got, err)
	}
	// Bytes input
	if got, err := eval(`java.queryTTF(java.base64DecodeToByteArray('` + errB64 + `')).getGlyfByUnicode(0x41)`); err != nil || got != "10,20" {
		t.Fatalf("bytes queryTTF = %q, %v", got, err)
	}

	// URL download + LRU cache by input string (1 network fetch), useCache=false refetches
	got, err = eval(`
		var u = '` + srv.URL + `/err.ttf';
		java.queryTTF(u).getGlyfIdByUnicode(0x41);
		java.queryTTF(u).getGlyfIdByUnicode(0x41);
		java.queryTTF(u, false).getGlyfIdByUnicode(0x41);
		'ok';
	`)
	if err != nil || got != "ok" {
		t.Fatalf("url queryTTF = %q, %v", got, err)
	}
	if n := fontHits.Load(); n != 2 {
		t.Fatalf("font fetched %d times, want 2 (1 cached + 1 uncached)", n)
	}

	// Non-font types, null and empty string return null
	if got, err := eval(`[java.queryTTF(123), java.queryTTF(null), java.queryTTF('')].map(function(x){return x === null;}).join(',')`); err != nil || got != "true,true,true" {
		t.Fatalf("non-font queryTTF = %q, %v", got, err)
	}
}
