package jre

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// FormatDate is SimpleDateFormat.format for the pattern letters sources use.
func FormatDate(pattern string, t time.Time) (string, error) {
	var b strings.Builder
	err := datePattern(pattern, func(lit string) error { b.WriteString(lit); return nil }, func(c byte, n int) error {
		pad := func(v int) { fmt.Fprintf(&b, "%0*d", n, v) }
		switch c {
		case 'y', 'Y', 'u':
			if n == 2 {
				fmt.Fprintf(&b, "%02d", t.Year()%100)
			} else {
				pad(t.Year())
			}
		case 'M', 'L':
			switch {
			case n >= 4:
				b.WriteString(t.Month().String())
			case n == 3:
				b.WriteString(t.Month().String()[:3])
			default:
				pad(int(t.Month()))
			}
		case 'd':
			pad(t.Day())
		case 'D':
			pad(t.YearDay())
		case 'H':
			pad(t.Hour())
		case 'k':
			pad((t.Hour()+23)%24 + 1)
		case 'K':
			pad(t.Hour() % 12)
		case 'h':
			pad((t.Hour()+11)%12 + 1)
		case 'm':
			pad(t.Minute())
		case 's':
			pad(t.Second())
		case 'S':
			pad(t.Nanosecond() / 1e6)
		case 'E':
			if n >= 4 {
				b.WriteString(t.Weekday().String())
			} else {
				b.WriteString(t.Weekday().String()[:3])
			}
		case 'a':
			b.WriteString(t.Format("PM"))
		case 'z':
			b.WriteString(t.Format("MST"))
		case 'Z':
			b.WriteString(t.Format("-0700"))
		case 'X':
			b.WriteString(t.Format([]string{"Z07", "Z0700", "Z07:00"}[min(n, 3)-1]))
		case 'G':
			b.WriteString("AD")
		default:
			return fmt.Errorf("Illegal pattern character '%c'", c)
		}
		return nil
	})
	return b.String(), err
}

// datePattern splits a SimpleDateFormat pattern into literals and fields.
func datePattern(p string, lit func(string) error, field func(c byte, n int) error) error {
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == '\'':
			if strings.HasPrefix(p[i:], "''") {
				if err := lit("'"); err != nil {
					return err
				}
				i += 2
				continue
			}
			var b strings.Builder
			i++
			for ; ; i++ {
				if i >= len(p) {
					return fmt.Errorf("Unterminated quote")
				}
				if p[i] == '\'' {
					if i+1 < len(p) && p[i+1] == '\'' {
						i++
					} else {
						i++
						break
					}
				}
				b.WriteByte(p[i])
			}
			if err := lit(b.String()); err != nil {
				return err
			}
		case c|32 >= 'a' && c|32 <= 'z':
			n := 1
			for i+n < len(p) && p[i+n] == c {
				n++
			}
			if err := field(c, n); err != nil {
				return err
			}
			i += n
		default:
			if err := lit(p[i : i+1]); err != nil {
				return err
			}
			i++
		}
	}
	return nil
}

var monthNames = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// ParseDate is a lenient SimpleDateFormat.parse: text after the pattern is ignored.
func ParseDate(pattern, s string, loc *time.Location) (time.Time, error) {
	year, month, day, hour, minute, sec, ms, pm := 1970, 1, 1, 0, 0, 0, 0, -1
	i := 0
	bad := func() error { return fmt.Errorf("Unparseable date: %q", s) }
	type fld struct {
		c byte
		n int
		l string
	}
	var fs []fld
	if err := datePattern(pattern, func(l string) error { fs = append(fs, fld{l: l}); return nil },
		func(c byte, n int) error { fs = append(fs, fld{c: c, n: n}); return nil }); err != nil {
		return time.Time{}, err
	}
	for k, f := range fs {
		if f.c == 0 {
			if !strings.HasPrefix(s[i:], f.l) {
				return time.Time{}, bad()
			}
			i += len(f.l)
			continue
		}
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if strings.IndexByte("EazZXGM", f.c) >= 0 && (f.c != 'M' || f.n >= 3) {
			j := i
			for j < len(s) && (s[j]|32 >= 'a' && s[j]|32 <= 'z' || strings.IndexByte("zZX", f.c) >= 0 && strings.IndexByte("+-:0123456789", s[j]) >= 0) {
				j++
			}
			w := strings.ToLower(s[i:j])
			if w == "" {
				return time.Time{}, bad()
			}
			i = j
			switch f.c {
			case 'M':
				month = 0
				for m, name := range monthNames {
					if strings.HasPrefix(w, name) {
						month = m + 1
					}
				}
				if month == 0 {
					return time.Time{}, bad()
				}
			case 'a':
				pm = 0
				if w == "pm" {
					pm = 1
				}
			case 'z', 'Z', 'X':
				if w == "z" || w == "gmt" || w == "utc" {
					loc = time.UTC
				} else if off, err := time.Parse("-0700", strings.ReplaceAll(strings.TrimPrefix(w, "gmt"), ":", "")); err == nil {
					loc = off.Location()
				} else if len(w) == 3 && f.c == 'X' {
					if off, err := time.Parse("-07", w); err == nil {
						loc = off.Location()
					}
				}
			}
			continue
		}
		j, limit := i, len(s)
		if k+1 < len(fs) && fs[k+1].c != 0 { // digits run together, as in yyyyMMdd
			limit = min(limit, i+f.n)
		}
		for j < limit && (s[j] >= '0' && s[j] <= '9' || j == i && s[j] == '-') {
			j++
		}
		v, err := strconv.Atoi(s[i:j])
		if err != nil {
			return time.Time{}, bad()
		}
		switch f.c {
		case 'y', 'Y', 'u':
			year = v
			if f.n <= 2 && j-i == 2 {
				now := time.Now().Year()
				year = now/100*100 + v
				if year > now+20 {
					year -= 100
				}
			}
		case 'M', 'L':
			month = v
		case 'd', 'D':
			day = v
		case 'H', 'K', 'k', 'h':
			hour = v
			if f.c == 'k' {
				hour %= 24
			} else if f.c == 'h' {
				hour %= 12
			}
		case 'm':
			minute = v
		case 's':
			sec = v
		case 'S':
			ms = v
		default:
			return time.Time{}, fmt.Errorf("Illegal pattern character '%c'", f.c)
		}
		i = j
	}
	if pm == 1 && hour < 12 {
		hour += 12
	}
	return time.Date(year, time.Month(month), day, hour, minute, sec, ms*1e6, loc), nil
}
