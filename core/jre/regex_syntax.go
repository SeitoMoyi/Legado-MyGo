package jre

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// The regexp2 engine speaks .NET syntax. translateRegex rewrites what Java and
// ICU spell differently: \Q..\E, possessive quantifiers, class union and
// intersection, \h \v \R, POSIX and Is/In properties, and the line terminators
// that ".", "^" and "$" know.

const (
	lineTerms = `\n\r\u0085\u2028\u2029`
	hspace    = ` \t\u00a0\u1680\u180e\u2000-\u200a\u202f\u205f\u3000`
	vspace    = `\n\x0b\f\r\u0085\u2028\u2029`
)

var propNames = map[string]string{
	"lower": `\p{Ll}`, "upper": `\p{Lu}`, "ascii": `\x00-\x7f`, "alpha": `\p{L}\p{Nl}`, "digit": `\p{Nd}`,
	"alnum": `\p{L}\p{Nl}\p{Nd}`, "punct": `\p{P}`, "graph": `\p{L}\p{M}\p{N}\p{P}\p{S}`,
	"print": `\p{L}\p{M}\p{N}\p{P}\p{S}\p{Zs}`, "blank": `\p{Zs}\t`, "cntrl": `\p{Cc}`, "xdigit": `0-9a-fA-F`, "space": `\s`,
	"alphabetic": `\p{L}\p{Nl}`, "ideographic": `\p{Han}\u3006\u3007`, "letter": `\p{L}`, "lowercase": `\p{Ll}`, "uppercase": `\p{Lu}`,
	"punctuation": `\p{P}`, "whitespace": `\s`, "white_space": `\s`, "control": `\p{Cc}`, "hex_digit": `0-9a-fA-F`,
	"javalowercase": `\p{Ll}`, "javauppercase": `\p{Lu}`, "javawhitespace": `\s`, "javaletter": `\p{L}`, "javadigit": `\p{Nd}`,
	"javaletterordigit":    `\p{L}\p{Nd}`,
	"cjkunifiedideographs": `\u4e00-\u9fff`, "cjk_unified_ideographs": `\u4e00-\u9fff`,
	"cjksymbolsandpunctuation": `\u3000-\u303f`, "cjk_symbols_and_punctuation": `\u3000-\u303f`,
	"halfwidthandfullwidthforms": `\uff00-\uffef`, "halfwidth_and_fullwidth_forms": `\uff00-\uffef`,
	"generalpunctuation": `\u2000-\u206f`, "general_punctuation": `\u2000-\u206f`,
	"basiclatin": `\x00-\x7f`, "basic_latin": `\x00-\x7f`,
	"any": `\u0000-\uffff`,
}

// property returns the inside of a character class for a \p name.
func property(name string) (string, error) {
	n := name
	if i := strings.IndexByte(n, '='); i >= 0 { // script=Han, sc=Han, gc=L, blk=...
		n = n[i+1:]
	}
	key := strings.ToLower(n)
	if v, ok := propNames[key]; ok {
		return v, nil
	}
	for _, p := range []string{"is", "in"} {
		if strings.HasPrefix(key, p) {
			if v, ok := propNames[key[2:]]; ok {
				return v, nil
			}
			n = n[2:]
			key = key[2:]
		}
	}
	if _, ok := unicode.Categories[n]; ok {
		return `\p{` + n + `}`, nil
	}
	for s := range unicode.Scripts {
		if strings.EqualFold(s, n) {
			return `\p{` + s + `}`, nil
		}
	}
	for c := range unicode.Categories {
		if strings.EqualFold(c, n) {
			return `\p{` + c + `}`, nil
		}
	}
	return "", fmt.Errorf("Unknown character property name {%s}", name)
}

type rxFlags struct{ dotall, multiline, comments bool }

type rxParser struct {
	s     string
	i     int
	out   strings.Builder
	flags rxFlags
	stack []rxFrame
	atom  int // where the last atom starts in out, or -1
}

type rxFrame struct {
	flags rxFlags
	start int
}

func translateRegex(p string) (string, error) {
	x := &rxParser{s: p, atom: -1}
	for x.i < len(x.s) {
		if err := x.step(); err != nil {
			return "", err
		}
	}
	return x.out.String(), nil
}

func (x *rxParser) emit(s string) { x.atom = x.out.Len(); x.out.WriteString(s) }

func (x *rxParser) step() error {
	c := x.s[x.i]
	if x.flags.comments {
		if c == '#' {
			if e := strings.IndexByte(x.s[x.i:], '\n'); e >= 0 {
				x.i += e + 1
			} else {
				x.i = len(x.s)
			}
			return nil
		}
		if c == ' ' || c >= 9 && c <= 13 {
			x.i++
			return nil
		}
	}
	switch c {
	case '\\':
		return x.escape()
	case '[':
		cls, n, err := parseClass(x.s[x.i:])
		if err != nil {
			return err
		}
		x.i += n
		x.emit(cls.String())
	case '(':
		x.stack = append(x.stack, rxFrame{x.flags, x.out.Len()})
		return x.open()
	case ')':
		x.i++
		x.out.WriteByte(')')
		if n := len(x.stack); n > 0 {
			x.flags, x.atom = x.stack[n-1].flags, x.stack[n-1].start
			x.stack = x.stack[:n-1]
		}
	case '.':
		x.i++
		if x.flags.dotall {
			x.emit(`[\s\S]`)
		} else {
			x.emit(`[^` + lineTerms + `]`)
		}
	case '^':
		x.i++
		if x.flags.multiline {
			x.emit(`(?:(?<=\A|\n|\r(?!\n)|[\u0085\u2028\u2029])(?!\z)|\A)`)
		} else {
			x.emit(`\A`)
		}
	case '$':
		x.i++
		if x.flags.multiline {
			x.emit(`(?=\r\n|[` + lineTerms + `]|\z)(?<!\r(?=\n))`)
		} else {
			x.emit(`\Z`)
		}
	case '|':
		x.i++
		x.out.WriteByte('|')
		x.atom = -1
	case '*', '+', '?':
		x.i++
		x.quantifier(string(c))
	case '{':
		if e := strings.IndexByte(x.s[x.i:], '}'); e > 0 && isCounted(x.s[x.i+1:x.i+e]) {
			q := strings.ReplaceAll(x.s[x.i:x.i+e+1], " ", "")
			x.i += e + 1
			x.quantifier(q)
			return nil
		}
		x.i++
		x.emit(`\{`)
	case '#', ' ':
		x.i++
		x.emit(`\` + string(c))
	default:
		n := 1
		for x.i+n < len(x.s) && x.s[x.i+n]&0xC0 == 0x80 {
			n++
		}
		x.emit(x.s[x.i : x.i+n])
		x.i += n
	}
	return nil
}

func isCounted(s string) bool {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && c != ',' {
			return false
		}
	}
	return strings.Count(s, ",") < 2
}

// quantifier writes q, turning a possessive one into an atomic group.
func (x *rxParser) quantifier(q string) {
	if x.i < len(x.s) {
		switch x.s[x.i] {
		case '?':
			x.i++
			q += "?"
		case '+':
			x.i++
			if x.atom >= 0 {
				all := x.out.String()
				x.out.Reset()
				x.out.WriteString(all[:x.atom] + "(?>" + all[x.atom:] + q + ")")
				return
			}
		}
	}
	x.out.WriteString(q)
}

func (x *rxParser) open() error {
	rest := x.s[x.i:]
	if !strings.HasPrefix(rest, "(?") {
		x.i++
		x.out.WriteByte('(')
		return nil
	}
	for _, p := range []string{"(?:", "(?=", "(?!", "(?<=", "(?<!", "(?>"} {
		if strings.HasPrefix(rest, p) {
			x.i += len(p)
			x.out.WriteString(p)
			return nil
		}
	}
	if strings.HasPrefix(rest, "(?<") || strings.HasPrefix(rest, "(?P<") {
		e := strings.IndexByte(rest, '>')
		if e < 0 {
			return fmt.Errorf("Missing '>' in group name")
		}
		x.i += e + 1
		x.out.WriteString("(?<" + rest[strings.IndexByte(rest, '<')+1:e+1])
		return nil
	}
	// Inline flags: (?is-x) or (?is-x:
	on, keep := true, [2]string{}
	f := x.flags
	for j := 2; j < len(rest); j++ {
		switch c := rest[j]; c {
		case '-':
			on = false
		case 's':
			f.dotall = on
		case 'm':
			f.multiline = on
		case 'x':
			f.comments = on
		case 'i':
			if on {
				keep[0] = "i"
			} else {
				keep[1] = "-i"
			}
		case 'u', 'U', 'd', 'c', 'w': // always on for Android
		case ')':
			x.i += j + 1
			x.stack = x.stack[:len(x.stack)-1]
			x.flags = f
			if k := keep[0] + keep[1]; k != "" {
				x.out.WriteString("(?" + k + ")")
			}
			x.atom = -1
			return nil
		case ':':
			x.i += j + 1
			x.flags = f
			x.out.WriteString("(?" + keep[0] + keep[1] + ":")
			return nil
		default:
			return fmt.Errorf("Unknown inline modifier near index %d", x.i+j)
		}
	}
	return fmt.Errorf("Unclosed group")
}

func (x *rxParser) escape() error {
	if x.i+1 >= len(x.s) {
		return fmt.Errorf("Unexpected end of pattern after \\")
	}
	c := x.s[x.i+1]
	if c == 'Q' {
		rest := x.s[x.i+2:]
		e := strings.Index(rest, `\E`)
		lit := rest
		x.i = len(x.s)
		if e >= 0 {
			lit = rest[:e]
			x.i = len(x.s) - len(rest) + e + 2
		}
		for _, r := range lit {
			x.emit(quoteRune(r))
		}
		return nil
	}
	switch c {
	case 'E':
		x.i += 2
		return nil
	case 'A', 'z', 'Z', 'G', 'b', 'B', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		x.i += 2
		x.emit(`\` + string(c))
		return nil
	case 'k':
		e := strings.IndexByte(x.s[x.i:], '>')
		if e < 0 {
			return fmt.Errorf("Invalid named back reference")
		}
		x.emit(x.s[x.i : x.i+e+1])
		x.i += e + 1
		return nil
	case 'R':
		x.i += 2
		x.emit(`(?:\r\n|[` + vspace + `])`)
		return nil
	case 'X':
		x.i += 2
		x.emit(`(?:\P{M}\p{M}*)`)
		return nil
	}
	in, n, neg, err := classEscape(x.s[x.i:])
	if err != nil {
		return err
	}
	x.i += n
	if neg {
		x.emit("[^" + in + "]")
	} else {
		x.emit("[" + in + "]")
	}
	return nil
}

func quoteRune(r rune) string {
	if r < 128 && !unicode.IsLetter(r) && !unicode.IsDigit(r) || r == '\\' {
		return fmt.Sprintf(`\x%02x`, r)
	}
	return string(r)
}

// classEscape reads one escape and returns what stands for it inside [].
func classEscape(s string) (in string, n int, neg bool, err error) {
	c := s[1]
	switch c {
	case 'd', 's', 'w':
		return `\` + string(c), 2, false, nil
	case 'D', 'S', 'W':
		return strings.ToLower(s[:2]), 2, true, nil
	case 'h':
		return hspace, 2, false, nil
	case 'H':
		return hspace, 2, true, nil
	case 'v':
		return vspace, 2, false, nil
	case 'V':
		return vspace, 2, true, nil
	case 't', 'n', 'r', 'f':
		return s[:2], 2, false, nil
	case 'a':
		return `\x07`, 2, false, nil
	case 'e':
		return `\x1b`, 2, false, nil
	case '0':
		j := 2
		v := 0
		for j < len(s) && j < 5 && s[j] >= '0' && s[j] <= '7' && v*8+int(s[j]-'0') < 256 {
			v = v*8 + int(s[j]-'0')
			j++
		}
		return fmt.Sprintf(`\x%02x`, v), j, false, nil
	case 'c':
		if len(s) < 3 {
			return "", 0, false, fmt.Errorf("Illegal control escape sequence")
		}
		return fmt.Sprintf(`\x%02x`, s[2]^64), 3, false, nil
	case 'x', 'u':
		w := 2
		if c == 'u' {
			w = 4
		}
		hex, used := "", 0
		if len(s) > 2 && s[2] == '{' {
			if e := strings.IndexByte(s, '}'); e > 0 {
				hex, used = s[3:e], e+1
			}
		} else if len(s) >= 2+w {
			hex, used = s[2:2+w], 2+w
		}
		v, e := strconv.ParseUint(hex, 16, 32)
		if e != nil {
			return "", 0, false, fmt.Errorf("Illegal hexadecimal escape sequence")
		}
		// A surrogate pair written as two escapes is one character here.
		if v >= 0xD800 && v < 0xDC00 && len(s) >= used+6 && s[used:used+2] == `\u` {
			if lo, e := strconv.ParseUint(s[used+2:used+6], 16, 32); e == nil && lo >= 0xDC00 && lo < 0xE000 {
				return string(rune(0x10000 + (v-0xD800)<<10 + (lo - 0xDC00))), used + 6, false, nil
			}
		}
		if v > 0xFFFF {
			return string(rune(v)), used, false, nil
		}
		return fmt.Sprintf(`\u%04x`, v), used, false, nil
	case 'p', 'P':
		if len(s) < 3 {
			return "", 0, false, fmt.Errorf("Unknown character property")
		}
		name, used := s[2:3], 3
		if s[2] == '{' {
			e := strings.IndexByte(s, '}')
			if e < 0 {
				return "", 0, false, fmt.Errorf("Unclosed character family")
			}
			name, used = s[3:e], e+1
		}
		neg = c == 'P'
		if strings.HasPrefix(name, "^") {
			name, neg = name[1:], !neg
		}
		in, err = property(name)
		return in, used, neg, err
	}
	r := []rune(s[1:min(len(s), 5)])[0]
	if r < 128 && unicode.IsLetter(r) {
		return "", 0, false, fmt.Errorf("Illegal/unsupported escape sequence \\%c", r)
	}
	return quoteRune(r), 1 + len(string(r)), false, nil
}

// rxClass is a union of plain items and nested classes, intersected with others.
type rxClass struct {
	neg   bool
	items strings.Builder // the inside of a .NET class
	alts  []string        // members that cannot be merged: negated sets and nested classes
	and   []string
}

func (c *rxClass) union() string {
	var parts []string
	if c.items.Len() > 0 {
		parts = append(parts, "["+c.items.String()+"]")
	}
	parts = append(parts, c.alts...)
	switch len(parts) {
	case 0:
		return `(?!)`
	case 1:
		return parts[0]
	}
	return "(?:" + strings.Join(parts, "|") + ")"
}

func (c *rxClass) String() string {
	if len(c.and) == 0 && len(c.alts) == 0 && c.items.Len() > 0 {
		if c.neg {
			return "[^" + c.items.String() + "]"
		}
		return "[" + c.items.String() + "]"
	}
	u := c.union()
	for _, a := range c.and {
		u = "(?:(?=" + a + ")" + u + ")"
	}
	if c.neg {
		return "(?:(?!" + u + `)[\s\S])`
	}
	return u
}

// parseClass reads a character class that starts at s[0] == '['.
func parseClass(s string) (*rxClass, int, error) {
	c := &rxClass{}
	i := 1
	if i < len(s) && s[i] == '^' {
		c.neg = true
		i++
	}
	first := true
	for i < len(s) {
		switch {
		case s[i] == ']' && !first:
			return c, i + 1, nil
		case s[i] == '[':
			if strings.HasPrefix(s[i:], "[:") { // ICU accepts POSIX sets
				if e := strings.Index(s[i:], ":]"); e > 0 {
					name := s[i+2 : i+e]
					neg := strings.HasPrefix(name, "^")
					in, err := property(strings.TrimPrefix(name, "^"))
					if err != nil {
						return nil, 0, err
					}
					c.add(in, neg)
					i += e + 2
					break
				}
			}
			sub, n, err := parseClass(s[i:])
			if err != nil {
				return nil, 0, err
			}
			if !sub.neg && len(sub.alts) == 0 && len(sub.and) == 0 {
				c.items.WriteString(sub.items.String())
			} else {
				c.alts = append(c.alts, sub.String())
			}
			i += n
		case strings.HasPrefix(s[i:], "&&"):
			// The rest of the class is the right-hand side.
			rest, n, err := parseClass("[" + s[i+2:])
			if err != nil {
				return nil, 0, err
			}
			c.and = append(c.and, rest.String())
			return c, i + 2 + n - 1, nil
		default:
			in, n, neg, err := classMember(s[i:])
			if err != nil {
				return nil, 0, err
			}
			i += n
			if !neg && isSingle(in) && i+1 < len(s) && s[i] == '-' && s[i+1] != ']' && s[i+1] != '[' && !strings.HasPrefix(s[i+1:], "&&") {
				hi, m, hn, err := classMember(s[i+1:])
				if err != nil {
					return nil, 0, err
				}
				if !hn && isSingle(hi) {
					i += 1 + m
					in += "-" + hi
				}
			}
			c.add(in, neg)
		}
		first = false
	}
	return nil, 0, fmt.Errorf("Unclosed character class")
}

func (c *rxClass) add(in string, neg bool) {
	if !neg {
		c.items.WriteString(in)
		return
	}
	switch in { // these have a negated form that can stay inside the class
	case `\d`, `\s`, `\w`:
		c.items.WriteString(strings.ToUpper(in))
	default:
		c.alts = append(c.alts, "[^"+in+"]")
	}
}

func isSingle(in string) bool {
	switch {
	case in == `\d`, in == `\s`, in == `\w`, strings.HasPrefix(in, `\p`):
		return false
	case strings.HasPrefix(in, `\x`):
		return len(in) == 4
	case strings.HasPrefix(in, `\u`):
		return len(in) == 6
	case strings.HasPrefix(in, `\`):
		return len(in) == 2
	}
	return len([]rune(in)) == 1
}

func classMember(s string) (in string, n int, neg bool, err error) {
	if s[0] == '\\' {
		if len(s) < 2 {
			return "", 0, false, fmt.Errorf("Unclosed character class")
		}
		if s[1] == 'b' { // an error in Java; ICU reads a backspace
			return `\x08`, 2, false, nil
		}
		return classEscape(s)
	}
	r := []rune(s[:min(len(s), 4)])[0]
	return quoteRune(r), len(string(r)), false, nil
}
