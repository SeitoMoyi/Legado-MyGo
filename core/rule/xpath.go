package rule

import (
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule/jsoup"
	"legado-mygo/core/rule/xpath"
)

// XPath evaluates XPath rules.
type XPath struct{ roots []*jsoup.Node }

// NewXPath accepts an element, a list of elements, an XPath result, or
// anything that prints as HTML.
func NewXPath(doc any) *XPath {
	switch d := doc.(type) {
	case *jsoup.Node:
		if d.Kind == jsoup.Document {
			return &XPath{d.Elements()}
		}
		return &XPath{[]*jsoup.Node{d}}
	case []*jsoup.Node:
		return &XPath{d}
	case xpath.Item:
		if d.Node != nil {
			return &XPath{[]*jsoup.Node{d.Node}}
		}
	}
	s := Text(doc)
	if strings.HasSuffix(s, "</td>") {
		s = "<tr>" + s + "</tr>"
	}
	if strings.HasSuffix(s, "</tr>") || strings.HasSuffix(s, "</tbody>") {
		s = "<table>" + s + "</table>"
	}
	if hasPrefixFold(jre.TrimSpace(s), "<?xml") {
		return &XPath{jsoup.ParseXML(s).Elements()}
	}
	return &XPath{jsoup.Parse(s).Elements()}
}

// Items returns what the rule selects.
func (x *XPath) Items(rule string) ([]xpath.Item, error) {
	if rule == "" {
		return nil, nil
	}
	sp := NewSplitter(rule, false)
	parts, err := sp.Split(listOps...)
	if err != nil {
		return nil, err
	}
	if len(parts) == 1 {
		return xpath.Select(x.roots, parts[0])
	}
	return combine(parts, sp.Operator, x.Items)
}

// Strings returns each result as text.
func (x *XPath) Strings(rule string) ([]string, error) {
	sp := NewSplitter(rule, false)
	parts, err := sp.Split(listOps...)
	if err != nil {
		return nil, err
	}
	if len(parts) > 1 {
		return combine(parts, sp.Operator, x.Strings)
	}
	l, err := xpath.Select(x.roots, rule)
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = v.String()
	}
	return out, err
}

// String joins the results with new lines.
func (x *XPath) String(rule string) (string, error) {
	sp := NewSplitter(rule, false)
	parts, err := sp.Split("&&", "||")
	if err != nil {
		return "", err
	}
	if len(parts) > 1 {
		l, err := combine(parts, sp.Operator, func(p string) ([]string, error) {
			s, err := x.String(p)
			if s == "" {
				return nil, err
			}
			return []string{s}, err
		})
		return strings.Join(l, "\n"), err
	}
	l, err := xpath.Select(x.roots, rule)
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = v.String()
	}
	return strings.Join(out, "\n"), err
}
