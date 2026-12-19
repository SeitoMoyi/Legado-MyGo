package text

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func gbkBytes(t *testing.T, s string) []byte {
	t.Helper()
	b, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCharsetDetectionAndDecodePage(t *testing.T) {
	// Ported from Legado-iOS CharsetAndPagingTests.
	if got := DecodePage([]byte("<p>中文内容</p>"), ""); got != "<p>中文内容</p>" {
		t.Errorf("UTF-8 passthrough = %q", got)
	}
	// UTF-8 BOM stripped.
	withBOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte("標題內容")...)
	if got := DecodePage(withBOM, ""); got != "標題內容" {
		t.Errorf("BOM strip = %q", got)
	}
	// Empty data.
	if got := DecodePage(nil, ""); got != "" {
		t.Errorf("empty = %q", got)
	}
	// GBK declared in header.
	gbk := gbkBytes(t, `<div id="txt">第三章 试探期的结束与开始</div>`)
	if got := DecodePage(gbk, "GBK"); !strings.Contains(got, "第三章 试探期的结束与开始") {
		t.Errorf("GBK header = %q", got)
	}
	// GBK declared only in <meta>.
	metaHTML := gbkBytes(t, `<html><head><meta http-equiv="Content-Type" content="text/html; charset=gbk"></head><body><div>第四章 意外的收获</div></body></html>`)
	if got := DecodePage(metaHTML, ""); !strings.Contains(got, "第四章 意外的收获") {
		t.Errorf("GBK meta = %q", got)
	}
	// HTML5 <meta charset="gb2312">.
	meta5 := gbkBytes(t, `<html><head><meta charset="gb2312"></head><body>第五章 测试</body></html>`)
	if got := DecodePage(meta5, ""); !strings.Contains(got, "第五章 测试") {
		t.Errorf("GB2312 meta5 = %q", got)
	}
	// Statistical detection without any declaration.
	long := strings.Repeat("他抬起头，看见远处的山在雾中若隐若现。", 40)
	if got := DecodePage(gbkBytes(t, "<div>"+long+"</div>"), ""); !strings.Contains(got, "若隐若现") {
		t.Errorf("statistical GBK = %q", got)
	}
	// Big5 with explicit declaration.
	big5Text := "第九章 意外的收穫與結局測試"
	big5, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(big5Text))
	if err != nil {
		t.Fatal(err)
	}
	if got := DecodePage(big5, "big5"); got != big5Text {
		t.Errorf("Big5 = %q, want %q", got, big5Text)
	}
	// Encoding name aliases.
	for _, name := range []string{"utf-8", "UTF8", "gbk", "GB2312", "gb18030", "big5", "Shift_JIS", "EUC-KR", "ISO-8859-1"} {
		if _, err := LookupCharset(name); err != nil {
			t.Errorf("LookupCharset(%q) failed: %v", name, err)
		}
	}
	if _, err := LookupCharset("klingon"); err == nil {
		t.Error("expected error for unknown charset")
	}
}

func TestURLAndOptionHelpers(t *testing.T) {
	// AbsURL & SplitOption (including cases from WebViewRequestTests).
	if got := AbsURL("https://example.com/dir/page", "next.html"); got != "https://example.com/dir/next.html" {
		t.Errorf("AbsURL relative = %q", got)
	}
	if got := AbsURL("https://example.com/dir/page", "/abs"); got != "https://example.com/abs" {
		t.Errorf("AbsURL root = %q", got)
	}
	if got := AbsURL("https://example.com/dir/page", "javascript:void(0)"); got != "" {
		t.Errorf("AbsURL javascript = %q", got)
	}
	if got := AbsURL("https://example.com/dir/page", "data:text/plain,hi"); got != "data:text/plain,hi" {
		t.Errorf("AbsURL data = %q", got)
	}
	addr, opt := SplitOption(`https://a.test/中文路径,{"method":"POST","body":"a=1"}`)
	if addr != "https://a.test/中文路径" || opt != `{"method":"POST","body":"a=1"}` {
		t.Errorf("SplitOption(CJK) = (%q, %q)", addr, opt)
	}
	if d := SubDomain("https://m.book.example.com.cn/a"); d != "example.com.cn" {
		t.Errorf("SubDomain(.com.cn) = %q", d)
	}
	if d := SubDomain("http://127.0.0.1:8080/x"); d != "127.0.0.1" {
		t.Errorf("SubDomain(ip) = %q", d)
	}
	if got := URLEncode("a b+中/~*.-_", UTF8); got != "a+b%2B%E4%B8%AD%2F%7E*.-_" {
		t.Errorf("URLEncode UTF8 = %q", got)
	}
	gbk, _ := LookupCharset("GBK")
	if got := URLEncode("中", gbk); got != "%D6%D0" {
		t.Errorf("URLEncode GBK = %q", got)
	}
}

func TestFormattingAndConversions(t *testing.T) {
	if got := BookName("测试书名 作者：张三"); got != "测试书名" {
		t.Errorf("BookName = %q", got)
	}
	if got := BookAuthor("作者：张三 著"); got != "张三" {
		t.Errorf("BookAuthor = %q", got)
	}
	for _, falsy := range []string{"", "  ", "null", "false", "FALSE", "no", "not", "0"} {
		if IsTrue(falsy) {
			t.Errorf("IsTrue(%q) = true, want false", falsy)
		}
	}
	for _, truthy := range []string{"1", "true", "yes", "第一卷"} {
		if !IsTrue(truthy) {
			t.Errorf("IsTrue(%q) = false, want true", truthy)
		}
	}
	if got := NumberChapter("正文 第一百二十三章 标题"); got != "第123章" {
		t.Errorf("NumberChapter = %q", got)
	}
	if got := NumberChapter("序章"); got != "序章" {
		t.Errorf("NumberChapter(no match) = %q", got)
	}
	if got := ToSimplified("體驗"); got != "体验" {
		t.Errorf("ToSimplified = %q", got)
	}
	if got := ToTraditional("体验"); got != "體驗" {
		t.Errorf("ToTraditional = %q", got)
	}
	html := `<p>第一段&nbsp;内容</p><p>第二段<img src="/a.png"></p>`
	formatted := FormatHTML(html)
	if !strings.Contains(formatted, "第一段 内容") || strings.Contains(formatted, "<img") {
		t.Errorf("FormatHTML = %q", formatted)
	}
	withImg := FormatKeepImages(html, nil)
	if !strings.Contains(withImg, `<img src="/a.png">`) {
		t.Errorf("FormatKeepImages = %q", withImg)
	}
}
