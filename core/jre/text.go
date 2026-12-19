package jre

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Trim is String.trim: it cuts every character up to U+0020.
func Trim(s string) string { return strings.TrimFunc(s, func(r rune) bool { return r <= ' ' }) }

// TrimSpace is Kotlin's trim(), which cuts Unicode white space such as U+3000.
func TrimSpace(s string) string { return strings.TrimFunc(s, IsSpace) }

// IsSpace is Kotlin's Char.isWhitespace.
func IsSpace(r rune) bool {
	return r >= 9 && r <= 13 || r >= 0x1c && r <= 0x20 || r == 0xa0 || r > 0x7f && r != 0x85 && unicode.Is(unicode.Z, r)
}

// IsBlank is Kotlin's isBlank.
func IsBlank(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !IsSpace(r) }) < 0
}

// Len counts UTF-16 units, as String.length does.
func Len(s string) (n int) {
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return
}

// Slice is substring over UTF-16 units; the bounds are clamped.
func Slice(s string, from, to int) string {
	n := len(s) // enough when s is ASCII
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			u := utf16.Encode([]rune(s))
			from, to = min(max(from, 0), len(u)), min(to, len(u))
			if from >= to {
				return ""
			}
			return string(utf16.Decode(u[from:to]))
		}
	}
	from, to = min(max(from, 0), n), min(to, n)
	if from >= to {
		return ""
	}
	return s[from:to]
}

// DoubleString is Double.toString.
func DoubleString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	if a := math.Abs(f); a >= 1e-3 && a < 1e7 {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	m, e, _ := strings.Cut(strconv.FormatFloat(f, 'E', -1, 64), "E")
	if !strings.Contains(m, ".") {
		m += ".0"
	}
	n, _ := strconv.Atoi(e)
	return m + "E" + strconv.Itoa(n)
}

// HashCode is String.hashCode.
func HashCode(s string) int32 {
	var h int32
	for _, u := range utf16.Encode([]rune(s)) {
		h = 31*h + int32(u)
	}
	return h
}
