package model

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"legado-mygo/core/jre"
)

// ReplaceRule is one Android Legado replacement rule. Extra keeps JSON fields
// this program does not know, so backups can move between the two apps.
type ReplaceRule struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Group              string `json:"group"`
	Pattern            string `json:"pattern"`
	Replacement        string `json:"replacement"`
	Scope              string `json:"scope"`
	ScopeTitle         bool   `json:"scopeTitle"`
	ScopeContent       bool   `json:"scopeContent"`
	ExcludeScope       string `json:"excludeScope"`
	IsEnabled          bool   `json:"isEnabled"`
	IsRegex            bool   `json:"isRegex"`
	TimeoutMillisecond int64  `json:"timeoutMillisecond"`
	Order              int    `json:"order"`

	Extra *jre.Object `json:"-"`
}

var lastReplaceID atomic.Int64

// NextReplaceRuleID gives a positive ID that does not repeat in this run.
func NextReplaceRuleID() int64 {
	for {
		now := time.Now().UnixMilli()
		last := lastReplaceID.Load()
		if now <= last {
			now = last + 1
		}
		if lastReplaceID.CompareAndSwap(last, now) {
			return now
		}
	}
}

// NewReplaceRule makes an enabled regex rule with Android's defaults.
func NewReplaceRule() *ReplaceRule {
	r := defaultReplaceRule()
	r.ID = NextReplaceRuleID()
	return r
}

func defaultReplaceRule() *ReplaceRule {
	return &ReplaceRule{
		ScopeContent:       true,
		IsEnabled:          true,
		IsRegex:            true,
		TimeoutMillisecond: 3000,
	}
}

// Timeout is how long the whole replacement may take. Non-positive stored
// values mean Android's default of three seconds.
func (r *ReplaceRule) Timeout() time.Duration {
	ms := r.TimeoutMillisecond
	if ms <= 0 {
		ms = 3000
	}
	const maxTimeout = time.Duration(1<<63 - 1)
	if ms > int64(maxTimeout/time.Millisecond) {
		return maxTimeout
	}
	return time.Duration(ms) * time.Millisecond
}

// Validate explains why a rule cannot run, or returns nil.
func (r *ReplaceRule) Validate() error {
	if r == nil || r.Pattern == "" {
		return fmt.Errorf("替换内容不能为空")
	}
	if r.IsRegex {
		if _, err := jre.CompileRegex(r.Pattern); err != nil {
			return fmt.Errorf("正则表达式无效：%w", err)
		}
		if endsWithUnescapedPipe(r.Pattern) {
			return fmt.Errorf("正则表达式不能以未转义的 | 结尾")
		}
	}
	return nil
}

// Valid reports whether Validate succeeds.
func (r *ReplaceRule) Valid() bool { return r.Validate() == nil }

func endsWithUnescapedPipe(pattern string) bool {
	if !strings.HasSuffix(pattern, "|") {
		return false
	}
	slashes := 0
	for i := len(pattern) - 2; i >= 0 && pattern[i] == '\\'; i-- {
		slashes++
	}
	return slashes%2 == 0
}

// Object returns the Android JSON object, including unknown fields.
func (r *ReplaceRule) Object() *jre.Object { return encode(r, r.Extra) }

// JSON writes one rule as Android does.
func (r *ReplaceRule) JSON() string { return jre.JSON(r.Object()) }

// ReplaceRulesJSON writes a list of rules as a JSON array.
func ReplaceRulesJSON(rules []*ReplaceRule) string {
	items := make([]any, 0, len(rules))
	for _, r := range rules {
		if r != nil {
			items = append(items, r.Object())
		}
	}
	return jre.JSON(items)
}

// Same reports whether two rules have the same modeled fields and extras.
func (r *ReplaceRule) Same(other *ReplaceRule) bool {
	if r == nil || other == nil {
		return r == other
	}
	if r.ID != other.ID || r.Name != other.Name || r.Group != other.Group ||
		r.Pattern != other.Pattern || r.Replacement != other.Replacement ||
		r.Scope != other.Scope || r.ScopeTitle != other.ScopeTitle ||
		r.ScopeContent != other.ScopeContent || r.ExcludeScope != other.ExcludeScope ||
		r.IsEnabled != other.IsEnabled || r.IsRegex != other.IsRegex ||
		r.TimeoutMillisecond != other.TimeoutMillisecond || r.Order != other.Order {
		return false
	}
	var left, right string
	if r.Extra != nil {
		left = jre.JSON(r.Extra)
	}
	if other.Extra != nil {
		right = jre.JSON(other.Extra)
	}
	return left == right
}

// ParseReplaceRules reads a JSON object or array. Invalid entries are skipped
// and counted; malformed JSON is returned as an error.
func ParseReplaceRules(text string) (rules []*ReplaceRule, skipped int, err error) {
	text = strings.TrimPrefix(text, "\ufeff")
	v, err := jre.ParseJSON(text)
	if err != nil {
		return nil, 0, fmt.Errorf("替换规则不是有效的 JSON：%w", err)
	}
	items, ok := v.([]any)
	if !ok {
		if _, ok := v.(*jre.Object); !ok {
			return nil, 0, fmt.Errorf("替换规则必须是 JSON 对象或数组")
		}
		items = []any{v}
	}
	for _, item := range items {
		o, ok := item.(*jre.Object)
		if !ok {
			skipped++
			continue
		}
		r, err := replaceRuleFromObject(o)
		if err != nil || !r.Valid() {
			skipped++
			continue
		}
		if r.ID <= 0 {
			r.ID = NextReplaceRuleID()
		}
		rules = append(rules, r)
	}
	return rules, skipped, nil
}

// ParseReplaceRule reads one rule in either the current or old Android format.
func ParseReplaceRule(text string) (*ReplaceRule, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	o, err := parseObject(text)
	if err != nil {
		return nil, fmt.Errorf("替换规则不是有效的 JSON 对象：%w", err)
	}
	r, err := replaceRuleFromObject(o)
	if err != nil {
		return nil, err
	}
	if r.ID <= 0 {
		r.ID = NextReplaceRuleID()
	}
	return r, nil
}

var standardReplaceFields = map[string]bool{
	"id": true, "name": true, "group": true, "pattern": true,
	"replacement": true, "scope": true, "scopeTitle": true,
	"scopeContent": true, "excludeScope": true, "isEnabled": true,
	"isRegex": true, "timeoutMillisecond": true, "order": true,
}

var oldReplaceFields = map[string]bool{
	"regex": true, "replaceSummary": true, "useTo": true,
	"enable": true, "serialNumber": true,
}

func replaceRuleFromObject(o *jre.Object) (*ReplaceRule, error) {
	r := defaultReplaceRule()
	pattern, _ := o.Get("pattern")
	if replaceString(pattern) != "" {
		r.Extra = decode(o, r)
		if err := r.Validate(); err != nil {
			return nil, err
		}
		return r, nil
	}

	// Empty pattern means the old exported shape. Standard fields that happen
	// to sit beside the old names still win only when their old alias is absent.
	std := jre.NewObject()
	for _, k := range o.Keys() {
		if standardReplaceFields[k] {
			v, _ := o.Get(k)
			std.Set(k, v)
		}
	}
	r.Extra = decode(std, r)
	for _, k := range o.Keys() {
		if standardReplaceFields[k] || oldReplaceFields[k] {
			continue
		}
		v, _ := o.Get(k)
		if r.Extra == nil {
			r.Extra = jre.NewObject()
		}
		r.Extra.Set(k, v)
	}
	if v, ok := o.Get("id"); ok {
		if n, ok := number(v); ok {
			r.ID = n
		}
	}
	if v, ok := o.Get("regex"); ok {
		r.Pattern = replaceString(v)
	}
	if v, ok := o.Get("replaceSummary"); ok {
		r.Name = replaceString(v)
	}
	if v, ok := o.Get("replacement"); ok {
		r.Replacement = replaceString(v)
	}
	if v, ok := o.Get("isRegex"); ok {
		r.IsRegex = replaceBool(v, r.IsRegex)
	}
	if v, ok := o.Get("useTo"); ok {
		r.Scope = replaceString(v)
	}
	if v, ok := o.Get("enable"); ok {
		r.IsEnabled = replaceBool(v, r.IsEnabled)
	}
	if v, ok := o.Get("serialNumber"); ok {
		if n, ok := number(v); ok {
			r.Order = int(n)
		}
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return r, nil
}

func replaceString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if isContainer(v) {
		return jre.JSON(v)
	}
	return jre.ToString(v)
}

func replaceBool(v any, def bool) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		if b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(x))); err == nil {
			return b
		}
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	}
	return def
}
