package script

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule"
	"legado-mygo/core/rule/jsoup"
	"legado-mygo/core/rule/xpath"
)

func init() {
	Register(elementClass, documentClass, elementsClass, textNodeClass, jsoupClass, methodClass)
}

func wrapNode(rt *Runtime, v any) (goja.Value, bool) {
	switch x := v.(type) {
	case *jsoup.Node:
		if x == nil {
			return goja.Null(), true
		}
		return rt.object(nodeClass(x), x), true
	case []*jsoup.Node:
		l := make([]any, len(x))
		for i, n := range x {
			l[i] = n
		}
		return rt.list(&list{items: l, class: elementsClass}), true
	case xpath.Item:
		if x.Node != nil {
			return rt.object(nodeClass(x.Node), x.Node), true
		}
		return rt.ToJS(x.String()), true
	case []xpath.Item:
		l := make([]any, len(x))
		for i, n := range x {
			if l[i] = n.String(); n.Node != nil {
				l[i] = n.Node
			}
		}
		return rt.list(&list{items: l, class: listClass}), true
	}
	return nil, false
}

func nodeClass(v any) *Class {
	switch x := v.(type) {
	case *jsoup.Node:
		switch x.Kind {
		case jsoup.Document:
			return documentClass
		case jsoup.Element:
			return elementClass
		}
		return textNodeClass
	case []*jsoup.Node:
		return elementsClass
	}
	return nil
}

func nodeText(v any) (string, bool) {
	switch v.(type) {
	case *jsoup.Node, []*jsoup.Node, xpath.Item, []xpath.Item:
		return rule.Text(v), true
	}
	return "", false
}

func nodesOf(items []any) []*jsoup.Node {
	out := make([]*jsoup.Node, 0, len(items))
	for _, x := range items {
		if n, ok := x.(*jsoup.Node); ok {
			out = append(out, n)
		}
	}
	return out
}

func el(c *Call) *jsoup.Node { return c.This.(*jsoup.Node) }

func (c *Call) node(i int) *jsoup.Node {
	n, ok := c.Any(i).(*jsoup.Node)
	if !ok {
		c.Failf("第 %d 个参数应为网页元素", i+1)
	}
	return n
}

func selectFrom(c *Call, list []*jsoup.Node, q string) []*jsoup.Node {
	out, err := jsoup.SelectAll(list, q)
	if err != nil {
		c.Fail(Named("org.jsoup.select.Selector$SelectorParseException", err))
	}
	return out
}

// fragment parses HTML as it would read inside parent.
func fragment(s string) []*jsoup.Node {
	body := jsoup.Parse(s).ByTag("body")
	if len(body) == 0 {
		return nil
	}
	out := slices.Clone(body[0].Children)
	for _, n := range out {
		n.Remove()
	}
	return out
}

func insertAt(c *Call, parent *jsoup.Node, i int, i0 int) {
	var nodes []*jsoup.Node
	if n, ok := c.Any(i0).(*jsoup.Node); ok {
		n.Remove()
		nodes = []*jsoup.Node{n}
	} else {
		nodes = fragment(c.Str(i0))
	}
	for k, n := range nodes {
		parent.Insert(i+k, n)
	}
}

func baseURI(n *jsoup.Node) string { return n.Root().Attr(baseKey) }

// baseKey holds the address of a document that Jsoup fetched or was told.
const baseKey = "\x00base"

func absURL(n *jsoup.Node, key string) string {
	if !n.HasAttr(key) {
		return ""
	}
	base, _ := jre.ParseURL(nil, baseURI(n))
	u, err := jre.ParseURL(base, n.Attr(key))
	if err != nil {
		return ""
	}
	return u.String()
}

func first(l []*jsoup.Node) any {
	if len(l) == 0 {
		return nil
	}
	return l[0]
}

var elementClass = &Class{Name: "org.jsoup.nodes.Element",
	New: func(c *Call) any { return jsoup.NewElement(c.Str(0)) },
	Methods: map[string]Method{
		"text": func(c *Call) any {
			if c.Len() > 0 {
				el(c).Empty()
				el(c).Append(jsoup.NewText(c.Str(0)))
				return el(c)
			}
			return el(c).Text()
		},
		"ownText":   func(c *Call) any { return el(c).OwnText() },
		"wholeText": func(c *Call) any { return el(c).WholeText() },
		"hasText":   func(c *Call) any { return el(c).Text() != "" },
		"data":      func(c *Call) any { return el(c).DataText() },
		"html": func(c *Call) any {
			if c.Len() > 0 {
				el(c).Empty()
				for _, n := range fragment(c.Str(0)) {
					el(c).Append(n)
				}
				return el(c)
			}
			return el(c).HTML()
		},
		"outerHtml": func(c *Call) any { return el(c).OuterHTML() },
		"attr": func(c *Call) any {
			if c.Len() > 1 {
				el(c).SetAttr(c.Str(0), c.Str(1))
				return el(c)
			}
			if k, ok := strings.CutPrefix(c.Str(0), "abs:"); ok {
				return absURL(el(c), k)
			}
			return el(c).Attr(c.Str(0))
		},
		"absUrl":     func(c *Call) any { return absURL(el(c), c.Str(0)) },
		"baseUri":    func(c *Call) any { return baseURI(el(c)) },
		"setBaseUri": func(c *Call) any { el(c).Root().SetAttr(baseKey, c.Str(0)); return nil },
		"hasAttr":    func(c *Call) any { return el(c).HasAttr(c.Str(0)) },
		"removeAttr": func(c *Call) any { el(c).RemoveAttr(c.Str(0)); return el(c) },
		"attributes": func(c *Call) any {
			m := jre.NewObject()
			for _, a := range el(c).Attrs {
				if a.Key != baseKey {
					m.Set(a.Key, a.Val)
				}
			}
			return m
		},
		"dataset": func(c *Call) any {
			m := jre.NewObject()
			for _, a := range el(c).Attrs {
				if k, ok := strings.CutPrefix(a.Key, "data-"); ok {
					m.Set(k, a.Val)
				}
			}
			return m
		},
		"id":         func(c *Call) any { return el(c).Attr("id") },
		"tagName":    func(c *Call) any { return el(c).Tag },
		"nodeName":   func(c *Call) any { return el(c).Name() },
		"className":  func(c *Call) any { return jre.Trim(el(c).Attr("class")) },
		"classNames": func(c *Call) any { return strings.Fields(el(c).Attr("class")) },
		"hasClass":   func(c *Call) any { return el(c).HasClass(c.Str(0)) },
		"addClass": func(c *Call) any {
			if !el(c).HasClass(c.Str(0)) {
				el(c).SetAttr("class", jre.Trim(el(c).Attr("class")+" "+c.Str(0)))
			}
			return el(c)
		},
		"removeClass": func(c *Call) any {
			l := slices.DeleteFunc(strings.Fields(el(c).Attr("class")), func(x string) bool { return x == c.Str(0) })
			el(c).SetAttr("class", strings.Join(l, " "))
			return el(c)
		},
		"val": func(c *Call) any {
			if c.Len() > 0 {
				el(c).SetAttr("value", c.Str(0))
				return el(c)
			}
			if el(c).Name() == "textarea" {
				return el(c).Text()
			}
			return el(c).Attr("value")
		},
		"select":             func(c *Call) any { return selectFrom(c, []*jsoup.Node{el(c)}, c.Str(0)) },
		"selectFirst":        func(c *Call) any { return first(selectFrom(c, []*jsoup.Node{el(c)}, c.Str(0))) },
		"is":                 func(c *Call) any { return matches(c, el(c), c.Str(0)) },
		"getElementById":     func(c *Call) any { return first(el(c).ByID(c.Str(0))) },
		"getElementsByTag":   func(c *Call) any { return el(c).ByTag(c.Str(0)) },
		"getElementsByClass": func(c *Call) any { return el(c).ByClass(c.Str(0)) },
		"getElementsByAttribute": func(c *Call) any {
			return selectFrom(c, []*jsoup.Node{el(c)}, "["+c.Str(0)+"]")
		},
		"getAllElements": func(c *Call) any { return selectFrom(c, []*jsoup.Node{el(c)}, "*") },
		"children":       func(c *Call) any { return el(c).Elements() },
		"childrenSize":   func(c *Call) any { return len(el(c).Elements()) },
		"child": func(c *Call) any {
			l, i := el(c).Elements(), int(c.Int(0))
			if i < 0 || i >= len(l) {
				c.Fail(Named("java.lang.IndexOutOfBoundsException", fmt.Errorf("Index: %d, Size: %d", i, len(l))))
			}
			return l[i]
		},
		"firstElementChild": func(c *Call) any { return first(el(c).Elements()) },
		"lastElementChild": func(c *Call) any {
			l := el(c).Elements()
			if len(l) == 0 {
				return nil
			}
			return l[len(l)-1]
		},
		"childNodes":    func(c *Call) any { return anyNodes(el(c).Children) },
		"childNodeSize": func(c *Call) any { return len(el(c).Children) },
		"childNode": func(c *Call) any {
			l, i := el(c).Children, int(c.Int(0))
			if i < 0 || i >= len(l) {
				c.Failf("序号越界：%d", i)
			}
			return l[i]
		},
		"textNodes":              func(c *Call) any { return anyNodes(el(c).TextNodes()) },
		"parent":                 parentOf,
		"parents":                func(c *Call) any { return el(c).Parents() },
		"siblingElements":        func(c *Call) any { return el(c).Siblings() },
		"nextElementSibling":     func(c *Call) any { return el(c).NextElement() },
		"previousElementSibling": func(c *Call) any { return el(c).PrevElement() },
		"nextElementSiblings":    func(c *Call) any { return follow(el(c), (*jsoup.Node).NextElement) },
		"previousElementSiblings": func(c *Call) any {
			return follow(el(c), (*jsoup.Node).PrevElement)
		},
		"elementSiblingIndex": func(c *Call) any { return el(c).ElementIndex() },
		"nextSibling":         func(c *Call) any { return sibling(el(c), 1) },
		"previousSibling":     func(c *Call) any { return sibling(el(c), -1) },
		"ownerDocument":       func(c *Call) any { return el(c).Root() },
		"root":                func(c *Call) any { return el(c).Root() },
		"remove":              func(c *Call) any { el(c).Remove(); return nil },
		"empty":               func(c *Call) any { el(c).Empty(); return el(c) },
		"clone":               func(c *Call) any { return el(c).Clone() },
		"append":              func(c *Call) any { insertAt(c, el(c), len(el(c).Children), 0); return el(c) },
		"appendChild":         func(c *Call) any { insertAt(c, el(c), len(el(c).Children), 0); return el(c) },
		"prepend":             func(c *Call) any { insertAt(c, el(c), 0, 0); return el(c) },
		"prependChild":        func(c *Call) any { insertAt(c, el(c), 0, 0); return el(c) },
		"appendText":          func(c *Call) any { el(c).Append(jsoup.NewText(c.Str(0))); return el(c) },
		"prependText":         func(c *Call) any { el(c).Insert(0, jsoup.NewText(c.Str(0))); return el(c) },
		"appendElement": func(c *Call) any {
			n := jsoup.NewElement(c.Str(0))
			el(c).Append(n)
			return n
		},
		"before": func(c *Call) any { insertAt(c, hasParent(c), el(c).Index(), 0); return el(c) },
		"after":  func(c *Call) any { insertAt(c, hasParent(c), el(c).Index()+1, 0); return el(c) },
		"replaceWith": func(c *Call) any {
			p, i, n := hasParent(c), el(c).Index(), c.node(0)
			el(c).Remove()
			n.Remove()
			p.Insert(i, n)
			return nil
		},
		"unwrap": func(c *Call) any { return unwrapNode(hasParent(c), el(c)) },
		"wrap": func(c *Call) any {
			l := fragment(c.Str(0))
			if len(l) == 0 {
				return el(c)
			}
			p, i := hasParent(c), el(c).Index()
			el(c).Remove()
			p.Insert(i, l[0])
			in := l[0]
			for e := in.Elements(); len(e) > 0; e = in.Elements() {
				in = e[0]
			}
			in.Append(el(c))
			return el(c)
		},
	},
}

func unwrapNode(p, n *jsoup.Node) any {
	i, kids := n.Index(), slices.Clone(n.Children)
	n.Remove()
	for k, x := range kids {
		x.Remove()
		p.Insert(i+k, x)
	}
	return first(kids)
}

func parentOf(c *Call) any { return el(c).Parent }

func hasParent(c *Call) *jsoup.Node {
	if el(c).Parent == nil {
		c.Failf("元素没有上级")
	}
	return el(c).Parent
}

func matches(c *Call, n *jsoup.Node, q string) bool {
	e, err := jsoup.Compile(q)
	c.Check(err)
	return slices.Contains(n.Root().Collect(e), n)
}

func anyNodes(l []*jsoup.Node) []any {
	out := make([]any, len(l))
	for i, n := range l {
		out[i] = n
	}
	return out
}

func follow(n *jsoup.Node, step func(*jsoup.Node) *jsoup.Node) []*jsoup.Node {
	out := []*jsoup.Node{}
	for n = step(n); n != nil; n = step(n) {
		out = append(out, n)
	}
	return out
}

func sibling(n *jsoup.Node, d int) any {
	if n.Parent == nil {
		return nil
	}
	i := n.Index() + d
	if i < 0 || i >= len(n.Parent.Children) {
		return nil
	}
	return n.Parent.Children[i]
}

var documentClass = &Class{Name: "org.jsoup.nodes.Document", Parent: elementClass, Methods: map[string]Method{
	"title": func(c *Call) any {
		if l := el(c).ByTag("title"); len(l) > 0 {
			return jre.Trim(l[0].Text())
		}
		return ""
	},
	"body":          func(c *Call) any { return first(el(c).ByTag("body")) },
	"head":          func(c *Call) any { return first(el(c).ByTag("head")) },
	"location":      func(c *Call) any { return baseURI(el(c)) },
	"createElement": func(c *Call) any { return jsoup.NewElement(c.Str(0)) },
	"outputSettings": func(c *Call) any {
		c.Failf("暂不支持 Document.outputSettings")
		return nil
	},
}}

var textNodeClass = &Class{Name: "org.jsoup.nodes.TextNode",
	New: func(c *Call) any { return jsoup.NewText(c.Str(0)) },
	Methods: map[string]Method{
		"text":            func(c *Call) any { return jsoup.NormaliseSpace(el(c).Data) },
		"getWholeText":    func(c *Call) any { return el(c).Data },
		"isBlank":         func(c *Call) any { return jre.IsBlank(el(c).Data) },
		"outerHtml":       func(c *Call) any { return el(c).OuterHTML() },
		"nodeName":        func(c *Call) any { return el(c).Name() },
		"attr":            func(c *Call) any { return "" },
		"parent":          parentOf,
		"remove":          func(c *Call) any { el(c).Remove(); return nil },
		"nextSibling":     func(c *Call) any { return sibling(el(c), 1) },
		"previousSibling": func(c *Call) any { return sibling(el(c), -1) },
	}}

func els(c *Call) []*jsoup.Node { return nodesOf(lst(c).items) }

func joinTexts(l []*jsoup.Node, sep string, f func(*jsoup.Node) string) string {
	out := make([]string, 0, len(l))
	for _, n := range l {
		out = append(out, f(n))
	}
	return strings.Join(out, sep)
}

// onEach applies a method of Element to every element and returns the list.
func onEach(name string) Method {
	return func(c *Call) any {
		for _, n := range els(c) {
			elementClass.Methods[name](&Call{c.RT, n, c.Args})
		}
		return c.This
	}
}

var elementsClass = &Class{Name: "org.jsoup.select.Elements", Parent: listClass, nodes: true,
	New: func(c *Call) any {
		if c.Len() == 0 {
			return []*jsoup.Node{}
		}
		l, _ := c.RT.List(c.Any(0))
		return nodesOf(l)
	},
	Methods: map[string]Method{
		"toString": func(c *Call) any { return c.RT.JSString(rule.OuterHTML(els(c))) },
		"text":     func(c *Call) any { return joinTexts(els(c), " ", (*jsoup.Node).Text) },
		"eachText": func(c *Call) any {
			out := []string{}
			for _, n := range els(c) {
				if s := n.Text(); s != "" {
					out = append(out, s)
				}
			}
			return out
		},
		"eachAttr": func(c *Call) any {
			out := []string{}
			for _, n := range els(c) {
				if k := c.Str(0); n.HasAttr(k) {
					out = append(out, n.Attr(k))
				}
			}
			return out
		},
		"hasText": func(c *Call) any {
			return slices.ContainsFunc(els(c), func(n *jsoup.Node) bool { return n.Text() != "" })
		},
		"outerHtml": func(c *Call) any { return rule.OuterHTML(els(c)) },
		"html": func(c *Call) any {
			if c.Len() > 0 {
				return onEach("html")(c)
			}
			return joinTexts(els(c), "\n", (*jsoup.Node).HTML)
		},
		"attr": func(c *Call) any {
			if c.Len() > 1 {
				return onEach("attr")(c)
			}
			key := c.Str(0)
			for _, n := range els(c) {
				if n.HasAttr(strings.TrimPrefix(key, "abs:")) {
					return elementClass.Methods["attr"](&Call{c.RT, n, c.Args})
				}
			}
			return ""
		},
		"hasAttr": func(c *Call) any {
			return slices.ContainsFunc(els(c), func(n *jsoup.Node) bool { return n.HasAttr(c.Str(0)) })
		},
		"hasClass": func(c *Call) any {
			return slices.ContainsFunc(els(c), func(n *jsoup.Node) bool { return n.HasClass(c.Str(0)) })
		},
		"val": func(c *Call) any {
			if l := els(c); len(l) > 0 && c.Len() == 0 {
				return l[0].Attr("value")
			}
			return ""
		},
		"select":      func(c *Call) any { return selectFrom(c, els(c), c.Str(0)) },
		"selectFirst": func(c *Call) any { return first(selectFrom(c, els(c), c.Str(0))) },
		"not": func(c *Call) any {
			drop := map[*jsoup.Node]bool{}
			for _, n := range els(c) {
				if matches(c, n, c.Str(0)) {
					drop[n] = true
				}
			}
			return slices.DeleteFunc(els(c), func(n *jsoup.Node) bool { return drop[n] })
		},
		"is": func(c *Call) any {
			return slices.ContainsFunc(els(c), func(n *jsoup.Node) bool { return matches(c, n, c.Str(0)) })
		},
		"eq": func(c *Call) any {
			l, i := els(c), int(c.Int(0))
			if i < 0 || i >= len(l) {
				return []*jsoup.Node{}
			}
			return l[i : i+1]
		},
		"first": func(c *Call) any { return first(els(c)) },
		"last": func(c *Call) any {
			l := els(c)
			if len(l) == 0 {
				return nil
			}
			return l[len(l)-1]
		},
		"parents": func(c *Call) any {
			out := []*jsoup.Node{}
			for _, n := range els(c) {
				for _, p := range n.Parents() {
					if !slices.Contains(out, p) {
						out = append(out, p)
					}
				}
			}
			return out
		},
		"next":        func(c *Call) any { return neighbours(els(c), (*jsoup.Node).NextElement) },
		"prev":        func(c *Call) any { return neighbours(els(c), (*jsoup.Node).PrevElement) },
		"empty":       onEach("empty"),
		"addClass":    onEach("addClass"),
		"removeClass": onEach("removeClass"),
		"removeAttr":  onEach("removeAttr"),
		"append":      onEach("append"),
		"prepend":     onEach("prepend"),
		"before":      onEach("before"),
		"after":       onEach("after"),
		"wrap":        onEach("wrap"),
		"unwrap":      onEach("unwrap"),
		"remove": func(c *Call) any {
			if c.Len() > 0 {
				return listClass.Methods["remove"](c)
			}
			return onEach("remove")(c)
		},
	}}

func neighbours(l []*jsoup.Node, step func(*jsoup.Node) *jsoup.Node) []*jsoup.Node {
	out := []*jsoup.Node{}
	for _, n := range l {
		if x := step(n); x != nil {
			out = append(out, x)
		}
	}
	return out
}

func parseDoc(s, base string, xml bool) *jsoup.Node {
	d := (*jsoup.Node)(nil)
	if xml {
		d = jsoup.ParseXML(s)
	} else {
		d = jsoup.Parse(s)
	}
	if base != "" {
		d.SetAttr(baseKey, base)
	}
	return d
}

var jsoupClass = &Class{Name: "org.jsoup.Jsoup", Static: map[string]Method{
	"parse":             func(c *Call) any { return parseDoc(c.Str(0), c.Opt(1, ""), c.Len() > 2) },
	"parseBodyFragment": func(c *Call) any { return parseDoc(c.Str(0), c.Opt(1, ""), false) },
	"connect":           func(c *Call) any { return newConnection(c.Str(0)) },
	"clean":             func(c *Call) any { c.Fail(errors.New("暂不支持 Jsoup.clean")); return nil },
}}

// methodClass is the enum Connection.Method.
var methodClass = &Class{Name: "org.jsoup.Connection$Method", Const: map[string]any{
	"GET": "GET", "POST": "POST", "PUT": "PUT", "DELETE": "DELETE", "PATCH": "PATCH", "HEAD": "HEAD", "OPTIONS": "OPTIONS", "TRACE": "TRACE",
}}
