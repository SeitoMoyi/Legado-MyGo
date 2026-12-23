package model

import (
	"fmt"
	"strings"

	"legado-mygo/core/jre"
)

// CoverRule is Android's cover search rule, stored in backups as coverRule.json.
// Extra keeps JSON fields this program does not know.
type CoverRule struct {
	Enable         bool   `json:"enable"`
	SearchURL      string `json:"searchUrl"`
	CoverRule      string `json:"coverRule"`
	ConcurrentRate string `json:"concurrentRate,omitempty"`
	LoginURL       string `json:"loginUrl,omitempty"`
	LoginUI        string `json:"loginUi,omitempty"`
	Header         string `json:"header,omitempty"`
	JSLib          string `json:"jsLib,omitempty"`
	EnabledCookies *bool  `json:"enabledCookieJar,omitempty"`

	Extra *jre.Object `json:"-"`
}

// DefaultCoverRule is assets/defaultData/coverRule.json on Android.
func DefaultCoverRule() *CoverRule {
	off := false
	return &CoverRule{Enable: false, SearchURL: "", CoverRule: "", EnabledCookies: &off}
}

// ParseCoverRule reads coverRule.json text.
func ParseCoverRule(s string) (*CoverRule, error) {
	o, err := parseObject(s)
	if err != nil {
		return nil, fmt.Errorf("封面规则 JSON 有误：%w", err)
	}
	r := DefaultCoverRule()
	r.Extra = decode(o, r)
	return r, nil
}

// Object returns the Android JSON object, including unknown fields.
func (r *CoverRule) Object() *jre.Object { return encode(r, r.Extra) }

// JSON writes the rule as coverRule.json.
func (r *CoverRule) JSON() string { return jre.JSON(r.Object()) }

// Active reports whether the rule is enabled and has what it needs.
func (r *CoverRule) Active() bool {
	return r != nil && r.Enable && strings.TrimSpace(r.SearchURL) != "" && strings.TrimSpace(r.CoverRule) != ""
}

// Validate explains why the rule cannot be saved.
func (r *CoverRule) Validate() error {
	if strings.TrimSpace(r.SearchURL) == "" || strings.TrimSpace(r.CoverRule) == "" {
		return fmt.Errorf("搜索url和cover规则不能为空")
	}
	return nil
}
