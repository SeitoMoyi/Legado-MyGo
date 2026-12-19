// Package text converts between bytes, web encodings and readable text the way
// the rules expect.
package text

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gogs/chardet"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/encoding/unicode/utf32"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule/jsoup"
)

// Charset is a Java charset found by name. The zero value is UTF-8.
type Charset struct {
	name string
	enc  encoding.Encoding // nil for UTF-8
	max  rune              // for single-byte charsets that x/text has no exact match for
}

// UTF8 is the default charset.
var UTF8 = Charset{}

// LookupCharset is Charset.forName.
func LookupCharset(name string) (Charset, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	c := Charset{name: n}
	switch n {
	case "utf-8", "utf8", "unicode-1-1-utf-8":
		return UTF8, nil
	case "gb2312", "gbk", "gb_2312-80", "euc-cn", "cp936", "ms936", "windows-936", "x-gbk", "csgb2312":
		c.enc = simplifiedchinese.GBK
	case "gb18030", "gb-18030":
		c.enc = simplifiedchinese.GB18030
	case "unicode", "utf-16", "utf16", "x-utf-16be", "ucs-2":
		c.enc = unicode.UTF16(unicode.BigEndian, unicode.UseBOM)
	case "utf-16be":
		c.enc = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
	case "utf-16le", "x-utf-16le-bom":
		c.enc = unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
	case "utf-32", "utf-32be":
		c.enc = utf32.UTF32(utf32.BigEndian, utf32.UseBOM)
	case "utf-32le":
		c.enc = utf32.UTF32(utf32.LittleEndian, utf32.UseBOM)
	case "ascii", "us-ascii", "iso646-us":
		c.max = 0x7f
	case "iso-8859-1", "iso8859-1", "iso8859_1", "latin1", "l1":
		c.enc = charmap.ISO8859_1
	default:
		if e, err := ianaindex.IANA.Encoding(n); err == nil && e != nil {
			c.enc = e
		} else if e, err := ianaindex.MIME.Encoding(n); err == nil && e != nil {
			c.enc = e
		} else if e, err := htmlindex.Get(n); err == nil {
			c.enc = e
		} else {
			return c, fmt.Errorf("不认识的编码 %q", name)
		}
	}
	return c, nil
}

// Decode turns bytes into text; bytes that do not fit become U+FFFD.
func (c Charset) Decode(b []byte) string {
	if c.max != 0 {
		r := make([]rune, len(b))
		for i, x := range b {
			if r[i] = rune(x); r[i] > c.max {
				r[i] = utf8.RuneError
			}
		}
		return string(r)
	}
	if c.enc == nil {
		return strings.ToValidUTF8(string(b), "\ufffd")
	}
	out, err := c.enc.NewDecoder().Bytes(b)
	if err != nil {
		return strings.ToValidUTF8(string(b), "\ufffd")
	}
	return string(out)
}

// Encode turns text into bytes; characters the charset lacks become "?".
func (c Charset) Encode(s string) []byte {
	if c.max == 0 && c.enc == nil {
		return []byte(s)
	}
	if c.enc != nil {
		if b, err := c.enc.NewEncoder().Bytes([]byte(s)); err == nil {
			return b
		}
	}
	var out []byte
	for _, r := range s {
		if c.max != 0 {
			if r > c.max {
				r = '?'
			}
			out = append(out, byte(r))
			continue
		}
		b, err := c.enc.NewEncoder().Bytes([]byte(string(r)))
		if err != nil {
			b = []byte{'?'}
		}
		out = append(out, b...)
	}
	return out
}

// TrimBOM drops a UTF-8 byte order mark.
func TrimBOM(b []byte) []byte {
	if len(b) > 3 {
		return bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	}
	return b
}

// DetectHTML finds the charset of a page: what its head declares, else a guess
// from the bytes.
func DetectHTML(b []byte) string {
	if name := declared(b); name != "" {
		return name
	}
	return Detect(b)
}

var headTag = jre.MustRegex(`(?i)<head>[\s\S]*?</head>`)

func declared(b []byte) string {
	head := ""
	if i := bytes.Index(b, []byte("<head>")); i >= 0 {
		if j := bytes.Index(b[i:], []byte("</head>")); j >= 0 {
			head = string(b[i : i+j+7])
		}
	}
	if head == "" {
		m, err := headTag.Find(UTF8.Decode(b))
		if err != nil || m == nil {
			return ""
		}
		head = m.Group(0)
	}
	for _, m := range jsoup.Parse(UTF8.Decode([]byte(head))).ByTag("meta") {
		if c := m.Attr("charset"); c != "" {
			return c
		}
		if !strings.EqualFold(m.Attr("http-equiv"), "content-type") {
			continue
		}
		c := m.Attr("content")
		if i := strings.Index(strings.ToLower(c), "charset="); i >= 0 {
			c = c[i+len("charset="):]
		} else if _, after, ok := strings.Cut(c, ";"); ok {
			c = after
		}
		if c != "" {
			return c
		}
	}
	return ""
}

// Detect guesses the charset from the bytes alone.
func Detect(b []byte) string {
	if utf8.Valid(b) {
		return "UTF-8"
	}
	r, err := chardet.NewTextDetector().DetectBest(b)
	if err != nil {
		return "UTF-8"
	}
	return r.Charset
}

// DecodePage decodes a page; name is the charset the server gave, or "".
func DecodePage(b []byte, name string) string {
	b = TrimBOM(b)
	if name != "" {
		if c, err := LookupCharset(name); err == nil {
			return c.Decode(b)
		}
	}
	c, err := LookupCharset(DetectHTML(b))
	if err != nil {
		c = UTF8
	}
	return c.Decode(b)
}
