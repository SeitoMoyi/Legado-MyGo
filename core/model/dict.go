package model

import (
	"fmt"
	"strings"

	"legado-mygo/core/jre"
)

// DictRule is one Android Legado dictionary rule. Extra keeps JSON fields
// this program does not know.
type DictRule struct {
	Name       string `json:"name"`
	URLRule    string `json:"urlRule"`
	ShowRule   string `json:"showRule"`
	Enabled    bool   `json:"enabled"`
	SortNumber int    `json:"sortNumber"`

	Extra *jre.Object `json:"-"`
}

// Object returns the Android JSON object, including unknown fields.
func (r *DictRule) Object() *jre.Object { return encode(r, r.Extra) }

// JSON writes one rule as Android does.
func (r *DictRule) JSON() string { return jre.JSON(r.Object()) }

// DictRulesJSON writes a list of rules as a JSON array.
func DictRulesJSON(rules []*DictRule) string {
	items := make([]any, 0, len(rules))
	for _, r := range rules {
		if r != nil {
			items = append(items, r.Object())
		}
	}
	return jre.JSON(items)
}

// Validate explains why a rule cannot be used, or returns nil.
func (r *DictRule) Validate() error {
	if r == nil || strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("字典名称不能为空")
	}
	if strings.TrimSpace(r.URLRule) == "" {
		return fmt.Errorf("字典网址规则不能为空")
	}
	return nil
}

// Valid reports whether Validate succeeds.
func (r *DictRule) Valid() bool { return r.Validate() == nil }

// ParseDictRules reads a JSON object or array. Invalid entries are skipped
// and counted; malformed JSON is returned as an error.
func ParseDictRules(text string) (rules []*DictRule, skipped int, err error) {
	text = strings.TrimPrefix(text, "\ufeff")
	v, err := jre.ParseJSON(text)
	if err != nil {
		return nil, 0, fmt.Errorf("字典规则不是有效的 JSON：%w", err)
	}
	items, ok := v.([]any)
	if !ok {
		if _, ok := v.(*jre.Object); !ok {
			return nil, 0, fmt.Errorf("字典规则必须是 JSON 对象或数组")
		}
		items = []any{v}
	}
	for _, item := range items {
		o, ok := item.(*jre.Object)
		if !ok {
			skipped++
			continue
		}
		r := &DictRule{Enabled: true}
		r.Extra = decode(o, r)
		r.Name = strings.TrimSpace(r.Name)
		if err := r.Validate(); err != nil {
			skipped++
			continue
		}
		rules = append(rules, r)
	}
	return rules, skipped, nil
}

// DefaultDictRulesJSON is Android's assets/defaultData/dictRules.json.
const DefaultDictRulesJSON = `[
  {
    "name": "百度汉语",
    "urlRule": "https://dict.baidu.com/s?wd={{key}}",
    "showRule": "@js:var jsoup = org.jsoup.Jsoup.parse(result)\njsoup.select(\"script,#search-bar,#right-panel,#copyright\").remove()\njsoup.select(\"#poem-list-items\").html()",
    "enabled": true,
    "sortNumber": 2
  },
  {
    "name": "海词英文",
    "urlRule": "https://apii.dict.cn/mini.php?q={{key}}",
    "showRule": "tag.body@all",
    "enabled": true,
    "sortNumber": 1
  },
  {
    "name": "海词中文",
    "urlRule": "https://hanyu.dict.cn/{{key}}",
    "showRule": "@js:var jsoup = org.jsoup.Jsoup.parse(result)\njsoup.select(\"script,#header,#footer,#page-share,.mslide,.title,#dictHcBtn,#dictHcBtnTop,#dictHc,#dictHcSettingArea,#dictHcClosetip\").remove()\njsoup.select(\"#cy\").html()",
    "enabled": true,
    "sortNumber": 0
  }
]`

// DefaultDictRules returns copies of the default rules.
func DefaultDictRules() []*DictRule {
	rules, _, _ := ParseDictRules(DefaultDictRulesJSON)
	return rules
}
