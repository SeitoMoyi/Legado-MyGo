package model

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"legado-mygo/core/jre"
)

// Rule subscription types matching Android's spType indices.
const (
	RuleSubTypeBookSource  = 0
	RuleSubTypeRSS         = 1
	RuleSubTypeReplaceRule = 2
)

// RuleSub is one Android RuleSub entry (backed up as sourceSub.json).
// Extra keeps JSON fields this program does not know.
type RuleSub struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Type        int    `json:"type"`
	CustomOrder int    `json:"customOrder"`
	AutoUpdate  bool   `json:"autoUpdate"`
	Update      int64  `json:"update"`

	Extra *jre.Object `json:"-"`
}

var lastRuleSubID atomic.Int64

// NextRuleSubID gives a positive ID that does not repeat in this run.
func NextRuleSubID() int64 {
	for {
		now := time.Now().UnixMilli()
		last := lastRuleSubID.Load()
		if now <= last {
			now = last + 1
		}
		if lastRuleSubID.CompareAndSwap(last, now) {
			return now
		}
	}
}

// NewRuleSub makes a subscription with Android's defaults.
func NewRuleSub() *RuleSub {
	now := time.Now().UnixMilli()
	return &RuleSub{ID: NextRuleSubID(), Type: RuleSubTypeBookSource, Update: now}
}

// Object returns the Android JSON object, including unknown fields.
func (r *RuleSub) Object() *jre.Object { return encode(r, r.Extra) }

// JSON writes one subscription as Android does.
func (r *RuleSub) JSON() string { return jre.JSON(r.Object()) }

// RuleSubsJSON writes a list of subscriptions as a JSON array.
func RuleSubsJSON(list []*RuleSub) string {
	items := make([]any, 0, len(list))
	for _, r := range list {
		if r != nil {
			items = append(items, r.Object())
		}
	}
	return jre.JSON(items)
}

// Validate explains why a subscription cannot be saved from the form.
func (r *RuleSub) Validate() error {
	if r == nil || strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("规则订阅名称不能为空")
	}
	if strings.TrimSpace(r.URL) == "" {
		return fmt.Errorf("规则订阅地址不能为空")
	}
	return nil
}

// ParseRuleSubs reads an Android sourceSub.json array, keeping unknown fields
// and entries of every type (including RSS and out-of-range type codes).
func ParseRuleSubs(raw []byte) (rules []*RuleSub, skipped int, err error) {
	text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	v, err := jre.ParseJSON(text)
	if err != nil {
		return nil, 0, fmt.Errorf("规则订阅不是有效的 JSON：%w", err)
	}
	items, ok := v.([]any)
	if !ok {
		return nil, 0, fmt.Errorf("规则订阅必须是 JSON 数组")
	}
	for _, item := range items {
		o, ok := item.(*jre.Object)
		if !ok {
			skipped++
			continue
		}
		r := NewRuleSub()
		r.Extra = decode(o, r)
		rules = append(rules, r)
	}
	return rules, skipped, nil
}
