package jsoup

import (
	"fmt"
	"strings"
)

type printer struct {
	strings.Builder
	xml bool // XML is printed as it is, HTML is pretty-printed
}

func (p *printer) indent(depth int) {
	p.WriteByte('\n')
	p.WriteString(strings.Repeat(" ", min(depth, 30)))
}

// OuterHTML is outerHtml().
func (n *Node) OuterHTML() string {
	if n.Kind == Document {
		return n.HTML()
	}
	p := printer{xml: n.xml}
	p.node(n, 0)
	return p.String()
}

// HTML is html(): the children printed.
func (n *Node) HTML() string {
	p := printer{xml: n.xml}
	for _, c := range n.Children {
		p.node(c, 0)
	}
	if p.xml {
		return p.String()
	}
	return javaTrim(p.String())
}

func (n *Node) effectivelyFirst() bool {
	return n.index == 0 || n.index == 1 && n.prev().isBlankText()
}

func (n *Node) shouldIndent() bool {
	if !n.tag.block && !(n.Parent != nil && n.Parent.tag.formatBlock) {
		return false
	}
	inlineable := !n.tag.block && (n.Parent == nil || n.Parent.tag.block) && !n.effectivelyFirst() && n.name != "br"
	return !inlineable && !preserves(n.Parent)
}

func (p *printer) node(n *Node, depth int) {
	switch n.Kind {
	case Text:
		p.text(n, depth)
	case CData:
		p.WriteString("<![CDATA[" + n.Data + "]]>")
	case Data:
		p.WriteString(n.Data)
	case Comment:
		if !p.xml && n.effectivelyFirst() && n.Parent != nil && n.Parent.tag.formatBlock {
			p.indent(depth)
		}
		p.WriteString("<!--" + n.Data + "-->")
	case Declaration:
		p.WriteString("<?" + n.Data)
		p.attrs(n)
		p.WriteString("?>")
	case Doctype:
		p.doctype(n)
	default:
		p.element(n, depth)
	}
}

func (p *printer) element(n *Node, depth int) {
	if !p.xml && p.Len() > 0 && n.shouldIndent() {
		p.indent(depth)
	}
	p.WriteString("<" + n.Tag)
	p.attrs(n)
	if len(n.Children) == 0 && n.selfClosing() {
		if !p.xml && n.tag.empty {
			p.WriteString(">")
		} else {
			p.WriteString(" />")
		}
		return
	}
	p.WriteByte('>')
	for _, c := range n.Children {
		p.node(c, depth+1)
	}
	if !p.xml && len(n.Children) > 0 && n.tag.formatBlock && !preserves(n.Parent) {
		p.indent(depth)
	}
	p.WriteString("</" + n.Tag + ">")
}

// selfClosing: void tags, and unknown ones that were written as <x/>.
func (n *Node) selfClosing() bool { return n.tag.empty || n.Data == selfClosed }

const selfClosed = "/"

func (p *printer) text(n *Node, depth int) {
	if p.xml {
		p.escape(n.Data, false, false, false, false)
		return
	}
	par := n.Parent
	blockish := par != nil && (par.tag.block || par.tag.formatBlock)
	if preserves(par) {
		p.escape(n.Data, false, false, false, false)
		return
	}
	next, prev := n.next(), n.prev()
	blank := isBlank(n.Data)
	if blank && (next != nil && next.Kind == Element && next.shouldIndent() || next.isBlankText() ||
		prev != nil && prev.Kind == Element && (prev.tag.block || prev.name == "br")) {
		return
	}
	if n.index == 0 && par != nil && par.tag.formatBlock && !blank || prev != nil && prev.name == "br" {
		p.indent(depth)
	}
	p.escape(n.Data, false, true, blockish && n.index == 0 || par != nil && par.Kind == Document, blockish && next == nil)
}

func (p *printer) escape(s string, attr, normalise, trimLeft, trimRight bool) {
	white, seen, skipped := false, false, false
	for _, c := range s {
		if normalise {
			if isSpace(c) {
				if trimLeft && !seen || white {
					continue
				}
				if trimRight {
					skipped = true
					continue
				}
				p.WriteByte(' ')
				white = true
				continue
			}
			white, seen = false, true
			if skipped {
				p.WriteByte(' ')
				skipped = false
			}
		}
		switch {
		case c == '&':
			p.WriteString("&amp;")
		case c == 0xA0 && p.xml:
			p.WriteString("&#xa0;")
		case c == 0xA0:
			p.WriteString("&nbsp;")
		case c == '<' && (!attr || p.xml):
			p.WriteString("&lt;")
		case c == '>' && !attr:
			p.WriteString("&gt;")
		case c == '"' && attr:
			p.WriteString("&quot;")
		case c < 0x20 && c != '\t' && c != '\n' && c != '\r':
			fmt.Fprintf(p, "&#x%x;", c)
		default:
			p.WriteRune(c)
		}
	}
}

const booleanAttrs = " allowfullscreen async autofocus checked compact declare default defer disabled formnovalidate hidden inert ismap itemscope multiple muted nohref noresize noshade novalidate nowrap open readonly required reversed seamless selected sortable truespeed typemustmatch "

func (p *printer) attrs(n *Node) {
	for _, a := range n.Attrs {
		key := validKey(a.Key, p.xml)
		if key == "" {
			continue
		}
		p.WriteString(" " + key)
		if !p.xml && (a.Null || (a.Val == "" || strings.EqualFold(a.Val, key)) && strings.Contains(booleanAttrs, " "+strings.ToLower(key)+" ")) {
			continue
		}
		p.WriteString(`="`)
		p.escape(a.Val, true, false, false, false)
		p.WriteByte('"')
	}
}

func validKey(k string, xml bool) string {
	k = strings.Map(func(r rune) rune {
		if xml {
			if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_:.", r)) {
				return r
			}
			return -1
		}
		if r <= 0x1f || r >= 0x7f && r <= 0x9f || strings.ContainsRune(` "'/=`, r) {
			return -1
		}
		return r
	}, k)
	if xml && k != "" && strings.IndexByte("-.0123456789", k[0]) >= 0 {
		return ""
	}
	return k
}

func (p *printer) doctype(n *Node) {
	if n.index > 0 && !p.xml {
		p.WriteByte('\n')
	}
	pub, sys := n.Attr("public"), n.Attr("system")
	if !p.xml && pub == "" && sys == "" {
		p.WriteString("<!doctype")
	} else {
		p.WriteString("<!DOCTYPE")
	}
	if n.Data != "" {
		p.WriteString(" " + n.Data)
	}
	if pub != "" {
		p.WriteString(` PUBLIC "` + pub + `"`)
	} else if sys != "" {
		p.WriteString(" SYSTEM")
	}
	if sys != "" {
		p.WriteString(` "` + sys + `"`)
	}
	p.WriteByte('>')
}
