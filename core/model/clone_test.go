package model

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"legado-mygo/core/jre"
)

func TestCloneNil(t *testing.T) {
	var b *Book
	var c *Chapter
	var rc *ReadConfig
	if b.Clone() != nil || c.Clone() != nil || rc.Clone() != nil {
		t.Fatal("nil Clone should return nil")
	}
}

func TestCloneCopiesEveryFieldIndependently(t *testing.T) {
	for _, tc := range []struct {
		name  string
		new   func() any
		clone func(any) any
	}{
		{"Book", func() any { return &Book{} }, func(v any) any { return v.(*Book).Clone() }},
		{"Chapter", func() any { return &Chapter{} }, func(v any) any { return v.(*Chapter).Clone() }},
		{"ReadConfig", func() any { return &ReadConfig{} }, func(v any) any { return v.(*ReadConfig).Clone() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := tc.new()
			fillReflect(reflect.ValueOf(orig).Elem())

			cp := tc.clone(orig)
			ov, cv := reflect.ValueOf(orig).Elem(), reflect.ValueOf(cp).Elem()
			for i := 0; i < ov.NumField(); i++ {
				f := ov.Field(i)
				cf := cv.Field(i)
				if !f.CanInterface() {
					continue
				}
				if f.IsZero() {
					t.Fatalf("field %s was not filled by the test", ov.Type().Field(i).Name)
				}
				if sigValue(f) != sigValue(cf) {
					t.Fatalf("field %s not copied: %s != %s", ov.Type().Field(i).Name, sigValue(f), sigValue(cf))
				}
			}

			// Mutate the clone deeply and check the original never changes.
			for i := 0; i < cv.NumField(); i++ {
				if !cv.Field(i).CanInterface() {
					continue
				}
				want := sigValue(ov.Field(i))
				mutateReflect(cv.Field(i))
				if got := sigValue(ov.Field(i)); got != want {
					t.Fatalf("mutating clone field %s changed original: want %s, got %s", cv.Type().Field(i).Name, want, got)
				}
			}
		})
	}
}

func fillReflect(v reflect.Value) {
	if v.CanAddr() {
		if rd, ok := v.Addr().Interface().(*Variables); ok {
			val := "var1"
			rd.PutVariable("k", &val)
			return
		}
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.Type() == reflect.TypeFor[*jre.Object]() {
			o := jre.NewObject()
			inner := jre.NewObject()
			inner.Set("x", int64(1))
			o.Set("nested", inner)
			o.Set("list", []any{"a", "b"})
			v.Set(reflect.ValueOf(o))
			return
		}
		p := reflect.New(v.Type().Elem())
		v.Set(p)
		fillReflect(p.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanSet() {
				fillReflect(v.Field(i))
			}
		}
	case reflect.String:
		v.SetString("s-" + fmt.Sprint(v.Addr().Pointer()))
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 2, 2)
		for i := 0; i < s.Len(); i++ {
			fillReflect(s.Index(i))
		}
		v.Set(s)
	default:
		panic("unhandled kind in fillReflect: " + v.Kind().String())
	}
}

func mutateReflect(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if obj, ok := v.Interface().(*jre.Object); ok {
			obj.Set("mutated", true)
			return
		}
		mutateReflect(v.Elem())
	case reflect.Struct:
		if rd, ok := v.Addr().Interface().(*Variables); ok {
			val := "var2"
			rd.PutVariable("k", &val)
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanSet() {
				mutateReflect(v.Field(i))
			}
		}
	case reflect.String:
		v.SetString(v.String() + "-changed")
	case reflect.Int, reflect.Int64:
		v.SetInt(v.Int() + 99)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Slice:
		if v.Len() > 0 {
			v.Index(0).SetString("changed")
		}
	}
}

func sigValue(v reflect.Value) string {
	if v.CanAddr() {
		if vj, ok := v.Addr().Interface().(*Variables); ok {
			return "vars:" + vj.VariableJSON()
		}
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return "nil"
		}
		if obj, ok := v.Interface().(*jre.Object); ok {
			return "json:" + jre.JSON(obj)
		}
		return "ptr(" + sigValue(v.Elem()) + ")"
	case reflect.Struct:
		parts := make([]string, v.NumField())
		for i := 0; i < v.NumField(); i++ {
			parts[i] = sigValue(v.Field(i))
		}
		return strings.Join(parts, "|")
	case reflect.Slice:
		parts := make([]string, v.Len())
		for i := 0; i < v.Len(); i++ {
			parts[i] = sigValue(v.Index(i))
		}
		return "slice[" + strings.Join(parts, ",") + "]"
	default:
		return fmt.Sprint(v.Interface())
	}
}
