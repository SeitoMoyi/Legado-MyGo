package source

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dop251/goja"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/rule"
	"legado-mygo/core/rule/jsoup"
	"legado-mygo/core/rule/xpath"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

type mode uint8

const (
	modeDefault mode = iota // jsoup shorthand or CSS
	modeXPath
	modeJSON
	modeJS
	modeRegex // regular expressions, or text that is put together
)

var (
	jsPattern    = jre.MustRegex(`(?i)<js>([\w\W]*?)</js>|@js:([\w\W]*)`)
	putPattern   = jre.MustRegex(`(?i)@put:(\{[^}]+?\})`)
	evalPattern  = jre.MustRegex(`(?i)@get:\{[^}]+?\}|\{\{[\w\W]*?\}\}`)
	groupPattern = jre.MustRegex(`\$\d{1,2}`)
)

// analyzer runs the rules of a source on one piece of content after another.
type analyzer struct {
	t    *task
	data model.RuleData
	// chapter is set while a chapter list or a chapter is read.
	chapter *model.Chapter
	next    any // address of the next chapter, a string or nil
	content any
	base    string
	// redirect is the address that relative links are resolved against.
	redirect  *jre.URL
	isJSON    bool
	isRegex   bool
	preUpdate bool

	html  *rule.HTML
	path  *rule.XPath
	json  *rule.JSON
	parts map[string][]*part
	regex map[string]*jre.Regex
}

func (t *task) analyzer(data model.RuleData) *analyzer {
	return &analyzer{t: t, data: data, parts: map[string][]*part{}, regex: map[string]*jre.Regex{}}
}

func (a *analyzer) setContent(v any) error {
	if v == nil {
		return errors.New("内容不可空")
	}
	a.content = v
	a.isJSON = false
	switch v.(type) {
	case *jsoup.Node, xpath.Item:
	case *goja.Object:
		if !isObject(v) {
			break
		}
		a.isJSON = text.IsJSON(toText(v))
	default:
		a.isJSON = text.IsJSON(toText(v))
	}
	a.html, a.path, a.json = nil, nil, nil
	return nil
}

// setRedirect sets the address links are resolved against; a bad one keeps the
// old.
func (a *analyzer) setRedirect(s string) {
	if _, ok := text.DataURI(s); ok {
		return
	}
	u, err := jre.ParseURL(nil, s)
	if err != nil {
		a.t.log("网址 %s 有误：%v", s, err)
		return
	}
	a.redirect = u
}

// toText is toString for anything a rule can yield.
func toText(v any) string { return script.JavaText(v) }

// isObject says whether v is a plain JavaScript object, whose fields rules name
// directly.
func isObject(v any) bool {
	o, ok := v.(*goja.Object)
	return ok && o.ClassName() == "Object"
}

// items lists the elements if v is a list.
func (a *analyzer) items(v any) ([]any, bool) {
	switch x := v.(type) {
	case [][]string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		return l, true
	case []xpath.Item:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		return l, true
	}
	return a.t.rt.List(v)
}

func (a *analyzer) same(v any) bool {
	switch x := v.(type) {
	case string:
		s, ok := a.content.(string)
		return ok && s == x
	case *jsoup.Node, *jre.Object, *goja.Object, xpath.Item:
		return a.content == v
	}
	return false
}

func (a *analyzer) asHTML(v any) *rule.HTML {
	if !a.same(v) {
		return rule.NewHTML(forRules(v))
	}
	if a.html == nil {
		a.html = rule.NewHTML(forRules(v))
	}
	return a.html
}

// forRules turns lists and script values into what package rule can read.
func forRules(v any) any {
	switch v.(type) {
	case string, *jsoup.Node, []*jsoup.Node, xpath.Item, []xpath.Item:
		return v
	}
	return toText(v)
}

func (a *analyzer) asXPath(v any) *rule.XPath {
	if !a.same(v) {
		return rule.NewXPath(forRules(v))
	}
	if a.path == nil {
		a.path = rule.NewXPath(forRules(v))
	}
	return a.path
}

func (a *analyzer) asJSON(v any) (*rule.JSON, error) {
	if a.json != nil && a.same(v) {
		return a.json, nil
	}
	doc := v
	switch x := v.(type) {
	case string, *jre.Object, []any:
	case *goja.Object:
		doc = a.t.rt.Plain(x)
	case script.List:
		doc = []any(x)
	case []string:
		l, _ := a.items(x)
		doc = l
	case *jsoup.Node, []*jsoup.Node, xpath.Item, []xpath.Item:
		doc = toText(v)
	}
	j, err := rule.NewJSON(doc)
	if err == nil && a.same(v) {
		a.json = j
	}
	return j, err
}

// evalJS runs a script of a rule on result.
func (a *analyzer) evalJS(code string, result any) (any, error) {
	vars := map[string]any{
		"java": a, "cookie": cookies{a.t}, "cache": cache{a.t}, "source": sourceOf(a.t), "book": a.book(), "result": result,
		"baseUrl": nilIfEmpty(a.base), "chapter": nil, "title": nil, "src": a.content, "nextChapterUrl": a.next, "rssArticle": nil,
	}
	if a.chapter != nil {
		vars["chapter"], vars["title"] = chapterBean{a.t, a.chapter}, a.chapter.Title
	}
	return a.t.eval(code, vars)
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// book is the book that rules work on, shown to scripts.
func (a *analyzer) book() any { return bookOf(a.t, a.data) }

// part is one step of a rule: rules and scripts run one after the other, each
// on the result of the one before.
type part struct {
	a    *analyzer
	mode mode
	rule string
	// regex and replacement come after "##".
	regex, replacement string
	firstOnly          bool
	put                model.Strings
	params             []param
}

type param struct {
	kind int // a group number, or one below
	text string
}

const (
	paramText = 0
	paramJS   = -1
	paramGet  = -2
)

func (a *analyzer) compile(s string, allInOne bool) (list []*part) {
	if s == "" {
		return nil
	}
	m, start := modeDefault, 0
	if allInOne && strings.HasPrefix(s, ":") {
		m, start, a.isRegex = modeRegex, 1, true
	} else if a.isRegex {
		m = modeRegex
	}
	add := func(from, to int) {
		if from < to {
			if x := jre.Trim(s[from:to]); x != "" {
				list = append(list, a.part(x, m))
			}
		}
	}
	_ = jsPattern.Each(s, func(x *jre.Match) bool {
		add(start, x.Start)
		list = append(list, a.part(jsOf(x), modeJS))
		start = x.End
		return true
	})
	add(start, len(s))
	return
}

func jsOf(m *jre.Match) string {
	if m.Groups[2].OK {
		return m.Group(2)
	}
	return m.Group(1)
}

func (a *analyzer) cached(s string) []*part {
	if l, ok := a.parts[s]; ok {
		return l
	}
	l := a.compile(s, false)
	a.parts[s] = l
	return l
}

func cutFold(s, p string) (string, bool) {
	if len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) {
		return s[len(p):], true
	}
	return s, false
}

func (a *analyzer) part(s string, m mode) *part {
	p := &part{a: a, mode: m, rule: s}
	if m != modeJS && m != modeRegex {
		if _, ok := cutFold(s, "@CSS:"); ok {
			p.mode = modeDefault
		} else if r, ok := strings.CutPrefix(s, "@@"); ok {
			p.mode, p.rule = modeDefault, r
		} else if r, ok := cutFold(s, "@XPath:"); ok {
			p.mode, p.rule = modeXPath, r
		} else if r, ok := cutFold(s, "@Json:"); ok {
			p.mode, p.rule = modeJSON, r
		} else if a.isJSON || strings.HasPrefix(s, "$.") || strings.HasPrefix(s, "$[") {
			p.mode = modeJSON
		} else if strings.HasPrefix(s, "/") {
			p.mode = modeXPath
		}
	}
	p.splitPut()
	start := 0
	first := true
	_ = evalPattern.Each(p.rule, func(x *jre.Match) bool {
		before := p.rule[start:x.Start]
		if first && p.mode != modeJS && p.mode != modeRegex && (x.Start == 0 || !strings.Contains(before, "##")) {
			p.mode = modeRegex
		}
		first = false
		if before != "" {
			p.splitGroups(before)
		}
		t := x.Group(0)
		if r, ok := cutFold(t, "@get:{"); ok {
			p.params = append(p.params, param{paramGet, strings.TrimSuffix(r, "}")})
		} else {
			p.params = append(p.params, param{paramJS, t[2 : len(t)-2]})
		}
		start = x.End
		return true
	})
	if rest := p.rule[start:]; rest != "" {
		p.splitGroups(rest)
	}
	return p
}

// splitPut takes @put:{…} out of the rule.
func (p *part) splitPut() {
	ms, err := putPattern.FindAll(p.rule)
	if err != nil {
		return
	}
	for _, m := range ms {
		p.rule = strings.ReplaceAll(p.rule, m.Group(0), "")
		l, err := model.StrictStringMap(m.Group(1))
		if err != nil {
			if l, err = model.StringMap(m.Group(1)); err != nil {
				continue
			}
			p.a.t.log("≡@put 规则 JSON 格式不规范，请改为规范格式")
		}
		p.put.PutAll(l)
	}
}

// splitGroups takes $1 and the like out of the text in front of "##".
func (p *part) splitGroups(s string) {
	head, _, _ := strings.Cut(s, "##")
	start := 0
	_ = groupPattern.Each(head, func(m *jre.Match) bool {
		if p.mode != modeJS {
			p.mode = modeRegex
		}
		if m.Start > start {
			p.params = append(p.params, param{paramText, s[start:m.Start]})
		}
		n, _ := strconv.Atoi(m.Group(0)[1:])
		p.params = append(p.params, param{n, m.Group(0)})
		start = m.End
		return true
	})
	if rest := s[start:]; rest != "" {
		p.params = append(p.params, param{paramText, rest})
	}
}

func isRule(s string) bool {
	return strings.HasPrefix(s, "@") || strings.HasPrefix(s, "$.") || strings.HasPrefix(s, "$[") || strings.HasPrefix(s, "//")
}

// evalText is the text that the result of {{…}} turns into.
func evalText(v any) string {
	if f, ok := v.(float64); ok && f == math.Trunc(f) && !math.IsInf(f, 0) {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return toText(v)
}

// prepare fills in what depends on the result so far and splits off "##".
func (p *part) prepare(result any) error {
	if len(p.params) > 0 {
		out := make([]string, len(p.params))
		// The original works from the end to the start, which scripts with
		// side effects can notice.
		for i := len(p.params) - 1; i >= 0; i-- {
			x := p.params[i]
			switch {
			case x.kind > paramText:
				out[i] = x.text
				if l, ok := p.a.items(result); ok {
					out[i] = ""
					if x.kind < len(l) && l[x.kind] != nil {
						out[i] = toText(l[x.kind])
					}
				}
			case x.kind == paramJS && isRule(x.text):
				key := "{{" + x.text
				l, ok := p.a.parts[key]
				if !ok {
					l = []*part{p.a.part(x.text, modeDefault)}
					p.a.parts[key] = l
				}
				s, err := p.a.run(l, p.a.content, false, true)
				if err != nil {
					return err
				}
				out[i] = s
			case x.kind == paramJS:
				v, err := p.a.evalJS(x.text, result)
				if err != nil {
					return err
				}
				if v != nil {
					out[i] = evalText(v)
				}
			case x.kind == paramGet:
				out[i] = p.a.get(x.text)
			default:
				out[i] = x.text
			}
		}
		p.rule = strings.Join(out, "")
		p.regex, p.replacement, p.firstOnly = "", "", false
	}
	l := strings.Split(p.rule, "##")
	p.rule = jre.TrimSpace(l[0])
	if len(l) > 1 {
		p.regex = l[1]
	}
	if len(l) > 2 {
		p.replacement = l[2]
	}
	if len(l) > 3 {
		p.firstOnly = true
	}
	return nil
}

// before saves the @put values.
func (p *part) before() error {
	for _, k := range p.put.Keys() {
		r, _ := p.put.Get(k)
		v, err := p.a.getString(r)
		if err != nil {
			return err
		}
		p.a.put(k, v)
	}
	return nil
}

func (p *part) replace(s string) string {
	if p.regex == "" {
		return s
	}
	re, ok := p.a.regex[p.regex]
	if !ok {
		re, _ = jre.CompileRegex(p.regex)
		p.a.regex[p.regex] = re
	}
	if p.firstOnly {
		if re != nil {
			if m, err := re.Find(s); err == nil {
				if m == nil {
					return ""
				}
				if out, err := re.ReplaceFirst(m.Group(0), p.replacement); err == nil {
					return out
				}
			}
		}
		return p.replacement
	}
	if re != nil {
		if out, err := re.ReplaceAll(s, p.replacement); err == nil {
			return out
		}
	}
	return strings.ReplaceAll(s, p.regex, p.replacement)
}

// getString runs a rule on the content.
func (a *analyzer) getString(s string) (string, error) {
	return a.run(a.cached(s), a.content, false, true)
}

// getURL runs a rule for an address. An empty result is the page itself.
func (a *analyzer) getURL(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	return a.run(a.cached(s), a.content, true, true)
}

func (a *analyzer) run(list []*part, content any, isURL, unescape bool) (string, error) {
	var result any
	if content != nil && len(list) > 0 {
		result = content
		if isObject(content) {
			p := list[0]
			if err := p.begin(result); err != nil {
				return "", err
			}
			if len(p.params) > 1 {
				result = p.rule
			} else {
				result = a.field(content, p.rule)
			}
			if result != nil {
				result = p.replace(toText(result))
			}
		} else {
			for _, p := range list {
				if err := p.begin(result); err != nil {
					return "", err
				}
				if result == nil {
					continue
				}
				if !jre.IsBlank(p.rule) || p.regex == "" {
					var err error
					if result, err = p.string(result, isURL); err != nil {
						return "", err
					}
				}
				if result != nil && p.regex != "" {
					result = p.replace(toText(result))
				}
			}
		}
	}
	s := ""
	if result != nil {
		s = toText(result)
	}
	if unescape && strings.Contains(s, "&") {
		s = jre.UnescapeHTML(s)
	}
	if isURL {
		if jre.IsBlank(s) {
			return a.base, nil
		}
		return text.ResolveURL(a.redirect, s), nil
	}
	return s, nil
}

func (p *part) begin(result any) error {
	if err := p.before(); err != nil {
		return err
	}
	return p.prepare(result)
}

// field reads a field of a JavaScript object.
func (a *analyzer) field(o any, name string) any {
	return a.t.rt.Export(o.(*goja.Object).Get(name))
}

// string runs the step on v; nil means it found nothing at all.
func (p *part) string(v any, isURL bool) (any, error) {
	switch p.mode {
	case modeJS:
		return p.a.evalJS(p.rule, v)
	case modeJSON:
		if p.rule == "" {
			return nil, nil
		}
		j, err := p.a.asJSON(v)
		if err != nil {
			return nil, err
		}
		return must(j.String(p.rule))
	case modeXPath:
		return must(p.a.asXPath(v).String(p.rule))
	case modeDefault:
		if isURL {
			return must(p.a.asHTML(v).First(p.rule))
		}
		s, ok, err := p.a.asHTML(v).String(p.rule)
		if err != nil || !ok {
			return nil, err
		}
		return s, nil
	}
	return p.rule, nil
}

// must makes sure that a failed call yields nil, not "".
func must[T any](v T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

// getStrings runs a rule for a list of texts. nil means there was no rule or
// no result.
func (a *analyzer) getStrings(s string, isURL bool) ([]string, error) {
	return a.runList(a.cached(s), a.content, isURL)
}

func (a *analyzer) runList(list []*part, content any, isURL bool) ([]string, error) {
	var result any
	replace := func(p *part) {
		if p.regex == "" || result == nil {
			return
		}
		if l, ok := a.items(result); ok {
			out := make([]string, len(l))
			for i, x := range l {
				out[i] = p.replace(toText(x))
			}
			result = out
			return
		}
		result = p.replace(toText(result))
	}
	if content != nil && len(list) > 0 {
		result = content
		if isObject(content) {
			p := list[0]
			if err := p.begin(result); err != nil {
				return nil, err
			}
			if len(p.params) > 1 {
				result = p.rule
			} else {
				result = a.field(content, p.rule)
			}
			replace(p)
		} else {
			for _, p := range list {
				if err := p.begin(result); err != nil {
					return nil, err
				}
				if result == nil {
					continue
				}
				if p.rule != "" {
					var err error
					if result, err = p.strings(result); err != nil {
						return nil, err
					}
				}
				if result == nil && p.regex != "" {
					result = "null"
				}
				replace(p)
			}
		}
	}
	if result == nil {
		return nil, nil
	}
	var out []string
	if s, ok := result.(string); ok {
		out = strings.Split(s, "\n")
	} else {
		l, ok := a.items(result)
		if !ok {
			if isURL {
				return []string{}, nil
			}
			return nil, nil
		}
		out = make([]string, len(l))
		for i, x := range l {
			out[i] = toText(x)
		}
	}
	if !isURL {
		return out, nil
	}
	urls := []string{}
	seen := map[string]bool{"": true}
	for _, s := range out {
		if u := text.ResolveURL(a.redirect, s); !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	return urls, nil
}

func (p *part) strings(v any) (any, error) {
	switch p.mode {
	case modeJS:
		return p.a.evalJS(p.rule, v)
	case modeJSON:
		j, err := p.a.asJSON(v)
		if err != nil {
			return nil, err
		}
		return must(j.Strings(p.rule))
	case modeXPath:
		return must(p.a.asXPath(v).Strings(p.rule))
	case modeDefault:
		return must(p.a.asHTML(v).Strings(p.rule))
	}
	return p.rule, nil
}

// getElement runs a rule whose result is content for other rules.
func (a *analyzer) getElement(s string) (any, error) {
	if s == "" || a.content == nil {
		return nil, nil
	}
	result := a.content
	for _, p := range a.compile(s, true) {
		if err := p.begin(result); err != nil {
			return nil, err
		}
		if result == nil {
			continue
		}
		var err error
		if p.mode == modeRegex {
			var l []string
			if l, err = rule.RegexGroups(toText(result), splitRules(p.rule)); l == nil {
				result = nil
			} else {
				result = l
			}
		} else {
			result, err = p.elements(result, true)
		}
		if err != nil {
			return nil, err
		}
		if p.regex != "" {
			result = p.replace(toText(result))
		}
	}
	return result, nil
}

// getElements runs the rule of a list.
func (a *analyzer) getElements(s string) ([]any, error) {
	if s == "" || a.content == nil {
		return nil, nil
	}
	result := a.content
	for _, p := range a.compile(s, true) {
		if err := p.before(); err != nil {
			return nil, err
		}
		if result == nil {
			continue
		}
		var err error
		if p.mode == modeRegex {
			result, err = must(rule.RegexAll(toText(result), splitRules(p.rule)))
		} else {
			result, err = p.elements(result, false)
		}
		if err != nil {
			return nil, err
		}
	}
	if result == nil {
		return nil, nil
	}
	l, ok := a.items(result)
	if !ok {
		return nil, fmt.Errorf("列表规则的结果不是列表，而是 %s", script.ClassName(result))
	}
	return l, nil
}

func splitRules(s string) (out []string) {
	for _, x := range strings.Split(s, "&&") {
		if x = jre.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return
}

func (p *part) elements(v any, single bool) (any, error) {
	switch p.mode {
	case modeJS:
		return p.a.evalJS(p.rule, v)
	case modeJSON:
		j, err := p.a.asJSON(v)
		if err != nil {
			return nil, err
		}
		if single {
			return j.Object(p.rule)
		}
		return must(j.List(p.rule))
	case modeXPath:
		return must(p.a.asXPath(v).Items(p.rule))
	}
	return must(p.a.asHTML(v).Elements(p.rule))
}

// put saves a value where the innermost owner keeps its variables.
func (a *analyzer) put(key, value string) {
	if key == "bookName" || key == "title" {
		a.t.log("≡变量 %s 在特定情况下会被覆盖，建议使用其他键名", key)
	}
	switch {
	case a.chapter != nil:
		a.chapter.PutVariable(key, &value)
	case a.data != nil:
		a.data.PutVariable(key, &value)
	default:
		sourceOf(a.t).put(key, value)
	}
}

func (a *analyzer) get(key string) string {
	switch key {
	case "bookName":
		switch b := a.data.(type) {
		case *model.Book:
			return b.Name
		case *model.SearchBook:
			return b.Name
		}
	case "title":
		if a.chapter != nil {
			return a.chapter.Title
		}
	}
	if a.chapter != nil {
		if v := a.chapter.Variable(key); v != "" {
			return v
		}
	}
	if a.data != nil {
		if v := a.data.Variable(key); v != "" {
			return v
		}
	}
	return sourceOf(a.t).get(key)
}
