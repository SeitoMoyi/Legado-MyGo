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
			if raw, _ := o.Get("style"); raw != nil {
				if so, ok := raw.(*jre.Object); ok {
					kind.Style = parseExploreKindStyle(so)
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

// parseExploreKindStyle reads how an entry is laid out. A value it cannot read
// keeps its default: the entries matter more than their looks.
func parseExploreKindStyle(o *jre.Object) *ExploreKindStyle {
	number := func(name string, or float32) float32 {
		v, ok := o.Get(name)
		if !ok || v == nil {
			return or
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(toText(v)), 32)
		if err != nil {
			return or
		}
		return float32(f)
	}
	style := &ExploreKindStyle{
		LayoutFlexGrow:         number("layout_flexGrow", 0),
		LayoutFlexShrink:       number("layout_flexShrink", 1),
		LayoutAlignSelf:        exploreKindField(o, "layout_alignSelf"),
		LayoutFlexBasisPercent: number("layout_flexBasisPercent", -1),
		LayoutWrapBefore:       strings.EqualFold(exploreKindField(o, "layout_wrapBefore"), "true"),
	}
	if style.LayoutAlignSelf == "" {
		style.LayoutAlignSelf = "auto"
	}
	return style
}
