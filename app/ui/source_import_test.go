package ui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	myui "github.com/egoist/mygo/ui"

	"legado-mygo/core/model"
	"legado-mygo/locales"
)

func TestImportFetchURLUAAndErrors(t *testing.T) {
	uaCh := make(chan []string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uaCh <- r.Header.Values("User-Agent")
		switch r.URL.Path {
		case "/status":
			http.Error(w, "nope", http.StatusInternalServerError)
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("a", maxImportBytes+1)))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	body, err := fetchImportURL(ctx, srv.URL+"/default")
	if err != nil || body != `{"ok":true}` {
		t.Fatalf("fetch default = %q, %v", body, err)
	}
	if ua := <-uaCh; len(ua) != 1 || ua[0] != "Legado" {
		t.Fatalf("default User-Agent = %q, want Legado", ua)
	}

	if _, err := fetchImportURL(ctx, srv.URL+"/default#requestWithoutUA"); err != nil {
		t.Fatalf("fetch without UA: %v", err)
	}
	if ua := <-uaCh; len(ua) != 0 {
		t.Fatalf("requestWithoutUA sent User-Agent = %q", ua)
	}

	if _, err := fetchImportURL(ctx, srv.URL+"/status"); err == nil || !strings.Contains(err.Error(), "服务器返回 HTTP 500") {
		t.Fatalf("status error = %v", err)
	}
	<-uaCh

	if _, err := fetchImportURL(ctx, srv.URL+"/big"); err == nil || !strings.Contains(err.Error(), "导入内容超过 16 MB") {
		t.Fatalf("size cap error = %v", err)
	}
	<-uaCh

	if _, err := fetchImportURL(ctx, "ftp://example.com/a.json"); err == nil || !strings.Contains(err.Error(), "网址格式无效") {
		t.Fatalf("invalid URL error = %v", err)
	}

	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	if _, err := fetchImportURL(ctx, closedURL+"/a.json"); err == nil || !strings.Contains(err.Error(), "网络请求失败") {
		t.Fatalf("network error = %v", err)
	}
}

func TestUnwrapLegadoImportLinkAndResolve(t *testing.T) {
	cases := []struct {
		raw      string
		wantKind string
		wantSrc  string
	}{
		{"legado://import/bookSource?src=" + url.QueryEscape("https://example.com/a.json"), importKindBookSource, "https://example.com/a.json"},
		{"legado://booksource/importonline?src=" + url.QueryEscape("https://example.com/b.json"), importKindBookSource, "https://example.com/b.json"},
		{"legado://import/replaceRule?src=" + url.QueryEscape("https://example.com/r.json"), importKindReplaceRule, "https://example.com/r.json"},
		{"legado://replace/importonline?src=" + url.QueryEscape("https://example.com/r2.json"), importKindReplaceRule, "https://example.com/r2.json"},
		{"legado://import/dictRule?src=" + url.QueryEscape("https://example.com/d.json"), importKindDictRule, "https://example.com/d.json"},
		{"legado://dict/importonline?src=" + url.QueryEscape("https://example.com/d2.json"), importKindDictRule, "https://example.com/d2.json"},
		{"legado://import/textTocRule?src=" + url.QueryEscape("https://example.com/t.json"), importKindTextTocRule, "https://example.com/t.json"},
		{"legado://import/bookSource?src=https://example.com/a.json#requestWithoutUA", importKindBookSource, "https://example.com/a.json#requestWithoutUA"},
		{"legado://import/bookSource?src=" + url.QueryEscape("https://example.com/a.json#requestWithoutUA"), importKindBookSource, "https://example.com/a.json#requestWithoutUA"},
		{"LEGADO://IMPORT/BookSource?src=" + url.QueryEscape("https://example.com/c.json"), importKindBookSource, "https://example.com/c.json"},
	}
	for _, tc := range cases {
		kind, src, err := unwrapLegadoImportLink(tc.raw)
		if err != nil {
			t.Errorf("unwrap %q: %v", tc.raw, err)
			continue
		}
		if kind != tc.wantKind || src != tc.wantSrc {
			t.Errorf("unwrap %q = (%q, %q), want (%q, %q)", tc.raw, kind, src, tc.wantKind, tc.wantSrc)
		}
	}

	bad := []struct {
		raw  string
		want string
	}{
		{"legado://import/bookSource", "缺少 src 参数"},
		{"legado://import/unknown?src=x", "不支持的导入链接类型"},
		{"legado://other/x?src=x", "无法识别的 legado 导入链接"},
		{"legado://booksource/other?src=x", "无法识别的 legado 导入链接"},
	}
	for _, tc := range bad {
		if _, _, err := unwrapLegadoImportLink(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("unwrap %q error = %v, want %q", tc.raw, err, tc.want)
		}
	}

	ctx := context.Background()
	link := "legado://import/replaceRule?src=" + url.QueryEscape("https://example.com/r.json")
	if _, err := resolveImportContent(ctx, link, importKindBookSource); err == nil || !strings.Contains(err.Error(), "该链接用于导入替换规则，不能用于导入书源") {
		t.Fatalf("kind mismatch error = %v", err)
	}
	rawJSON := `{"bookSourceName":"本地","bookSourceUrl":"https://local.test"}`
	got, err := resolveImportContent(ctx, rawJSON, importKindBookSource)
	if err != nil || got != rawJSON {
		t.Fatalf("resolve raw JSON = %q, %v", got, err)
	}
}

func TestImportSourceURLsWrapper(t *testing.T) {
	var (
		mu       sync.Mutex
		requests = map[string]int{}
		uas      = map[string]string{}
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/one.json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path]++
		uas[r.URL.Path] = r.Header.Get("User-Agent")
		mu.Unlock()
		fmt.Fprint(w, `[{"bookSourceName":"包装一","bookSourceUrl":"https://wrapper-one.test","bookSourceType":0,"enabled":true,"searchUrl":"https://wrapper-one.test/s?q={{key}}"}]`)
	})
	mux.HandleFunc("/two.json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path]++
		uas[r.URL.Path] = r.Header.Get("User-Agent")
		mu.Unlock()
		fmt.Fprint(w, `[{"bookSourceName":"包装二","bookSourceUrl":"https://wrapper-two.test","bookSourceType":0,"enabled":true,"searchUrl":"https://wrapper-two.test/s?q={{key}}"}]`)
	})
	mux.HandleFunc("/nested.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"sourceUrls":[%q]}`, srvURL(r, "/one.json"))
	})
	mux.HandleFunc("/missing.json", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx := context.Background()
	wrapper := fmt.Sprintf(`{"sourceUrls":[%q,%q,%q]}`,
		srv.URL+"/one.json", srv.URL+"/two.json#requestWithoutUA", srv.URL+"/one.json")
	list, skipped, err := parseSourceImportText(ctx, wrapper, 0, make(map[string]bool))
	if err != nil {
		t.Fatalf("wrapper parse: %v", err)
	}
	if len(list) != 2 || skipped != 0 {
		t.Fatalf("wrapper sources = %d, skipped=%d; want 2, 0", len(list), skipped)
	}
	if list[0].Name != "包装一" || list[1].Name != "包装二" {
		t.Fatalf("wrapper names = %q, %q", list[0].Name, list[1].Name)
	}
	mu.Lock()
	if requests["/one.json"] != 1 || requests["/two.json"] != 1 {
		t.Fatalf("wrapper requests = %v", requests)
	}
	if uas["/one.json"] != "Legado" || uas["/two.json"] != "" {
		t.Fatalf("wrapper UAs = %v", uas)
	}
	mu.Unlock()

	nested := fmt.Sprintf(`{"sourceUrls":[%q]}`, srv.URL+"/nested.json")
	list, _, err = parseSourceImportText(ctx, nested, 0, make(map[string]bool))
	if err != nil || len(list) != 1 || list[0].Name != "包装一" {
		t.Fatalf("nested wrapper = %+v, %v", list, err)
	}

	badCases := []struct {
		body string
		want string
	}{
		{`{"sourceUrls":"x"}`, "sourceUrls 必须是网址数组"},
		{`{"sourceUrls":[123]}`, "sourceUrls 第 1 项不是网址"},
		{`{"sourceUrls":[]}`, "sourceUrls 中没有网址"},
		{`{"sourceUrls":["not-a-url"]}`, "sourceUrls 包含无效网址"},
		{`{"sourceUrls":[` + fmt.Sprintf("%q", srv.URL+"/missing.json") + `]}`, "HTTP 404"},
	}
	for _, tc := range badCases {
		if _, _, err := parseSourceImportText(ctx, tc.body, 0, make(map[string]bool)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("wrapper %s error = %v, want %q", tc.body, err, tc.want)
		}
	}

	urls := make([]string, maxSourceURLs+1)
	for i := range urls {
		urls[i] = fmt.Sprintf("%q", fmt.Sprintf("%s/one.json?i=%d", srv.URL, i))
	}
	tooMany := `{"sourceUrls":[` + strings.Join(urls, ",") + `]}`
	if _, _, err := parseSourceImportText(ctx, tooMany, 0, make(map[string]bool)); err == nil || !strings.Contains(err.Error(), "超过 20 个") {
		t.Fatalf("too many URLs error = %v", err)
	}
}

func srvURL(r *http.Request, path string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}

func makeQRImage(t *testing.T, text string, size int) image.Image {
	t.Helper()
	matrix, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, size, size, nil)
	if err != nil {
		t.Fatalf("encode QR %q: %v", text, err)
	}
	img := image.NewGray(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if matrix.Get(x, y) {
				img.SetGray(x, y, color.Gray{Y: 0})
			} else {
				img.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	return img
}

func encodeTestImage(t *testing.T, img image.Image, format string) []byte {
	t.Helper()
	var buf strings.Builder
	switch format {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
	case "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
			t.Fatal(err)
		}
	case "gif":
		if err := gif.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown format %q", format)
	}
	return []byte(buf.String())
}

func writeTestQRFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	data := encodeTestImage(t, makeQRImage(t, text, 360), "png")
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func invertImage(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(255 - r>>8), G: uint8(255 - g>>8), B: uint8(255 - bl>>8), A: 255,
			})
		}
	}
	return dst
}

func rotateImage(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(b.Min.X+(h-1-y), b.Min.Y+x))
		}
	}
	return dst
}

func TestQRDecodeImagesAndErrors(t *testing.T) {
	payload := "https://example.com/sources.json#requestWithoutUA"
	base := makeQRImage(t, payload, 360)
	for _, format := range []string{"png", "jpeg", "gif"} {
		data := encodeTestImage(t, base, format)
		got, err := decodeQRFromBytes(data)
		if err != nil || got != payload {
			t.Errorf("decode %s QR = %q, %v", format, got, err)
		}
	}
	const webpQRBase64 = "UklGRq4BAABXRUJQVlA4TKIBAAAvZ8FZAA8w//M///MfeJBa21YdWouBQFICpaQ0UhqlUAISwcgS4f4c7zsi+j8B/g9lYG8A+nWrcaqVfTt0S7WimuHWsMzdiu9y7BK0V5y5XwBLS6sYYJw/E3CrcWZ+LbSKgZm7x0/1FWfuVtQ0Sqv4PnbsDSuN0iqGtdsfuk8GpoXbD/zh4xWYmVbROC2tAsxMq2xKO3UMr1s1DVUeE/26hZXonjnjzP3iPXO/4DW8bg0rDQ9dWO7DMncrwMy0isZpaWfOCN0KT4Su8qilVXj02AUYpflOw+sWVhqb7aEzTrViWFoAHs00hZVGOXRhJeCWJ061Aku1Yjh4RoYX8GjuKo9mmvLE6ZePWWBmuDWsNLQCzI1hJfq5Uys8ceauwkp0K8C0tGOXu2pY6nW/1OtWI8MvnjUAw0pDKwYYhQ/7oftkYOZ+AU9klKYGpt9+vAJ7jdCtwDLTKmdvqdbN8PVEoKlhmWmnLkGrGJaWpoZlZj9/BST6dQswVHn0/GkaBeCJ0K9bWIlzp1oxMC2tAisNNzDKqWO/4xaWGcCw/PI5+z9M"
	webpData, err := base64.StdEncoding.DecodeString(webpQRBase64)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decodeQRFromBytes(webpData); err != nil || got != payload {
		t.Fatalf("decode webp QR = %q, %v", got, err)
	}
	if got, err := decodeQRFromBytes(encodeTestImage(t, invertImage(base), "png")); err != nil || got != payload {
		t.Fatalf("decode inverted QR = %q, %v", got, err)
	}
	if got, err := decodeQRFromBytes(encodeTestImage(t, rotateImage(base), "png")); err != nil || got != payload {
		t.Fatalf("decode rotated QR = %q, %v", got, err)
	}

	dir := t.TempDir()
	file := writeTestQRFile(t, dir, "qr.png", payload)
	if got, err := decodeQRFromFile(file); err != nil || got != payload {
		t.Fatalf("decodeQRFromFile = %q, %v", got, err)
	}
	if _, err := decodeQRFromFile(filepath.Join(dir, "missing.png")); err == nil || !strings.Contains(err.Error(), "读取二维码图片失败") {
		t.Fatalf("missing file error = %v", err)
	}
	if _, err := decodeQRFromBytes(nil); err == nil || !strings.Contains(err.Error(), "图片内容为空") {
		t.Fatalf("empty bytes error = %v", err)
	}
	if _, err := decodeQRFromBytes([]byte("not an image")); err == nil || !strings.Contains(err.Error(), "无法读取图片") {
		t.Fatalf("invalid bytes error = %v", err)
	}
	blank := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range blank.Pix {
		blank.Pix[i] = 255
	}
	if _, err := decodeQRFromBytes(encodeTestImage(t, blank, "png")); err == nil || !strings.Contains(err.Error(), "未在图片中找到二维码") {
		t.Fatalf("no QR error = %v", err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSourceImportURLPreviewOptionsAndSave(t *testing.T) {
	sameJSON := `{"bookSourceName":"已有同内容源","bookSourceUrl":"https://same.test","bookSourceGroup":"同组","bookSourceType":0,"enabled":true,"customOrder":9,"lastUpdateTime":300,"searchUrl":"https://same.test/s?q={{key}}"}`
	sameParsed, err := model.ParseSources("[" + sameJSON + "]")
	if err != nil || len(sameParsed) != 1 {
		t.Fatalf("parse same source: %v, %v", sameParsed, err)
	}
	sameSrc := sameParsed[0]

	oldUpdTime := &model.BookSource{
		Name: "旧名时间", URL: "https://old-updtime.test", Group: "旧分组",
		Enabled: false, EnabledExplore: false, CustomOrder: 7, LastUpdateTime: 100,
		SearchURL: "https://old-updtime.test/old?q={{key}}",
	}
	oldUpdContent := &model.BookSource{
		Name: "旧名内容", URL: "https://old-updcontent.test", Group: "旧分组2",
		Enabled: false, EnabledExplore: false, CustomOrder: 11, LastUpdateTime: 300,
		SearchURL: "https://old-updcontent.test/old?q={{key}}",
	}

	incoming := "[" + strings.Join([]string{
		`{"bookSourceName":"网址新增源","bookSourceUrl":"https://new.test","bookSourceType":0,"enabled":true,"searchUrl":"https://new.test/s?q={{key}}"}`,
		`{"bookSourceName":"新名时间","bookSourceUrl":"https://old-updtime.test","bookSourceGroup":"新分组","bookSourceType":0,"enabled":true,"customOrder":0,"lastUpdateTime":200,"searchUrl":"https://old-updtime.test/new?q={{key}}"}`,
		`{"bookSourceName":"新名内容","bookSourceUrl":"https://old-updcontent.test","bookSourceGroup":"新分组2","bookSourceType":0,"enabled":true,"customOrder":0,"lastUpdateTime":300,"searchUrl":"https://old-updcontent.test/new?q={{key}}"}`,
		sameJSON,
		`{"bookSourceName":"缺少链接","bookSourceType":0}`,
	}, ",") + "]"

	var (
		mu       sync.Mutex
		uaHeader []string
		hits     int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uaHeader = r.Header.Values("User-Agent")
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, incoming)
	}))
	defer srv.Close()

	app, db := newTestApp(t, filepath.Join(t.TempDir(), "url-import.db"), nil)
	if err := db.SaveSources(oldUpdTime, oldUpdContent, sameSrc); err != nil {
		t.Fatal(err)
	}
	app.reloadSources()
	tt := myui.NewTester(app.View, 960, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")

	click(t, tt, "导入书源")
	link := "legado://import/bookSource?src=" + url.QueryEscape(srv.URL+"/sources.json#requestWithoutUA")
	replaceText(t, tt, "书源 JSON 或网址", link)
	click(t, tt, "解析预览")
	waitUntil(t, tt, 3*time.Second, "URL import preview", func() bool {
		return tt.HasText("新增 1 · 更新 2 · 已有 1 · 跳过无效 1")
	})
	for _, want := range []string{"[新增] 网址新增源", "[更新] 新名时间", "[更新] 新名内容", "[已有] 已有同内容源"} {
		if !tt.HasText(want) {
			t.Fatalf("preview missing %q; texts=%q", want, tt.Texts())
		}
	}
	if !tt.Checked("导入书源:网址新增源") || !tt.Checked("导入书源:新名时间") ||
		!tt.Checked("导入书源:新名内容") || tt.Checked("导入书源:已有同内容源") {
		t.Fatalf("unexpected default selection")
	}
	if !tt.HasText("已选择 3 个") {
		t.Fatalf("selected count wrong: %q", tt.Texts())
	}
	mu.Lock()
	if hits != 1 || len(uaHeader) != 0 {
		t.Fatalf("server hits=%d UA=%q", hits, uaHeader)
	}
	mu.Unlock()
	if src, _ := db.Source("https://new.test"); src != nil {
		t.Fatal("source saved before confirm")
	}

	tt.Resize(360, 780)
	tt.Frame()
	if !tt.HasText("新增 1 · 更新 2 · 已有 1 · 跳过无效 1") {
		t.Fatalf("narrow preview missing summary: %q", tt.Texts())
	}
	click(t, tt, "取消全选书源")
	waitUntil(t, tt, 2*time.Second, "deselect all", func() bool { return tt.HasText("已选择 0 个") })
	click(t, tt, "全选书源")
	waitUntil(t, tt, 2*time.Second, "select all", func() bool { return tt.HasText("已选择 4 个") })
	click(t, tt, "取消全选书源")
	waitUntil(t, tt, 2*time.Second, "deselect all again", func() bool { return tt.HasText("已选择 0 个") })
	click(t, tt, "只选择新增和更新的书源")
	waitUntil(t, tt, 2*time.Second, "select changed", func() bool { return tt.HasText("已选择 3 个") })
	if tt.Checked("导入书源:已有同内容源") {
		t.Fatal("unchanged source selected by changed filter")
	}

	click(t, tt, "导入时保留原名称")
	click(t, tt, "导入时保留原分组")
	click(t, tt, "导入时保留原启用状态")
	tt.Frame()
	if !tt.Checked("导入时保留原名称") || !tt.Checked("导入时保留原分组") || !tt.Checked("导入时保留原启用状态") {
		t.Fatal("keep options not checked")
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 4*time.Second, "URL import saved", func() bool {
		if app.sourceImport.open.Peek() {
			return false
		}
		src, err := db.Source("https://new.test")
		return err == nil && src != nil
	})
	if !tt.HasText("已导入 3 个书源") || !tt.HasText("跳过 1 条无效内容") {
		t.Fatalf("missing import summary: %q", tt.Texts())
	}

	newSrc, _ := db.Source("https://new.test")
	if newSrc == nil || newSrc.Name != "网址新增源" || !newSrc.Enabled {
		t.Fatalf("new source = %+v", newSrc)
	}
	updTime, _ := db.Source("https://old-updtime.test")
	if updTime == nil || updTime.Name != "旧名时间" || updTime.Group != "旧分组" ||
		updTime.Enabled || updTime.EnabledExplore || updTime.CustomOrder != 7 ||
		updTime.LastUpdateTime != 200 || !strings.Contains(updTime.SearchURL, "/new") {
		t.Fatalf("updated time source = %+v", updTime)
	}
	updContent, _ := db.Source("https://old-updcontent.test")
	if updContent == nil || updContent.Name != "旧名内容" || updContent.Group != "旧分组2" ||
		updContent.Enabled || updContent.EnabledExplore || updContent.CustomOrder != 11 ||
		!strings.Contains(updContent.SearchURL, "/new") {
		t.Fatalf("updated content source = %+v", updContent)
	}
	same, _ := db.Source("https://same.test")
	if same == nil || same.Name != "已有同内容源" {
		t.Fatalf("same source = %+v", same)
	}
	assertCleanTester(t, tt)
}

func TestSourceQRImageImportAndErrors(t *testing.T) {
	var (
		mu       sync.Mutex
		uaHeader []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uaHeader = r.Header.Values("User-Agent")
		mu.Unlock()
		fmt.Fprint(w, `[{"bookSourceName":"二维码网址书源","bookSourceUrl":"https://qr-url.test","bookSourceType":0,"enabled":true,"searchUrl":"https://qr-url.test/s?q={{key}}"}]`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	urlQR := writeTestQRFile(t, dir, "url.png", srv.URL+"/url.json#requestWithoutUA")
	jsonQRPayload := `{"bookSourceName":"QR JSON Source","bookSourceUrl":"https://qr-json.test","bookSourceType":0,"enabled":true,"searchUrl":"https://qr-json.test/s?q={{key}}"}`
	jsonQR := writeTestQRFile(t, dir, "json.png", jsonQRPayload)
	blank := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range blank.Pix {
		blank.Pix[i] = 255
	}
	noQR := filepath.Join(dir, "blank.png")
	if err := os.WriteFile(noQR, encodeTestImage(t, blank, "png"), 0o644); err != nil {
		t.Fatal(err)
	}

	var pickMu sync.Mutex
	pickPath := ""
	var pickedExts []string
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "qr-import.db"), func(_ string, exts []string) ([]string, error) {
		pickMu.Lock()
		p := pickPath
		pickedExts = append([]string(nil), exts...)
		pickMu.Unlock()
		if p == "" {
			return nil, nil
		}
		return []string{p}, nil
	})
	setPick := func(p string) {
		pickMu.Lock()
		pickPath = p
		pickMu.Unlock()
	}
	tt := myui.NewTester(app.View, 960, 760)
	t.Cleanup(tt.Close)
	click(t, tt, "导航:书源")

	setPick(urlQR)
	click(t, tt, "书源更多选项")
	click(t, tt, "二维码导入")
	waitUntil(t, tt, 4*time.Second, "QR URL preview", func() bool {
		return tt.HasText("新增 1 · 更新 0 · 已有 0 · 跳过无效 0") && tt.HasText("二维码网址书源")
	})
	mu.Lock()
	if len(uaHeader) != 0 {
		t.Fatalf("QR URL sent User-Agent = %q", uaHeader)
	}
	mu.Unlock()
	pickMu.Lock()
	exts := append([]string(nil), pickedExts...)
	pickMu.Unlock()
	if strings.Join(exts, ",") != "png,jpg,jpeg,webp,gif" {
		t.Fatalf("QR image picker extensions = %v", exts)
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 4*time.Second, "QR URL saved", func() bool {
		if app.sourceImport.open.Peek() {
			return false
		}
		src, err := db.Source("https://qr-url.test")
		return err == nil && src != nil
	})
	if !tt.HasText("二维码网址书源") {
		t.Fatalf("QR source not shown: %q", tt.Texts())
	}

	click(t, tt, "导入书源")
	waitUntil(t, tt, 2*time.Second, "import dialog open", func() bool { return app.sourceImport.open.Peek() })
	setPick(noQR)
	click(t, tt, "从图片识别二维码")
	waitUntil(t, tt, 4*time.Second, "no QR error", func() bool {
		return tt.HasText("识别二维码图片失败：未在图片中找到二维码")
	})
	if !app.sourceImport.open.Peek() {
		t.Fatal("import dialog closed on QR decode error")
	}
	setPick(jsonQR)
	click(t, tt, "从图片识别二维码")
	waitUntil(t, tt, 4*time.Second, "raw JSON QR preview", func() bool {
		return tt.HasText("新增 1 · 更新 0 · 已有 0 · 跳过无效 0") && tt.HasText("QR JSON Source")
	})
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 4*time.Second, "row QR saved", func() bool {
		if app.sourceImport.open.Peek() {
			return false
		}
		src, err := db.Source("https://qr-json.test")
		return err == nil && src != nil
	})
	assertCleanTester(t, tt)
}

type fakeQRScanner struct {
	view   myui.TestWebView
	mu     sync.Mutex
	closes int
}

func (f *fakeQRScanner) View() myui.NativeWebView { return &f.view }

func (f *fakeQRScanner) Close() {
	f.mu.Lock()
	f.closes++
	f.mu.Unlock()
}

func (f *fakeQRScanner) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closes
}

func TestSourceCameraScanOverlayLifecycle(t *testing.T) {
	var (
		openMu   sync.Mutex
		openErr  error
		onCode   func(string)
		scanners []*fakeQRScanner
	)
	app, db := newTestApp(t, filepath.Join(t.TempDir(), "scan.db"), nil)
	app.cfg.CanScanCamera = true
	app.cfg.OpenQRScanner = func(cb func(string)) (QRScanner, error) {
		openMu.Lock()
		defer openMu.Unlock()
		if openErr != nil {
			return nil, openErr
		}
		onCode = cb
		sc := &fakeQRScanner{}
		scanners = append(scanners, sc)
		return sc, nil
	}
	getLast := func() (*fakeQRScanner, func(string)) {
		openMu.Lock()
		defer openMu.Unlock()
		return scanners[len(scanners)-1], onCode
	}

	dir := t.TempDir()
	firstPayload := `{"bookSourceName":"扫码新增源","bookSourceUrl":"https://scan.test","bookSourceType":0,"enabled":true,"searchUrl":"https://scan.test/s?q={{key}}"}`
	secondPayload := `{"bookSourceName":"扫码第二源","bookSourceUrl":"https://scan2.test","bookSourceType":0,"enabled":true,"searchUrl":"https://scan2.test/s?q={{key}}"}`
	imageQR := writeTestQRFile(t, dir, "scan.png", `{"bookSourceName":"扫码图片源","bookSourceUrl":"https://scan-image.test","bookSourceType":0,"enabled":true,"searchUrl":"https://scan-image.test/s?q={{key}}"}`)

	var pickMu sync.Mutex
	pickPath := ""
	app.cfg.PickFiles = func(_ string, _ []string) ([]string, error) {
		pickMu.Lock()
		p := pickPath
		pickMu.Unlock()
		if p == "" {
			return nil, nil
		}
		return []string{p}, nil
	}
	tt := myui.NewTester(app.View, 430, 780)
	t.Cleanup(tt.Close)
	click(t, tt, "底部:书源")

	// Live camera plugin failure falls back with a clear Chinese message.
	openMu.Lock()
	openErr = errors.ErrUnsupported
	openMu.Unlock()
	click(t, tt, "导入书源")
	waitUntil(t, tt, 2*time.Second, "dialog open", func() bool { return app.sourceImport.open.Peek() })
	click(t, tt, "用相机扫描二维码")
	waitUntil(t, tt, 2*time.Second, "camera unsupported message", func() bool {
		return tt.HasText("当前设备不支持相机扫码，请使用“从图片识别二维码”")
	})
	if app.screen.Peek() != ScreenMain || len(scanners) != 0 {
		t.Fatal("unsupported camera should not open scanner")
	}
	openMu.Lock()
	openErr = nil
	openMu.Unlock()

	// First valid code wins, duplicates are ignored, and the scanner closes once.
	click(t, tt, "用相机扫描二维码")
	waitUntil(t, tt, 2*time.Second, "scanner overlay", func() bool {
		return app.screen.Peek() == ScreenQRScan && tt.HasText("扫描二维码") &&
			tt.HasText("从相册选图") && tt.HasText("取消扫码")
	})
	sc1, cb1 := getLast()
	done := make(chan struct{})
	go func() {
		cb1(firstPayload)
		cb1(secondPayload)
		close(done)
	}()
	<-done
	waitUntil(t, tt, 4*time.Second, "scanned preview", func() bool {
		return app.screen.Peek() == ScreenMain && app.sourceImport.open.Peek() &&
			tt.HasText("新增 1 · 更新 0 · 已有 0 · 跳过无效 0") && tt.HasText("扫码新增源")
	})
	if sc1.closeCount() != 1 {
		t.Fatalf("scanner closes after first code = %d", sc1.closeCount())
	}
	if tt.HasText("扫码第二源") {
		t.Fatal("duplicate code should be ignored")
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 4*time.Second, "scan source saved", func() bool {
		if app.sourceImport.open.Peek() {
			return false
		}
		src, err := db.Source("https://scan.test")
		return err == nil && src != nil
	})
	if src, err := db.Source("https://scan2.test"); err != nil || src != nil {
		t.Fatalf("second scan source = %+v, %v", src, err)
	}
	if sc1.closeCount() != 1 {
		t.Fatalf("scanner closes after save = %d", sc1.closeCount())
	}

	// Cancel closes the camera and returns to the import dialog.
	click(t, tt, "导入书源")
	waitUntil(t, tt, 2*time.Second, "dialog open for cancel", func() bool { return app.sourceImport.open.Peek() })
	click(t, tt, "用相机扫描二维码")
	waitUntil(t, tt, 2*time.Second, "scanner overlay for cancel", func() bool {
		return app.screen.Peek() == ScreenQRScan
	})
	sc2, _ := getLast()
	click(t, tt, "取消扫码")
	waitUntil(t, tt, 2*time.Second, "scanner canceled", func() bool {
		return app.screen.Peek() == ScreenMain && app.sourceImport.open.Peek()
	})
	if sc2.closeCount() != 1 {
		t.Fatalf("cancel scanner closes = %d", sc2.closeCount())
	}

	// Picking a QR image from inside the scanner closes it and opens the preview.
	click(t, tt, "用相机扫描二维码")
	waitUntil(t, tt, 2*time.Second, "scanner overlay for image", func() bool {
		return app.screen.Peek() == ScreenQRScan
	})
	sc3, _ := getLast()
	pickMu.Lock()
	pickPath = imageQR
	pickMu.Unlock()
	click(t, tt, "从相册选图")
	waitUntil(t, tt, 4*time.Second, "scanner image preview", func() bool {
		return app.screen.Peek() == ScreenMain && app.sourceImport.open.Peek() &&
			tt.HasText("新增 1 · 更新 0 · 已有 0 · 跳过无效 0") && tt.HasText("扫码图片源")
	})
	if sc3.closeCount() != 1 {
		t.Fatalf("scanner closes after image pick = %d", sc3.closeCount())
	}
	click(t, tt, "取消")
	waitUntil(t, tt, 2*time.Second, "dialog canceled", func() bool { return !app.sourceImport.open.Peek() })

	// Closing the app destroys an active scanner once.
	click(t, tt, "导入书源")
	waitUntil(t, tt, 2*time.Second, "dialog open for close", func() bool { return app.sourceImport.open.Peek() })
	click(t, tt, "用相机扫描二维码")
	waitUntil(t, tt, 2*time.Second, "scanner overlay for close", func() bool {
		return app.screen.Peek() == ScreenQRScan
	})
	sc4, _ := getLast()
	app.SaveOnClose()
	if sc4.closeCount() != 1 {
		t.Fatalf("SaveOnClose scanner closes = %d", sc4.closeCount())
	}
	app.closeQRScanner()
	if sc4.closeCount() != 1 {
		t.Fatalf("SaveOnClose then UI close closes = %d", sc4.closeCount())
	}
	assertCleanTester(t, tt)
}

func TestOpenSourceJSONFileReportsResult(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.json")
	good := filepath.Join(dir, "good.json")
	goodJSON := `[{"bookSourceName":"文件导入源一","bookSourceUrl":"https://file-one.test","searchUrl":"https://file-one.test/s?q={{key}}"},{"bookSourceName":"文件导入源二","bookSourceUrl":"https://file-two.test","searchUrl":"https://file-two.test/s?q={{key}}"}]`
	if err := os.WriteFile(good, []byte(goodJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	app, db := newTestApp(t, filepath.Join(dir, "open.db"), nil)
	tt := myui.NewTester(app.View, 1000, 700)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Intentional behavior change: opening a .json file now previews first and
	// saves only after the user confirms the preview.
	openAndWaitStatus := func(path string) string {
		t.Helper()
		app.sourcesStatus.Set("")
		start := time.Now()
		app.OpenSourceJSONFile(path)
		if time.Since(start) > 200*time.Millisecond {
			t.Fatal("OpenSourceJSONFile blocked the calling goroutine")
		}
		waitUntil(t, tt, 3*time.Second, "source file status for "+filepath.Base(path), func() bool {
			return app.sourcesStatus.Peek() != ""
		})
		return app.sourcesStatus.Peek()
	}

	if msg := openAndWaitStatus(broken); !strings.HasPrefix(msg, locales.SourceImportFailedPrefix()) {
		t.Fatalf("broken file status = %q, want prefix %q", msg, locales.SourceImportFailedPrefix())
	}
	waitUntil(t, tt, 2*time.Second, "broken notice shown", func() bool { return app.extLinks.noticeOpen.Peek() })
	click(t, tt, "知道了")
	if msg := openAndWaitStatus(missing); !strings.HasPrefix(msg, locales.SourceImportReadFileFailedPrefix()) {
		t.Fatalf("missing file status = %q, want prefix %q", msg, locales.SourceImportReadFileFailedPrefix())
	}
	click(t, tt, "知道了")
	if list, _ := db.Sources(); len(list) != 0 {
		t.Fatalf("failed imports saved %d sources, want 0", len(list))
	}

	app.OpenSourceJSONFile(good)
	waitUntil(t, tt, 3*time.Second, "good file opens preview", func() bool {
		return len(app.sourceImport.items.Peek()) > 0 && tt.HasText("文件导入源一") && tt.HasText("文件导入源二")
	})
	if list, _ := db.Sources(); len(list) != 0 {
		t.Fatalf("file saved %d sources before confirmation, want 0", len(list))
	}
	click(t, tt, "确认导入选中的书源")
	waitUntil(t, tt, 3*time.Second, "confirmed file import saved", func() bool {
		list, _ := db.Sources()
		return len(list) == 2 && len(app.sources.Peek()) == 2
	})

	// Messages follow the app language, in English when English is active.
	tt.SetLocale("en")
	defer tt.SetLocale("")
	if msg := openAndWaitStatus(missing); !strings.HasPrefix(msg, "Failed to read source file: ") {
		t.Fatalf("English missing file status = %q", msg)
	}
	click(t, tt, "OK")
	if msg := openAndWaitStatus(broken); !strings.HasPrefix(msg, "Failed to import sources: ") {
		t.Fatalf("English broken file status = %q", msg)
	}
	click(t, tt, "OK")
	assertCleanTester(t, tt)
}
