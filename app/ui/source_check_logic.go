package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"legado-mygo/core/host"
	"legado-mygo/core/model"
	"legado-mygo/core/script"
	"legado-mygo/core/source"
	"legado-mygo/locales"
)

const sourceCheckPrefsKey = "check_source_prefs_v1"

type sourceCheckConfig struct {
	Keyword   string `json:"keyword"`
	TimeoutMS int64  `json:"timeoutMs"`
	Search    bool   `json:"search"`
	Discovery bool   `json:"discovery"`
	Info      bool   `json:"info"`
	Category  bool   `json:"category"`
	Content   bool   `json:"content"`
}

func defaultSourceCheckConfig() sourceCheckConfig {
	return sourceCheckConfig{
		Keyword: "我的", TimeoutMS: 180000,
		Search: true, Discovery: true, Info: true, Category: true, Content: true,
	}
}

func (c sourceCheckConfig) normalized() sourceCheckConfig {
	def := defaultSourceCheckConfig()
	if strings.TrimSpace(c.Keyword) == "" {
		c.Keyword = def.Keyword
	}
	if c.TimeoutMS <= 0 {
		c.TimeoutMS = def.TimeoutMS
	}
	if !c.Search && !c.Discovery {
		c.Search = true
	}
	if !c.Info {
		c.Category, c.Content = false, false
	}
	if !c.Category {
		c.Content = false
	}
	return c
}

func (c sourceCheckConfig) summary() string {
	c = c.normalized()
	var parts []string
	if c.Search {
		parts = append(parts, locales.TabSearch())
	}
	if c.Discovery {
		parts = append(parts, locales.TabExplore())
	}
	if c.Info {
		parts = append(parts, locales.SourceEditTabInfo())
	}
	if c.Category {
		parts = append(parts, locales.SourceEditTabToc())
	}
	if c.Content {
		parts = append(parts, locales.SourceEditTabContent())
	}
	return locales.SourceCheckConfigSummary(int(c.TimeoutMS/1000), strings.Join(parts, " "))
}

type invalidGroupsSummaryError struct{ msg string }

func (e *invalidGroupsSummaryError) Error() string { return e.msg }

type sourceCheckOutcome struct {
	url       string
	group     string
	comment   string
	respondMS int64
	invalid   bool
	cancelled bool
}

func sourceCheckKeyword(src *model.BookSource, fallback string) string {
	if src.Search != nil && strings.TrimSpace(src.Search.CheckKeyword) != "" {
		return src.Search.CheckKeyword
	}
	return fallback
}

// checkSourceOnce runs one source's check with Android's group and comment
// semantics. User cancellation returns cancelled=true and nothing to store.
func checkSourceOnce(ctx context.Context, eng *source.Engine, src *model.BookSource, cfg sourceCheckConfig) sourceCheckOutcome {
	cfg = cfg.normalized()
	work := src.Clone()
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	start := time.Now()

	sctx, cancel := context.WithTimeout(host.WithSilent(ctx), timeout)
	err := doSourceCheck(sctx, eng, work, cfg)
	cancel()

	if ctx.Err() != nil {
		return sourceCheckOutcome{url: src.URL, cancelled: true}
	}

	elapsed := time.Since(start).Milliseconds()
	out := sourceCheckOutcome{url: src.URL}
	if err == nil {
		out.respondMS = elapsed
	} else {
		msg := err.Error()
		var jsErr *script.Error
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			work.AddSourceGroups("校验超时")
			msg = locales.SourceCheckTimeoutGroup() + "：" + err.Error()
		case errors.As(err, &jsErr):
			work.AddSourceGroups("js失效")
		default:
			var summary *invalidGroupsSummaryError
			if errors.As(err, &summary) {
				// Android throws NoStackTraceException(finalCheckMessage) here:
				// recorded in the error comment without adding 网站失效.
			} else {
				work.AddSourceGroups("网站失效")
			}
		}
		work.AddErrorComment(msg)
		out.respondMS = cfg.TimeoutMS + elapsed
	}
	out.group, out.comment = work.Group, work.Comment
	out.invalid = work.HasInvalidGroup()
	return out
}

func doSourceCheck(ctx context.Context, eng *source.Engine, work *model.BookSource, cfg sourceCheckConfig) error {
	work.RemoveInvalidGroups()
	work.RemoveErrorComment()

	if cfg.Search {
		if strings.TrimSpace(work.SearchURL) != "" {
			work.RemoveSourceGroups("搜索链接规则为空")
			books, err := eng.Search(ctx, work, sourceCheckKeyword(work, cfg.Keyword), 1)
			if err != nil {
				return err
			}
			if len(books) == 0 {
				work.AddSourceGroups("搜索失效")
			} else {
				work.RemoveSourceGroups("搜索失效")
				if err := checkBookForSource(ctx, eng, work, books[0].Book(), cfg, true); err != nil {
					return err
				}
			}
		} else {
			work.AddSourceGroups("搜索链接规则为空")
		}
	}

	if cfg.Discovery && strings.TrimSpace(work.ExploreURL) != "" {
		kinds, err := eng.ExploreKinds(ctx, work, false)
		if err != nil {
			return err
		}
		findURL := ""
		for _, k := range kinds {
			if strings.TrimSpace(k.URL) != "" {
				findURL = k.URL
				break
			}
		}
		if strings.TrimSpace(findURL) == "" {
			work.AddSourceGroups("发现规则为空")
		} else {
			work.RemoveSourceGroups("发现规则为空")
			books, err := eng.Explore(ctx, work, findURL, 1)
			if err != nil {
				return err
			}
			if len(books) == 0 {
				work.AddSourceGroups("发现失效")
			} else {
				work.RemoveSourceGroups("发现失效")
				if err := checkBookForSource(ctx, eng, work, books[0].Book(), cfg, false); err != nil {
					return err
				}
			}
		}
	}

	if inv := work.InvalidGroupNames(); inv != "" {
		return &invalidGroupsSummaryError{msg: inv}
	}
	return nil
}

// checkBookForSource mirrors CheckSourceService.checkBook, where a disabled
// stage returns non-locally and leaves directory/text failure groups as they are.
func checkBookForSource(ctx context.Context, eng *source.Engine, src *model.BookSource, b *model.Book, cfg sourceCheckConfig, isSearch bool) error {
	if !cfg.Info {
		return nil
	}
	prefix := "搜索"
	if !isSearch {
		prefix = "发现"
	}
	if strings.TrimSpace(b.TocURL) == "" {
		if err := eng.Info(ctx, src, b, false); err != nil {
			return err
		}
	}
	if !cfg.Category || src.Type == model.SourceFile {
		return nil
	}
	chapters, err := eng.Toc(ctx, src, b, false)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		if errors.Is(err, source.ErrNoChapters) {
			src.AddSourceGroups(prefix + "目录失效")
			return nil
		}
		return err
	}
	picked := make([]*model.Chapter, 0, 2)
	for _, ch := range chapters {
		if ch.IsVolume && strings.HasPrefix(ch.URL, ch.Title) {
			continue
		}
		picked = append(picked, ch)
		if len(picked) == 2 {
			break
		}
	}
	if len(picked) == 0 {
		return errors.New("目录列表为空")
	}
	nextURL := picked[0].URL
	if len(picked) >= 2 {
		nextURL = picked[1].URL
	}
	if !cfg.Content {
		return nil
	}
	if _, err := eng.Content(ctx, src, b, picked[0], nextURL); err != nil {
		if ctx.Err() != nil {
			return err
		}
		if errors.Is(err, source.ErrNoContent) {
			src.AddSourceGroups(prefix + "正文失效")
			return nil
		}
		return err
	}
	src.RemoveSourceGroups(prefix+"目录失效", prefix+"正文失效")
	return nil
}
