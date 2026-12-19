// Package model holds the data that book sources, books and chapters are made
// of. Field names follow the JSON that CCSSNE/legado exports, so files can move
// between the two. Fields this program does not know are kept and written back.
package model

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"legado-mygo/core/jre"
)

type field struct {
	index int
	name  string
	opt   bool // left out of the JSON when empty
}

var fieldCache sync.Map

func fieldsOf(t reflect.Type) []field {
	if v, ok := fieldCache.Load(t); ok {
		return v.([]field)
	}
	var out []field
	for i := range t.NumField() {
		tag := t.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, opt := strings.CutSuffix(tag, ",omitempty")
		out = append(out, field{i, name, opt})
	}
	fieldCache.Store(t, out)
	return out
}

// decode fills dst, a pointer to a struct, from o and returns what is left.
// Exported sources are often loose about types (a number in quotes, an array
// where an object belongs), so a value of the wrong type leaves the default in
// place and is kept among the rest.
func decode(o *jre.Object, dst any) (extra *jre.Object) {
	v := reflect.ValueOf(dst).Elem()
	known := map[string]bool{}
	for _, f := range fieldsOf(v.Type()) {
		val, ok := o.Get(f.name)
		if !ok {
			continue
		}
		if val == nil || setField(v.Field(f.index), val) {
			known[f.name] = true
		}
	}
	for _, k := range o.Keys() {
		if !known[k] {
			if extra == nil {
				extra = jre.NewObject()
			}
			x, _ := o.Get(k)
			extra.Set(k, x)
		}
	}
	return
}

type decoder interface{ fromJSON(v any) bool }

func setField(f reflect.Value, val any) bool {
	if f.Kind() == reflect.Pointer {
		n := reflect.New(f.Type().Elem())
		if d, ok := n.Interface().(decoder); ok {
			if !d.fromJSON(val) {
				return false
			}
		} else if !setField(n.Elem(), val) {
			return false
		}
		f.Set(n)
		return true
	}
	switch f.Kind() {
	case reflect.String:
		if s, ok := val.(string); ok {
			f.SetString(s)
		} else if isContainer(val) {
			f.SetString(jre.JSON(val))
		} else {
			f.SetString(jre.ToString(val))
		}
		return true
	case reflect.Bool:
		switch x := val.(type) {
		case bool:
			f.SetBool(x)
		case string:
			b, err := strconv.ParseBool(strings.ToLower(x))
			if err != nil {
				return false
			}
			f.SetBool(b)
		default:
			n, ok := number(val)
			if !ok {
				return false
			}
			f.SetBool(n != 0)
		}
		return true
	case reflect.Int, reflect.Int64:
		n, ok := number(val)
		if !ok {
			return false
		}
		f.SetInt(n)
		return true
	}
	return false
}

func isContainer(v any) bool {
	switch v.(type) {
	case *jre.Object, []any:
		return true
	}
	return false
}

func number(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.Abs(x) > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return number(f)
		}
	}
	return 0, false
}

type encoder interface{ toJSON() any }

// encode is the opposite of decode.
func encode(src any, extra *jre.Object) *jre.Object {
	v := reflect.Indirect(reflect.ValueOf(src))
	o := jre.NewObject()
	for _, f := range fieldsOf(v.Type()) {
		x := v.Field(f.index)
		if f.opt && x.IsZero() {
			continue
		}
		if x.Kind() == reflect.Pointer {
			if x.IsNil() {
				continue
			}
			if e, ok := x.Interface().(encoder); ok {
				o.Set(f.name, e.toJSON())
				continue
			}
			x = x.Elem()
		}
		switch x.Kind() {
		case reflect.String:
			o.Set(f.name, x.String())
		case reflect.Bool:
			o.Set(f.name, x.Bool())
		case reflect.Int, reflect.Int64:
			o.Set(f.name, x.Int())
		}
	}
	if extra != nil {
		for _, k := range extra.Keys() {
			if _, ok := o.Get(k); !ok {
				x, _ := extra.Get(k)
				o.Set(k, x)
			}
		}
	}
	return o
}

func parseObject(s string) (*jre.Object, error) {
	v, err := jre.ParseJSON(s)
	if err != nil {
		return nil, err
	}
	o, ok := v.(*jre.Object)
	if !ok {
		return nil, fmt.Errorf("JSON 不是对象")
	}
	return o, nil
}

// StringMap reads a JSON object whose values are used as text, such as headers
// or variables. The order of the keys is kept.
func StringMap(s string) (*Strings, error) {
	o, err := parseObject(s)
	if err != nil {
		return nil, err
	}
	return stringsOf(o), nil
}

// StringMaps reads a JSON list of objects whose values are used as text.
func StringMaps(s string) ([]*Strings, error) {
	v, err := jre.ParseJSON(s)
	if err != nil {
		return nil, err
	}
	l, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("JSON 不是数组")
	}
	var out []*Strings
	for _, x := range l {
		if o, ok := x.(*jre.Object); ok {
			out = append(out, stringsOf(o))
		}
	}
	return out, nil
}

// StrictStringMap is StringMap for standard JSON only.
func StrictStringMap(s string) (*Strings, error) {
	v, err := jre.ParseStrictJSON(s)
	if err != nil {
		return nil, err
	}
	o, ok := v.(*jre.Object)
	if !ok {
		return nil, fmt.Errorf("JSON 不是对象")
	}
	return stringsOf(o), nil
}

func stringsOf(o *jre.Object) *Strings {
	m := &Strings{}
	for _, k := range o.Keys() {
		v, _ := o.Get(k)
		switch {
		case v == nil:
		case isContainer(v):
			m.Set(k, jre.JSON(v))
		default:
			m.Set(k, jre.ToString(v))
		}
	}
	return m
}

// Strings is a map of strings that remembers the order keys were added in.
type Strings struct {
	keys []string
	vals map[string]string
}

func (m *Strings) Keys() []string {
	if m == nil {
		return nil
	}
	return m.keys
}

func (m *Strings) Get(k string) (string, bool) {
	if m == nil {
		return "", false
	}
	v, ok := m.vals[k]
	return v, ok
}

// Find looks a key up without regard to case.
func (m *Strings) Find(k string) (string, bool) {
	for _, x := range m.Keys() {
		if strings.EqualFold(x, k) {
			return m.vals[x], true
		}
	}
	return "", false
}

func (m *Strings) Set(k, v string) {
	if m.vals == nil {
		m.vals = map[string]string{}
	}
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
}

func (m *Strings) Delete(k string) {
	if _, ok := m.vals[k]; !ok {
		return
	}
	delete(m.vals, k)
	for i, x := range m.keys {
		if x == k {
			m.keys = append(m.keys[:i:i], m.keys[i+1:]...)
			break
		}
	}
}

// PutAll copies every entry of o.
func (m *Strings) PutAll(o *Strings) {
	for _, k := range o.Keys() {
		m.Set(k, o.vals[k])
	}
}

func (m *Strings) Len() int { return len(m.Keys()) }

// JSON writes the map as a JSON object.
func (m *Strings) JSON() string {
	o := jre.NewObject()
	for _, k := range m.Keys() {
		o.Set(k, m.vals[k])
	}
	return jre.JSON(o)
}
