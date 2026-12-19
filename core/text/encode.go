package text

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
)

const upperHex = "0123456789ABCDEF"

func percent(s string, c Charset, keep func(byte) bool, space string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 && (keep(byte(r)) || r == ' ' && space != "") {
			if r == ' ' {
				b.WriteString(space)
			} else {
				b.WriteByte(byte(r))
			}
			continue
		}
		for _, x := range c.Encode(string(r)) {
			b.WriteByte('%')
			b.WriteByte(upperHex[x>>4])
			b.WriteByte(upperHex[x&15])
		}
	}
	return b.String()
}

func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

func formSafe(c byte) bool { return alnum(c) || strings.IndexByte("*-._", c) >= 0 }

// URLEncode is java.net.URLEncoder: a space becomes "+".
func URLEncode(s string, c Charset) string { return percent(s, c, formSafe, "+") }

// QueryEncode escapes what may not stand in a query, leaving "%" alone.
func QueryEncode(s string, c Charset) string {
	return percent(s, c, func(x byte) bool {
		return alnum(x) || strings.IndexByte("-._~!$%&()*+,/:;=?@[\\]^`{|}", x) >= 0
	}, "")
}

// URLDecode is java.net.URLDecoder.
func URLDecode(s string, c Charset) (string, error) {
	var out strings.Builder
	var raw []byte
	flush := func() {
		if len(raw) > 0 {
			out.WriteString(c.Decode(raw))
			raw = raw[:0]
		}
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '%':
			if i+2 >= len(s) {
				return "", fmt.Errorf("网址编码不完整：%s", s)
			}
			x, err := hex.DecodeString(s[i+1 : i+3])
			if err != nil {
				return "", fmt.Errorf("网址编码有误：%s", s)
			}
			raw = append(raw, x[0])
			i += 2
		case '+':
			flush()
			out.WriteByte(' ')
		default:
			flush()
			out.WriteByte(s[i])
		}
	}
	flush()
	return out.String(), nil
}

func encoded(s string, keep func(byte) bool) bool {
	u := utf16.Encode([]rune(s))
	isHex := func(c uint16) bool {
		return c >= '0' && c <= '9' || c >= 'A' && c <= 'F' || c >= 'a' && c <= 'f'
	}
	for i := 0; i < len(u); {
		c := u[i]
		if c < 0x80 && keep(byte(c)) {
			i++
			continue
		}
		if c == '%' && i+2 < len(u) && isHex(u[i+1]) && isHex(u[i+2]) {
			i += 3
			continue
		}
		return false
	}
	return true
}

// FormEncoded says whether s needs no more escaping as a form value.
func FormEncoded(s string) bool { return encoded(s, formSafe) }

// QueryEncoded says the same for a whole query.
func QueryEncoded(s string) bool {
	return encoded(s, func(c byte) bool {
		return alnum(c) || strings.IndexByte("!$&()*+,-./:;=?@[\\]^_`{|}~", c) >= 0
	})
}

// Escape is JavaScript's old escape(), for charset "escape". It also escapes
// the marks that the browser function leaves alone, as the original does.
func Escape(s string) string {
	var b strings.Builder
	for _, c := range utf16.Encode([]rune(s)) {
		switch {
		case c < 0x80 && alnum(byte(c)):
			b.WriteByte(byte(c))
		case c < 256:
			fmt.Fprintf(&b, "%%%02x", c)
		default:
			fmt.Fprintf(&b, "%%u%x", c)
		}
	}
	return b.String()
}

// Flags of android.util.Base64.
const (
	Base64NoPadding = 1
	Base64NoWrap    = 2
	Base64CRLF      = 4
	Base64URLSafe   = 8
)

// Base64Encode is android.util.Base64.encodeToString.
func Base64Encode(b []byte, flags int) string {
	e := base64.StdEncoding
	if flags&Base64URLSafe != 0 {
		e = base64.URLEncoding
	}
	if flags&Base64NoPadding != 0 {
		e = e.WithPadding(base64.NoPadding)
	}
	s := e.EncodeToString(b)
	if flags&Base64NoWrap != 0 || s == "" {
		return s
	}
	nl := "\n"
	if flags&Base64CRLF != 0 {
		nl = "\r\n"
	}
	var w strings.Builder
	for ; len(s) > 76; s = s[76:] {
		w.WriteString(s[:76] + nl)
	}
	w.WriteString(s + nl)
	return w.String()
}

// Base64Decode accepts both alphabets and skips anything else, which covers the
// decoders of Android, hutool and java.util on every input that they accept.
func Base64Decode(s string) ([]byte, error) {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case alnum(c), c == '+', c == '/':
			b = append(b, c)
		case c == '-':
			b = append(b, '+')
		case c == '_':
			b = append(b, '/')
		case c == '=':
			i = len(s)
		}
	}
	if len(b)%4 == 1 {
		return nil, fmt.Errorf("Base64 长度不对")
	}
	return base64.RawStdEncoding.DecodeString(string(b))
}

// IsHex says whether s holds only hexadecimal digits.
func IsHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f') {
			return false
		}
	}
	return true
}

// HexDecode reads hexadecimal text; an odd length gets a leading zero.
func HexDecode(s string) ([]byte, error) {
	if len(s)%2 == 1 {
		s = "0" + s
	}
	return hex.DecodeString(s)
}
