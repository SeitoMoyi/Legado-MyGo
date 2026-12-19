package rule

import (
	"fmt"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule/jsoup"
	"legado-mygo/core/rule/xpath"
)

// Text is Java's toString for the values that rules pass to each other.
func Text(v any) string {
	switch d := v.(type) {
	case nil:
		return "null"
	case string:
		return d
	case *jsoup.Node:
		return d.OuterHTML()
	case []*jsoup.Node:
		return OuterHTML(d)
	case xpath.Item:
		return d.String()
	case []xpath.Item:
		l := make([]string, len(d))
		for i, x := range d {
			l[i] = x.String()
		}
		return "[" + strings.Join(l, ", ") + "]"
	case []string:
		return "[" + strings.Join(d, ", ") + "]"
	case fmt.Stringer:
		return d.String()
	}
	return jre.ToString(v)
}
