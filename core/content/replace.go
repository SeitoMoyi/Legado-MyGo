// Package content processes cached chapter text and titles for display without
// changing the raw text stored for offline reading.
package content

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"legado-mygo/core/jre"
	"legado-mygo/core/model"
	"legado-mygo/core/script"
	"legado-mygo/core/text"
)

// Chinese conversion modes, matching Android's chineseConverterType values.
const (
	ChineseOff                     = 0
	ChineseTraditionalToSimplified = 1
	ChineseSimplifiedToTraditional = 2
)

// RuleSet holds the enabled, scoped rules for a book.
type RuleSet struct {
	Content []*model.ReplaceRule
	Title   []*model.ReplaceRule
}

// Options controls display processing and its callbacks. DisableRule should
// persist a rule that timed out. Notify is called from the processing goroutine.
type Options struct {
	UseReplaceRule   bool
	ChineseConverter int
	KeepSameTitle    bool
	DisableRule      func(*model.ReplaceRule) error
	Notify           func(string)
}

// Result is the text and title to show, plus the rules that changed them.
type Result struct {
	Title            string
	Text             string
	Ruby             []text.Ruby // readings to print above Text
	Applied          []*model.ReplaceRule
	SameTitleRemoved bool
	// Converted reports whether the Chinese conversion applies to this
	// chapter: it is on and the chapter is not Japanese.
	Converted bool
}

// Process prepares one chapter for display. Errors returned by this function
// are cancellation errors; failures of one rule are reported and skipped.
func Process(ctx context.Context, raw string, book *model.Book, chapter *model.Chapter, rules RuleSet, opts Options) (Result, error) {
	p := newProcessor(ctx, opts)
	raw, ruby := text.SplitRuby(raw)
	result := Result{Text: raw}
	if chapter != nil {
		result.Title = chapter.Title
	}
	if book != nil && result.Title != "" {
		result.Title = strings.NewReplacer("\r", "", "\n", "").Replace(result.Title)
	}

	// As on Android the shown title is converted first and then replaced, while
	// the title looked for at the start of the body is replaced but not converted.
	titleNoConvert := result.Title
	conv := convertNone
	if opts.ChineseConverter != ChineseOff {
		conv = conversionFor(strings.Split(raw, "\n"), book)
	}
	result.Converted = conv != convertNone
	result.Title = conv.convert(result.Title, opts.ChineseConverter)
	var titleApplied []*model.ReplaceRule
	if opts.UseReplaceRule && len(rules.Title) > 0 {
		shown := result.Title
		var err error
		result.Title, titleApplied, err = p.apply(ctx, shown, rules.Title, true)
		if err != nil {
			return Result{}, err
		}
		if shown == titleNoConvert {
			titleNoConvert = result.Title
		} else if titleNoConvert, _, err = p.apply(ctx, titleNoConvert, rules.Title, true); err != nil {
			return Result{}, err
		}
	}

	if raw != "null" {
		if book != nil && chapter != nil && !opts.KeepSameTitle {
			body, removed := removeRepeatedTitle(result.Text, book.Name, chapter.Title, false)
			if !removed && opts.UseReplaceRule && titleNoConvert != chapter.Title {
				body, removed = removeRepeatedTitle(body, book.Name, titleNoConvert, true)
			}
			result.Text = body
			result.SameTitleRemoved = removed
		}
		result.Text = text.MapOutsideImages(result.Text, func(seg string) string {
			return conv.convert(seg, opts.ChineseConverter)
		})
		if opts.UseReplaceRule && len(rules.Content) > 0 {
			result.Text = trimLines(result.Text)
			var contentApplied []*model.ReplaceRule
			var applyErr error
			result.Text = text.MapOutsideImages(result.Text, func(seg string) string {
				if applyErr != nil || strings.TrimSpace(seg) == "" {
					return seg
				}
				out, applied, err := p.apply(ctx, seg, rules.Content, false)
				if err != nil {
					applyErr = err
					return seg
				}
				contentApplied = append(contentApplied, applied...)
				return out
			})
			if applyErr != nil {
				return Result{}, applyErr
			}
			titleApplied = append(titleApplied, contentApplied...)
		}
	}
	result.Ruby = moveRuby(raw, result.Text, ruby, func(s string) string { return convertChinese(s, opts.ChineseConverter) })
	result.Applied = uniqueRules(titleApplied)
	return result, nil
}

// ProcessTitle converts the title first, then applies the title rules.
func ProcessTitle(ctx context.Context, title string, rules []*model.ReplaceRule, opts Options) (string, []*model.ReplaceRule, error) {
	p := newProcessor(ctx, opts)
	title = strings.NewReplacer("\r", "", "\n", "").Replace(title)
	title = titleConversionFor([]string{title}, nil).convert(title, opts.ChineseConverter)
	var applied []*model.ReplaceRule
	if opts.UseReplaceRule && len(rules) > 0 {
		var err error
		title, applied, err = p.apply(ctx, title, rules, true)
		if err != nil {
			return "", nil, err
		}
	}
	return title, applied, nil
}

// ProcessTitles processes a chapter list with one shared error report, so a
// broken or timed-out rule is reported and disabled once for the whole list.
func ProcessTitles(ctx context.Context, book *model.Book, titles []string, rules []*model.ReplaceRule, opts Options) ([]string, error) {
	p := newProcessor(ctx, opts)
	conv := titleConversionFor(titles, book)
	out := make([]string, len(titles))
	for i, title := range titles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		title = conv.convert(strings.NewReplacer("\r", "", "\n", "").Replace(title), opts.ChineseConverter)
		if opts.UseReplaceRule && len(rules) > 0 {
			var err error
			title, _, err = p.apply(ctx, title, rules, true)
			if err != nil {
				return nil, err
			}
		}
		out[i] = title
	}
	return out, nil
}

type processor struct {
	ctx         context.Context
	opts        Options
	reported    map[*model.ReplaceRule]bool
	reportedIDs map[int64]bool
	stopped     map[*model.ReplaceRule]bool
	stoppedIDs  map[int64]bool
}

func newProcessor(ctx context.Context, opts Options) *processor {
	return &processor{
		ctx: ctx, opts: opts,
		reported: map[*model.ReplaceRule]bool{}, reportedIDs: map[int64]bool{},
		stopped: map[*model.ReplaceRule]bool{}, stoppedIDs: map[int64]bool{},
	}
}

func (p *processor) apply(ctx context.Context, text string, rules []*model.ReplaceRule, ignoreBlank bool) (string, []*model.ReplaceRule, error) {
	var applied []*model.ReplaceRule
	for _, rule := range rules {
		if rule == nil || !rule.IsEnabled || rule.Pattern == "" || p.isStopped(rule) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		next, err := replaceWithRule(ctx, text, rule)
		if err != nil {
			if ctx.Err() != nil {
				return "", nil, ctx.Err()
			}
			if jre.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
				rule.IsEnabled = false
				p.stop(rule)
				stopErr := error(nil)
				if p.opts.DisableRule != nil {
					stopErr = p.opts.DisableRule(rule)
				}
				if stopErr != nil {
					p.notify(fmt.Sprintf("替换规则「%s」超时，停用失败：%v", replaceRuleLabel(rule), stopErr))
				} else {
					p.notify(fmt.Sprintf("替换规则「%s」超时，已停用", replaceRuleLabel(rule)))
				}
			} else {
				p.report(rule, fmt.Sprintf("替换规则「%s」出错，已跳过：%v", replaceRuleLabel(rule), err))
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		if next == text {
			continue
		}
		if ignoreBlank && strings.TrimSpace(next) == "" {
			continue
		}
		applied = append(applied, rule)
		text = next
	}
	return text, applied, nil
}

func (p *processor) notify(message string) {
	if p.opts.Notify != nil {
		p.opts.Notify(message)
	}
}

func (p *processor) report(rule *model.ReplaceRule, message string) {
	if rule.ID > 0 && p.reportedIDs[rule.ID] || rule.ID <= 0 && p.reported[rule] {
		return
	}
	if rule.ID > 0 {
		p.reportedIDs[rule.ID] = true
	} else {
		p.reported[rule] = true
	}
	p.notify(message)
}

func (p *processor) isStopped(rule *model.ReplaceRule) bool {
	if rule.ID > 0 {
		return p.stoppedIDs[rule.ID]
	}
	return p.stopped[rule]
}

func (p *processor) stop(rule *model.ReplaceRule) {
	if rule.ID > 0 {
		p.stoppedIDs[rule.ID] = true
	} else {
		p.stopped[rule] = true
	}
}

func replaceWithRule(ctx context.Context, input string, rule *model.ReplaceRule) (string, error) {
	if !rule.IsRegex {
		start := time.Now()
		out := strings.ReplaceAll(input, rule.Pattern, rule.Replacement)
		if time.Since(start) > rule.Timeout() {
			return "", jre.ErrTimeout
		}
		return out, nil
	}
	timeout := rule.Timeout()
	re, err := jre.CompileRegexTimeout(rule.Pattern, timeout)
	if err != nil {
		return "", err
	}
	deadline := time.Now().Add(timeout)
	if strings.HasPrefix(rule.Replacement, "@js:") {
		code := strings.TrimPrefix(rule.Replacement, "@js:")
		ruleCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		rt := script.New(ruleCtx)
		rt.SetBudget(timeout)
		return re.ReplaceFuncContext(ctx, input, deadline, func(m *jre.Match) (string, error) {
			v, err := rt.Eval(code, map[string]any{"result": m.Group(0)})
			if err != nil {
				if ruleCtx.Err() != nil {
					return "", ruleCtx.Err()
				}
				return "", err
			}
			return script.Text(v), nil
		})
	}
	return re.ReplaceAllContext(ctx, input, rule.Replacement, deadline)
}

func replaceRuleLabel(rule *model.ReplaceRule) string {
	if name := strings.TrimSpace(rule.Name); name != "" {
		return name
	}
	if rule.Pattern != "" {
		return rule.Pattern
	}
	return fmt.Sprintf("%d", rule.ID)
}

func uniqueRules(rules []*model.ReplaceRule) []*model.ReplaceRule {
	seen := make(map[*model.ReplaceRule]bool, len(rules))
	seenIDs := make(map[int64]bool, len(rules))
	out := make([]*model.ReplaceRule, 0, len(rules))
	for _, rule := range rules {
		if rule.ID > 0 {
			if seenIDs[rule.ID] {
				continue
			}
			seenIDs[rule.ID] = true
		} else if seen[rule] {
			continue
		} else {
			seen[rule] = true
		}
		out = append(out, rule)
	}
	return out
}

func convertChinese(s string, mode int) string {
	switch mode {
	case ChineseTraditionalToSimplified:
		return text.ToSimplified(s)
	case ChineseSimplifiedToTraditional:
		return text.ToTraditional(s)
	default:
		return s
	}
}

func isImageMarkerLine(line string) bool {
	t := strings.TrimSpace(line)
	if len(t) < 4 || t[len(t)-1] != '>' {
		return false
	}
	if !strings.EqualFold(t[:4], "<img") {
		return false
	}
	return len(t) == 4 || t[4] == ' ' || t[4] == '\t' || t[4] == '/' || t[4] == '>'
}

func trimLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, "\n")
}

func removeRepeatedTitle(content, bookName, title string, literal bool) (string, bool) {
	if content == "" || strings.TrimSpace(title) == "" {
		return content, false
	}
	prefix := `^(\s|\p{P})*`
	if bookName != "" {
		prefix = `^(\s|\p{P}|` + regexp.QuoteMeta(bookName) + `)*`
	}
	titleExpr := titlePattern(title)
	if literal {
		titleExpr = regexp.QuoteMeta(title)
	}
	re, err := jre.CompileRegex(prefix + titleExpr + `\s*`)
	if err != nil {
		return content, false
	}
	m, err := re.Find(content)
	if err != nil || m == nil || m.End == 0 {
		return content, false
	}
	return content[m.End:], true
}

func titlePattern(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteString(`\s*`)
				space = true
			}
			continue
		}
		space = false
		b.WriteString(regexp.QuoteMeta(string(r)))
	}
	return b.String()
}
