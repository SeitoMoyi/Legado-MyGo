package rule

import (
	"fmt"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/rule/jsonpath"
)

// JSON evaluates JSONPath rules.
type JSON struct{ doc any }

// NewJSON parses a string, or takes a value that is already parsed.
func NewJSON(doc any) (*JSON, error) {
	s, ok := doc.(string)
	if !ok {
		return &JSON{doc}, nil
	}
	if s == "" {
		return nil, fmt.Errorf("JSON 内容为空")
	}
	v, err := jre.ParseJSON(s)
	if err != nil {
		return nil, err
	}
	return &JSON{v}, nil
}

// String returns the value of a rule as text; a list is joined with new lines.
// A path that finds nothing gives "".
func (j *JSON) String(rule string) (string, error) {
	if rule == "" {
		return "", nil
	}
	sp := NewSplitter(rule, true)
	parts, err := sp.Split("&&", "||")
	if err != nil {
		return "", err
	}
	if len(parts) > 1 {
		l, err := combine(parts, sp.Operator, func(p string) ([]string, error) {
			s, err := j.String(p)
			if s == "" {
				return nil, err
			}
			return []string{s}, err
		})
		return strings.Join(l, "\n"), err
	}
	sp.Reset()
	s, err := sp.Inner("{$.", j.String)
	if err != nil || s != "" {
		return s, err
	}
	v, err := jsonpath.Read(j.doc, rule)
	if err != nil || v == nil {
		return "", nil
	}
	if l, ok := v.([]any); ok {
		return strings.Join(texts(l), "\n"), nil
	}
	return jre.ToString(v), nil
}

func texts(l []any) []string {
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = jre.ToString(v)
	}
	return out
}

// Strings returns each value as text.
func (j *JSON) Strings(rule string) ([]string, error) {
	if rule == "" {
		return nil, nil
	}
	sp := NewSplitter(rule, true)
	parts, err := sp.Split(listOps...)
	if err != nil {
		return nil, err
	}
	if len(parts) > 1 {
		return combine(parts, sp.Operator, j.Strings)
	}
	sp.Reset()
	s, err := sp.Inner("{$.", j.String)
	if err != nil {
		return nil, err
	}
	if s != "" {
		return []string{s}, nil
	}
	v, err := jsonpath.Read(j.doc, rule)
	if err != nil || v == nil {
		return nil, nil
	}
	if l, ok := v.([]any); ok {
		return texts(l), nil
	}
	return []string{jre.ToString(v)}, nil
}

// Object returns the value itself.
func (j *JSON) Object(rule string) (any, error) { return jsonpath.Read(j.doc, rule) }

// List returns the values of a list.
func (j *JSON) List(rule string) ([]any, error) {
	if rule == "" {
		return nil, nil
	}
	sp := NewSplitter(rule, true)
	parts, err := sp.Split(listOps...)
	if err != nil {
		return nil, err
	}
	if len(parts) > 1 {
		l, err := combine(parts, sp.Operator, j.List)
		if sp.Operator != "%%" {
			return l, err
		}
		var out []any
		for _, v := range l {
			if v != nil {
				out = append(out, v)
			}
		}
		return out, err
	}
	v, err := jsonpath.Read(j.doc, parts[0])
	if err != nil {
		return nil, nil
	}
	l, _ := v.([]any)
	return l, nil
}
