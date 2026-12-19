package jsoup

import (
	"strings"

	"golang.org/x/net/html"
)

const (
	nullAttr = "\uE000\uE00Anull" // a value for attributes written without one
	carriage = "\uE000\uE00D"     // keeps \r inside script and style
)

const voidTags = " area base br col embed hr img input keygen link meta param source track wbr basefont bgsound command frame image "

const rawTags = " script style textarea title iframe noembed noframes xmp plaintext "

// Parse is Jsoup.parse for HTML.
func Parse(s string) *Node {
	doc := &Node{Kind: Document, Tag: "#root", name: "#root", tag: documentTag}
	s = strings.TrimPrefix(s, "\uFEFF")
	root, err := html.ParseWithOptions(strings.NewReader(prepare(s)), html.ParseOptionEnableScripting(false))
	if err != nil { // only for input nested beyond the parser's limit
		h, b := NewElement("html"), NewElement("body")
		doc.Append(h)
		h.Append(NewElement("head"))
		h.Append(b)
		b.Append(NewText(s))
		return doc
	}
	convert(doc, root)
	return doc
}

// convert copies the tree without recursion, since pages may nest deeply.
func convert(doc *Node, root *html.Node) {
	type item struct {
		dst *Node
		src *html.Node
	}
	stack := []item{{doc, root}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for c := it.src.FirstChild; c != nil; c = c.NextSibling {
			n := &Node{}
			switch c.Type {
			case html.TextNode:
				n.Kind, n.Data = Text, c.Data
				if it.dst.name == "script" || it.dst.name == "style" {
					n.Kind, n.Data = Data, strings.ReplaceAll(c.Data, carriage, "\r")
				}
			case html.CommentNode:
				n.Kind, n.Data = Comment, c.Data
			case html.DoctypeNode:
				n.Kind, n.Data = Doctype, c.Data
				for _, a := range c.Attr {
					n.Attrs = append(n.Attrs, Attr{Key: a.Key, Val: a.Val})
				}
			case html.ElementNode:
				n.Kind, n.Tag = Element, c.Data
				n.name = strings.ToLower(n.Tag)
				n.tag = lookupTag(n.name, c.Namespace)
				order := ""
				for _, a := range c.Attr {
					k := a.Key
					if a.Namespace != "" {
						k = a.Namespace + ":" + k
					}
					if k == selfClosedAttr {
						n.Data = selfClosed
						continue
					}
					if k == orderAttr {
						order = a.Val
						continue
					}
					if n.lookup(k) != nil {
						continue
					}
					if a.Val == nullAttr {
						n.Attrs = append(n.Attrs, Attr{Key: k, Null: true})
					} else {
						n.Attrs = append(n.Attrs, Attr{Key: k, Val: a.Val})
					}
				}
				if order != "" {
					n.Attrs = restoreOrder(n.Attrs, order)
				}
			default:
				continue
			}
			it.dst.Append(n)
			if c.FirstChild != nil {
				stack = append(stack, item{n, c})
			}
		}
	}
}

// Marker attributes, taken out again by convert.
const (
	selfClosedAttr = "\ue000self"
	orderAttr      = "\ue000order" // x/net/html sorts the attributes of formatting elements
)

const formattingTags = " a b big code em font i nobr s small strike strong tt u "

func restoreOrder(attrs []Attr, order string) []Attr {
	out := make([]Attr, 0, len(attrs))
	for _, k := range strings.Split(order, "\ue000") {
		for _, a := range attrs {
			if a.Key == k {
				out = append(out, a)
			}
		}
	}
	if len(out) != len(attrs) {
		return attrs
	}
	return out
}

type rawTag struct {
	name  string
	attrs []rawAttr
	self  bool
	cut   bool // ended by the next '<' instead of '>'
	end   int  // just after '>'
}

type rawAttr struct {
	start, end int // of the name
	val        string
	has        bool
}

func letter(c byte) bool { return c|32 >= 'a' && c|32 <= 'z' }

func ws(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

// scanTag reads a start tag at s[i] == '<'. It fails on an unfinished tag.
func scanTag(s string, i int) (t rawTag, ok bool) {
	j := i + 1
	for j < len(s) && !ws(s[j]) && s[j] != '/' && s[j] != '>' && s[j] != '<' {
		j++
	}
	t.name = s[i+1 : j]
	for {
		for j < len(s) && (ws(s[j]) || s[j] == '/') {
			if s[j] == '/' && j+1 < len(s) && s[j+1] == '>' {
				t.self, t.end = true, j+2
				return t, true
			}
			j++
		}
		if j >= len(s) {
			return t, false
		}
		if s[j] == '>' {
			t.end = j + 1
			return t, true
		}
		if s[j] == '<' {
			t.cut, t.end = true, j
			return t, true
		}
		a := rawAttr{start: j}
		j++ // a leading '=' belongs to the name
		for j < len(s) && !ws(s[j]) && s[j] != '/' && s[j] != '>' && s[j] != '=' {
			j++
		}
		a.end = j
		k := j
		for k < len(s) && ws(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '=' {
			j = k + 1
			for j < len(s) && ws(s[j]) {
				j++
			}
			if j >= len(s) {
				return t, false
			}
			a.has = true
			if q := s[j]; q == '"' || q == '\'' {
				e := strings.IndexByte(s[j+1:], q)
				if e < 0 {
					return t, false
				}
				a.val = s[j+1 : j+1+e]
				j += e + 2
			} else if q != '>' {
				b := j
				for j < len(s) && !ws(s[j]) && s[j] != '>' {
					j++
				}
				a.val = s[b:j]
			} else {
				a.has = false
			}
		}
		t.attrs = append(t.attrs, a)
	}
}

// prepare rewrites what jsoup reads differently from the HTML standard: <x/>
// closes any element, and an attribute may have no value at all.
func prepare(s string) string {
	var b strings.Builder
	b.Grow(len(s) + len(s)/16)
	last := 0
	for i := 0; i < len(s); {
		o := strings.IndexByte(s[i:], '<')
		if o < 0 {
			break
		}
		i += o
		if strings.HasPrefix(s[i:], "<!--") {
			e := strings.Index(s[i+4:], "-->")
			if e < 0 {
				break
			}
			i += e + 7
			continue
		}
		if i+1 >= len(s) || !letter(s[i+1]) {
			i++
			continue
		}
		t, ok := scanTag(s, i)
		if !ok {
			break
		}
		name := strings.ToLower(t.name)
		for _, a := range t.attrs {
			if !a.has {
				b.WriteString(s[last:a.end])
				b.WriteString(`="` + nullAttr + `"`)
				last = a.end
				if last < t.end && s[last] != '>' && s[last] != '/' && !ws(s[last]) { // "x=>"
					last++
				}
			}
		}
		if t.cut {
			b.WriteString(s[last:t.end] + ">")
			last, i = t.end, t.end
			continue
		}
		if len(t.attrs) > 1 && strings.Contains(formattingTags, " "+name+" ") {
			end := t.end - 1
			if t.self {
				end--
			}
			b.WriteString(s[last:end])
			b.WriteString(" " + orderAttr + `="`)
			seen := map[string]bool{}
			for _, a := range t.attrs {
				if k := strings.ToLower(s[a.start:a.end]); !seen[k] && !strings.Contains(k, `"`) {
					if len(seen) > 0 {
						b.WriteString("\ue000")
					}
					seen[k] = true
					b.WriteString(k)
				}
			}
			b.WriteByte('"')
			last = end
		}
		i = t.end
		if t.self && !strings.Contains(voidTags, " "+name+" ") {
			b.WriteString(s[last : t.end-2])
			if tags[name] == nil {
				b.WriteString(" " + selfClosedAttr + `="1"`)
			}
			b.WriteString("></" + t.name + ">")
			last = t.end
			continue
		}
		if strings.Contains(rawTags, " "+name+" ") {
			e := indexClose(s[i:], name)
			if name == "script" || name == "style" {
				body := s[i : i+e]
				if strings.Contains(body, "\r") {
					b.WriteString(s[last:i])
					b.WriteString(strings.ReplaceAll(body, "\r", carriage))
					last = i + e
				}
			}
			if name == "textarea" && strings.HasPrefix(s[i:], "\n") { // jsoup keeps this one
				b.WriteString(s[last:i] + "\n")
				last = i
			}
			i += e
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func indexClose(s, name string) int {
	for i := 0; ; {
		o := strings.Index(s[i:], "</")
		if o < 0 {
			return len(s)
		}
		i += o
		e := i + 2 + len(name)
		if e <= len(s) && strings.EqualFold(s[i+2:e], name) && (e == len(s) || ws(s[e]) || s[e] == '/' || s[e] == '>') {
			return i
		}
		i += 2
	}
}

// ParseXML is Jsoup.parse with Parser.xmlParser(): names keep their case and no
// element is invented, moved or closed early.
func ParseXML(s string) *Node {
	doc := &Node{Kind: Document, Tag: "#root", name: "#root", tag: documentTag, xml: true}
	cur := doc
	text := func(t string) {
		if t == "" {
			return
		}
		t = html.UnescapeString(t)
		if k := len(cur.Children); k > 0 && cur.Children[k-1].Kind == Text {
			cur.Children[k-1].Data += t
			return
		}
		cur.Append(NewText(t))
	}
	last := 0
	for i := 0; i < len(s); {
		o := strings.IndexByte(s[i:], '<')
		if o < 0 || i+o+1 >= len(s) {
			break
		}
		i += o
		rest := s[i:]
		var n *Node
		next := 0
		switch c := s[i+1]; {
		case strings.HasPrefix(rest, "<!--"):
			e := strings.Index(rest[4:], "-->")
			if e < 0 {
				e = len(rest) - 4
			}
			n, next = &Node{Kind: Comment, Data: rest[4 : 4+e]}, min(len(rest), e+7)
		case strings.HasPrefix(rest, "<![CDATA["):
			e := strings.Index(rest, "]]>")
			if e < 0 {
				n, next = &Node{Kind: CData, Data: rest[9:]}, len(rest)
			} else {
				n, next = &Node{Kind: CData, Data: rest[9:e]}, e+3
			}
		case c == '!' || c == '?':
			e := strings.IndexByte(rest, '>')
			if e < 0 {
				e = len(rest) - 1
			}
			next = e + 1
			n = declaration(rest[:e+1])
		case c == '/' && len(rest) > 2 && letter(rest[2]):
			e := strings.IndexByte(rest, '>')
			if e < 0 {
				e = len(rest) - 1
			}
			name := strings.TrimRight(rest[2:e], "/")
			if k := strings.IndexFunc(name, isSpace); k >= 0 {
				name = name[:k]
			}
			text(s[last:i])
			i += e + 1
			last = i
			for p := cur; p != doc; p = p.Parent {
				if p.Tag == name {
					cur = p.Parent
					break
				}
			}
			continue
		case letter(c):
			t, ok := scanTag(s, i)
			if !ok {
				i = len(s)
				text(s[last:i])
				last = i
				continue
			}
			n = &Node{Kind: Element, Tag: t.name, name: strings.ToLower(t.name), tag: unknownTag, xml: true}
			for _, a := range t.attrs {
				k := s[a.start:a.end]
				dup := false
				for _, b := range n.Attrs {
					dup = dup || b.Key == k
				}
				if !dup {
					n.Attrs = append(n.Attrs, Attr{Key: k, Val: html.UnescapeString(a.val), Null: !a.has})
				}
			}
			text(s[last:i])
			cur.Append(n)
			if t.self {
				n.Data = selfClosed
			} else {
				cur = n
			}
			i = t.end
			last = i
			continue
		default:
			i++
			continue
		}
		text(s[last:i])
		cur.Append(n)
		i += next
		last = i
	}
	text(s[last:])
	return doc
}

func declaration(s string) *Node {
	body := strings.TrimSuffix(s[1:], ">")
	if d, ok := cutFold(body, "!doctype"); ok {
		f := strings.Fields(d)
		n := &Node{Kind: Doctype}
		if len(f) > 0 {
			n.Data = f[0]
			d = d[strings.Index(d, f[0])+len(f[0]):]
			var q []string
			for {
				i := strings.IndexAny(d, `"'`)
				if i < 0 {
					break
				}
				e := strings.IndexByte(d[i+1:], d[i])
				if e < 0 {
					break
				}
				q = append(q, d[i+1:i+1+e])
				d = d[i+e+2:]
			}
			keys := []string{"system"}
			if len(f) > 1 && strings.EqualFold(f[1], "PUBLIC") {
				keys = []string{"public", "system"}
			}
			for i, k := range keys {
				if i < len(q) {
					n.Attrs = append(n.Attrs, Attr{Key: k, Val: q[i]})
				}
			}
		}
		return n
	}
	if strings.HasPrefix(body, "?") {
		t, ok := scanTag("<"+strings.TrimSuffix(body[1:], "?")+">", 0)
		src := "<" + strings.TrimSuffix(body[1:], "?") + ">"
		if ok && t.name != "" {
			n := &Node{Kind: Declaration, Data: t.name, xml: true}
			for _, a := range t.attrs {
				n.Attrs = append(n.Attrs, Attr{Key: src[a.start:a.end], Val: html.UnescapeString(a.val)})
			}
			return n
		}
	}
	return &Node{Kind: Comment, Data: strings.TrimPrefix(body, "!")}
}
