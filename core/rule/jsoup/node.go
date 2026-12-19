// Package jsoup parses, queries and prints HTML and XML the way jsoup 1.16.2
// does, because book-source rules depend on jsoup's selector dialect, its text
// normalisation and even its pretty-printed output.
//
// The selector parser, the evaluators and the printer follow jsoup (MIT, see
// NOTICE.md); the HTML tree itself is built by golang.org/x/net/html.
package jsoup

import (
	"strings"
)

type Kind uint8

const (
	Document Kind = iota
	Element
	Text
	Data // script and style contents
	CData
	Comment
	Doctype
	Declaration // <?xml ... ?>
)

type Attr struct {
	Key, Val string
	Null     bool // written without a value
}

// Node is a node of either tree. Children must be changed through the methods.
type Node struct {
	Kind     Kind
	Tag      string // as written; lower case in HTML
	Data     string
	Attrs    []Attr
	Parent   *Node
	Children []*Node

	name   string // lower-case tag
	tag    *tagInfo
	xml    bool
	index  int
	eindex int
	elems  []*Node
}

// NewElement makes a detached HTML element.
func NewElement(tag string) *Node {
	tag = strings.ToLower(tag)
	return &Node{Kind: Element, Tag: tag, name: tag, tag: lookupTag(tag, "")}
}

// NewText makes a detached text node.
func NewText(s string) *Node { return &Node{Kind: Text, Data: s} }

// Name is the lower-case tag name.
func (n *Node) Name() string { return n.name }

func (n *Node) isElement() bool { return n != nil && n.Kind <= Element }

// Append adds c as the last child.
func (n *Node) Append(c *Node) {
	c.Remove()
	c.Parent, c.index, c.xml = n, len(n.Children), n.xml
	n.Children = append(n.Children, c)
	if c.Kind == Element {
		c.eindex = len(n.elems)
		n.elems = append(n.elems, c)
	}
}

// Insert puts c at position i.
func (n *Node) Insert(i int, c *Node) {
	c.Remove()
	i = min(max(i, 0), len(n.Children))
	c.Parent, c.xml = n, n.xml
	n.Children = append(n.Children, nil)
	copy(n.Children[i+1:], n.Children[i:])
	n.Children[i] = c
	n.renumber()
}

func (n *Node) renumber() {
	n.elems = nil
	for i, c := range n.Children {
		c.index = i
		if c.Kind == Element {
			c.eindex = len(n.elems)
			n.elems = append(n.elems, c)
		}
	}
}

// Remove detaches n from its parent.
func (n *Node) Remove() {
	p := n.Parent
	if p == nil {
		return
	}
	kids := make([]*Node, 0, len(p.Children))
	kids = append(append(kids, p.Children[:n.index]...), p.Children[n.index+1:]...)
	p.Children = kids
	n.Parent = nil
	p.renumber()
}

// Empty removes every child.
func (n *Node) Empty() {
	for _, c := range n.Children {
		c.Parent = nil
	}
	n.Children, n.elems = nil, nil
}

// Index is siblingIndex: the position among all siblings.
func (n *Node) Index() int { return n.index }

// ElementIndex is elementSiblingIndex.
func (n *Node) ElementIndex() int {
	if n.Parent == nil {
		return 0
	}
	return n.eindex
}

// Elements returns the child elements.
func (n *Node) Elements() []*Node { return append([]*Node(nil), n.elems...) }

func (n *Node) next() *Node {
	if n.Parent == nil || n.index+1 >= len(n.Parent.Children) {
		return nil
	}
	return n.Parent.Children[n.index+1]
}

func (n *Node) prev() *Node {
	if n.Parent == nil || n.index == 0 {
		return nil
	}
	return n.Parent.Children[n.index-1]
}

// NextElement and PrevElement are the neighbouring element siblings, or nil.
func (n *Node) NextElement() *Node {
	if n.Parent == nil || n.eindex+1 >= len(n.Parent.elems) {
		return nil
	}
	return n.Parent.elems[n.eindex+1]
}

func (n *Node) PrevElement() *Node {
	if n.Parent == nil || n.eindex == 0 {
		return nil
	}
	return n.Parent.elems[n.eindex-1]
}

// Siblings returns the other elements under the same parent.
func (n *Node) Siblings() (out []*Node) {
	if n.Parent == nil {
		return nil
	}
	for _, e := range n.Parent.elems {
		if e != n {
			out = append(out, e)
		}
	}
	return
}

// Root walks up to the top of the tree.
func (n *Node) Root() *Node {
	for n.Parent != nil {
		n = n.Parent
	}
	return n
}

// Walk visits n and its descendants in document order.
func (n *Node) Walk(f func(*Node)) {
	f(n)
	for _, c := range append([]*Node(nil), n.Children...) {
		c.Walk(f)
	}
}

// Clone copies the subtree, detached.
func (n *Node) Clone() *Node {
	c := *n
	c.Parent, c.Children, c.elems = nil, nil, nil
	c.Attrs = append([]Attr(nil), n.Attrs...)
	for _, k := range n.Children {
		c.Append(k.Clone())
	}
	return &c
}

func (n *Node) lookup(key string) *Attr {
	for i := range n.Attrs {
		if strings.EqualFold(n.Attrs[i].Key, key) {
			return &n.Attrs[i]
		}
	}
	return nil
}

// HasAttr is hasAttr, with its "abs:" prefix.
func (n *Node) HasAttr(key string) bool {
	if n.lookup(key) != nil {
		return true
	}
	if k, ok := cutFold(key, "abs:"); ok && n.lookup(k) != nil {
		return n.Attr(key) != ""
	}
	return false
}

// Attr is attr: the value, or "". The trees have no base URI here, so "abs:x"
// answers only for a value that is already absolute.
func (n *Node) Attr(key string) string {
	if a := n.lookup(key); a != nil && a.Val != "" {
		return a.Val
	}
	if k, ok := cutFold(key, "abs:"); ok {
		if v := n.Attr(k); absolute(v) {
			return v
		}
	}
	return ""
}

func absolute(v string) bool {
	i := strings.Index(v, ":")
	if i <= 0 {
		return false
	}
	switch strings.ToLower(v[:i]) {
	case "http", "https", "ftp", "file", "jar":
		return true
	}
	return false
}

func cutFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// SetAttr sets or replaces an attribute.
func (n *Node) SetAttr(key, val string) {
	if a := n.lookup(key); a != nil {
		a.Val, a.Null = val, false
		return
	}
	n.Attrs = append(n.Attrs, Attr{Key: key, Val: val})
}

// RemoveAttr removes an attribute.
func (n *Node) RemoveAttr(key string) {
	for i := range n.Attrs {
		if strings.EqualFold(n.Attrs[i].Key, key) {
			n.Attrs = append(n.Attrs[:i:i], n.Attrs[i+1:]...)
			return
		}
	}
}

// HasClass ignores case, as jsoup does.
func (n *Node) HasClass(c string) bool {
	a := n.lookup("class")
	if a == nil {
		return false
	}
	for _, f := range strings.FieldsFunc(a.Val, isSpace) {
		if strings.EqualFold(f, c) {
			return true
		}
	}
	return false
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}

func isBlank(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !isSpace(r) }) < 0
}

func (n *Node) isBlankText() bool { return n != nil && n.Kind == Text && isBlank(n.Data) }

func isTextNode(n *Node) bool { return n != nil && (n.Kind == Text || n.Kind == CData) }

type textBuf struct {
	strings.Builder
	white bool // the last character is a space
}

func (b *textBuf) space() {
	if !b.white {
		b.WriteByte(' ')
		b.white = true
	}
}

// add appends s with runs of white space folded, nbsp included, and invisible
// characters dropped.
func (b *textBuf) add(s string) {
	for _, c := range s {
		if isSpace(c) || c == 160 {
			b.space()
		} else if c != 0x200B && c != 0xAD {
			b.WriteRune(c)
			b.white = false
		}
	}
}

func (b *textBuf) raw(s string) {
	if s != "" {
		b.WriteString(s)
		b.white = strings.HasSuffix(s, " ")
	}
}

func (b *textBuf) node(t *Node) {
	if t.Kind == CData || preserves(t.Parent) {
		b.raw(t.Data)
	} else {
		b.add(t.Data)
	}
}

func javaTrim(s string) string { return strings.TrimFunc(s, func(r rune) bool { return r <= ' ' }) }

// Text is Element.text(), or the normalised text of a text node.
func (n *Node) Text() string {
	if !n.isElement() {
		return NormaliseSpace(n.Data)
	}
	var b textBuf
	n.text(&b)
	return javaTrim(b.String())
}

func (n *Node) text(b *textBuf) {
	switch n.Kind {
	case Text, CData:
		b.node(n)
		return
	case Document, Element:
	default:
		return
	}
	if b.Len() > 0 && (n.tag.block || n.name == "br") {
		b.space()
	}
	for _, c := range n.Children {
		c.text(b)
	}
	if n.tag.block {
		if nx := n.next(); isTextNode(nx) || nx != nil && nx.Kind == Element && !nx.tag.formatBlock {
			b.space()
		}
	}
}

// OwnText is ownText().
func (n *Node) OwnText() string {
	var b textBuf
	for _, c := range n.Children {
		if isTextNode(c) {
			b.node(c)
		} else if c.name == "br" {
			b.space()
		}
	}
	return javaTrim(b.String())
}

// TextNodes returns the direct text children.
func (n *Node) TextNodes() (out []*Node) {
	for _, c := range n.Children {
		if isTextNode(c) {
			out = append(out, c)
		}
	}
	return
}

// WholeText is wholeText(): nothing normalised, br as a newline.
func (n *Node) WholeText() string {
	var b strings.Builder
	n.Walk(func(c *Node) { wholeText(&b, c) })
	return b.String()
}

func (n *Node) wholeOwnText() string {
	var b strings.Builder
	for _, c := range n.Children {
		wholeText(&b, c)
	}
	return b.String()
}

func wholeText(b *strings.Builder, c *Node) {
	if isTextNode(c) {
		b.WriteString(c.Data)
	} else if c.name == "br" {
		b.WriteByte('\n')
	}
}

// DataText is data(): script, style and comment contents.
func (n *Node) DataText() string {
	var b strings.Builder
	n.Walk(func(c *Node) {
		switch c.Kind {
		case Data, Comment, CData:
			b.WriteString(c.Data)
		}
	})
	return b.String()
}

// NormaliseSpace is StringUtil.normaliseWhitespace.
func NormaliseSpace(s string) string {
	var b textBuf
	b.add(s)
	return b.String()
}

// NewElementNamed makes a detached element whose tag keeps its case.
func NewElementNamed(tag string) *Node {
	n := NewElement(tag)
	n.Tag = tag
	return n
}

// Adopt sets the parent without listing n among its children.
func (n *Node) Adopt(parent *Node) { n.Parent = parent }

// Parents lists the ancestor elements, nearest first.
func (n *Node) Parents() (out []*Node) {
	for p := n.Parent; p != nil && p.Kind == Element; p = p.Parent {
		out = append(out, p)
	}
	return
}
