package model

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"legado-mygo/core/jre"
)

// TxtTocRule is one Android Legado TXT chapter-heading rule. Extra keeps JSON
// fields this program does not know so backups can move between the two apps.
type TxtTocRule struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Rule         string `json:"rule"`
	Example      string `json:"example"`
	SerialNumber int    `json:"serialNumber"`
	Enable       bool   `json:"enable"`

	Extra *jre.Object `json:"-"`
}

var lastTxtTocRuleID atomic.Int64

// NextTxtTocRuleID gives a positive ID that does not repeat in this run.
func NextTxtTocRuleID() int64 {
	for {
		now := time.Now().UnixMilli()
		last := lastTxtTocRuleID.Load()
		if now <= last {
			now = last + 1
		}
		if lastTxtTocRuleID.CompareAndSwap(last, now) {
			return now
		}
	}
}

// NewTxtTocRule makes a rule with Android's defaults.
func NewTxtTocRule() *TxtTocRule {
	return &TxtTocRule{
		ID:           NextTxtTocRuleID(),
		SerialNumber: -1,
		Enable:       true,
	}
}

func defaultTxtTocRule() *TxtTocRule {
	return &TxtTocRule{SerialNumber: -1, Enable: true}
}

// TextPattern is the pattern Android compiles with Pattern.MULTILINE.
func (r *TxtTocRule) TextPattern() string {
	if r == nil {
		return ""
	}
	return "(?m)" + r.Rule
}

// Object returns the Android JSON object, including unknown fields.
func (r *TxtTocRule) Object() *jre.Object { return encode(r, r.Extra) }

// JSON writes one rule as Android does.
func (r *TxtTocRule) JSON() string { return jre.JSON(r.Object()) }

// TxtTocRulesJSON writes a list of rules as a JSON array.
func TxtTocRulesJSON(rules []*TxtTocRule) string {
	items := make([]any, 0, len(rules))
	for _, r := range rules {
		if r != nil {
			items = append(items, r.Object())
		}
	}
	return jre.JSON(items)
}

// Validate explains why a rule cannot be used, or returns nil.
func (r *TxtTocRule) Validate() error {
	if r == nil || strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("规则名称不能为空")
	}
	if _, err := jre.CompileRegex(r.TextPattern()); err != nil {
		return fmt.Errorf("正则表达式无效：%w", err)
	}
	return nil
}

// Valid reports whether Validate succeeds.
func (r *TxtTocRule) Valid() bool { return r.Validate() == nil }

// ParseTxtTocRules reads a JSON object or array. BOM and invalid entries are
// tolerated: invalid entries are skipped and counted, malformed JSON is an error.
func ParseTxtTocRules(raw []byte) (rules []*TxtTocRule, skipped int, err error) {
	text := strings.TrimPrefix(string(raw), "\ufeff")
	v, err := jre.ParseJSON(text)
	if err != nil {
		return nil, 0, fmt.Errorf("TXT目录规则不是有效的 JSON：%w", err)
	}
	items, ok := v.([]any)
	if !ok {
		if _, ok := v.(*jre.Object); !ok {
			return nil, 0, fmt.Errorf("TXT目录规则必须是 JSON 对象或数组")
		}
		items = []any{v}
	}
	for _, item := range items {
		o, ok := item.(*jre.Object)
		if !ok {
			skipped++
			continue
		}
		r := defaultTxtTocRule()
		r.Extra = decode(o, r)
		r.Name = strings.TrimSpace(r.Name)
		if err := r.Validate(); err != nil {
			skipped++
			continue
		}
		if r.ID == 0 {
			r.ID = NextTxtTocRuleID()
		}
		rules = append(rules, r)
	}
	return rules, skipped, nil
}
