package source

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
)

// ExploreKindStyle is the part of Android's FlexChildStyle used by explore
// controls. The percentages are fractions: 0.25 is a quarter of the row.
type ExploreKindStyle struct {
	LayoutFlexGrow         float32 `json:"layout_flexGrow,omitempty"`
	LayoutFlexShrink       float32 `json:"layout_flexShrink,omitempty"`
	LayoutAlignSelf        string  `json:"layout_alignSelf,omitempty"`
	LayoutFlexBasisPercent float32 `json:"layout_flexBasisPercent,omitempty"`
	LayoutWrapBefore       bool    `json:"layout_wrapBefore,omitempty"`
}

// ExploreKind is one entry of an explore page. URL is empty for a heading.
type ExploreKind struct {
	Title string            `json:"title"`
	URL   string            `json:"url,omitempty"`
	Style *ExploreKindStyle `json:"style,omitempty"`
}

// ExploreKinds lists the explore addresses. A script that makes them runs once
// until refresh is set. The engine keeps a per-session copy.
func (e *Engine) ExploreKinds(ctx context.Context, src *model.BookSource, refresh bool) ([]ExploreKind, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if src == nil {
		return nil, errors.New("书源为空")
	}
	if err := e.usable(src); err != nil {
		return nil, err
	}
	rule := src.ExploreURL
	if jre.IsBlank(rule) {
		return nil, nil
	}

	key := src.URL + "\x00" + rule
	e.kindsMu.Lock()
	if refresh {
		delete(e.kinds, key)
	}
	cached, ok := e.kinds[key]
	e.kindsMu.Unlock()
	if ok && !refresh {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return cloneExploreKinds(cached), nil
	}

	if code, ok := scriptIn(rule); ok {
		v, err := sourceOf(e.task(ctx, src)).evalJS(code, nil)
		if err != nil {
			return nil, fmt.Errorf("发现规则脚本出错：%w", err)
		}
		if v == nil {
			return nil, errors.New("发现规则脚本没有返回内容")
		}
		rule = jre.TrimSpace(toText(v))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list, err := parseExploreKinds(ctx, rule)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	e.kindsMu.Lock()
	e.kinds[key] = cloneExploreKinds(list)
	e.kindsMu.Unlock()
	return list, nil
}

func cloneExploreKinds(list []ExploreKind) []ExploreKind {
	if list == nil {
		return nil
	}
	return append([]ExploreKind(nil), list...)
}

var kindSplit = jre.MustRegex(`(&&|\n)+`)

func parseExploreKinds(ctx context.Context, s string) (out []ExploreKind, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{") {
		v, err := jre.ParseJSON(s)
		if err != nil {
			return nil, fmt.Errorf("发现规则不是正确的 JSON：%w", err)
		}
		items, ok := v.([]any)
		if !ok {
			return nil, errors.New("发现规则应是 JSON 数组")
		}
		out = make([]ExploreKind, 0, len(items))
		for i, x := range items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			o, ok := x.(*jre.Object)
			if !ok {
				return nil, fmt.Errorf("发现规则第 %d 项不是对象", i+1)
			}
			kind := ExploreKind{Title: exploreKindField(o, "title"), URL: exploreKindField(o, "url")}
			if raw, ok := o.Get("style"); ok && raw != nil {
				so, ok := raw.(*jre.Object)
				if !ok {
					return nil, fmt.Errorf("发现规则第 %d 项 style 不是对象", i+1)
				}
				kind.Style, err = parseExploreKindStyle(so)
				if err != nil {
					return nil, fmt.Errorf("发现规则第 %d 项样式有误：%w", i+1, err)
				}
			}
			out = append(out, kind)
		}
		return out, nil
	}

	for _, raw := range kindSplit.Split(s) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		title, url, _ := strings.Cut(line, "::")
		out = append(out, ExploreKind{Title: strings.TrimSpace(title), URL: strings.TrimSpace(url)})
	}
	return out, nil
}

func exploreKindField(o *jre.Object, key string) string {
	v, ok := o.Get(key)
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(toText(v))
}

func parseExploreKindStyle(o *jre.Object) (*ExploreKindStyle, error) {
	style := &ExploreKindStyle{LayoutFlexShrink: 1, LayoutAlignSelf: "auto", LayoutFlexBasisPercent: -1}
	for _, field := range []struct {
		name string
		set  func(any) error
	}{
		{"layout_flexGrow", func(v any) error { return setExploreFloat(&style.LayoutFlexGrow, v) }},
		{"layout_flexShrink", func(v any) error { return setExploreFloat(&style.LayoutFlexShrink, v) }},
		{"layout_flexBasisPercent", func(v any) error { return setExploreFloat(&style.LayoutFlexBasisPercent, v) }},
		{"layout_alignSelf", func(v any) error { style.LayoutAlignSelf = strings.TrimSpace(toText(v)); return nil }},
		{"layout_wrapBefore", func(v any) error {
			b, ok := v.(bool)
			if !ok {
				return errors.New("layout_wrapBefore 应为布尔值")
			}
			style.LayoutWrapBefore = b
			return nil
		}},
	} {
		if v, ok := o.Get(field.name); ok && v != nil {
			if err := field.set(v); err != nil {
				return nil, fmt.Errorf("%s：%w", field.name, err)
			}
		}
	}
	return style, nil
}

func setExploreFloat(dst *float32, v any) error {
	var s string
	switch x := v.(type) {
	case float64:
		*dst = float32(x)
		return nil
	case int64:
		*dst = float32(x)
		return nil
	case jre.BigNumber:
		s = string(x)
	case string:
		s = strings.TrimSpace(x)
	default:
		return errors.New("应为数字")
	}
	f, err := strconv.ParseFloat(s, 32)
	if err != nil {
		return err
	}
	*dst = float32(f)
	return nil
}
