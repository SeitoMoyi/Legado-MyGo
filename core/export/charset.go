package export

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// ValidateCharset checks a Java charset name accepted by TXT export.
func ValidateCharset(name string) error {
	_, _, err := encoderFor(name)
	return err
}

func encoderFor(name string) (encoding.Encoding, bool, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "", "UTF-8", "UTF8":
		return nil, false, nil
	case "GB2312", "GBK", "WINDOWS-936", "CP936":
		return simplifiedchinese.GBK, false, nil
	case "GB18030":
		return simplifiedchinese.GB18030, false, nil
	case "UNICODE", "UTF-16", "UTF16":
		return unicode.UTF16(unicode.BigEndian, unicode.UseBOM), false, nil
	case "UTF-16BE":
		return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM), false, nil
	case "UTF-16LE":
		return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), false, nil
	case "ASCII", "US-ASCII":
		return nil, true, nil
	case "ISO-8859-1", "LATIN1":
		return charmap.ISO8859_1, false, nil
	}
	n := strings.ToLower(strings.TrimSpace(name))
	for _, lookup := range []func(string) (encoding.Encoding, error){
		ianaindex.IANA.Encoding, ianaindex.MIME.Encoding, htmlindex.Get,
	} {
		if e, err := lookup(n); err == nil && e != nil {
			return e, false, nil
		}
	}
	return nil, false, fmt.Errorf("不认识的编码 %q", name)
}

func charsetStream(w io.Writer, name string) (io.Writer, func() error, error) {
	enc, ascii, err := encoderFor(name)
	if err != nil {
		return nil, nil, err
	}
	if ascii {
		aw := transform.NewWriter(w, asciiTransformer{})
		return aw, aw.Close, nil
	}
	if enc == nil {
		return w, func() error { return nil }, nil
	}
	// Java writes "?" for a character the charset lacks. The encoder stands in
	// 0x1A for it, which book text (control characters are gone) never holds. The
	// Unicode charsets lack nothing, and 0x1A can be half of a character there.
	t := transform.Transformer(encoding.ReplaceUnsupported(enc.NewEncoder()))
	if probe, err := enc.NewEncoder().Bytes([]byte("a")); err == nil && len(probe) == 1 {
		t = transform.Chain(t, subToQuestion{})
	}
	tw := transform.NewWriter(w, t)
	return tw, tw.Close, nil
}

// subToQuestion turns the substitute byte of ReplaceUnsupported into "?".
type subToQuestion struct{ transform.NopResetter }

func (subToQuestion) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	n := copy(dst, src)
	for i, c := range dst[:n] {
		if c == 0x1a {
			dst[i] = '?'
		}
	}
	if n < len(src) {
		err = transform.ErrShortDst
	}
	return n, n, err
}

type asciiTransformer struct{}

func (asciiTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nSrc < len(src) {
		r, size := utf8.DecodeRune(src[nSrc:])
		if r == utf8.RuneError && size == 1 && !utf8.FullRune(src[nSrc:]) && !atEOF {
			return nDst, nSrc, transform.ErrShortSrc
		}
		if nDst >= len(dst) {
			return nDst, nSrc, transform.ErrShortDst
		}
		if r > 0x7f {
			dst[nDst] = '?'
		} else {
			dst[nDst] = byte(r)
		}
		nDst++
		nSrc += size
	}
	return nDst, nSrc, nil
}

func (asciiTransformer) Reset() {}
